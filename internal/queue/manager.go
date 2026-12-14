// Package queue runs conversions one at a time in FIFO order and provides
// the planning service used for previews.
package queue

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"shrinkfin/internal/config"
	"shrinkfin/internal/encode"
	"shrinkfin/internal/jellyfin"
	"shrinkfin/internal/media"
	"shrinkfin/internal/store"
)

// Manager owns the worker and planning logic.
type Manager struct {
	cfg  *config.Config
	jf   *jellyfin.Client
	st   *store.Store
	caps *encode.Caps
	wake chan struct{}
	// estimating lets one size estimate run at a time.
	estimating chan struct{}

	mu        sync.Mutex
	runningID string
	cancel    context.CancelFunc
}

// New creates a manager.
func New(cfg *config.Config, jf *jellyfin.Client, st *store.Store, caps *encode.Caps) *Manager {
	return &Manager{cfg: cfg, jf: jf, st: st, caps: caps, wake: make(chan struct{}, 1), estimating: make(chan struct{}, 1)}
}

// ConversionsAvailable returns why conversions are disabled, or nil. Every
// conversion runs on Quick Sync; without it Shrinkfin still browses and
// serves existing outputs.
func (m *Manager) ConversionsAvailable() error {
	if !m.caps.QSV {
		return fmt.Errorf("conversions are disabled: Intel Quick Sync is not available (%s)", m.caps.QSVError)
	}
	return nil
}

// Caps returns the detected capabilities.
func (m *Manager) Caps() *encode.Caps { return m.caps }

// Start cleans leftovers, recovers interrupted jobs and starts the worker
// and the retention loop.
func (m *Manager) Start(ctx context.Context) {
	if err := os.MkdirAll(m.cfg.IncomingDir(), 0o755); err != nil {
		slog.Error("cannot create incoming dir", "err", err)
	}
	// Half-written files from a previous run are useless: remove them.
	entries, _ := os.ReadDir(m.cfg.IncomingDir())
	for _, e := range entries {
		p := filepath.Join(m.cfg.IncomingDir(), e.Name())
		slog.Info("removing leftover temp file", "file", e.Name())
		os.RemoveAll(p)
	}
	if n := m.st.RecoverInterrupted(); n > 0 {
		slog.Warn("marked jobs as interrupted after restart", "count", n)
	}
	m.st.ExpireOutputs(time.Now())

	if err := m.ConversionsAvailable(); err != nil {
		// Queued jobs stay queued and run once Quick Sync works again.
		slog.Error("not starting the job worker", "err", err)
	} else {
		go m.worker(ctx)
	}
	go func() {
		t := time.NewTicker(m.cfg.CleanupInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				m.st.ExpireOutputs(now)
			}
		}
	}()
	m.Wake()
}

// Wake nudges the worker to look for queued jobs.
func (m *Manager) Wake() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) worker(ctx context.Context) {
	for {
		// Pick the next job and mark it as running under m.mu, so Cancel sees
		// it either as still queued (and removes it before it starts) or as
		// running (and cancels it): never removed yet converted anyway.
		jctx, cancel := context.WithCancel(ctx)
		m.mu.Lock()
		job, ok := m.st.NextQueued()
		if ok {
			m.runningID, m.cancel = job.ID, cancel
		}
		m.mu.Unlock()
		if !ok {
			cancel()
			select {
			case <-ctx.Done():
				return
			case <-m.wake:
				continue
			}
		}

		err := m.process(jctx, job)

		m.mu.Lock()
		m.runningID, m.cancel = "", nil
		m.mu.Unlock()
		cancelled := jctx.Err() != nil && ctx.Err() == nil
		cancel()
		if err == nil {
			// Done (its output is saved), even if Shrinkfin is shutting down right now.
			m.st.RemoveJob(job.ID)
		}
		if ctx.Err() != nil {
			return // shutting down: an unfinished job stays "running" and is recovered as interrupted
		}
		now := time.Now()
		switch {
		case err == nil:
		case cancelled:
			slog.Info("job cancelled", "job", job.ID, "title", job.Item.DisplayTitle())
			m.st.UpdateJob(job.ID, true, func(j *store.Job) {
				j.Status, j.Error, j.FinishedAt, j.Progress = store.StatusCancelled, "Cancelled", &now, nil
			})
		default:
			slog.Error("job failed", "job", job.ID, "title", job.Item.DisplayTitle(), "err", err)
			m.st.UpdateJob(job.ID, true, func(j *store.Job) {
				j.Status, j.Error, j.FinishedAt, j.Progress = store.StatusFailed, err.Error(), &now, nil
			})
		}
	}
}

// Cancel stops a running job or removes a queued one. Finished
// (failed/cancelled/interrupted) jobs are dismissed.
func (m *Manager) Cancel(id string) error {
	// Held across RemoveJob too, so the worker cannot pick this job up in between (see worker).
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runningID == id && m.cancel != nil {
		m.cancel()
		return nil
	}
	if !m.st.RemoveJob(id) {
		return errors.New("job not found")
	}
	return nil
}

// Retry re-queues a failed/cancelled/interrupted job at the end of the queue.
func (m *Manager) Retry(id string) error {
	// One retry at a time: a double click must not queue the job twice.
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.st.Job(id)
	if !ok {
		return errors.New("job not found")
	}
	if j.Status == store.StatusQueued || j.Status == store.StatusRunning {
		return errors.New("job is already queued or running")
	}
	m.st.RemoveJob(id)
	nj := j
	nj.ID = store.NewID()
	nj.Status = store.StatusQueued
	nj.CreatedAt = time.Now()
	nj.StartedAt, nj.FinishedAt, nj.Progress, nj.Error, nj.Plan = nil, nil, nil, "", nil
	m.st.AddJobs(&nj)
	m.Wake()
	return nil
}

// ---------------------------------------------------------------------------
// Item resolution shared by previews and jobs.

// Resolved is a Jellyfin item prepared for planning.
type Resolved struct {
	Item     *jellyfin.Item
	Snapshot media.ItemSnapshot
	Source   *media.SourceInfo
	Orig     media.OriginalLanguage
	Default  []int
}

// Resolve fetches items (and their series, for production countries) and
// builds snapshots. Missing items are returned with an error entry.
func (m *Manager) Resolve(ctx context.Context, ids []string) (map[string]*Resolved, error) {
	items, err := m.jf.Items(ctx, ids...)
	if err != nil {
		return nil, err
	}
	seriesCountries := map[string][]string{}
	var seriesIDs []string
	for _, it := range items {
		if it.Type == "Episode" && it.SeriesID != "" {
			if _, ok := seriesCountries[it.SeriesID]; !ok {
				seriesCountries[it.SeriesID] = nil
				seriesIDs = append(seriesIDs, it.SeriesID)
			}
		}
	}
	if len(seriesIDs) > 0 {
		if series, err := m.jf.Items(ctx, seriesIDs...); err == nil {
			for _, s := range series {
				seriesCountries[s.ID] = s.ProductionLocations
			}
		}
	}
	out := map[string]*Resolved{}
	for i := range items {
		it := &items[i]
		src := it.Source()
		if src == nil {
			continue
		}
		countries := it.ProductionLocations
		if it.Type == "Episode" {
			countries = seriesCountries[it.SeriesID]
		}
		orig := media.DetectOriginalLanguage(countries, src.Audio)
		out[it.ID] = &Resolved{
			Item:     it,
			Snapshot: Snapshot(it, countries, src),
			Source:   src,
			Orig:     orig,
			Default:  media.DefaultAudioSelection(orig.Code, src.Audio),
		}
	}
	return out, nil
}

// Snapshot captures item metadata for persistence.
func Snapshot(it *jellyfin.Item, countries []string, src *media.SourceInfo) media.ItemSnapshot {
	s := media.ItemSnapshot{
		ItemID: it.ID, Type: it.Type, Name: it.Name, Year: it.ProductionYear,
		SeriesID: it.SeriesID, SeriesName: it.SeriesName, SeasonNumber: it.ParentIndexNumber,
		EpisodeNumber: it.IndexNumber, Countries: countries, Source: src,
	}
	if src != nil {
		s.SourceSummary = src.Summary()
	}
	return s
}

// sourcePath returns the source file to read. Shrinkfin runs on the same
// server as Jellyfin and opens the file at the path Jellyfin reports, so the
// media must be mounted into both containers at the same path (/media).
// There is deliberately no streaming fallback: reading a remux over HTTP
// from Jellyfin is slower and less reliable than the local disk.
func sourcePath(src *media.SourceInfo) (string, error) {
	if src.Path == "" {
		return "", errors.New("no file path reported by Jellyfin for this item")
	}
	fi, err := os.Stat(src.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("source file not found at %s: mount the media into Shrinkfin at the same path as in Jellyfin (/media)", src.Path)
	case err != nil:
		return "", fmt.Errorf("cannot access the source file: %w", err)
	case fi.IsDir():
		return "", fmt.Errorf("%s is a folder (disc structure); only video files are supported", src.Path)
	}
	f, err := os.Open(src.Path)
	if err != nil {
		return "", fmt.Errorf("cannot read the source file (check the container user's permissions): %w", err)
	}
	f.Close()
	return src.Path, nil
}

// CheckMedia compares Jellyfin's library folders with what Shrinkfin can
// see at the same paths, and returns the folders that are missing here.
func (m *Manager) CheckMedia(ctx context.Context) (folders, missing []string, err error) {
	folders, err = m.jf.LibraryFolders(ctx)
	if err != nil {
		return nil, nil, err
	}
	missing = []string{}
	for _, f := range folders {
		if fi, err := os.Stat(f); err != nil || !fi.IsDir() {
			missing = append(missing, f)
		}
	}
	return folders, missing, nil
}

// LogMediaCheck logs the result of CheckMedia.
func (m *Manager) LogMediaCheck(ctx context.Context) {
	folders, missing, err := m.CheckMedia(ctx)
	switch {
	case err != nil:
		slog.Warn("cannot list Jellyfin library folders", "err", err)
	case len(missing) > 0:
		slog.Error("Jellyfin library folders are not mounted in Shrinkfin at the same path; their items cannot be converted", "missing", missing)
	default:
		slog.Info("media folders readable at the same paths as in Jellyfin", "folders", folders)
	}
}

// PlanRequest is the body of /api/plan and /api/jobs.
type PlanRequest struct {
	Items []struct {
		ItemID       string `json:"itemId"`
		AudioStreams []int  `json:"audioStreams,omitempty"`
	} `json:"items"`
	AudioLanguages []string        `json:"audioLanguages,omitempty"`
	Settings       encode.Settings `json:"settings"`
}

// ItemPlan is the preview for one item.
type ItemPlan struct {
	ItemID       string                 `json:"itemId"`
	Title        string                 `json:"title"`
	Before       string                 `json:"before"`
	Orig         media.OriginalLanguage `json:"originalLanguage"`
	AudioStreams []int                  `json:"audioStreams"`
	Plan         *encode.Plan           `json:"plan,omitempty"`
	Error        string                 `json:"error,omitempty"`
}

// Preview plans every item of a request without running anything.
func (m *Manager) Preview(ctx context.Context, req PlanRequest) ([]ItemPlan, error) {
	s, err := req.Settings.Normalize()
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(req.Items))
	for _, it := range req.Items {
		ids = append(ids, it.ItemID)
	}
	res, err := m.Resolve(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]ItemPlan, len(req.Items))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, ri := range req.Items {
		out[i].ItemID = ri.ItemID
		r, ok := res[ri.ItemID]
		if !ok {
			out[i].Error = "Item not found in Jellyfin"
			continue
		}
		wg.Add(1)
		go func(i int, explicit []int, r *Resolved) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			ip := &out[i]
			ip.Title = r.Snapshot.DisplayTitle()
			ip.Before = r.Source.Summary()
			ip.Orig = r.Orig
			ip.AudioStreams = media.SelectAudio(explicit, req.AudioLanguages, r.Orig.Code, r.Source.Audio)
			p, err := encode.BuildPlan(encode.PlanInput{
				Source: r.Source, AudioStreams: ip.AudioStreams, OrigLang: r.Orig.Code,
				Settings: s, Caps: m.caps,
			})
			if err != nil {
				ip.Error = err.Error()
				return
			}
			// Flag unreadable sources before they are queued. Skipped when
			// conversions are off anyway (e.g. UI work on a dev machine
			// without the media), so previews still show the plan.
			if m.caps.QSV {
				if _, err := sourcePath(r.Source); err != nil {
					ip.Error = err.Error()
					return
				}
			}
			ip.Plan = p
		}(i, ri.AudioStreams, r)
	}
	wg.Wait()
	return out, nil
}

// Enqueue validates a request and appends one job per item.
func (m *Manager) Enqueue(ctx context.Context, req PlanRequest) ([]store.Job, error) {
	if err := m.ConversionsAvailable(); err != nil {
		return nil, err
	}
	if len(req.Items) == 0 {
		return nil, errors.New("no items selected")
	}
	s, err := req.Settings.Normalize()
	if err != nil {
		return nil, err
	}
	previews, err := m.Preview(ctx, req)
	if err != nil {
		return nil, err
	}
	var jobs []*store.Job
	ids := make([]string, 0, len(req.Items))
	for _, it := range req.Items {
		ids = append(ids, it.ItemID)
	}
	res, err := m.Resolve(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i, p := range previews {
		if p.Error != "" {
			return nil, fmt.Errorf("%s: %s", firstNonEmpty(p.Title, p.ItemID), p.Error)
		}
		if len(p.AudioStreams) == 0 {
			return nil, fmt.Errorf("%s: at least one audio track is required", p.Title)
		}
		r := res[p.ItemID]
		j := &store.Job{
			ID: store.NewID(), Status: store.StatusQueued, CreatedAt: time.Now(),
			Item: r.Snapshot, Settings: s, AudioLanguages: req.AudioLanguages,
		}
		// Explicit per-item picks are stored as stream indices; language
		// picks are re-resolved when the job starts (in case the file
		// changed in the meantime).
		if len(req.Items[i].AudioStreams) > 0 {
			j.AudioStreams = p.AudioStreams
		} else if len(req.AudioLanguages) == 0 {
			j.AudioStreams = p.AudioStreams
		}
		jobs = append(jobs, j)
	}
	m.st.AddJobs(jobs...)
	m.Wake()
	out := make([]store.Job, len(jobs))
	for i, j := range jobs {
		out[i] = *j
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Running a job.

func (m *Manager) process(ctx context.Context, job store.Job) (err error) {
	log := slog.With("job", job.ID, "title", job.Item.DisplayTitle())
	now := time.Now()
	m.st.UpdateJob(job.ID, true, func(j *store.Job) {
		j.Status, j.StartedAt, j.Error, j.Progress = store.StatusRunning, &now, "", &encode.Progress{}
	})

	res, err := m.Resolve(ctx, []string{job.Item.ItemID})
	if err != nil {
		return err // already says "cannot reach Jellyfin (…)" or which request failed
	}
	r, ok := res[job.Item.ItemID]
	if !ok {
		return errors.New("the source item no longer exists in Jellyfin")
	}
	src := r.Source
	input, err := sourcePath(src)
	if err != nil {
		return err
	}

	probe, err := encode.Probe(ctx, m.cfg.FFprobePath, input)
	if err != nil {
		return err
	}
	fixVideoIndex(src, probe)

	audio := media.SelectAudio(job.AudioStreams, job.AudioLanguages, r.Orig.Code, src.Audio)
	outputID := store.NewID()
	plan, err := encode.BuildPlan(encode.PlanInput{
		Source: src, Probe: probe, Input: input, AudioStreams: audio, OrigLang: r.Orig.Code,
		Title: r.Snapshot.DisplayTitle(), Settings: job.Settings, Caps: m.caps,
	})
	if err != nil {
		return err
	}
	m.st.UpdateJob(job.ID, true, func(j *store.Job) {
		j.Item, j.Plan, j.AudioStreams = r.Snapshot, plan, audio
	})
	log.Info("starting conversion", "encoder", plan.EncoderName, "pipeline", plan.Pipeline, "output", plan.Summary, "input", input)
	log.Info("ffmpeg command", "cmd", encode.CommandLine(m.cfg.FFmpegPath, plan.Args))

	// Cache the poster now so the output never depends on Jellyfin later.
	// If the job fails from here on, nothing it wrote may stay behind.
	hasPoster := m.cachePoster(ctx, r.Item, outputID)
	final := ""
	defer func() {
		if err != nil {
			os.Remove(m.st.PosterPath(outputID))
			if final != "" {
				os.Remove(final)
			}
		}
	}()

	tmp := filepath.Join(m.cfg.IncomingDir(), job.ID+".mkv")
	defer os.Remove(tmp)
	result, err := encode.Run(ctx, m.cfg.FFmpegPath, plan.Args, tmp, plan.Duration, src.FrameRate, func(p encode.Progress) {
		m.st.UpdateJob(job.ID, false, func(j *store.Job) { j.Progress = &p })
	})
	if err != nil {
		return err
	}

	info, err := encode.InspectOutput(ctx, m.cfg.FFprobePath, tmp)
	if err != nil {
		return fmt.Errorf("output verification failed: %w", err)
	}
	if info.VideoCodec == "" {
		return errors.New("output verification failed: no video track in the result")
	}
	if len(info.Audio) == 0 {
		return errors.New("output verification failed: no audio track in the result")
	}
	// ffmpeg can stop early on a damaged source and still exit cleanly. Allow
	// for small differences between Jellyfin's duration and the real one.
	if plan.Duration > 60 && info.Duration < plan.Duration*0.9 {
		return fmt.Errorf("output verification failed: the result is %s long, but the source is %s",
			time.Duration(info.Duration)*time.Second, time.Duration(plan.Duration)*time.Second)
	}

	sample := job.Settings.ClipDuration > 0 || job.Settings.ClipStart > 0
	name := m.uniqueName(r.Snapshot.FileName(sample))
	if err := os.Rename(tmp, filepath.Join(m.cfg.OutputDir, name)); err != nil {
		return fmt.Errorf("moving output into place: %w", err)
	}
	// Without its sidecar (saved below) the file would never be listed or expire.
	final = filepath.Join(m.cfg.OutputDir, name)
	fi, _ := os.Stat(final)
	size := info.Size
	if fi != nil {
		size = fi.Size()
	}
	created := time.Now()
	out := &store.Output{
		ID: outputID, JobID: job.ID, FileName: name, Size: size,
		CreatedAt: created, ExpiresAt: created.Add(m.cfg.Retention()),
		Item: r.Snapshot, Settings: plan.Settings, Sample: sample,
		Before: src.Summary(), After: info, Plan: plan, HasPoster: hasPoster,
		Bench: store.Bench{
			EncoderName: plan.EncoderName, Pipeline: plan.Pipeline,
			ElapsedSec: result.Elapsed.Seconds(),
			Frames:     result.Frames, AvgFPS: result.AvgFPS, Speed: result.Speed,
			EncodedSec: plan.Duration, InputSize: src.Size, OutputSize: size,
		},
	}
	if err := m.st.AddOutput(out); err != nil {
		return fmt.Errorf("saving output metadata: %w", err)
	}
	log.Info("conversion finished", "file", name, "elapsed", result.Elapsed.Round(time.Second).String(),
		"avg_fps", fmt.Sprintf("%.1f", result.AvgFPS), "speed", fmt.Sprintf("%.2fx", result.Speed),
		"input_gb", fmt.Sprintf("%.2f", float64(src.Size)/1e9), "output_gb", fmt.Sprintf("%.2f", float64(size)/1e9))
	return nil
}

// fixVideoIndex makes sure the main video index points at a real video
// stream (not an embedded cover image) according to ffprobe.
func fixVideoIndex(src *media.SourceInfo, p *encode.ProbeResult) {
	for _, s := range p.Streams {
		if s.Index == src.VideoIndex && s.CodecType == "video" && s.Disposition["attached_pic"] != 1 {
			return
		}
	}
	for _, s := range p.Streams {
		if s.CodecType == "video" && s.Disposition["attached_pic"] != 1 {
			src.VideoIndex = s.Index
			return
		}
	}
}

func (m *Manager) uniqueName(name string) string {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	cand := name
	for i := 2; ; i++ {
		_, err := os.Stat(filepath.Join(m.cfg.OutputDir, cand))
		if os.IsNotExist(err) && !m.st.FileNameTaken(cand) {
			return cand
		}
		cand = fmt.Sprintf("%s (%d)%s", base, i, ext)
	}
}

// cachePoster stores the poster (series poster for episodes) next to the
// output's sidecar.
func (m *Manager) cachePoster(ctx context.Context, it *jellyfin.Item, outputID string) bool {
	candidates := []string{it.ID}
	if it.Type == "Episode" && it.SeriesID != "" {
		candidates = []string{it.SeriesID, it.ID}
	}
	for _, id := range candidates {
		resp, err := m.jf.Image(ctx, id, "Primary", 0, 600)
		if err != nil {
			continue
		}
		f, err := os.Create(m.st.PosterPath(outputID))
		if err != nil {
			resp.Body.Close()
			return false
		}
		_, err = io.Copy(f, resp.Body)
		resp.Body.Close()
		// Close matters here: the poster was just written, and a failed close can mean it isn't complete on disk.
		if cerr := f.Close(); err == nil && cerr == nil {
			return true
		}
	}
	os.Remove(m.st.PosterPath(outputID)) // a half-written poster, if the last try failed mid-copy
	return false
}

// RunningID returns the id of the running job, if any.
func (m *Manager) RunningID() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.runningID
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

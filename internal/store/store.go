// Package store persists Shrinkfin's state as plain JSON files, no database:
//
//	<output>/.shrinkfin/state.json          queue (jobs), written atomically
//	<output>/.shrinkfin/outputs/<id>.json   one sidecar per finished output
//	<output>/.shrinkfin/posters/<id>.jpg    cached poster per output
//
// Sidecars make each output self-describing: even if state.json were lost,
// every finished file, its metadata and its expiry date survive.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"shrinkfin/internal/encode"
	"shrinkfin/internal/media"
)

// Job statuses.
const (
	StatusQueued      = "queued"
	StatusRunning     = "running"
	StatusFailed      = "failed"
	StatusCancelled   = "cancelled"
	StatusInterrupted = "interrupted" // was running when the app stopped
)

// Job is a queued, running or unsuccessful conversion. Successful jobs turn
// into Outputs and leave the queue.
type Job struct {
	ID             string             `json:"id"`
	Status         string             `json:"status"`
	CreatedAt      time.Time          `json:"createdAt"`
	StartedAt      *time.Time         `json:"startedAt,omitempty"`
	FinishedAt     *time.Time         `json:"finishedAt,omitempty"`
	Item           media.ItemSnapshot `json:"item"`
	Settings       encode.Settings    `json:"settings"`
	AudioStreams   []int              `json:"audioStreams,omitempty"`
	AudioLanguages []string           `json:"audioLanguages,omitempty"`
	Plan           *encode.Plan       `json:"plan,omitempty"`
	Progress       *encode.Progress   `json:"progress,omitempty"`
	Error          string             `json:"error,omitempty"`
}

// Bench records how a conversion performed (speed, sizes), for comparing settings and sources.
type Bench struct {
	EncoderName string  `json:"encoderName"`
	Pipeline    string  `json:"pipeline"`
	ElapsedSec  float64 `json:"elapsedSec"`
	Frames      int64   `json:"frames"`
	AvgFPS      float64 `json:"avgFps"`
	Speed       float64 `json:"speed"`
	EncodedSec  float64 `json:"encodedSec"`
	InputSize   int64   `json:"inputSize"`
	OutputSize  int64   `json:"outputSize"`
}

// Output is a finished file.
type Output struct {
	ID        string             `json:"id"`
	JobID     string             `json:"jobId"`
	FileName  string             `json:"fileName"`
	Size      int64              `json:"size"`
	CreatedAt time.Time          `json:"createdAt"`
	ExpiresAt time.Time          `json:"expiresAt"`
	Item      media.ItemSnapshot `json:"item"`
	Settings  encode.Settings    `json:"settings"`
	Sample    bool               `json:"sample,omitempty"`
	Before    string             `json:"before"`
	After     *encode.OutputInfo `json:"after,omitempty"`
	Plan      *encode.Plan       `json:"plan,omitempty"`
	Bench     Bench              `json:"bench"`
	HasPoster bool               `json:"hasPoster"`
}

type stateFile struct {
	Version int    `json:"version"`
	Jobs    []*Job `json:"jobs"`
}

// Store is the in-memory state backed by files.
type Store struct {
	mu        sync.Mutex
	outputDir string
	dir       string
	jobs      []*Job
	outputs   map[string]*Output
	onChange  func(kind string)
}

// Open loads (or initialises) the state under outputDir/.shrinkfin.
func Open(outputDir string, onChange func(kind string)) (*Store, error) {
	s := &Store{
		outputDir: outputDir,
		dir:       filepath.Join(outputDir, ".shrinkfin"),
		outputs:   map[string]*Output{},
		onChange:  onChange,
	}
	for _, d := range []string{s.dir, s.outputsDir(), s.PostersDir()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	if b, err := os.ReadFile(s.statePath()); err == nil {
		var st stateFile
		if err := json.Unmarshal(b, &st); err != nil {
			// Keep the broken file for inspection and start with an empty
			// queue; outputs are unaffected (they have their own sidecars).
			bad := s.statePath() + ".corrupt-" + time.Now().Format("20060102-150405")
			if rerr := os.Rename(s.statePath(), bad); rerr != nil {
				slog.Error("state.json is corrupt; queue reset (could not keep a copy)", "err", err, "rename_err", rerr)
			} else {
				slog.Error("state.json is corrupt; queue reset", "saved_as", bad, "err", err)
			}
		} else {
			s.jobs = st.Jobs
		}
	}
	entries, _ := os.ReadDir(s.outputsDir())
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.outputsDir(), e.Name()))
		if err != nil {
			continue
		}
		var o Output
		if err := json.Unmarshal(b, &o); err != nil || o.ID == "" {
			slog.Warn("skipping unreadable output sidecar", "file", e.Name(), "err", err)
			continue
		}
		s.outputs[o.ID] = &o
	}
	// Posters cached by a conversion that never finished (Shrinkfin stopped
	// mid-job) belong to no output. No job runs yet, so all of them are leftovers.
	posters, _ := os.ReadDir(s.PostersDir())
	for _, e := range posters {
		if id, ok := strings.CutSuffix(e.Name(), ".jpg"); !ok || s.outputs[id] == nil {
			os.Remove(filepath.Join(s.PostersDir(), e.Name()))
		}
	}
	return s, nil
}

func (s *Store) statePath() string  { return filepath.Join(s.dir, "state.json") }
func (s *Store) outputsDir() string { return filepath.Join(s.dir, "outputs") }

// PostersDir holds cached poster images.
func (s *Store) PostersDir() string { return filepath.Join(s.dir, "posters") }

// PosterPath returns the cached poster path of an output.
func (s *Store) PosterPath(outputID string) string {
	return filepath.Join(s.PostersDir(), outputID+".jpg")
}

// OutputPath returns the absolute path of an output file.
func (s *Store) OutputPath(o *Output) string { return filepath.Join(s.outputDir, o.FileName) }

func (s *Store) changed(kind string) {
	if s.onChange != nil {
		s.onChange(kind)
	}
}

// NewID returns a random id.
func NewID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// writeJSONAtomic writes to a temp file in the same directory, fsyncs and
// renames, so readers never see a half-written file.
func writeJSONAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (s *Store) saveJobsLocked() {
	if err := writeJSONAtomic(s.statePath(), stateFile{Version: 1, Jobs: s.jobs}); err != nil {
		slog.Error("saving state.json failed", "err", err)
	}
}

// ---- jobs -----------------------------------------------------------------

// RecoverInterrupted marks jobs that were running when the app stopped.
func (s *Store) RecoverInterrupted() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, j := range s.jobs {
		if j.Status == StatusRunning {
			j.Status = StatusInterrupted
			j.Error = "Interrupted: Shrinkfin stopped while this job was running. Retry to start it again."
			now := time.Now()
			j.FinishedAt = &now
			j.Progress = nil
			n++
		}
	}
	if n > 0 {
		s.saveJobsLocked()
	}
	return n
}

// AddJobs appends jobs to the end of the queue (FIFO).
func (s *Store) AddJobs(jobs ...*Job) {
	s.mu.Lock()
	s.jobs = append(s.jobs, jobs...)
	s.saveJobsLocked()
	s.mu.Unlock()
	s.changed("jobs")
}

// Jobs returns a deep copy of all jobs in queue order.
func (s *Store) Jobs() []Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Job, len(s.jobs))
	for i, j := range s.jobs {
		out[i] = cloneJob(j)
	}
	return out
}

func cloneJob(j *Job) Job {
	c := *j
	if j.Progress != nil {
		p := *j.Progress
		c.Progress = &p
	}
	return c
}

// Job returns a copy of one job.
func (s *Store) Job(id string) (Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.ID == id {
			return cloneJob(j), true
		}
	}
	return Job{}, false
}

// NextQueued returns the first queued job, if any.
func (s *Store) NextQueued() (Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.Status == StatusQueued {
			return cloneJob(j), true
		}
	}
	return Job{}, false
}

// UpdateJob mutates a job under the lock. persist=false is used for the
// frequent progress updates (no point rewriting state.json every second).
func (s *Store) UpdateJob(id string, persist bool, fn func(*Job)) bool {
	s.mu.Lock()
	var found bool
	for _, j := range s.jobs {
		if j.ID == id {
			fn(j)
			found = true
			break
		}
	}
	if found && persist {
		s.saveJobsLocked()
	}
	s.mu.Unlock()
	if found {
		s.changed("jobs")
	}
	return found
}

// RemoveJob deletes a job from the list.
func (s *Store) RemoveJob(id string) bool {
	s.mu.Lock()
	idx := -1
	for i, j := range s.jobs {
		if j.ID == id {
			idx = i
		}
	}
	if idx >= 0 {
		s.jobs = append(s.jobs[:idx], s.jobs[idx+1:]...)
		s.saveJobsLocked()
	}
	s.mu.Unlock()
	if idx >= 0 {
		s.changed("jobs")
	}
	return idx >= 0
}

// MoveJob reorders a queued job: "up", "down", "top" or "bottom". Only
// queued jobs are moved, and only relative to other queued jobs.
func (s *Store) MoveJob(id, dir string) error {
	s.mu.Lock()
	var queued []int
	pos := -1
	for i, j := range s.jobs {
		if j.Status == StatusQueued {
			if j.ID == id {
				pos = len(queued)
			}
			queued = append(queued, i)
		}
	}
	if pos < 0 {
		s.mu.Unlock()
		return errors.New("only queued jobs can be moved")
	}
	var target int
	switch dir {
	case "up":
		target = max(pos-1, 0)
	case "down":
		target = min(pos+1, len(queued)-1)
	case "top":
		target = 0
	case "bottom":
		target = len(queued) - 1
	default:
		s.mu.Unlock()
		return fmt.Errorf("unknown direction %q", dir)
	}
	if target != pos {
		// Rotate the queued sub-sequence, keeping non-queued jobs in place.
		q := make([]*Job, len(queued))
		for i, idx := range queued {
			q[i] = s.jobs[idx]
		}
		moved := q[pos]
		q = append(q[:pos], q[pos+1:]...)
		q = append(q[:target], append([]*Job{moved}, q[target:]...)...)
		for i, idx := range queued {
			s.jobs[idx] = q[i]
		}
		s.saveJobsLocked()
	}
	s.mu.Unlock()
	s.changed("jobs")
	return nil
}

// ---- outputs --------------------------------------------------------------

// AddOutput persists a finished output.
func (s *Store) AddOutput(o *Output) error {
	if err := writeJSONAtomic(filepath.Join(s.outputsDir(), o.ID+".json"), o); err != nil {
		return err
	}
	s.mu.Lock()
	s.outputs[o.ID] = o
	s.mu.Unlock()
	s.changed("outputs")
	return nil
}

// Outputs returns all outputs, newest first.
func (s *Store) Outputs() []Output {
	s.mu.Lock()
	out := make([]Output, 0, len(s.outputs))
	for _, o := range s.outputs {
		out = append(out, *o)
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

// Output returns one output.
func (s *Store) Output(id string) (Output, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.outputs[id]
	if !ok {
		return Output{}, false
	}
	return *o, true
}

// FileNameTaken reports whether an output already uses the file name.
func (s *Store) FileNameTaken(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.outputs {
		if strings.EqualFold(o.FileName, name) {
			return true
		}
	}
	return false
}

// ExtendOutput adds d to the expiry date (counted from now if it already passed).
func (s *Store) ExtendOutput(id string, d time.Duration) (Output, error) {
	s.mu.Lock()
	o, ok := s.outputs[id]
	if !ok {
		s.mu.Unlock()
		return Output{}, errors.New("output not found")
	}
	base := o.ExpiresAt
	if now := time.Now(); base.Before(now) {
		base = now
	}
	o.ExpiresAt = base.Add(d)
	c := *o
	// Saved under the lock: two quick extends then save in order, and a
	// delete running at the same time cannot be followed by this write.
	err := writeJSONAtomic(filepath.Join(s.outputsDir(), id+".json"), &c)
	s.mu.Unlock()
	if err != nil {
		return c, err
	}
	s.changed("outputs")
	return c, nil
}

// DeleteOutput removes the file, its sidecar and its poster.
func (s *Store) DeleteOutput(id string) error {
	s.mu.Lock()
	o, ok := s.outputs[id]
	if ok {
		delete(s.outputs, id)
	}
	s.mu.Unlock()
	if !ok {
		return errors.New("output not found")
	}
	if err := os.Remove(filepath.Join(s.outputDir, o.FileName)); err != nil && !os.IsNotExist(err) {
		slog.Warn("deleting output file", "file", o.FileName, "err", err)
	}
	os.Remove(s.PosterPath(id))
	os.Remove(filepath.Join(s.outputsDir(), id+".json"))
	s.changed("outputs")
	return nil
}

// ExpireOutputs deletes outputs past their expiry date, and drops sidecars
// whose file vanished (e.g. deleted by hand on the host).
func (s *Store) ExpireOutputs(now time.Time) {
	for _, o := range s.Outputs() {
		_, statErr := os.Stat(filepath.Join(s.outputDir, o.FileName))
		switch {
		case now.After(o.ExpiresAt):
			slog.Info("retention: deleting expired output", "file", o.FileName, "expired", o.ExpiresAt.Format(time.RFC3339))
			if err := s.DeleteOutput(o.ID); err != nil {
				slog.Error("retention: could not delete output", "file", o.FileName, "err", err)
			}
		case os.IsNotExist(statErr):
			slog.Warn("output file missing on disk; removing its entry", "file", o.FileName)
			if err := s.DeleteOutput(o.ID); err != nil {
				slog.Error("could not remove the entry of a missing output", "file", o.FileName, "err", err)
			}
		}
	}
}

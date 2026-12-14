package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"shrinkfin/internal/encode"
	"shrinkfin/internal/media"
	"shrinkfin/internal/store"
)

// SizeEstimate is the measured size estimate of one item.
type SizeEstimate struct {
	ItemID        string  `json:"itemId"`
	Title         string  `json:"title"`
	EstimatedSize int64   `json:"estimatedSize"`
	VideoKbps     int     `json:"videoKbps"`
	AudioKbps     int     `json:"audioKbps"`
	Clips         int     `json:"clips"`
	SampledSec    float64 `json:"sampledSec"`
	ElapsedSec    float64 `json:"elapsedSec"`
}

// Estimate measures how big the first item of a request will be, by
// encoding a few short test clips with the request's settings (see
// encode.EstimateClips). onProgress gets the fraction done, 0 to 1.
//
// Estimates run one at a time; a running conversion is not paused, so both
// share the iGPU and both run slower.
func (m *Manager) Estimate(ctx context.Context, req PlanRequest, onProgress func(float64)) (*SizeEstimate, error) {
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
	s.ClipStart, s.ClipDuration = 0, 0

	item := req.Items[0]
	res, err := m.Resolve(ctx, []string{item.ItemID})
	if err != nil {
		return nil, err // already says "cannot reach Jellyfin (…)" or which request failed
	}
	r, ok := res[item.ItemID]
	if !ok {
		return nil, errors.New("item not found in Jellyfin")
	}
	src := r.Source
	input, err := sourcePath(src)
	if err != nil {
		return nil, err
	}

	select {
	case m.estimating <- struct{}{}:
		defer func() { <-m.estimating }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	probe, err := encode.Probe(ctx, m.cfg.FFprobePath, input)
	if err != nil {
		return nil, err
	}
	fixVideoIndex(src, probe)
	audio := media.SelectAudio(item.AudioStreams, req.AudioLanguages, r.Orig.Code, src.Audio)
	in := encode.PlanInput{
		Source: src, Probe: probe, Input: input, AudioStreams: audio, OrigLang: r.Orig.Code,
		Title: r.Snapshot.DisplayTitle(), Settings: s, Caps: m.caps,
	}
	plan, err := encode.BuildPlan(in)
	if err != nil {
		return nil, err
	}

	if err := os.MkdirAll(m.cfg.IncomingDir(), 0o755); err != nil {
		return nil, err
	}
	clips := encode.EstimateClips(plan.Duration)
	start := time.Now()
	var bytes int64
	var seconds float64
	for i, c := range clips {
		tmp := filepath.Join(m.cfg.IncomingDir(), "estimate-"+store.NewID()+".mkv")
		_, err := encode.Run(ctx, m.cfg.FFmpegPath, encode.ClipArgs(plan, in, c), tmp, c.Duration, src.FrameRate, func(p encode.Progress) {
			onProgress((float64(i) + p.Percent/100) / float64(len(clips)))
		})
		fi, statErr := os.Stat(tmp)
		os.Remove(tmp)
		if err != nil {
			return nil, fmt.Errorf("test clip %d of %d failed: %w", i+1, len(clips), err)
		}
		if statErr != nil {
			return nil, statErr
		}
		bytes += fi.Size()
		seconds += c.Duration
	}
	videoKbps := float64(bytes) * 8 / 1000 / seconds
	audioKbps := 0
	for _, ap := range plan.Audio {
		audioKbps += ap.BitrateKbps
	}
	est := &SizeEstimate{
		ItemID: item.ItemID, Title: r.Snapshot.DisplayTitle(),
		EstimatedSize: encode.EstimateSize(plan, videoKbps),
		VideoKbps:     int(videoKbps), AudioKbps: audioKbps,
		Clips: len(clips), SampledSec: seconds, ElapsedSec: time.Since(start).Seconds(),
	}
	slog.Info("size estimate", "title", est.Title, "max_height", s.MaxHeight, "quality", s.Quality,
		"video_kbps", est.VideoKbps, "estimated_gb", fmt.Sprintf("%.2f", float64(est.EstimatedSize)/1e9),
		"elapsed", time.Since(start).Round(time.Second).String())
	return est, nil
}

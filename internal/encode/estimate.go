package encode

import (
	"fmt"
	"math"
)

// With ICQ (constant quality) the output size depends on the picture:
// grain and motion cost bits, clean digital footage does not. It cannot be
// computed up front, so it is measured: a few short clips spread over the source are
// encoded with the exact settings (video only), and their bitrate is
// extrapolated to the full length.

// EstimateClip is one test clip of a size estimate, in seconds.
type EstimateClip struct {
	Start    float64
	Duration float64
}

// estimateClipSec is the length of one test clip. Long enough for the
// encoder to settle past its first keyframe, short enough that four clips
// of a 4K source take about a minute on a UHD 630.
const estimateClipSec = 15

// EstimateClips spreads test clips over a source of the given length. The
// positions skip the opening logos and the end credits, which are cheap to
// encode and would make the estimate too low.
func EstimateClips(duration float64) []EstimateClip {
	if duration < 20 {
		return []EstimateClip{{Start: 0, Duration: math.Max(duration, 1)}}
	}
	clip := math.Min(estimateClipSec, duration/8)
	var out []EstimateClip
	for _, f := range []float64{0.12, 0.35, 0.58, 0.80} {
		out = append(out, EstimateClip{Start: math.Floor(duration * f), Duration: clip})
	}
	return out
}

// ClipArgs returns ffmpeg arguments that encode only the video of one clip,
// exactly as the full conversion would (same pipeline, filters and encoder
// settings). Audio is known from the plan and is not encoded.
func ClipArgs(p *Plan, in PlanInput, c EstimateClip) []string {
	src := in.Source
	codec := p.Settings.Codec
	scale := p.Width != src.Width || p.Height != src.Height
	a := []string{"-hide_banner", "-nostdin", "-y", "-loglevel", "error", "-progress", "pipe:1", "-nostats", "-stats_period", "1"}
	a = append(a, qsvDeviceArgs(in.Caps.Device, p.Pipeline == "qsv" && p.Tonemap)...)
	if p.Pipeline == "qsv" {
		a = append(a, "-hwaccel", "qsv", "-hwaccel_device", "qs", "-hwaccel_output_format", "qsv")
	}
	a = append(a, "-probesize", "50M", "-analyzeduration", "50M", "-ss", ff(c.Start), "-i", in.Input, "-t", ff(c.Duration))
	a = append(a, "-map", fmt.Sprintf("0:%d", src.VideoIndex), "-an", "-sn", "-dn", "-map_metadata", "-1", "-map_chapters", "-1")
	a = append(a, "-vf", videoFilter(p, codec, scale))
	a = append(a, videoEncoderArgs(p, codec)...)
	return append(a, "-f", "matroska", "{{OUTPUT}}")
}

// EstimateSize extrapolates the full output size from the measured video
// bitrate: video plus the planned audio tracks, plus about 1% for the
// container, subtitles and chapters.
func EstimateSize(p *Plan, videoKbps float64) int64 {
	audioKbps := 0
	for _, ap := range p.Audio {
		audioKbps += ap.BitrateKbps
	}
	bytes := (videoKbps + float64(audioKbps)) * 1000 / 8 * p.Duration
	return int64(bytes * 1.01)
}

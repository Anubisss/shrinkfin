package encode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"shrinkfin/internal/media"
)

// ProbeResult is the subset of ffprobe's JSON we use.
type ProbeResult struct {
	Streams  []ProbeStream `json:"streams"`
	Format   ProbeFormat   `json:"format"`
	Chapters []struct {
		ID int64 `json:"id"`
	} `json:"chapters"`
}

// ProbeStream is one stream as reported by ffprobe.
type ProbeStream struct {
	Index          int               `json:"index"`
	CodecType      string            `json:"codec_type"`
	CodecName      string            `json:"codec_name"`
	Profile        string            `json:"profile"`
	Width          int               `json:"width"`
	Height         int               `json:"height"`
	PixFmt         string            `json:"pix_fmt"`
	ColorTransfer  string            `json:"color_transfer"`
	ColorPrimaries string            `json:"color_primaries"`
	ColorSpace     string            `json:"color_space"`
	Channels       int               `json:"channels"`
	ChannelLayout  string            `json:"channel_layout"`
	BitRate        string            `json:"bit_rate"`
	AvgFrameRate   string            `json:"avg_frame_rate"`
	Tags           map[string]string `json:"tags"`
	Disposition    map[string]int    `json:"disposition"`
	SideData       []map[string]any  `json:"side_data_list"`
}

// ProbeFormat is the container info.
type ProbeFormat struct {
	Duration string `json:"duration"`
	Size     string `json:"size"`
	BitRate  string `json:"bit_rate"`
}

// Lang returns the normalised stream language.
func (s ProbeStream) Lang() string { return media.NormalizeLang(s.Tags["language"]) }

// Tag returns a tag case-insensitively.
func (s ProbeStream) Tag(k string) string {
	for tk, v := range s.Tags {
		if strings.EqualFold(tk, k) {
			return v
		}
	}
	return ""
}

// DoviConfig returns the Dolby Vision configuration record, if present.
func (s ProbeStream) DoviConfig() (profile, compat int, el bool, ok bool) {
	for _, sd := range s.SideData {
		if t, _ := sd["side_data_type"].(string); t == "DOVI configuration record" {
			p, _ := sd["dv_profile"].(float64)
			c, _ := sd["dv_bl_signal_compatibility_id"].(float64)
			e, _ := sd["el_present_flag"].(float64)
			return int(p), int(c), e == 1, true
		}
	}
	return 0, 0, false, false
}

// Probe runs ffprobe on a file or URL.
func Probe(ctx context.Context, ffprobe, input string) (*ProbeResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffprobe, "-v", "error", "-hide_banner",
		"-print_format", "json", "-show_streams", "-show_format", "-show_chapters", input)
	out, err := cmd.Output()
	if err != nil {
		msg := err.Error()
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			msg = lastLines(string(ee.Stderr), 3)
		}
		return nil, fmt.Errorf("ffprobe failed: %s", msg)
	}
	var r ProbeResult
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, fmt.Errorf("ffprobe output: %w", err)
	}
	return &r, nil
}

// OutputInfo describes a finished file (from ffprobe), for the "after" view.
type OutputInfo struct {
	Width      int           `json:"width"`
	Height     int           `json:"height"`
	VideoCodec string        `json:"videoCodec"`
	BitDepth   int           `json:"bitDepth"`
	HDR        media.HDRInfo `json:"hdr"`
	Duration   float64       `json:"duration"`
	Size       int64         `json:"size"`
	Bitrate    int64         `json:"bitrate"`
	Audio      []media.Track `json:"audio"`
	Subtitles  []media.Track `json:"subtitles"`
	Chapters   int           `json:"chapters"`
	Summary    string        `json:"summary"`
}

// InspectOutput probes a finished file.
func InspectOutput(ctx context.Context, ffprobe, path string) (*OutputInfo, error) {
	p, err := Probe(ctx, ffprobe, path)
	if err != nil {
		return nil, err
	}
	o := &OutputInfo{Chapters: len(p.Chapters)}
	o.Duration, _ = strconv.ParseFloat(p.Format.Duration, 64)
	o.Size, _ = strconv.ParseInt(p.Format.Size, 10, 64)
	o.Bitrate, _ = strconv.ParseInt(p.Format.BitRate, 10, 64)
	videoSeen := false
	for _, s := range p.Streams {
		switch s.CodecType {
		case "video":
			if videoSeen || s.Disposition["attached_pic"] == 1 {
				continue
			}
			videoSeen = true
			o.Width, o.Height = s.Width, s.Height
			o.VideoCodec = s.CodecName
			o.BitDepth = 8
			if strings.Contains(s.PixFmt, "10") {
				o.BitDepth = 10
			}
			h := media.HDRInfo{Format: media.HDRNone}
			switch s.ColorTransfer {
			case "smpte2084":
				h.Format = media.HDR10
			case "arib-std-b67":
				h.Format = media.HLG
			}
			if prof, compat, el, ok := s.DoviConfig(); ok {
				h.Format = media.DolbyVision
				h.DVProfile, h.DVCompat, h.HasEL = prof, compat, el
			}
			h.Label = media.HDRLabel(h)
			o.HDR = h
		case "audio", "subtitle":
			lang := s.Lang()
			br, _ := strconv.ParseInt(s.BitRate, 10, 64)
			if br == 0 {
				br, _ = strconv.ParseInt(s.Tag("BPS"), 10, 64)
			}
			t := media.Track{
				Index: s.Index, Codec: s.CodecName, Language: lang, LanguageName: media.LangName(lang),
				Title: s.Tag("title"), Profile: s.Profile, Channels: s.Channels, ChannelLayout: s.ChannelLayout,
				Bitrate: br, Default: s.Disposition["default"] == 1, Forced: s.Disposition["forced"] == 1,
				HearingImpaired: s.Disposition["hearing_impaired"] == 1,
			}
			if s.CodecType == "audio" {
				o.Audio = append(o.Audio, t)
			} else {
				o.Subtitles = append(o.Subtitles, t)
			}
		}
	}
	vc := media.VideoCodecLabel(o.VideoCodec)
	if o.BitDepth >= 10 {
		vc += " 10-bit"
	}
	o.Summary = strings.Join([]string{o.HDR.Label, media.ResolutionLabel(o.Width, o.Height), vc}, " · ")
	return o, nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

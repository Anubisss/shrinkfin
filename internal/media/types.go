// Package media holds the domain model shared by the Jellyfin client, the
// encoder and the HTTP API: source technical info, tracks, HDR format and the
// audio track selection heuristics.
package media

import (
	"fmt"
	"strings"
)

// HDR format identifiers.
const (
	HDRNone     = "sdr"
	HDR10       = "hdr10"
	HDR10Plus   = "hdr10plus"
	HLG         = "hlg"
	DolbyVision = "dv"
)

// HDRInfo describes the dynamic range of a video stream.
type HDRInfo struct {
	// Format is the primary format: dv, hdr10plus, hdr10, hlg or sdr.
	Format string `json:"format"`
	// DVProfile is the Dolby Vision profile (5, 7, 8) when Format is dv.
	DVProfile int `json:"dvProfile,omitempty"`
	DVLevel   int `json:"dvLevel,omitempty"`
	// DVCompat is the base-layer signal compatibility id (1 = HDR10, 4 = HLG,
	// 2 = SDR, 6 = Blu-ray P7, 0 = none e.g. profile 5 IPTPQc2).
	DVCompat int `json:"dvCompat,omitempty"`
	// HasEL is true for dual-layer profile 7 (enhancement layer present).
	HasEL bool `json:"hasEl,omitempty"`
	// HDR10Plus is true when HDR10+ dynamic metadata is present alongside DV.
	HDR10Plus bool `json:"hdr10Plus,omitempty"`
	// Label is a human readable summary, e.g. "Dolby Vision P7 + HDR10".
	Label string `json:"label"`
}

// IsHDR reports whether the stream uses a PQ/HLG transfer.
func (h HDRInfo) IsHDR() bool { return h.Format != HDRNone && h.Format != "" }

// HasHDR10Base reports whether the base layer is plain HDR10-compatible PQ
// BT.2020 (true for HDR10, HDR10+, DV 7 and DV 8.1). DV profile 5 is not:
// its base layer uses Dolby's IPTPQc2 colour space and looks wrong (green /
// purple) without the RPU.
func (h HDRInfo) HasHDR10Base() bool {
	switch h.Format {
	case HDR10, HDR10Plus:
		return true
	case DolbyVision:
		return h.DVProfile != 5 && h.DVCompat != 2 && h.DVCompat != 4
	}
	return false
}

// Track is an audio or subtitle stream of the source.
type Track struct {
	// Index is the absolute stream index in the source file (ffmpeg's 0:N).
	Index           int    `json:"index"`
	Codec           string `json:"codec"`
	Language        string `json:"language"` // normalised ISO 639-2/T, "" when unknown
	LanguageName    string `json:"languageName"`
	Title           string `json:"title,omitempty"`
	DisplayTitle    string `json:"displayTitle,omitempty"`
	Profile         string `json:"profile,omitempty"`
	Channels        int    `json:"channels,omitempty"`
	ChannelLayout   string `json:"channelLayout,omitempty"`
	Bitrate         int64  `json:"bitrate,omitempty"`
	Default         bool   `json:"default,omitempty"`
	Forced          bool   `json:"forced,omitempty"`
	HearingImpaired bool   `json:"hearingImpaired,omitempty"`
	// External subtitles live in separate files next to the source; they are
	// not part of the source stream and are not copied.
	External bool `json:"external,omitempty"`
}

// IsAtmos reports whether the track advertises Dolby Atmos.
func (t Track) IsAtmos() bool {
	s := strings.ToLower(t.Profile + " " + t.Title + " " + t.DisplayTitle)
	return strings.Contains(s, "atmos")
}

// IsCommentary is a best-effort check for commentary / description tracks.
func (t Track) IsCommentary() bool {
	s := strings.ToLower(t.Title + " " + t.DisplayTitle)
	for _, k := range []string{"commentary", "comment", "kommentar", "description", "descriptive", "narrat", "audio desc"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// CodecLabel is a short human name for an audio/subtitle codec.
func CodecLabel(codec, profile string) string {
	c := strings.ToLower(codec)
	p := strings.ToLower(profile)
	switch c {
	case "eac3":
		return "E-AC-3"
	case "ac3":
		return "AC-3"
	case "truehd":
		return "TrueHD"
	case "dts", "dca":
		switch {
		case strings.Contains(p, "ma"):
			return "DTS-HD MA"
		case strings.Contains(p, "hra") || strings.Contains(p, "hd"):
			return "DTS-HD"
		case strings.Contains(p, "x"):
			return "DTS:X"
		}
		return "DTS"
	case "aac":
		return "AAC"
	case "flac":
		return "FLAC"
	case "opus":
		return "Opus"
	case "mp3":
		return "MP3"
	case "subrip", "srt":
		return "SRT"
	case "pgssub", "hdmv_pgs_subtitle":
		return "PGS"
	case "ass", "ssa":
		return "ASS"
	case "dvdsub", "dvd_subtitle", "vobsub":
		return "VobSub"
	case "mov_text":
		return "MP4 text"
	case "webvtt":
		return "WebVTT"
	}
	if strings.HasPrefix(c, "pcm") {
		return "PCM"
	}
	return strings.ToUpper(codec)
}

// ChannelsLabel formats a channel count as 2.0 / 5.1 / 7.1.
func ChannelsLabel(ch int) string {
	switch ch {
	case 0:
		return ""
	case 1:
		return "1.0"
	case 2:
		return "2.0"
	case 6:
		return "5.1"
	case 8:
		return "7.1"
	}
	return fmt.Sprintf("%dch", ch)
}

// SourceInfo is the technical summary of a source file.
type SourceInfo struct {
	MediaSourceID string  `json:"mediaSourceId"`
	Container     string  `json:"container"`
	Path          string  `json:"path,omitempty"`
	Size          int64   `json:"size"`
	Duration      float64 `json:"duration"` // seconds
	Bitrate       int64   `json:"bitrate,omitempty"`
	// VideoIndex is the absolute index of the main video stream.
	VideoIndex     int     `json:"videoIndex"`
	Width          int     `json:"width"`
	Height         int     `json:"height"`
	VideoCodec     string  `json:"videoCodec"`
	VideoProfile   string  `json:"videoProfile,omitempty"`
	BitDepth       int     `json:"bitDepth,omitempty"`
	FrameRate      float64 `json:"frameRate,omitempty"`
	ColorTransfer  string  `json:"colorTransfer,omitempty"`
	ColorPrimaries string  `json:"colorPrimaries,omitempty"`
	HDR            HDRInfo `json:"hdr"`
	Audio          []Track `json:"audio"`
	Subtitles      []Track `json:"subtitles"`
	Chapters       int     `json:"chapters"`
}

// ResolutionLabel returns "4K", "1080p", ... based on the frame size. Width
// matters for scope (2.39:1) content: 3840x1600 is still 4K.
func ResolutionLabel(w, h int) string {
	switch {
	case w >= 3200 || h >= 1800:
		return "4K"
	case w >= 2400 || h >= 1300:
		return "1440p"
	case w >= 1700 || h >= 900:
		return "1080p"
	case w >= 1100 || h >= 650:
		return "720p"
	case w == 0:
		return ""
	}
	return "SD"
}

// VideoCodecLabel returns a display name for a video codec.
func VideoCodecLabel(codec string) string {
	switch strings.ToLower(codec) {
	case "hevc", "h265":
		return "HEVC"
	case "h264", "avc":
		return "H.264"
	case "av1":
		return "AV1"
	case "vc1":
		return "VC-1"
	case "mpeg2video":
		return "MPEG-2"
	case "vp9":
		return "VP9"
	}
	return strings.ToUpper(codec)
}

// Summary returns e.g. "Dolby Vision P7 + HDR10 · 4K · HEVC".
func (s SourceInfo) Summary() string {
	parts := []string{s.HDR.Label, ResolutionLabel(s.Width, s.Height)}
	vc := VideoCodecLabel(s.VideoCodec)
	if s.BitDepth >= 10 {
		vc += fmt.Sprintf(" %d-bit", s.BitDepth)
	}
	parts = append(parts, vc)
	return joinNonEmpty(parts, " · ")
}

func joinNonEmpty(parts []string, sep string) string {
	out := parts[:0:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

// HDRLabel builds the display label for an HDRInfo.
func HDRLabel(h HDRInfo) string {
	switch h.Format {
	case DolbyVision:
		base := ""
		switch {
		case h.DVProfile == 5:
			base = ""
		case h.HDR10Plus:
			base = " + HDR10+"
		case h.DVCompat == 4:
			base = " + HLG"
		case h.DVCompat == 2:
			base = " + SDR"
		default:
			base = " + HDR10"
		}
		p := fmt.Sprintf("P%d", h.DVProfile)
		if h.DVProfile == 8 && h.DVCompat == 1 {
			p = "P8.1"
		}
		if h.DVProfile == 7 && h.HasEL {
			p = "P7 (dual layer)"
		}
		if h.DVProfile == 0 {
			p = ""
		}
		return strings.TrimSpace("Dolby Vision " + p + base)
	case HDR10Plus:
		return "HDR10+"
	case HDR10:
		return "HDR10"
	case HLG:
		return "HLG"
	}
	return "SDR"
}

package encode

import "fmt"

// Settings are the conversion options. The UI starts from Defaults and
// sends every value; Normalize validates and clamps them. All encoding runs
// on the Intel iGPU (Quick Sync).
type Settings struct {
	// MaxHeight is the bounding box height: 720, 1080, 1440 or 2160
	// (0 = keep source). The width box is 16:9 (e.g. 2560 for 1440), so
	// scope movies (3840x1600) become 2560x1066. Never upscales.
	MaxHeight int    `json:"maxHeight"`
	Codec     string `json:"codec"` // hevc | h264

	// Quality is the Quick Sync ICQ (constant quality) value: lower = better
	// and bigger. The size follows from the picture; see estimate.go.
	Quality int `json:"quality"`

	HDR string `json:"hdr"` // auto (keep the source's HDR) | sdr (tone-map)

	AudioCodec   string `json:"audioCodec"`   // auto | eac3 | aac | copy
	AudioBitrate int    `json:"audioBitrate"` // kbps for a 5.1 E-AC-3 encode

	// Optional sample encode: start offset and length in seconds. Useful to
	// judge quality before converting a whole season.
	ClipStart    float64 `json:"clipStart,omitempty"`
	ClipDuration float64 `json:"clipDuration,omitempty"`
}

// Defaults are the settings every conversion starts with, and why:
//
//   - 1440p: close to native on tablet and laptop screens and more than a
//     phone screen can show. 4K would mostly cost encode time and size; it
//     is one click away in Advanced.
//   - HEVC 10-bit: practically every recent phone, tablet and computer
//     decodes it in hardware, it is
//     ~40% smaller than H.264 at the same quality, and 10-bit avoids banding
//     in gradients (skies, dark scenes), even for SDR.
//   - ICQ (Quick Sync's constant-quality mode) instead of fixed bitrates:
//     a dark drama gets few bits and a grainy action film gets more. ICQ
//     cannot be combined with a max bitrate on Gen9 (UHD 630), so encodes
//     are uncapped; ICQ is well behaved in practice. ICQ 18 keeps skin
//     texture and film grain. Gen9 Quick Sync is less efficient per bit
//     than x265, so this sits about 2 steps lower (better) than the x265
//     CRF that looks equivalent.
//   - Audio: E-AC-3 5.1 at 1024 kbps (Dolby Digital Plus; generous headroom
//     for ffmpeg's encoder, ~0.46 GB per hour; passes through to AirPods
//     spatial audio / AV receivers). Stereo re-encodes get AAC 256k;
//     tracks that are already AC-3/E-AC-3/AAC at a sane bitrate are copied,
//     which also keeps E-AC-3 Atmos (JOC) intact.
var Defaults = Settings{MaxHeight: 1440, Codec: "hevc", Quality: 18, HDR: "auto", AudioCodec: "auto", AudioBitrate: 1024}

// Normalize validates the settings, fills in empty values from Defaults
// and clamps the rest.
func (s Settings) Normalize() (Settings, error) {
	switch s.MaxHeight {
	case 0, 480, 720, 1080, 1440, 2160:
	default:
		return s, fmt.Errorf("unsupported resolution %d", s.MaxHeight)
	}
	switch s.Codec {
	case "hevc", "h264":
	case "":
		s.Codec = "hevc"
	default:
		return s, fmt.Errorf("unsupported codec %q", s.Codec)
	}
	if s.Quality == 0 {
		s.Quality = Defaults.Quality
	}
	s.Quality = clamp(s.Quality, 10, 40)
	switch s.HDR {
	case "auto", "sdr":
	case "", "hdr10": // "hdr10" was once offered, but always did the same as "auto"
		s.HDR = "auto"
	default:
		return s, fmt.Errorf("unsupported HDR mode %q", s.HDR)
	}
	switch s.AudioCodec {
	case "auto", "eac3", "aac", "copy":
	case "":
		s.AudioCodec = "auto"
	default:
		return s, fmt.Errorf("unsupported audio codec %q", s.AudioCodec)
	}
	if s.AudioBitrate == 0 {
		s.AudioBitrate = Defaults.AudioBitrate
	}
	s.AudioBitrate = clamp(s.AudioBitrate, 96, 1536)
	if s.ClipStart < 0 {
		s.ClipStart = 0
	}
	if s.ClipDuration < 0 {
		s.ClipDuration = 0
	}
	return s, nil
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

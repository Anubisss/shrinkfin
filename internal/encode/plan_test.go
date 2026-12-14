package encode

import (
	"slices"
	"strings"
	"testing"

	"shrinkfin/internal/media"
)

// caps returns a Quick Sync machine, with or without OpenCL tone-mapping.
func caps(opencl bool) *Caps {
	return &Caps{Zscale: true, QSV: true, OpenCL: opencl, Device: "/dev/dri/renderD128"}
}

func source(hdr media.HDRInfo) *media.SourceInfo {
	return &media.SourceInfo{
		Width: 3840, Height: 2160, VideoCodec: "hevc", BitDepth: 10, Duration: 7200, FrameRate: 23.976, HDR: hdr,
		Audio: []media.Track{
			{Index: 1, Codec: "truehd", Language: "eng", Channels: 8},
			{Index: 2, Codec: "eac3", Language: "eng", Channels: 6, Bitrate: 640000},
		},
		Subtitles: []media.Track{{Index: 3, Codec: "subrip", Language: "eng"}, {Index: 4, Codec: "mov_text", Language: "hun"}, {Index: 5, Codec: "dvb_teletext"}},
	}
}

func settings() Settings {
	s, err := Defaults.Normalize()
	if err != nil {
		panic(err)
	}
	return s
}

var (
	p7  = media.HDRInfo{Format: media.DolbyVision, DVProfile: 7, DVCompat: 6, HasEL: true}
	p81 = media.HDRInfo{Format: media.DolbyVision, DVProfile: 8, DVCompat: 1}
	p84 = media.HDRInfo{Format: media.DolbyVision, DVProfile: 8, DVCompat: 4}
	p5  = media.HDRInfo{Format: media.DolbyVision, DVProfile: 5}
	h10 = media.HDRInfo{Format: media.HDR10}
	sdr = media.HDRInfo{Format: media.HDRNone}
)

func plan(t *testing.T, in PlanInput) *Plan {
	t.Helper()
	if in.AudioStreams == nil {
		in.AudioStreams = []int{1}
	}
	if in.Input == "" {
		in.Input = "/src.mkv"
	}
	p, err := BuildPlan(in)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	return p
}

func TestHDRDecisions(t *testing.T) {
	cases := []struct {
		name         string
		hdr          media.HDRInfo
		mode         string // settings.HDR
		opencl       bool
		wantHDR      string
		wantTonemap  bool
		wantPipeline string
	}{
		{"P8.1 keeps HDR10 base", p81, "auto", true, media.HDR10, false, "qsv"},
		{"P7 keeps HDR10 base", p7, "auto", true, media.HDR10, false, "qsv"},
		{"P8.4 keeps HLG base", p84, "auto", true, media.HLG, false, "qsv"},
		{"P5 tone-maps to SDR", p5, "auto", true, media.HDRNone, true, "qsv"},
		{"P5 even if HDR10 asked", p5, "hdr10", true, media.HDRNone, true, "qsv"},
		{"HDR10 stays HDR10", h10, "auto", true, media.HDR10, false, "qsv"},
		{"HDR10 to SDR on GPU", h10, "sdr", true, media.HDRNone, true, "qsv"},
		{"HDR10 to SDR without OpenCL", h10, "sdr", false, media.HDRNone, true, "hybrid"},
		{"DV to SDR", p81, "sdr", true, media.HDRNone, true, "qsv"},
		{"SDR stays SDR", sdr, "auto", true, media.HDRNone, false, "qsv"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := settings()
			s.HDR = c.mode
			p := plan(t, PlanInput{Source: source(c.hdr), Settings: s, Caps: caps(c.opencl)})
			if p.HDR != c.wantHDR || p.Tonemap != c.wantTonemap || p.Pipeline != c.wantPipeline {
				t.Errorf("got hdr=%q tonemap=%v pipeline=%s, want %q %v %s (notes: %v)",
					p.HDR, p.Tonemap, p.Pipeline, c.wantHDR, c.wantTonemap, c.wantPipeline, p.Notes)
			}
			args := strings.Join(p.Args, " ")
			if !strings.Contains(args, "-c:v hevc_qsv") || strings.Contains(args, "libx26") || strings.Contains(args, "dolbyvision") {
				t.Errorf("unexpected encoder args: %s", args)
			}
			if c.wantTonemap && c.wantPipeline == "qsv" && !strings.Contains(args, "tonemap_opencl") {
				t.Errorf("GPU tone-mapping expected: %s", args)
			}
			if c.wantTonemap && c.wantPipeline == "hybrid" && !strings.Contains(args, "zscale") {
				t.Errorf("zscale tone-mapping expected: %s", args)
			}
		})
	}
}

func TestP5NeedsOpenCL(t *testing.T) {
	_, err := BuildPlan(PlanInput{Source: source(p5), Settings: settings(), Caps: caps(false), AudioStreams: []int{1}})
	if err == nil {
		t.Error("profile 5 without OpenCL must be rejected")
	}
}

func TestICQAndCodec(t *testing.T) {
	p := plan(t, PlanInput{Source: source(h10), Settings: settings(), Caps: caps(true)})
	i := slices.Index(p.Args, "-global_quality")
	if i < 0 || p.Args[i+1] != "18" || p.EncoderName != "hevc_qsv" || p.Width != 2560 || p.Height != 1440 {
		t.Errorf("defaults should be 1440p hevc_qsv ICQ 18: %dx%d %v", p.Width, p.Height, p.Args)
	}
	s := settings()
	s.Codec = "h264"
	p = plan(t, PlanInput{Source: source(h10), Settings: s, Caps: caps(true)})
	if p.EncoderName != "h264_qsv" || p.HDR != media.HDRNone || !p.Tonemap {
		t.Errorf("H.264 must be SDR on h264_qsv: enc=%s hdr=%s", p.EncoderName, p.HDR)
	}
	if _, err := (Settings{Codec: "av1"}).Normalize(); err == nil {
		t.Error("AV1 output must be rejected (the UHD 630 cannot encode it)")
	}
}

func TestHybridForUndecodableSource(t *testing.T) {
	src := source(sdr)
	src.VideoCodec = "av1"
	p := plan(t, PlanInput{Source: src, Settings: settings(), Caps: caps(true)})
	if p.Pipeline != "hybrid" || !strings.Contains(strings.Join(p.Args, " "), "hwupload") {
		t.Errorf("AV1 source should decode in software and upload: %s", p.Pipeline)
	}
}

func TestScaleAndStreams(t *testing.T) {
	src := source(h10)
	src.Width, src.Height = 3840, 1608
	s := settings()
	s.MaxHeight = 1080
	p := plan(t, PlanInput{Source: src, Settings: s, Caps: caps(true), AudioStreams: []int{2, 1}})
	if p.Width != 1920 || p.Height != 804 {
		t.Errorf("scale: %dx%d", p.Width, p.Height)
	}
	if p.Audio[0].Action != "copy" || p.Audio[1].Action != "encode" || p.Audio[1].Codec != "eac3" || p.Audio[1].Channels != 6 {
		t.Errorf("audio: %+v", p.Audio)
	}
	if !p.Audio[0].Default || p.Audio[1].Default {
		t.Error("first selected track must be default")
	}
	acts := []string{}
	for _, s := range p.Subtitles {
		acts = append(acts, s.Action)
	}
	if strings.Join(acts, ",") != "copy,convert,drop" {
		t.Errorf("subs: %v", acts)
	}
	// Never upscale.
	if w, h := fitBox(1280, 720, 1080); w != 1280 || h != 720 {
		t.Errorf("upscaled to %dx%d", w, h)
	}
	// Samples drop subtitles.
	s = settings()
	s.ClipDuration = 60
	p = plan(t, PlanInput{Source: src, Settings: s, Caps: caps(true)})
	for _, sp := range p.Subtitles {
		if sp.Action != "drop" {
			t.Error("sample should not include subtitles")
		}
	}
}

func TestNoAudioRejected(t *testing.T) {
	_, err := BuildPlan(PlanInput{Source: source(h10), Settings: settings(), Caps: caps(true), AudioStreams: []int{}})
	if err == nil {
		t.Error("expected error without audio")
	}
}

// The audio tracks of a typical UHD release (dub first and default, English
// original in four flavours): the pre-selected English track must be the one
// that is copied unchanged and keeps Atmos.
func TestDefaultAudioIsCopiedWithAtmos(t *testing.T) {
	atmos := func(codec string) string {
		if codec == "truehd" {
			return "Dolby TrueHD + Dolby Atmos"
		}
		return "Dolby Digital Plus + Dolby Atmos"
	}
	audio := []media.Track{
		{Index: 1, Language: "hun", Codec: "eac3", Channels: 8, Bitrate: 640_000, Default: true},
		{Index: 2, Language: "hun", Codec: "ac3", Channels: 6, Bitrate: 640_000},
		{Index: 3, Language: "eng", Codec: "eac3", Channels: 8, Bitrate: 1_536_000, Profile: atmos("eac3")},
		{Index: 4, Language: "eng", Codec: "eac3", Channels: 6, Bitrate: 768_000, Profile: atmos("eac3")},
		{Index: 5, Language: "eng", Codec: "truehd", Channels: 8, Bitrate: 4_820_000, Profile: atmos("truehd")},
		{Index: 6, Language: "eng", Codec: "dts", Channels: 6, Bitrate: 3_785_000, Profile: "DTS-HD MA"},
	}
	orig := media.DetectOriginalLanguage([]string{"United States of America"}, audio)
	if got := media.DefaultAudioSelection(orig.Code, audio); !slices.Equal(got, []int{4}) {
		t.Fatalf("default selection = %v, want [4]", got)
	}
	s := settings()
	want := map[int]struct {
		action string
		atmos  bool
	}{
		1: {"copy", false}, 2: {"copy", false},
		3: {"encode", false}, // over MaxCopyKbps: E-AC-3 5.1, Atmos lost
		4: {"copy", true},
		5: {"encode", false}, 6: {"encode", false},
	}
	for _, tr := range audio {
		ap := planAudio(tr, s)
		w := want[tr.Index]
		if ap.Action != w.action || strings.Contains(ap.Label, "Atmos") != w.atmos {
			t.Errorf("track %d: %s %q, want %s atmos=%v", tr.Index, ap.Action, ap.Label, w.action, w.atmos)
		}
	}
}

// With the default settings, re-encoded surround gets E-AC-3 5.1 at 1024k
// and re-encoded stereo gets AAC at 256k.
func TestDefaultAudioBitrates(t *testing.T) {
	src := source(sdr)
	src.Audio = append(src.Audio, media.Track{Index: 6, Codec: "flac", Language: "hun", Channels: 2})
	p := plan(t, PlanInput{Source: src, Settings: settings(), Caps: caps(true), AudioStreams: []int{1, 6}})
	want := []struct {
		codec          string
		channels, kbps int
	}{{"eac3", 6, 1024}, {"aac", 2, 256}}
	for i, w := range want {
		a := p.Audio[i]
		if a.Action != "encode" || a.Codec != w.codec || a.Channels != w.channels || a.BitrateKbps != w.kbps {
			t.Errorf("track %d: got %s %s %dch %dk, want encode %s %dch %dk", i, a.Action, a.Codec, a.Channels, a.BitrateKbps, w.codec, w.channels, w.kbps)
		}
	}
	args := strings.Join(p.Args, " ")
	for _, s := range []string{"-c:a:0 eac3 -b:a:0 1024k -ac:a:0 6", "-c:a:1 aac -b:a:1 256k -ac:a:1 2"} {
		if !strings.Contains(args, s) {
			t.Errorf("ffmpeg args lack %q", s)
		}
	}
}

// A sample that starts after the end of the source is rejected with a clear
// message instead of producing an empty file.
func TestSampleStartPastEnd(t *testing.T) {
	s := settings()
	s.ClipStart, s.ClipDuration = 150*60, 60 // the test source is 2 h long
	_, err := BuildPlan(PlanInput{Source: source(sdr), Settings: s, Caps: caps(true), AudioStreams: []int{2}})
	if err == nil || !strings.Contains(err.Error(), "only 120 minutes long") {
		t.Fatalf("got %v, want a sample-past-the-end error", err)
	}
}

// "hdr10" is no longer offered; old saved settings and queued jobs that
// still carry it behave as "auto", as they always did.
func TestHDR10SettingIsAuto(t *testing.T) {
	s, err := Settings{HDR: "hdr10"}.Normalize()
	if err != nil || s.HDR != "auto" {
		t.Fatalf("got %q, %v; want auto", s.HDR, err)
	}
}

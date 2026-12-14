package encode

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"shrinkfin/internal/media"
)

// PlanInput is everything needed to plan one conversion.
type PlanInput struct {
	Source *media.SourceInfo
	// Probe is ffprobe's view of the source. It is nil for previews; at job
	// time it is authoritative for stream indices, subtitles and attachments.
	Probe        *ProbeResult
	Input        string
	AudioStreams []int
	OrigLang     string
	Title        string
	Settings     Settings // normalised
	Caps         *Caps
}

// AudioPlan describes one output audio track.
type AudioPlan struct {
	SourceIndex  int    `json:"sourceIndex"`
	Language     string `json:"language"`
	LanguageName string `json:"languageName"`
	Action       string `json:"action"` // copy | encode
	Codec        string `json:"codec"`
	Channels     int    `json:"channels"`
	BitrateKbps  int    `json:"bitrateKbps"`
	Label        string `json:"label"`
	SourceLabel  string `json:"sourceLabel"`
	Default      bool   `json:"default"`
	title        string
}

// SubPlan describes one output subtitle track.
type SubPlan struct {
	SourceIndex  int    `json:"sourceIndex"`
	Language     string `json:"language"`
	LanguageName string `json:"languageName"`
	Codec        string `json:"codec"`
	Action       string `json:"action"` // copy | convert | drop
	Forced       bool   `json:"forced,omitempty"`
	HI           bool   `json:"hearingImpaired,omitempty"`
	Title        string `json:"title,omitempty"`
}

// Plan is the resolved conversion: what will be produced and how.
type Plan struct {
	Settings    Settings `json:"settings"` // effective settings
	EncoderName string   `json:"encoderName"`
	// Pipeline is "qsv" (decode, scale, tone-map and encode on the GPU) or
	// "hybrid" (software decode and filters, GPU encode) for sources the
	// UHD 630 cannot decode or when GPU tone-mapping is unavailable.
	Pipeline  string      `json:"pipeline"`
	Width     int         `json:"width"`
	Height    int         `json:"height"`
	HDR       string      `json:"hdr"` // hdr10 | hlg | sdr
	Tonemap   bool        `json:"tonemap"`
	Summary   string      `json:"summary"`
	Audio     []AudioPlan `json:"audio"`
	Subtitles []SubPlan   `json:"subtitles"`
	Chapters  int         `json:"chapters"`
	Notes     []string    `json:"notes"`
	Duration  float64     `json:"duration"`
	Args      []string    `json:"-"`
}

func (p *Plan) note(format string, a ...any) { p.Notes = append(p.Notes, fmt.Sprintf(format, a...)) }

// BuildPlan resolves settings against the source and capabilities.
func BuildPlan(in PlanInput) (*Plan, error) {
	src := in.Source
	s := in.Settings
	caps := in.Caps
	p := &Plan{Settings: s, Chapters: src.Chapters, Notes: []string{}, Audio: []AudioPlan{}, Subtitles: []SubPlan{}}

	if len(src.Audio) == 0 {
		return nil, fmt.Errorf("source has no audio track")
	}
	if len(in.AudioStreams) == 0 {
		return nil, fmt.Errorf("at least one audio track must be selected")
	}

	// ---- dynamic range ---------------------------------------------------
	// Quick Sync cannot write Dolby Vision metadata, so Dolby Vision sources
	// keep their base layer (HDR10, HLG or SDR). Profile 5 has no such base
	// layer: its picture is only correct after applying the Dolby Vision
	// reshaping, which the GPU tone-mapper (tonemap_opencl) does on the way
	// to SDR.
	codec := s.Codec
	hdrIn := src.HDR
	p5 := hdrIn.Format == media.DolbyVision && !hdrIn.HasHDR10Base() && hdrIn.DVCompat != 2 && hdrIn.DVCompat != 4
	base := hdrIn.Format
	if base == media.DolbyVision {
		switch hdrIn.DVCompat {
		case 4:
			base = media.HLG
		case 2:
			base = media.HDRNone
		default:
			base = media.HDR10 // profiles 7, 8.1 and (for tone-mapping) 5
		}
	}
	if base == media.HDR10Plus {
		base = media.HDR10
	}
	out := base
	switch {
	case p5:
		if !caps.OpenCL {
			msg := "Dolby Vision profile 5 needs GPU tone-mapping (OpenCL), which is not available"
			if caps.OpenCLError != "" {
				msg += ": " + caps.OpenCLError
			}
			return nil, errors.New(msg)
		}
		out = media.HDRNone
		p.note("Dolby Vision profile 5 has no HDR10 base layer, so it is tone-mapped to SDR using its Dolby Vision metadata.")
	case s.HDR == "sdr" && base != media.HDRNone:
		out = media.HDRNone
	case hdrIn.Format == media.DolbyVision:
		p.note("Quick Sync cannot write Dolby Vision metadata; the %s base layer is kept.", media.HDRLabel(media.HDRInfo{Format: base}))
	}
	if codec == "h264" && out != media.HDRNone {
		out = media.HDRNone
		p.note("H.264 output is always SDR; HDR is tone-mapped.")
	}
	p.HDR = out
	p.Tonemap = out == media.HDRNone && base != media.HDRNone
	if p.Tonemap && !caps.OpenCL && !caps.Zscale {
		return nil, fmt.Errorf("HDR to SDR tone-mapping needs OpenCL or ffmpeg with zscale")
	}
	if hdrIn.HDR10Plus && out == media.HDR10 {
		p.note("HDR10+ dynamic metadata is not carried over; the file is plain HDR10.")
	}

	// ---- size ------------------------------------------------------------
	p.Width, p.Height = fitBox(src.Width, src.Height, s.MaxHeight)
	scale := p.Width != src.Width || p.Height != src.Height

	p.Duration = src.Duration
	if src.Duration > 0 && s.ClipStart >= src.Duration {
		return nil, fmt.Errorf("the sample starts at minute %d, but the video is only %d minutes long",
			int(s.ClipStart/60), int(src.Duration/60))
	}
	if s.ClipDuration > 0 {
		p.Duration = math.Min(s.ClipDuration, math.Max(src.Duration-s.ClipStart, 1))
	} else if s.ClipStart > 0 {
		p.Duration = math.Max(src.Duration-s.ClipStart, 1)
	}

	// ---- audio -----------------------------------------------------------
	byIndex := map[int]media.Track{}
	for _, t := range src.Audio {
		byIndex[t.Index] = t
	}
	for i, idx := range in.AudioStreams {
		t, ok := byIndex[idx]
		if !ok {
			return nil, fmt.Errorf("audio stream %d does not exist in the source", idx)
		}
		if in.Probe != nil && !probeHasType(in.Probe, idx, "audio") {
			return nil, fmt.Errorf("stream %d is not an audio stream in the source file", idx)
		}
		ap := planAudio(t, s)
		ap.Default = i == 0
		p.Audio = append(p.Audio, ap)
	}

	// ---- subtitles -------------------------------------------------------
	p.Subtitles = planSubtitles(src, in.Probe)
	if s.ClipDuration > 0 {
		// With a time limit, ffmpeg keeps reading the source until every
		// subtitle stream shows a packet past the end. Sparse tracks (e.g.
		// forced subs) can make that gigabytes of extra reading, so samples skip
		// subtitles. Full conversions always include them.
		for i := range p.Subtitles {
			p.Subtitles[i].Action = "drop"
		}
		if len(p.Subtitles) > 0 {
			p.note("Samples skip subtitles; full conversions copy all of them.")
		}
	}

	// ---- pipeline ----------------------------------------------------------
	switch {
	case p.Tonemap && !caps.OpenCL:
		p.Pipeline = "hybrid"
		p.note("GPU tone-mapping (OpenCL) is unavailable; tone-mapping on the CPU, encoding on the GPU.")
	case !hwDecodable(src):
		p.Pipeline = "hybrid"
		p.note("The iGPU cannot decode %s; decoding on the CPU, encoding on the GPU.", media.VideoCodecLabel(src.VideoCodec))
	default:
		p.Pipeline = "qsv"
	}
	if p.Pipeline == "hybrid" && p.Tonemap && !caps.Zscale {
		return nil, fmt.Errorf("tone-mapping this source needs ffmpeg with zscale")
	}

	p.Summary = summary(p, codec)
	if in.Input != "" {
		p.Args = buildArgs(p, in, codec, scale)
	}
	return p, nil
}

func summary(p *Plan, codec string) string {
	hdr := media.HDRLabel(media.HDRInfo{Format: p.HDR})
	if p.Tonemap {
		hdr = "SDR (tone-mapped)"
	}
	vc := media.VideoCodecLabel(codec)
	if codec != "h264" {
		vc += " 10-bit"
	}
	return fmt.Sprintf("%s · %s · %s", hdr, media.ResolutionLabel(p.Width, p.Height), vc)
}

// fitBox scales (w, h) to fit a 16:9 box of the given height, keeping the
// aspect ratio and never upscaling. Dimensions are rounded to even numbers.
func fitBox(w, h, maxH int) (int, int) {
	if maxH == 0 || w == 0 || h == 0 {
		return w, h
	}
	maxW := maxH * 16 / 9
	if maxH == 480 {
		maxW = 854
	}
	if w <= maxW && h <= maxH {
		return w, h
	}
	r := math.Min(float64(maxW)/float64(w), float64(maxH)/float64(h))
	even := func(v float64) int { return int(math.Round(v/2)) * 2 }
	return even(float64(w) * r), even(float64(h) * r)
}

// hwDecodable reports whether the UHD 630 can decode the source in hardware.
// Gen9.5 decodes H.264 (8-bit), HEVC Main/Main10, VP9, VC-1 and MPEG-2; it
// cannot decode AV1 or H.264 High 10.
func hwDecodable(src *media.SourceInfo) bool {
	switch src.VideoCodec {
	case "hevc", "vp9", "vc1", "mpeg2video":
		return true
	case "h264":
		return src.BitDepth <= 8 && !strings.Contains(strings.ToLower(src.VideoProfile), "10")
	}
	return false
}

// Audio rules ("auto"):
//   - AAC / AC-3 / E-AC-3 up to 1 Mbit/s: copy (no generation loss, keeps
//     Atmos in E-AC-3 JOC).
//   - Anything multichannel otherwise (TrueHD, DTS, DTS-HD MA, FLAC, PCM,
//     >1 Mbit/s E-AC-3): E-AC-3 5.1 at the set bitrate (1024k). 7.1 is
//     downmixed to 5.1 (ffmpeg's E-AC-3 encoder tops out at 5.1).
//   - Stereo/mono otherwise: AAC at 30% of the set bitrate, 128k–256k.
func planAudio(t media.Track, s Settings) AudioPlan {
	ap := AudioPlan{
		SourceIndex:  t.Index,
		Language:     t.Language,
		LanguageName: t.LanguageName,
		SourceLabel:  trackLabel(t.Codec, t.Profile, t.Channels),
		title:        t.Title,
	}
	srcKbps := int(t.Bitrate / 1000)
	codec := strings.ToLower(t.Codec)
	mode := s.AudioCodec
	if mode == "auto" {
		switch {
		case t.Copyable():
			mode = "copy"
		case t.Channels > 2:
			mode = "eac3"
		default:
			mode = "aac"
		}
	}
	switch mode {
	case "copy":
		ap.Action, ap.Codec, ap.Channels = "copy", codec, t.Channels
		ap.BitrateKbps = srcKbps
		if ap.BitrateKbps == 0 {
			ap.BitrateKbps = 640
		}
	case "eac3":
		ap.Action, ap.Codec = "encode", "eac3"
		ap.Channels = min(max(t.Channels, 1), 6)
		ap.BitrateKbps = s.AudioBitrate
		if ap.Channels <= 2 {
			ap.BitrateKbps = min(s.AudioBitrate, 256)
		}
	case "aac":
		ap.Action, ap.Codec = "encode", "aac"
		ap.Channels = min(max(t.Channels, 1), 6)
		if ap.Channels > 2 {
			ap.BitrateKbps = min(max(s.AudioBitrate*6/10, 256), 512)
		} else {
			ap.BitrateKbps = min(max(s.AudioBitrate*3/10, 128), 256)
		}
	}
	ap.Label = trackLabel(ap.Codec, "", ap.Channels)
	if ap.Action == "copy" {
		ap.Label = ap.SourceLabel
		if t.IsAtmos() && !strings.Contains(ap.Label, "Atmos") {
			ap.Label += " Atmos"
		}
	}
	return ap
}

func trackLabel(codec, profile string, ch int) string {
	return strings.TrimSpace(media.CodecLabel(codec, profile) + " " + media.ChannelsLabel(ch))
}

// Subtitles: Infuse reads SRT, ASS/SSA, PGS, VobSub and WebVTT from MKV, so
// they are copied untouched. MP4 "mov_text" cannot live in MKV and becomes
// SRT. Teletext / closed-caption streams are dropped.
func planSubtitles(src *media.SourceInfo, probe *ProbeResult) []SubPlan {
	out := []SubPlan{}
	add := func(idx int, codec, lang, title string, forced, hi bool) {
		sp := SubPlan{SourceIndex: idx, Codec: codec, Language: lang, LanguageName: media.LangName(lang),
			Title: title, Forced: forced, HI: hi, Action: "copy"}
		switch strings.ToLower(codec) {
		case "mov_text", "tx3g", "text":
			sp.Action, sp.Codec = "convert", "subrip"
		case "subrip", "srt", "ass", "ssa", "hdmv_pgs_subtitle", "pgssub", "dvd_subtitle", "dvdsub", "webvtt":
		default:
			sp.Action = "drop"
		}
		out = append(out, sp)
	}
	if probe != nil {
		for _, s := range probe.Streams {
			if s.CodecType == "subtitle" {
				add(s.Index, s.CodecName, s.Lang(), s.Tag("title"), s.Disposition["forced"] == 1, s.Disposition["hearing_impaired"] == 1)
			}
		}
		return out
	}
	for _, t := range src.Subtitles {
		if !t.External {
			add(t.Index, t.Codec, t.Language, t.Title, t.Forced, t.HearingImpaired)
		}
	}
	return out
}

func probeHasType(p *ProbeResult, idx int, typ string) bool {
	for _, s := range p.Streams {
		if s.Index == idx {
			return s.CodecType == typ
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// ffmpeg command line

// zscale-based HDR -> SDR tone-mapping (Hable, no desaturation) for the
// hybrid pipeline, done after scaling so it runs on fewer pixels.
const swTonemap = "zscale=t=linear:npl=100,format=gbrpf32le,zscale=p=bt709,tonemap=tonemap=hable:desat=0,zscale=t=bt709:m=bt709:r=tv"

func buildArgs(p *Plan, in PlanInput, codec string, scale bool) []string {
	s := p.Settings
	src := in.Source
	a := []string{"-hide_banner", "-nostdin", "-y", "-loglevel", "error", "-progress", "pipe:1", "-nostats", "-stats_period", "1"}

	// Hardware setup and input options.
	a = append(a, qsvDeviceArgs(in.Caps.Device, p.Pipeline == "qsv" && p.Tonemap)...)
	if p.Pipeline == "qsv" {
		a = append(a, "-hwaccel", "qsv", "-hwaccel_device", "qs", "-hwaccel_output_format", "qsv")
	}
	a = append(a, "-probesize", "50M", "-analyzeduration", "50M")
	if s.ClipStart > 0 {
		a = append(a, "-ss", ff(s.ClipStart))
	}
	a = append(a, "-i", in.Input)
	if s.ClipDuration > 0 {
		a = append(a, "-t", ff(s.ClipDuration))
	}

	// Stream mapping: video, selected audio, subtitles, attachments (fonts).
	a = append(a, "-map", fmt.Sprintf("0:%d", src.VideoIndex))
	for _, ap := range p.Audio {
		a = append(a, "-map", fmt.Sprintf("0:%d", ap.SourceIndex))
	}
	var subs []SubPlan
	for _, sp := range p.Subtitles {
		if sp.Action != "drop" {
			subs = append(subs, sp)
			a = append(a, "-map", fmt.Sprintf("0:%d", sp.SourceIndex))
		}
	}
	attachments := 0
	if in.Probe != nil {
		for _, st := range in.Probe.Streams {
			if st.CodecType == "attachment" {
				attachments++
			}
		}
	}
	if attachments > 0 {
		a = append(a, "-map", "0:t")
	}

	// Metadata: start clean (release-group titles and stale statistics tags
	// from the source are wrong after re-encoding), then set what we want.
	a = append(a, "-map_metadata", "-1", "-map_chapters", "0", "-metadata", "title="+in.Title)
	for i := 0; i < attachments; i++ {
		a = append(a, fmt.Sprintf("-map_metadata:s:t:%d", i), fmt.Sprintf("0:s:t:%d", i))
	}

	// Video.
	a = append(a, "-vf", videoFilter(p, codec, scale))
	a = append(a, videoEncoderArgs(p, codec)...)
	switch {
	case p.HDR == media.HDR10:
		a = append(a, "-color_primaries", "bt2020", "-color_trc", "smpte2084", "-colorspace", "bt2020nc")
	case p.HDR == media.HLG:
		a = append(a, "-color_primaries", "bt2020", "-color_trc", "arib-std-b67", "-colorspace", "bt2020nc")
	case p.Tonemap:
		a = append(a, "-color_primaries", "bt709", "-color_trc", "bt709", "-colorspace", "bt709")
	}
	vlang := "und"
	if in.Probe != nil {
		for _, st := range in.Probe.Streams {
			if st.Index == src.VideoIndex && st.Lang() != "" {
				vlang = st.Lang()
			}
		}
	}
	a = append(a, "-metadata:s:v:0", "language="+vlang)

	// Audio.
	for i, ap := range p.Audio {
		spec := fmt.Sprintf(":a:%d", i)
		if ap.Action == "copy" {
			a = append(a, "-c"+spec, "copy")
		} else {
			a = append(a, "-c"+spec, ap.Codec, "-b"+spec, fmt.Sprintf("%dk", ap.BitrateKbps), "-ac"+spec, strconv.Itoa(ap.Channels))
		}
		lang := ap.Language
		if lang == "" {
			lang = "und"
		}
		title := ap.title
		if ap.Action != "copy" || looksLikeReleaseTitle(title) {
			title = ap.Label
		}
		disp := "0"
		if ap.Default {
			disp = "default"
		}
		a = append(a, "-metadata:s"+spec, "language="+lang, "-metadata:s"+spec, "title="+title, "-disposition"+spec, disp)
	}

	// Subtitles: keep forced / SDH flags, clear "default" so the player
	// picks subtitles from its own language preferences.
	for i, sp := range subs {
		spec := fmt.Sprintf(":s:%d", i)
		if sp.Action == "convert" {
			a = append(a, "-c"+spec, "srt")
		} else {
			a = append(a, "-c"+spec, "copy")
		}
		lang := sp.Language
		if lang == "" {
			lang = "und"
		}
		a = append(a, "-metadata:s"+spec, "language="+lang)
		if sp.Title != "" {
			a = append(a, "-metadata:s"+spec, "title="+sp.Title)
		}
		var d []string
		if sp.Forced {
			d = append(d, "forced")
		}
		if sp.HI {
			d = append(d, "hearing_impaired")
		}
		disp := "0"
		if len(d) > 0 {
			disp = strings.Join(d, "+")
		}
		a = append(a, "-disposition"+spec, disp)
	}
	if attachments > 0 {
		a = append(a, "-c:t", "copy")
	}

	a = append(a, "-max_muxing_queue_size", "4096", "-f", "matroska", "{{OUTPUT}}")
	return a
}

func videoFilter(p *Plan, codec string, scale bool) string {
	hwFmt := "p010le"
	if codec == "h264" {
		hwFmt = "nv12"
	}
	if p.Pipeline == "qsv" {
		vpp := "vpp_qsv="
		if scale {
			vpp += fmt.Sprintf("w=%d:h=%d:", p.Width, p.Height)
		}
		if p.Tonemap {
			// Same chain Jellyfin uses on Intel: map QSV surfaces to OpenCL,
			// tone-map on the GPU, map back for the encoder. tonemap_opencl
			// applies Dolby Vision metadata when present (apply_dovi defaults
			// to on), which is what makes profile 5 sources look right.
			return vpp + "format=p010le," +
				"hwmap=derive_device=opencl:mode=read," +
				"tonemap_opencl=format=" + strings.TrimSuffix(hwFmt, "le") + ":p=bt709:t=bt709:m=bt709:tonemap=hable:desat=0:peak=100," +
				"hwmap=derive_device=qsv:mode=write:reverse=1:extra_hw_frames=16,format=qsv"
		}
		return vpp + "format=" + hwFmt
	}
	var f []string
	if scale {
		f = append(f, fmt.Sprintf("scale=%d:%d:flags=lanczos", p.Width, p.Height))
	}
	if p.Tonemap {
		f = append(f, swTonemap)
	}
	f = append(f, "format="+hwFmt, "hwupload=extra_hw_frames=64", "format=qsv")
	return strings.Join(f, ",")
}

func videoEncoderArgs(p *Plan, codec string) []string {
	s := p.Settings
	name, profile := "hevc_qsv", "main10"
	if codec == "h264" {
		name, profile = "h264_qsv", "high"
	}
	p.EncoderName = name
	a := []string{"-c:v", name, "-preset", "slow", "-g", "240", "-profile:v", profile}
	// ICQ: constant quality (see settings.go).
	return append(a, "-global_quality", strconv.Itoa(s.Quality))
}

// looksLikeReleaseTitle detects scene-style titles that are noise in a
// player's track menu ("ENG.UHD.BD.DDP.5.1").
func looksLikeReleaseTitle(t string) bool {
	return strings.Count(t, ".") >= 3 && !strings.Contains(t, " ")
}

func ff(v float64) string { return strconv.FormatFloat(v, 'f', 3, 64) }

package encode

import (
	"slices"
	"strings"
	"testing"
)

func TestEstimateClips(t *testing.T) {
	clips := EstimateClips(7200)
	if len(clips) != 4 {
		t.Fatalf("clips = %d", len(clips))
	}
	for _, c := range clips {
		// Never in the first 10% (logos) or the last 15% (credits).
		if c.Start < 720 || c.Start+c.Duration > 7200*0.85 || c.Duration != 15 {
			t.Errorf("clip %+v", c)
		}
	}
	// A 2-minute short: clips shrink but stay inside the source.
	for _, c := range EstimateClips(120) {
		if c.Duration != 15 || c.Start+c.Duration > 120 {
			t.Errorf("short clip %+v", c)
		}
	}
	if c := EstimateClips(10); len(c) != 1 || c[0].Start != 0 || c[0].Duration != 10 {
		t.Errorf("tiny source: %+v", c)
	}
}

func TestClipArgsMatchFullEncode(t *testing.T) {
	src := source(p5) // GPU tone-mapping: the most involved video chain
	in := PlanInput{Source: src, Input: "/media/movie.mkv", AudioStreams: []int{1}, Settings: settings(), Caps: caps(true)}
	p := plan(t, in)
	clip := ClipArgs(p, in, EstimateClip{Start: 864, Duration: 15})
	got := strings.Join(clip, " ")
	full := strings.Join(p.Args, " ")

	for _, want := range []string{"-ss 864.000 -i /media/movie.mkv -t 15.000", "-map 0:0 -an -sn -dn", "-global_quality 18", "{{OUTPUT}}"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	// Same video filter and encoder settings as the real conversion.
	vf := func(a []string) string { return a[slices.Index(a, "-vf")+1] }
	if vf(clip) != vf(p.Args) || !strings.Contains(full, strings.Join(videoEncoderArgs(p, "hevc"), " ")) ||
		!strings.Contains(got, strings.Join(videoEncoderArgs(p, "hevc"), " ")) {
		t.Errorf("clip encodes differently from the full conversion:\n%s\n%s", got, full)
	}
	if strings.Contains(got, "-map 0:1") || strings.Contains(got, "-c:a") {
		t.Errorf("clip must be video only: %s", got)
	}
}

func TestEstimateSize(t *testing.T) {
	in := PlanInput{Source: source(sdr), Settings: settings(), Caps: caps(true), AudioStreams: []int{2}} // E-AC-3 640k copied
	p := plan(t, in)
	// 2 h at 5000 kbps video + 640 kbps audio = 5.076 GB, plus 1%.
	if got := EstimateSize(p, 5000); got < 5_120_000_000 || got > 5_130_000_000 {
		t.Errorf("estimate = %d", got)
	}
}

package media

import (
	"reflect"
	"testing"
)

func tr(idx int, lang, codec string, ch int, extra ...func(*Track)) Track {
	t := Track{Index: idx, Language: NormalizeLang(lang), Codec: codec, Channels: ch}
	for _, f := range extra {
		f(&t)
	}
	return t
}

func atmos(t *Track)            { t.Profile = "Dolby Digital Plus + Dolby Atmos" }
func def(t *Track)              { t.Default = true }
func comm(t *Track)             { t.Title = "Director's Commentary" }
func kbps(n int64) func(*Track) { return func(t *Track) { t.Bitrate = n * 1000 } }

func TestNormalizeLang(t *testing.T) {
	cases := map[string]string{"en": "eng", "eng": "eng", "English": "eng", "ger": "deu", "de-DE": "deu", "fre": "fra", "und": "", "": "", "pt-BR": "por", "xyz": "xyz"}
	for in, want := range cases {
		if got := NormalizeLang(in); got != want {
			t.Errorf("NormalizeLang(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDetectOriginalLanguage(t *testing.T) {
	// Hungarian dub first and default, English lossless original.
	dubbed := []Track{tr(1, "hun", "ac3", 6, def), tr(2, "eng", "truehd", 8), tr(3, "eng", "ac3", 6)}
	if got := DetectOriginalLanguage([]string{"United States of America"}, dubbed); got.Code != "eng" {
		t.Errorf("country: got %s", got.Code)
	}
	if got := DetectOriginalLanguage(nil, dubbed); got.Code != "eng" || got.Source != "highest-quality audio track" {
		t.Errorf("quality heuristic: got %+v", got)
	}
	if got := DetectOriginalLanguage(nil, []Track{tr(1, "deu", "eac3", 6)}); got.Code != "deu" {
		t.Errorf("single language: got %s", got.Code)
	}
	// Same tier: falls back to the single default track.
	same := []Track{tr(1, "fra", "ac3", 6, def), tr(2, "eng", "ac3", 6)}
	if got := DetectOriginalLanguage(nil, same); got.Code != "fra" {
		t.Errorf("default track: got %s", got.Code)
	}
	if got := DetectOriginalLanguage(nil, nil); got.Code != "eng" {
		t.Errorf("fallback: got %s", got.Code)
	}
	// French production with French original present.
	if got := DetectOriginalLanguage([]string{"France"}, []Track{tr(1, "eng", "eac3", 6), tr(2, "fra", "dts", 6)}); got.Code != "fra" {
		t.Errorf("france: got %s", got.Code)
	}
}

func TestBestTrackPerLanguage(t *testing.T) {
	audio := []Track{
		tr(1, "hun", "eac3", 6),
		tr(2, "eng", "eac3", 6, atmos, kbps(768)),
		tr(3, "eng", "eac3", 8, atmos, kbps(1664)),
		tr(4, "eng", "truehd", 8, atmos),
		tr(5, "eng", "dts", 6, func(t *Track) { t.Profile = "DTS-HD MA" }),
		tr(6, "eng", "ac3", 2, comm),
	}
	// Copyable E-AC-3 Atmos at a sane bitrate beats TrueHD (keeps Atmos).
	if got := BestTrackPerLanguage([]string{"en"}, audio); !reflect.DeepEqual(got, []int{2}) {
		t.Errorf("got %v", got)
	}
	if got := BestTrackPerLanguage([]string{"hun", "eng", "jpn"}, audio); !reflect.DeepEqual(got, []int{1, 2}) {
		t.Errorf("got %v", got)
	}
}

func TestSelectAudio(t *testing.T) {
	audio := []Track{tr(1, "hun", "ac3", 6), tr(2, "eng", "truehd", 8), tr(3, "eng", "ac3", 6)}
	// Default: original (eng) + English, never empty, original first.
	if got := SelectAudio(nil, nil, "eng", audio); !reflect.DeepEqual(got, []int{2}) {
		t.Errorf("default: %v", got)
	}
	// Explicit picks; original-language track becomes first (default).
	if got := SelectAudio([]int{1, 3}, nil, "eng", audio); !reflect.DeepEqual(got, []int{3, 1}) {
		t.Errorf("explicit: %v", got)
	}
	// Invalid explicit picks fall back to defaults instead of producing silence.
	if got := SelectAudio([]int{99}, nil, "eng", audio); len(got) == 0 {
		t.Error("empty selection")
	}
	// Language pick missing in this file: fall back to defaults.
	if got := SelectAudio(nil, []string{"jpn"}, "eng", audio); !reflect.DeepEqual(got, []int{2}) {
		t.Errorf("languages fallback: %v", got)
	}
	// No English and unknown original: still one track.
	if got := SelectAudio(nil, nil, "eng", []Track{tr(1, "", "aac", 2)}); !reflect.DeepEqual(got, []int{1}) {
		t.Errorf("unknown: %v", got)
	}
}

func TestFileName(t *testing.T) {
	s, e := 1, 2
	ep := ItemSnapshot{Type: "Episode", SeriesName: "Mr. Robot", Name: "eps1.1_ones-and-zer0es.mpeg", SeasonNumber: &s, EpisodeNumber: &e}
	if got := ep.FileName(false); got != "Mr. Robot - S01E02 - eps1.1_ones-and-zer0es.mpeg.mkv" {
		t.Errorf("episode: %q", got)
	}
	mv := ItemSnapshot{Type: "Movie", Name: "Spider-Man: No Way Home", Year: 2021}
	if got := mv.FileName(true); got != "Spider-Man - No Way Home (2021) - sample.mkv" {
		t.Errorf("movie: %q", got)
	}
	if got := SanitizeFileName(`a/b\c*?"<>|`); got != "a-b-c------" {
		t.Errorf("sanitize: %q", got)
	}
}

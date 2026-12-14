package media

import (
	"fmt"
	"sort"
	"strings"
)

// OriginalLanguage is the detected original language of an item and where
// the guess came from (shown in the UI so the heuristic is transparent).
type OriginalLanguage struct {
	Code   string `json:"code"`
	Name   string `json:"name"`
	Source string `json:"source"`
}

// DetectOriginalLanguage guesses the original language of an item.
//
// Order of evidence:
//  1. Production countries (movies have them in Jellyfin; series usually do
//     not). The first country whose language has a matching audio track wins.
//  2. If every audio track has the same language, that is the original.
//  3. The language of the best track, when one language clearly wins on
//     quality (the original mix is usually lossless or Atmos, dubs lossy).
//  4. Exactly one default-flagged track. Multiple default flags are ignored,
//     because some releases flag every track as default.
//  5. The first audio track.
//  6. English.
//
// Dubbed releases often put the dub first and flag it as default, which is
// why production country is preferred.
func DetectOriginalLanguage(countries []string, audio []Track) OriginalLanguage {
	has := map[string]bool{}
	for _, t := range audio {
		if t.Language != "" {
			has[t.Language] = true
		}
	}
	mk := func(code, source string) OriginalLanguage {
		return OriginalLanguage{Code: code, Name: LangName(code), Source: source}
	}
	for _, c := range countries {
		if l := CountryLang(c); l != "" && has[l] {
			return mk(l, fmt.Sprintf("production country (%s)", c))
		}
	}
	if len(has) == 1 {
		for l := range has {
			return mk(l, "only audio language")
		}
	}
	// The original mix is nearly always the best track on a disc (lossless
	// or Atmos); dubs are usually lossy AC-3/E-AC-3. Use that when one
	// language clearly wins on quality tier.
	bestBy := map[string]int{}
	for _, t := range audio {
		if t.Language == "" || t.IsCommentary() {
			continue
		}
		if sc := originalTier(t); sc > bestBy[t.Language] {
			bestBy[t.Language] = sc
		}
	}
	topLang, top, second := "", -1, -1
	for l, sc := range bestBy {
		switch {
		case sc > top:
			topLang, second, top = l, top, sc
		case sc > second:
			second = sc
		}
	}
	if topLang != "" && top > second {
		return mk(topLang, "highest-quality audio track")
	}
	var defaults []Track
	for _, t := range audio {
		if t.Default && t.Language != "" {
			defaults = append(defaults, t)
		}
	}
	if len(defaults) == 1 {
		return mk(defaults[0].Language, "default audio track")
	}
	for _, t := range audio {
		if t.Language != "" {
			return mk(t.Language, "first audio track")
		}
	}
	return mk("eng", "fallback")
}

// MaxCopyKbps is the highest AAC / AC-3 / E-AC-3 bitrate that the "auto"
// audio mode copies as-is; above it the track is re-encoded. Selection and
// the encode plan share it so the pre-selected track is the one that is
// actually copied.
const MaxCopyKbps = 1024

// Copyable reports whether "auto" audio copies the track unchanged.
func (t Track) Copyable() bool {
	switch strings.ToLower(t.Codec) {
	case "aac", "ac3", "eac3":
		return t.Bitrate == 0 || t.Bitrate/1000 <= MaxCopyKbps
	}
	return false
}

// trackScore ranks audio tracks of one language for a portable copy.
// Higher is better. The goal is the best result *after* conversion:
//   - E-AC-3 with Atmos (JOC) at a sane bitrate can be copied as-is and keeps
//     Atmos, which Infuse plays as spatial audio on AirPods/Apple TV.
//   - Lossless tracks (TrueHD, DTS-HD MA, FLAC, PCM) are the best source for
//     a fresh E-AC-3 5.1 encode.
//   - Lossy cores (DTS, AC-3, AAC) come after.
//
// More channels win within a tier; commentary/description tracks lose.
func trackScore(t Track) int {
	s := tierScore(t)
	ch := t.Channels
	if ch > 8 {
		ch = 8
	}
	s += ch * 2
	if t.IsCommentary() {
		s -= 1000
	}
	return s
}

// tierScore is the codec quality tier of a track (see trackScore).
func tierScore(t Track) int {
	c := strings.ToLower(t.Codec)
	p := strings.ToLower(t.Profile)
	s := 0
	switch {
	case c == "eac3" && t.IsAtmos() && t.Copyable():
		s = 100
	case c == "eac3" && t.IsAtmos():
		s = 90
	case c == "truehd", c == "flac", strings.HasPrefix(c, "pcm"), (c == "dts" || c == "dca") && strings.Contains(p, "ma"):
		s = 80
	case c == "eac3":
		s = 60
	case c == "dts", c == "dca", c == "ac3":
		s = 50
	case c == "aac", c == "opus":
		s = 40
	default:
		s = 20
	}
	return s
}

// originalTier groups tracks for original-language detection: premium
// (lossless or Atmos) > E-AC-3 / DTS > the rest.
func originalTier(t Track) int {
	switch s := tierScore(t); {
	case s >= 80:
		return 3
	case s >= 50 && strings.ToLower(t.Codec) != "ac3":
		return 2
	}
	return 1
}

// BestTrackPerLanguage returns, for each requested language, the absolute
// index of the best matching audio track. Languages without a track are
// skipped.
func BestTrackPerLanguage(langs []string, audio []Track) []int {
	var out []int
	seen := map[int]bool{}
	for _, l := range langs {
		l = NormalizeLang(l)
		if l == "" {
			continue
		}
		best := -1
		bestScore := 0
		for _, t := range audio {
			if t.Language != l {
				continue
			}
			sc := trackScore(t)
			if best == -1 || sc > bestScore {
				best, bestScore = t.Index, sc
			}
		}
		if best >= 0 && !seen[best] {
			out = append(out, best)
			seen[best] = true
		}
	}
	return out
}

// DefaultAudioSelection pre-selects the best original-language track and the
// best English track. It never returns an empty selection when the source has
// audio: as a last resort the best-scored track overall is used.
func DefaultAudioSelection(orig string, audio []Track) []int {
	sel := BestTrackPerLanguage([]string{orig, "eng"}, audio)
	if len(sel) == 0 && len(audio) > 0 {
		sel = []int{BestOverall(audio)}
	}
	return sel
}

// BestOverall returns the index of the best-scored track regardless of language.
func BestOverall(audio []Track) int {
	best, bestScore := audio[0].Index, trackScore(audio[0])
	for _, t := range audio[1:] {
		if sc := trackScore(t); sc > bestScore {
			best, bestScore = t.Index, sc
		}
	}
	return best
}

// SelectAudio resolves the audio tracks for one item of a job.
//
//   - explicit: track indices picked by the user for this exact item; used
//     as-is when they all exist in the source.
//   - langs: language codes picked for a multi-item job (e.g. a whole
//     season); the best track per language is chosen in every episode.
//
// The result is ordered with the original language first (it becomes the
// default track), then by source order. It is never empty for a source with
// audio.
func SelectAudio(explicit []int, langs []string, orig string, audio []Track) []int {
	byIndex := map[int]Track{}
	for _, t := range audio {
		byIndex[t.Index] = t
	}
	var sel []int
	if len(explicit) > 0 {
		for _, i := range explicit {
			if _, ok := byIndex[i]; ok {
				sel = append(sel, i)
			}
		}
	} else if len(langs) > 0 {
		sel = BestTrackPerLanguage(langs, audio)
	}
	if len(sel) == 0 {
		sel = DefaultAudioSelection(orig, audio)
	}
	sel = dedupe(sel)
	sort.SliceStable(sel, func(a, b int) bool {
		ta, tb := byIndex[sel[a]], byIndex[sel[b]]
		oa, ob := ta.Language == orig, tb.Language == orig
		if oa != ob {
			return oa
		}
		return ta.Index < tb.Index
	})
	return sel
}

func dedupe(in []int) []int {
	seen := map[int]bool{}
	out := in[:0:0]
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

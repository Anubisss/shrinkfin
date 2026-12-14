package media

import (
	"fmt"
	"strings"
)

// ItemSnapshot is the metadata of a Jellyfin item captured when a job is
// queued, and refreshed when it starts. Outputs keep it forever, so they stay
// fully described even if the item is later renamed, moved or deleted in
// Jellyfin.
type ItemSnapshot struct {
	ItemID        string      `json:"itemId"`
	Type          string      `json:"type"` // Movie | Episode
	Name          string      `json:"name"`
	Year          int         `json:"year,omitempty"`
	SeriesID      string      `json:"seriesId,omitempty"`
	SeriesName    string      `json:"seriesName,omitempty"`
	SeasonNumber  *int        `json:"seasonNumber,omitempty"`
	EpisodeNumber *int        `json:"episodeNumber,omitempty"`
	Countries     []string    `json:"countries,omitempty"`
	Source        *SourceInfo `json:"source,omitempty"`
	SourceSummary string      `json:"sourceSummary,omitempty"`
}

// EpisodeCode returns "S01E02" (or "" for movies).
func (s ItemSnapshot) EpisodeCode() string {
	if s.Type != "Episode" {
		return ""
	}
	se, ep := 0, 0
	if s.SeasonNumber != nil {
		se = *s.SeasonNumber
	}
	if s.EpisodeNumber != nil {
		ep = *s.EpisodeNumber
	}
	return fmt.Sprintf("S%02dE%02d", se, ep)
}

// DisplayTitle is the human title: "Movie (2024)" or "Show · S01E02 · Name".
func (s ItemSnapshot) DisplayTitle() string {
	if s.Type == "Episode" {
		return fmt.Sprintf("%s · %s · %s", s.SeriesName, s.EpisodeCode(), s.Name)
	}
	if s.Year > 0 {
		return fmt.Sprintf("%s (%d)", s.Name, s.Year)
	}
	return s.Name
}

// FileName returns the output file name, e.g. "Movie Title (2024).mkv" or
// "Show - S01E02 - Episode Title.mkv". Samples end in " - sample".
func (s ItemSnapshot) FileName(sample bool) string {
	var base string
	if s.Type == "Episode" {
		base = fmt.Sprintf("%s - %s - %s", s.SeriesName, s.EpisodeCode(), s.Name)
	} else if s.Year > 0 {
		base = fmt.Sprintf("%s (%d)", s.Name, s.Year)
	} else {
		base = s.Name
	}
	if sample {
		base += " - sample"
	}
	return SanitizeFileName(base) + ".mkv"
}

// SanitizeFileName makes a name safe for every common filesystem (the file
// ends up on macOS, iOS Files and possibly SMB shares).
func SanitizeFileName(s string) string {
	s = strings.ReplaceAll(s, ": ", " - ")
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 32:
		case strings.ContainsRune(`/\:*?"<>|`, r):
			b.WriteRune('-')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(strings.Trim(b.String(), ". "))
	if len(out) > 200 {
		out = out[:200]
	}
	if out == "" {
		out = "output"
	}
	return out
}

package queue

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"shrinkfin/internal/media"
)

func TestSourcePath(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "movie.mkv")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := sourcePath(&media.SourceInfo{Path: file}); err != nil || got != file {
		t.Errorf("readable file: got %q, %v", got, err)
	}
	cases := map[string]string{
		"":                             "no file path reported",
		filepath.Join(dir, "gone.mkv"): "mount the media",
		dir:                            "is a folder",
	}
	for path, want := range cases {
		_, err := sourcePath(&media.SourceInfo{Path: path})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want error containing %q", path, err, want)
		}
	}
}

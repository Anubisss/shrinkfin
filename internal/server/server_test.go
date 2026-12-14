package server

import (
	"mime"
	"testing"
)

// The file name must survive characters that are special in the header.
func TestContentDisposition(t *testing.T) {
	for _, name := range []string{
		"Movie (2024).mkv",
		"Love; Death, Robots - S01E01 - Sonnie's Edge.mkv",
		"Amélie (2001).mkv",
		"50% + more = fun.mkv",
	} {
		_, params, err := mime.ParseMediaType(contentDisposition(name))
		if err != nil {
			t.Fatalf("%q: %v", name, err)
		}
		if params["filename"] != name {
			t.Errorf("%q: parsed as %q", name, params["filename"])
		}
	}
}

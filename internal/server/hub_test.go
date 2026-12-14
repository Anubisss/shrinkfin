package server

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A client that falls behind skips the states in between, but always gets
// the latest one of each kind.
func TestHubDeliversLatestState(t *testing.T) {
	h := NewHub()
	var n atomic.Int64
	h.SetSnapshot(func(kind string) any { return map[string]any{"kind": kind, "n": n.Load()} })
	srv := httptest.NewServer(h)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	readData := func() string {
		for sc.Scan() {
			if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				return d
			}
		}
		t.Fatal("stream ended")
		return ""
	}
	readData() // initial jobs
	readData() // initial outputs

	// Publish far more than any buffer while the client is not reading.
	for i := 1; i <= 100; i++ {
		n.Store(int64(i))
		h.Publish("jobs")
		if i == 50 {
			h.Publish("outputs")
		}
	}
	var got []string
	for len(got) < 2 || !strings.Contains(got[len(got)-1], `"n":100`) {
		got = append(got, readData())
	}
	var sawOutputs bool
	for _, d := range got {
		sawOutputs = sawOutputs || strings.Contains(d, `"kind":"outputs"`)
	}
	if !sawOutputs {
		t.Errorf("the outputs update was lost: %v", got)
	}
}

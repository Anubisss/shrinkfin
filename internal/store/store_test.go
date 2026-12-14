package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPersistenceAndMove(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	a, b, c := &Job{ID: "a", Status: StatusQueued}, &Job{ID: "b", Status: StatusQueued}, &Job{ID: "c", Status: StatusRunning}
	s.AddJobs(c, a, b)
	if err := s.MoveJob("b", "top"); err != nil {
		t.Fatal(err)
	}
	if next, _ := s.NextQueued(); next.ID != "b" {
		t.Errorf("next = %s", next.ID)
	}
	if err := s.MoveJob("c", "up"); err == nil {
		t.Error("running jobs must not move")
	}

	// Simulate a restart: running job becomes interrupted, order is kept.
	s2, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := s2.RecoverInterrupted(); n != 1 {
		t.Errorf("recovered %d", n)
	}
	jobs := s2.Jobs()
	if jobs[0].Status != StatusInterrupted || jobs[1].ID != "b" || jobs[2].ID != "a" {
		t.Errorf("jobs after restart: %+v", jobs)
	}
}

func TestOutputsExpire(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir, nil)
	for _, id := range []string{"old", "new"} {
		if err := os.WriteFile(filepath.Join(dir, id+".mkv"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	for _, o := range []*Output{
		{ID: "old", FileName: "old.mkv", CreatedAt: now.Add(-31 * 24 * time.Hour), ExpiresAt: now.Add(-time.Hour)},
		{ID: "new", FileName: "new.mkv", CreatedAt: now, ExpiresAt: now.Add(30 * 24 * time.Hour)},
	} {
		if err := s.AddOutput(o); err != nil {
			t.Fatal(err)
		}
	}

	// Reload from sidecars, as after a restart.
	s2, _ := Open(dir, nil)
	s2.ExpireOutputs(now)
	if _, ok := s2.Output("old"); ok {
		t.Error("expired output still listed")
	}
	if _, err := os.Stat(filepath.Join(dir, "old.mkv")); !os.IsNotExist(err) {
		t.Error("expired file not deleted")
	}
	if _, ok := s2.Output("new"); !ok {
		t.Error("fresh output deleted")
	}
	o, _ := s2.ExtendOutput("new", 30*24*time.Hour)
	if o.ExpiresAt.Before(now.Add(59 * 24 * time.Hour)) {
		t.Errorf("extend: %v", o.ExpiresAt)
	}
}

// A poster without an output (its conversion never finished) is removed at
// startup; an output's own poster is kept.
func TestOrphanPostersRemoved(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := s.AddOutput(&Output{ID: "kept", FileName: "kept.mkv", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"kept", "orphan"} {
		if err := os.WriteFile(s.PosterPath(id), []byte("jpg"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Open(dir, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.PosterPath("kept")); err != nil {
		t.Errorf("an output's poster was removed: %v", err)
	}
	if _, err := os.Stat(s.PosterPath("orphan")); !os.IsNotExist(err) {
		t.Errorf("orphan poster still there: %v", err)
	}
}

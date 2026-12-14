package encode

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Progress is a live snapshot of a running encode.
type Progress struct {
	Percent float64 `json:"percent"`
	Frame   int64   `json:"frame"`
	FPS     float64 `json:"fps"`
	Speed   float64 `json:"speed"`
	OutTime float64 `json:"outTime"` // seconds encoded
	Size    int64   `json:"size"`    // bytes written so far
	ETA     float64 `json:"eta"`     // seconds remaining
	Elapsed float64 `json:"elapsed"`
	Bitrate string  `json:"bitrate,omitempty"`
}

// Result summarises a finished encode.
type Result struct {
	Elapsed time.Duration
	Frames  int64
	AvgFPS  float64
	Speed   float64
}

// Run executes ffmpeg with the plan's args, writing to output, and calls
// onProgress about once per second. It returns the last stderr lines on
// failure.
//
// Progress is derived from the frame count and the source frame rate:
// ffmpeg's out_time stays "N/A" until every output stream (including sparse
// subtitle tracks) has produced a packet, which can take most of a movie.
func Run(ctx context.Context, ffmpeg string, args []string, output string, duration, frameRate float64, onProgress func(Progress)) (*Result, error) {
	full := make([]string, len(args))
	for i, a := range args {
		if a == "{{OUTPUT}}" {
			a = output
		}
		full[i] = a
	}
	cmd := exec.CommandContext(ctx, ffmpeg, full...)
	// Cancel with SIGINT so ffmpeg can finalise cleanly; we delete the
	// partial file anyway, but this avoids zombie hw sessions.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGINT) }

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start ffmpeg: %w", err)
	}

	// ffmpeg may ignore SIGINT while blocked on network reads; make sure a
	// cancelled job really stops. (exec's WaitDelay only starts counting in
	// Wait, which we reach after stdout closes.)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-done:
		case <-ctx.Done():
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				_ = cmd.Process.Kill() // it may have exited meanwhile
			}
		}
	}()

	tail := &tailBuffer{max: 40}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			tail.add(sc.Text())
		}
	}()

	var last Progress
	sc := bufio.NewScanner(stdout)
	cur := Progress{}
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "frame":
			cur.Frame, _ = strconv.ParseInt(v, 10, 64)
		case "fps":
			cur.FPS, _ = strconv.ParseFloat(v, 64)
		case "bitrate":
			cur.Bitrate = v
		case "total_size":
			cur.Size, _ = strconv.ParseInt(v, 10, 64)
		case "out_time_us", "out_time_ms": // both are microseconds
			if us, err := strconv.ParseInt(v, 10, 64); err == nil && us > 0 {
				cur.OutTime = float64(us) / 1e6
			}
		case "speed":
			cur.Speed, _ = strconv.ParseFloat(strings.TrimSuffix(v, "x"), 64)
		case "progress":
			cur.Elapsed = time.Since(start).Seconds()
			done := cur.OutTime
			if frameRate > 0 && cur.Frame > 0 {
				done = float64(cur.Frame) / frameRate
			}
			if cur.Elapsed > 0 && done > 0 {
				cur.Speed = done / cur.Elapsed
			}
			if duration > 0 {
				cur.Percent = min(100, done/duration*100)
				if cur.Speed > 0 {
					cur.ETA = max(0, (duration-done)/cur.Speed)
				}
			}
			last = cur
			if onProgress != nil {
				onProgress(cur)
			}
		}
	}
	_, _ = io.Copy(io.Discard, stdout) // drain, so ffmpeg never blocks on a full pipe
	wg.Wait()
	err = cmd.Wait()
	elapsed := time.Since(start)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		msg := tail.String()
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("ffmpeg failed: %s", msg)
	}
	r := &Result{Elapsed: elapsed, Frames: last.Frame}
	if elapsed > 0 {
		r.AvgFPS = float64(last.Frame) / elapsed.Seconds()
		r.Speed = last.Speed
	}
	return r, nil
}

// CommandLine renders args for logs (with the output placeholder kept).
func CommandLine(ffmpeg string, args []string) string {
	var b strings.Builder
	b.WriteString(ffmpeg)
	for _, a := range args {
		b.WriteByte(' ')
		if strings.ContainsAny(a, " ;&|'\"()[]") || a == "" {
			b.WriteString("'" + strings.ReplaceAll(a, "'", `'\''`) + "'")
		} else {
			b.WriteString(a)
		}
	}
	return b.String()
}

type tailBuffer struct {
	mu    sync.Mutex
	lines []string
	max   int
}

func (t *tailBuffer) add(l string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if strings.TrimSpace(l) == "" {
		return
	}
	t.lines = append(t.lines, l)
	if len(t.lines) > t.max {
		t.lines = t.lines[len(t.lines)-t.max:]
	}
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	// The last few lines carry the actual error.
	l := t.lines
	if len(l) > 8 {
		l = l[len(l)-8:]
	}
	return strings.Join(l, "\n")
}

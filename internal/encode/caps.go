// Package encode turns a source + settings into an ffmpeg command, runs it
// with live progress and inspects the result.
package encode

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// Caps describes what the local ffmpeg build and hardware can do. It is
// detected once at startup and exposed via /api/health.
type Caps struct {
	FFmpegPath    string `json:"ffmpegPath"`
	FFprobePath   string `json:"ffprobePath"`
	FFmpegVersion string `json:"ffmpegVersion"`
	JellyfinBuild bool   `json:"jellyfinBuild"`

	// Zscale enables tone-mapping in software for sources the GPU cannot
	// decode, or when OpenCL is unavailable (the hybrid pipeline).
	Zscale bool `json:"zscale"`

	// QSV is true when a real Quick Sync HEVC Main10 test encode succeeded.
	// Every conversion runs on Quick Sync, so without it conversions are
	// disabled (browsing and existing outputs keep working).
	QSV      bool   `json:"qsv"`
	QSVError string `json:"qsvError,omitempty"`
	Device   string `json:"device"`
	// OpenCL is true when an OpenCL device could be derived from VAAPI, which
	// enables GPU tone-mapping (tonemap_opencl) for HDR -> SDR.
	OpenCL      bool   `json:"openCL"`
	OpenCLError string `json:"openCLError,omitempty"`
}

// DetectCaps probes ffmpeg and the iGPU.
func DetectCaps(ctx context.Context, ffmpeg, ffprobe, device string) *Caps {
	c := &Caps{FFmpegPath: ffmpeg, FFprobePath: ffprobe, Device: device}

	out, err := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-version").Output()
	if err != nil {
		c.FFmpegVersion = "not found: " + err.Error()
		c.QSVError = "ffmpeg not available"
		return c
	}
	first, _, _ := strings.Cut(string(out), "\n")
	c.FFmpegVersion = strings.TrimPrefix(first, "ffmpeg version ")
	if i := strings.Index(c.FFmpegVersion, " Copyright"); i > 0 {
		c.FFmpegVersion = c.FFmpegVersion[:i]
	}
	c.JellyfinBuild = strings.Contains(strings.ToLower(first), "jellyfin")

	enc, _ := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-encoders").Output()
	hasQSVEnc := hasWord(string(enc), "hevc_qsv")

	flt, _ := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-filters").Output()
	filters := string(flt)
	c.Zscale = hasWord(filters, "zscale")
	hasOCLTonemap := hasWord(filters, "tonemap_opencl")

	switch {
	case runtime.GOOS != "linux":
		c.QSVError = "Shrinkfin is running on " + runtime.GOOS + "; Quick Sync needs Linux with an Intel iGPU"
	case !hasQSVEnc:
		c.QSVError = "this ffmpeg build has no hevc_qsv encoder"
	case !fileExists(device):
		c.QSVError = fmt.Sprintf("render device %s not found (pass /dev/dri into the container)", device)
	default:
		// A real 10-bit HEVC encode of a few frames: proves the driver, the
		// QSV runtime, device permissions and Main10 support in one go.
		args := append(qsvDeviceArgs(device, false),
			"-hide_banner", "-loglevel", "error",
			"-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=24:duration=1",
			"-vf", "format=p010le,hwupload=extra_hw_frames=16,format=qsv",
			"-c:v", "hevc_qsv", "-profile:v", "main10", "-global_quality", "25",
			"-frames:v", "12", "-f", "null", "-")
		if msg, err := runQuick(ctx, ffmpeg, args); err != nil {
			c.QSVError = msg
		} else {
			c.QSV = true
		}
	}

	if c.QSV {
		if !hasOCLTonemap {
			c.OpenCLError = "this ffmpeg build has no tonemap_opencl filter"
		} else {
			args := append(qsvDeviceArgs(device, true),
				"-hide_banner", "-loglevel", "error",
				"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=1:duration=1",
				"-frames:v", "1", "-f", "null", "-")
			if msg, err := runQuick(ctx, ffmpeg, args); err != nil {
				c.OpenCLError = msg
			} else {
				c.OpenCL = true
			}
		}
	}
	return c
}

// Log writes the hardware summary line printed at startup.
func (c *Caps) Log() {
	slog.Info("ffmpeg", "path", c.FFmpegPath, "version", c.FFmpegVersion, "jellyfin_build", c.JellyfinBuild)
	if c.QSV {
		slog.Info("hardware acceleration: Intel Quick Sync AVAILABLE", "device", c.Device, "opencl_tonemap", c.OpenCL, "opencl_error", c.OpenCLError)
	} else {
		slog.Error("hardware acceleration: Intel Quick Sync NOT available, conversions are disabled", "reason", c.QSVError)
	}
}

// qsvDeviceArgs initialises VAAPI on the render node with the Intel iHD
// driver and derives a QSV device from it (the setup Jellyfin uses on
// Linux). With opencl, an OpenCL device is derived as well for tone-mapping.
func qsvDeviceArgs(device string, opencl bool) []string {
	a := []string{
		"-init_hw_device", "vaapi=va:" + device + ",driver=iHD",
		"-init_hw_device", "qsv=qs@va",
	}
	if opencl {
		a = append(a, "-init_hw_device", "opencl=ocl@va")
	}
	return append(a, "-filter_hw_device", "qs")
}

func runQuick(ctx context.Context, bin string, args []string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 400 {
			msg = msg[len(msg)-400:]
		}
		if msg == "" {
			msg = err.Error()
		}
		return msg, err
	}
	return "", nil
}

func hasWord(haystack, word string) bool {
	return regexp.MustCompile(`(?m)\s` + regexp.QuoteMeta(word) + `\s`).MatchString(haystack)
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

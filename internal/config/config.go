// Package config loads Shrinkfin's configuration from environment variables.
package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds every runtime setting. All values come from env vars with
// sensible defaults so the container works with only JELLYFIN_URL and
// JELLYFIN_API_KEY set.
type Config struct {
	JellyfinURL    string
	JellyfinAPIKey string

	// OutputDir is where finished files live. All persistent state lives in
	// hidden subfolders of it so a single Docker volume is enough.
	OutputDir     string
	RetentionDays int
	Port          int

	FFmpegPath  string
	FFprobePath string

	// VAAPIDevice is the DRM render node used for Quick Sync.
	VAAPIDevice string

	// CleanupInterval is how often expired outputs are removed.
	CleanupInterval time.Duration
}

// StateDir is the hidden folder (inside OutputDir) with JSON state, sidecars
// and cached posters.
func (c *Config) StateDir() string { return filepath.Join(c.OutputDir, ".shrinkfin") }

// IncomingDir is the hidden folder for in-progress encodes. It lives on the
// same volume as OutputDir so the final rename is atomic and multi-GB temp
// files never touch the container's writable layer.
func (c *Config) IncomingDir() string { return filepath.Join(c.OutputDir, ".incoming") }

// Retention returns the retention period as a duration.
func (c *Config) Retention() time.Duration {
	return time.Duration(c.RetentionDays) * 24 * time.Hour
}

// Load reads the configuration. If a .env file exists in the working
// directory it is loaded first (handy for local development); real env vars
// always win.
func Load() (*Config, error) {
	loadDotEnv(".env")

	c := &Config{
		JellyfinURL:     strings.TrimRight(os.Getenv("JELLYFIN_URL"), "/"),
		JellyfinAPIKey:  os.Getenv("JELLYFIN_API_KEY"),
		OutputDir:       envOr("OUTPUT_DIR", "/app/data"),
		RetentionDays:   envInt("RETENTION_DAYS", 30),
		Port:            envInt("PORT", 8080),
		FFmpegPath:      os.Getenv("FFMPEG_PATH"),
		FFprobePath:     os.Getenv("FFPROBE_PATH"),
		VAAPIDevice:     envOr("VAAPI_DEVICE", "/dev/dri/renderD128"),
		CleanupInterval: time.Hour,
	}
	if c.FFmpegPath == "" {
		c.FFmpegPath = findBinary("ffmpeg")
	}
	if c.FFprobePath == "" {
		c.FFprobePath = findBinary("ffprobe")
	}
	if c.JellyfinURL == "" || c.JellyfinAPIKey == "" {
		return nil, fmt.Errorf("JELLYFIN_URL and JELLYFIN_API_KEY must be set")
	}
	if c.RetentionDays < 1 {
		c.RetentionDays = 1
	}
	abs, err := filepath.Abs(c.OutputDir)
	if err != nil {
		return nil, err
	}
	c.OutputDir = abs
	return c, nil
}

// findBinary prefers the jellyfin-ffmpeg build (installed in the Docker
// image) and falls back to whatever is on PATH (e.g. Homebrew on a Mac).
func findBinary(name string) string {
	jf := filepath.Join("/usr/lib/jellyfin-ffmpeg", name)
	if _, err := os.Stat(jf); err == nil {
		return jf
	}
	return name
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// loadDotEnv sets variables from a simple KEY=VALUE file without overriding
// variables that are already set.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if _, exists := os.LookupEnv(k); !exists {
			os.Setenv(k, v)
		}
	}
}

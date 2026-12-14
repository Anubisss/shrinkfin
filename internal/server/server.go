// Package server exposes the JSON API, server-sent events, the image proxy,
// downloads and the embedded web UI.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"shrinkfin/internal/config"
	"shrinkfin/internal/encode"
	"shrinkfin/internal/jellyfin"
	"shrinkfin/internal/media"
	"shrinkfin/internal/queue"
	"shrinkfin/internal/store"
)

// Version is set at build time.
var Version = "dev"

// Server wires everything together.
type Server struct {
	cfg    *config.Config
	jf     *jellyfin.Client
	st     *store.Store
	mgr    *queue.Manager
	hub    *Hub
	static fs.FS
}

// New creates the server. static is the built frontend (may be empty in dev).
func New(cfg *config.Config, jf *jellyfin.Client, st *store.Store, mgr *queue.Manager, hub *Hub, static fs.FS) *Server {
	return &Server{cfg: cfg, jf: jf, st: st, mgr: mgr, hub: hub, static: static}
}

func init() {
	for ext, typ := range map[string]string{
		".webmanifest": "application/manifest+json",
		".mkv":         "video/x-matroska",
		".svg":         "image/svg+xml",
	} {
		if err := mime.AddExtensionType(ext, typ); err != nil {
			panic(err)
		}
	}
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/meta", s.meta)
	mux.HandleFunc("GET /api/library/movies", s.movies)
	mux.HandleFunc("GET /api/library/series", s.series)
	mux.HandleFunc("GET /api/series/{id}", s.seriesDetail)
	mux.HandleFunc("GET /api/items/{id}", s.itemDetail)
	mux.HandleFunc("GET /api/images/{id}", s.image)
	mux.HandleFunc("POST /api/plan", s.plan)
	mux.HandleFunc("POST /api/estimate", s.estimate)
	mux.HandleFunc("GET /api/jobs", s.jobs)
	mux.HandleFunc("POST /api/jobs", s.createJobs)
	mux.HandleFunc("DELETE /api/jobs/{id}", s.cancelJob)
	mux.HandleFunc("POST /api/jobs/{id}/retry", s.retryJob)
	mux.HandleFunc("POST /api/jobs/{id}/move", s.moveJob)
	mux.HandleFunc("GET /api/outputs", s.outputs)
	mux.HandleFunc("GET /api/outputs/{id}/download/{name}", s.download)
	mux.HandleFunc("GET /api/outputs/{id}/download", s.download)
	mux.HandleFunc("GET /api/outputs/{id}/poster", s.poster)
	mux.HandleFunc("POST /api/outputs/{id}/extend", s.extendOutput)
	mux.HandleFunc("DELETE /api/outputs/{id}", s.deleteOutput)
	mux.HandleFunc("GET /api/events", s.hub.ServeHTTP)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { writeErr(w, http.StatusNotFound, "not found") })
	mux.Handle("/", s.staticHandler())
	return logRequests(mux)
}

// ---- helpers --------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("writing JSON response failed", "err", err) // usually the client went away
	}
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// jellyfinErr turns a Jellyfin failure into a clear API error.
func jellyfinErr(w http.ResponseWriter, err error) {
	if errors.Is(err, jellyfin.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Not found in Jellyfin")
		return
	}
	writeErr(w, http.StatusBadGateway, err.Error())
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/events" && !strings.HasPrefix(r.URL.Path, "/api/images/") {
			slog.Debug("http", "method", r.Method, "path", r.URL.Path, "dur", time.Since(start).Round(time.Millisecond).String())
		}
	})
}

// ---- health & meta ----------------------------------------------------------

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	jfStatus := map[string]any{"url": s.cfg.JellyfinURL}
	if info, err := s.jf.Ping(ctx); err != nil {
		jfStatus["reachable"] = false
		jfStatus["error"] = err.Error()
	} else {
		jfStatus["reachable"] = true
		jfStatus["serverName"] = info.ServerName
		jfStatus["version"] = info.Version
	}
	// Source files are opened at the path Jellyfin reports.
	mediaStatus := map[string]any{}
	if folders, missing, err := s.mgr.CheckMedia(ctx); err != nil {
		mediaStatus["error"] = err.Error()
	} else {
		mediaStatus["folders"], mediaStatus["missing"] = folders, missing
	}
	caps := s.mgr.Caps()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"media":    mediaStatus,
		"version":  Version,
		"jellyfin": jfStatus,
		"hardware": map[string]any{
			"qsv":         caps.QSV,
			"qsvError":    caps.QSVError,
			"device":      caps.Device,
			"openCL":      caps.OpenCL,
			"openCLError": caps.OpenCLError,
		},
		"ffmpeg":        caps,
		"outputDir":     s.cfg.OutputDir,
		"retentionDays": s.cfg.RetentionDays,
	})
}

func (s *Server) meta(w http.ResponseWriter, r *http.Request) {
	caps := s.mgr.Caps()
	writeJSON(w, http.StatusOK, map[string]any{
		"version":       Version,
		"defaults":      encode.Defaults,
		"retentionDays": s.cfg.RetentionDays,
		// Conversions run only on Quick Sync; gpuError says why they're off.
		"gpu":      caps.QSV,
		"gpuError": caps.QSVError,
		"openCL":   caps.OpenCL,
	})
}

// ---- library ----------------------------------------------------------------

// LibraryItem is a poster-grid entry.
type LibraryItem struct {
	ID         string  `json:"id"`
	Type       string  `json:"type"`
	Name       string  `json:"name"`
	Year       int     `json:"year,omitempty"`
	Resolution string  `json:"resolution,omitempty"`
	HDR        string  `json:"hdr,omitempty"`
	HDRFormat  string  `json:"hdrFormat,omitempty"`
	VideoCodec string  `json:"videoCodec,omitempty"`
	Size       int64   `json:"size,omitempty"`
	Duration   float64 `json:"duration,omitempty"`
	Episodes   int     `json:"episodes,omitempty"`
	Seasons    int     `json:"seasons,omitempty"`
	HasPoster  bool    `json:"hasPoster"`
	Added      string  `json:"added,omitempty"`
}

func libraryItem(it *jellyfin.Item) LibraryItem {
	li := LibraryItem{
		ID: it.ID, Type: it.Type, Name: it.Name, Year: it.ProductionYear,
		Episodes: it.RecursiveItemCount, Seasons: it.ChildCount, Added: it.DateCreated,
	}
	_, li.HasPoster = it.ImageTags["Primary"]
	if src := it.Source(); src != nil {
		li.Resolution = media.ResolutionLabel(src.Width, src.Height)
		li.HDR = src.HDR.Label
		li.HDRFormat = src.HDR.Format
		li.VideoCodec = media.VideoCodecLabel(src.VideoCodec)
		li.Size = src.Size
		li.Duration = src.Duration
	}
	return li
}

func (s *Server) movies(w http.ResponseWriter, r *http.Request) {
	items, err := s.jf.Movies(r.Context(), r.URL.Query().Get("search"))
	if err != nil {
		jellyfinErr(w, err)
		return
	}
	out := make([]LibraryItem, 0, len(items))
	for i := range items {
		out = append(out, libraryItem(&items[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) series(w http.ResponseWriter, r *http.Request) {
	items, err := s.jf.Series(r.Context(), r.URL.Query().Get("search"))
	if err != nil {
		jellyfinErr(w, err)
		return
	}
	out := make([]LibraryItem, 0, len(items))
	for i := range items {
		out = append(out, libraryItem(&items[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

// EpisodeInfo is an episode row in the series view.
type EpisodeInfo struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Season   int               `json:"season"`
	Episode  int               `json:"episode"`
	Source   *media.SourceInfo `json:"source,omitempty"`
	Summary  string            `json:"summary"`
	HasImage bool              `json:"hasImage"`
}

func (s *Server) seriesDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sr, err := s.jf.Item(r.Context(), id)
	if err != nil {
		jellyfinErr(w, err)
		return
	}
	eps, err := s.jf.Episodes(r.Context(), id)
	if err != nil {
		jellyfinErr(w, err)
		return
	}
	type season struct {
		Number   int           `json:"number"`
		Name     string        `json:"name"`
		Episodes []EpisodeInfo `json:"episodes"`
	}
	bySeason := map[int]*season{}
	for i := range eps {
		e := &eps[i]
		sn, en := 0, 0
		if e.ParentIndexNumber != nil {
			sn = *e.ParentIndexNumber
		}
		if e.IndexNumber != nil {
			en = *e.IndexNumber
		}
		src := e.Source()
		if src == nil {
			continue // virtual/missing episode
		}
		if bySeason[sn] == nil {
			name := e.SeasonName
			if name == "" {
				name = fmt.Sprintf("Season %d", sn)
				if sn == 0 {
					name = "Specials"
				}
			}
			bySeason[sn] = &season{Number: sn, Name: name}
		}
		_, hasImg := e.ImageTags["Primary"]
		bySeason[sn].Episodes = append(bySeason[sn].Episodes, EpisodeInfo{
			ID: e.ID, Name: e.Name, Season: sn, Episode: en,
			Source: src, Summary: src.Summary(), HasImage: hasImg,
		})
	}
	seasons := make([]*season, 0, len(bySeason))
	for _, v := range bySeason {
		seasons = append(seasons, v)
	}
	sort.Slice(seasons, func(i, j int) bool {
		// Specials last.
		a, b := seasons[i].Number, seasons[j].Number
		if a == 0 || b == 0 {
			return b == 0 && a != 0
		}
		return a < b
	})
	li := libraryItem(sr)
	writeJSON(w, http.StatusOK, map[string]any{
		"series":    li,
		"countries": sr.ProductionLocations,
		"seasons":   seasons,
	})
}

func (s *Server) itemDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	res, err := s.mgr.Resolve(r.Context(), []string{id})
	if err != nil {
		jellyfinErr(w, err)
		return
	}
	ri, ok := res[id]
	if !ok {
		writeErr(w, http.StatusNotFound, "Not found in Jellyfin")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"item":             ri.Snapshot,
		"title":            ri.Snapshot.DisplayTitle(),
		"source":           ri.Source,
		"summary":          ri.Source.Summary(),
		"originalLanguage": ri.Orig,
		"defaultAudio":     ri.Default,
	})
}

// image proxies artwork so the API key never reaches the browser.
func (s *Server) image(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	q := r.URL.Query()
	typ := q.Get("type")
	switch typ {
	case "", "Primary":
		typ = "Primary"
	case "Backdrop", "Thumb":
	default:
		writeErr(w, http.StatusBadRequest, "bad image type")
		return
	}
	mw, _ := strconv.Atoi(q.Get("w"))
	mh, _ := strconv.Atoi(q.Get("h"))
	mw, mh = min(max(mw, 0), 2000), min(max(mh, 0), 2000)
	resp, err := s.jf.Image(r.Context(), id, typ, mw, mh)
	if err != nil {
		if errors.Is(err, jellyfin.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "image unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = io.Copy(w, resp.Body) // fails only if the browser goes away mid-image
}

// ---- planning & jobs ---------------------------------------------------------

func decode(r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<20)
	return json.NewDecoder(r.Body).Decode(v)
}

func (s *Server) plan(w http.ResponseWriter, r *http.Request) {
	var req queue.PlanRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	if len(req.Items) == 0 {
		writeErr(w, http.StatusBadRequest, "no items")
		return
	}
	out, err := s.mgr.Preview(r.Context(), req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// estimate measures the output size by encoding test clips. It takes from
// seconds to a few minutes, so it streams newline-delimited JSON: progress
// lines {"progress":0.42}, then {"result":{...}} or {"error":"..."}.
// Closing the request stops the test encodes.
func (s *Server) estimate(w http.ResponseWriter, r *http.Request) {
	var req queue.PlanRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	var mu sync.Mutex
	var last time.Time
	send := func(v any) {
		mu.Lock()
		defer mu.Unlock()
		_ = enc.Encode(v) // the client may be gone; the request context then stops the estimate
		rc.Flush()
	}
	send(map[string]float64{"progress": 0})
	est, err := s.mgr.Estimate(r.Context(), req, func(f float64) {
		if time.Since(last) < 500*time.Millisecond {
			return
		}
		last = time.Now()
		send(map[string]float64{"progress": f})
	})
	if err != nil {
		if r.Context().Err() == nil {
			send(map[string]string{"error": err.Error()})
		}
		return
	}
	send(map[string]any{"result": est})
}

func (s *Server) jobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.st.Jobs())
}

func (s *Server) createJobs(w http.ResponseWriter, r *http.Request) {
	var req queue.PlanRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	jobs, err := s.mgr.Enqueue(r.Context(), req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, jobs)
}

func (s *Server) cancelJob(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.Cancel(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) retryJob(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.Retry(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) moveJob(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Direction string `json:"direction"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	if err := s.st.MoveJob(r.PathValue("id"), body.Direction); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- outputs -----------------------------------------------------------------

func (s *Server) outputs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"outputs":       s.st.Outputs(),
		"retentionDays": s.cfg.RetentionDays,
	})
}

// download serves the file with Range support (http.ServeContent) and a
// proper file name. The optional {name} path segment makes the URL end in
// the real file name, which some iOS download handlers prefer.
func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	o, ok := s.st.Output(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(s.st.OutputPath(&o))
	if err != nil {
		http.Error(w, "file missing", http.StatusNotFound)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		http.Error(w, "file error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "video/x-matroska")
	w.Header().Set("Content-Disposition", contentDisposition(o.FileName))
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

func contentDisposition(name string) string {
	ascii := strings.Map(func(r rune) rune {
		if r < 32 || r > 126 || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	// QueryEscape (unlike PathEscape) also escapes ";" and ",", which would end the value early.
	enc := strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, ascii, enc)
}

func (s *Server) poster(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.st.Output(id); !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=604800")
	http.ServeFile(w, r, s.st.PosterPath(id))
}

func (s *Server) extendOutput(w http.ResponseWriter, r *http.Request) {
	o, err := s.st.ExtendOutput(r.PathValue("id"), s.cfg.Retention())
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, o)
}

func (s *Server) deleteOutput(w http.ResponseWriter, r *http.Request) {
	if err := s.st.DeleteOutput(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- static UI -----------------------------------------------------------------

func (s *Server) staticHandler() http.Handler {
	fileServer := http.FileServerFS(s.static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" {
			p = "index.html"
		}
		if fi, err := fs.Stat(s.static, p); err != nil || fi.IsDir() {
			// SPA fallback (also for folders such as /assets/, which are not listed).
			p = "index.html"
			if _, err := fs.Stat(s.static, p); err != nil {
				http.Error(w, "UI not built. Run `make web` (or use the Vite dev server on :5173).", http.StatusNotFound)
				return
			}
			r = r.Clone(r.Context())
			r.URL.Path = "/"
		}
		if strings.HasPrefix(p, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		fileServer.ServeHTTP(w, r)
	})
}

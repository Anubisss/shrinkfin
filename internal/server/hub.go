package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Hub fans out server-sent events. Payloads are small (the whole job list is
// a few KB), so every change simply pushes the full current state; clients
// never have to merge deltas.
type Hub struct {
	mu      sync.Mutex
	clients map[*client]struct{}
	// snapshot returns the payload for an event kind ("jobs" or "outputs").
	snapshot func(kind string) any
}

// client holds the newest payload per kind that one browser has not received
// yet. A slow browser skips the states in between but always ends up with the latest.
type client struct {
	mu      sync.Mutex
	pending map[string][]byte
	notify  chan struct{} // capacity 1: "pending has something"
}

func (c *client) take() map[string][]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.pending
	c.pending = map[string][]byte{}
	return p
}

// NewHub creates a hub; snapshot is set later via SetSnapshot.
func NewHub() *Hub { return &Hub{clients: map[*client]struct{}{}} }

// SetSnapshot sets the payload provider.
func (h *Hub) SetSnapshot(fn func(kind string) any) { h.snapshot = fn }

// Publish broadcasts the current state for kind.
func (h *Hub) Publish(kind string) {
	if h.snapshot == nil {
		return
	}
	b, err := json.Marshal(h.snapshot(kind))
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		c.mu.Lock()
		c.pending[kind] = b // replaces an older state the client has not received yet
		c.mu.Unlock()
		select {
		case c.notify <- struct{}{}:
		default: // already signalled
		}
	}
}

// ServeHTTP streams events to one client.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	c := &client{pending: map[string][]byte{}, notify: make(chan struct{}, 1)}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.clients, c)
		h.mu.Unlock()
	}()

	fmt.Fprint(w, "retry: 3000\n\n")
	if h.snapshot != nil {
		for _, k := range []string{"jobs", "outputs"} {
			if b, err := json.Marshal(h.snapshot(k)); err == nil {
				fmt.Fprintf(w, "event: %s\ndata: %s\n\n", k, b)
			}
		}
	}
	fl.Flush()

	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-c.notify:
			pending := c.take()
			for _, k := range []string{"jobs", "outputs"} {
				if b, ok := pending[k]; ok {
					fmt.Fprintf(w, "event: %s\ndata: %s\n\n", k, b)
				}
			}
			fl.Flush()
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

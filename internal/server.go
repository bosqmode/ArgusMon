package internal

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"time"
)

//go:embed webui/static
var staticFS embed.FS

type Server struct {
	hub     *Hub
	sampler *Sampler
}

func NewServer(hub *Hub, sampler *Sampler) *Server {
	return &Server{hub: hub, sampler: sampler}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/stream", s.handleStream)
	mux.HandleFunc("/api/history", s.handleHistory)
	mux.HandleFunc("/api/snapshot", s.handleSnapshot)
	mux.HandleFunc("/api/config", s.handleConfig)
	mux.HandleFunc("/api/interval", s.handleInterval)

	sub, err := fs.Sub(staticFS, "webui/static")
	if err != nil {
		log.Fatal(err)
	}
	mux.Handle("/", http.FileServer(http.FS(sub)))
	return mux
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.hub.History())
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	snap, ok := s.hub.Latest()
	if !ok {
		http.Error(w, "no data yet", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, snap)
}

// handleStream is the SSE endpoint: sends the latest snapshot immediately,
// then one JSON event per sample.
func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, cancel := s.hub.Subscribe()
	defer cancel()

	if snap, ok := s.hub.Latest(); ok {
		if data, err := json.Marshal(snap); err == nil {
			fmt.Fprintf(w, "data: %s\n\n", data)
			flusher.Flush()
		}
	}

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case payload, open := <-ch:
			if !open {
				return
			}
			fmt.Fprintf(w, "data: %s\n\n", payload)
			flusher.Flush()
		case <-ticker.C:
			fmt.Fprintf(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"intervalMs":    s.sampler.Interval().Milliseconds(),
		"minIntervalMs": MinInterval.Milliseconds(),
		"maxIntervalMs": MaxInterval.Milliseconds(),
	})
}

// handleInterval changes the sample interval at runtime.
// Accepts JSON {"intervalMs": N} or query ?ms=N; clamped to [500ms, 1h].
func (s *Server) handleInterval(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		IntervalMs int64 `json:"intervalMs"`
	}
	ms := req.IntervalMs
	if err := json.NewDecoder(r.Body).Decode(&req); err == nil && req.IntervalMs > 0 {
		ms = req.IntervalMs
	} else if q := r.URL.Query().Get("ms"); q != "" {
		if v, err := strconv.ParseInt(q, 10, 64); err == nil {
			ms = v
		}
	}
	if ms <= 0 {
		http.Error(w, "intervalMs must be positive", http.StatusBadRequest)
		return
	}
	eff := s.sampler.SetInterval(time.Duration(ms) * time.Millisecond)
	writeJSON(w, map[string]any{"intervalMs": eff.Milliseconds()})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("writeJSON: %v", err)
	}
}

package internal

import (
	"encoding/json"
	"sync"
)

// Hub keeps a ring buffer of recent snapshots and fans them out to SSE clients.
type Hub struct {
	mu    sync.RWMutex
	buf   []Snapshot
	max   int
	subs  map[chan []byte]struct{}
	subMu sync.Mutex
}

func NewHub(historySec int) *Hub {
	if historySec < 10 {
		historySec = 10
	}
	return &Hub{max: historySec, subs: map[chan []byte]struct{}{}}
}

// Push stores a snapshot and broadcasts to subscribers (non-blocking; slow
// clients get dropped rather than stalling the sampler).
func (h *Hub) Push(s Snapshot) {
	h.mu.Lock()
	h.buf = append(h.buf, s)
	if len(h.buf) > h.max {
		h.buf = h.buf[len(h.buf)-h.max:]
	}
	subs := make([]chan []byte, 0, len(h.subs))
	h.subMu.Lock()
	for ch := range h.subs {
		subs = append(subs, ch)
	}
	h.subMu.Unlock()
	h.mu.Unlock()

	payload, err := json.Marshal(s)
	if err != nil {
		return
	}
	for _, ch := range subs {
		select {
		case ch <- payload:
		default: // client too slow, skip
		}
	}
}

// History returns a copy of the buffered snapshots (oldest first).
func (h *Hub) History() []Snapshot {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]Snapshot, len(h.buf))
	copy(out, h.buf)
	return out
}

// Latest returns the most recent snapshot, if any.
func (h *Hub) Latest() (Snapshot, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if len(h.buf) == 0 {
		return Snapshot{}, false
	}
	return h.buf[len(h.buf)-1], true
}

// Subscribe registers a client channel; the returned cancel func removes it.
// NOTE: the cancel func deliberately does NOT close the channel. Push copies
// the subscriber list before sending, so a channel closed here could still
// receive a send from an in-flight Push — a send on a closed channel panics
// and would take down the sampler goroutine. The channel is simply dropped
// from the map and garbage-collected; handleStream exits via its request
// context instead.
func (h *Hub) Subscribe() (<-chan []byte, func()) {
	ch := make(chan []byte, 8)
	h.subMu.Lock()
	h.subs[ch] = struct{}{}
	h.subMu.Unlock()
	return ch, func() {
		h.subMu.Lock()
		delete(h.subs, ch)
		h.subMu.Unlock()
	}
}

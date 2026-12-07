package internal

import (
	"sync"
	"time"
)

// Interval bounds, enforced server-side.
const (
	MinInterval = 500 * time.Millisecond
	MaxInterval = time.Hour
)

// Sampler collects snapshots at a configurable interval. The interval can be
// changed at runtime; changes take effect immediately (the current sleep is
// interrupted).
type Sampler struct {
	c        *Collector
	hub      *Hub
	mu       sync.Mutex
	interval time.Duration
	wake     chan struct{}
}

func NewSampler(c *Collector, hub *Hub, interval time.Duration) *Sampler {
	return &Sampler{
		c:        c,
		hub:      hub,
		interval: clampInterval(interval),
		wake:     make(chan struct{}, 1),
	}
}

func clampInterval(d time.Duration) time.Duration {
	if d < MinInterval {
		return MinInterval
	}
	if d > MaxInterval {
		return MaxInterval
	}
	return d
}

// Run collects and publishes snapshots forever.
func (s *Sampler) Run() {
	for {
		s.mu.Lock()
		iv := s.interval
		s.mu.Unlock()

		s.hub.Push(s.c.Collect())

		t := time.NewTimer(iv)
		select {
		case <-t.C:
		case <-s.wake: // interval changed mid-sleep
		}
		t.Stop()
	}
}

func (s *Sampler) Interval() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.interval
}

// SetInterval clamps d to [MinInterval, MaxInterval], applies it, and returns
// the effective value.
func (s *Sampler) SetInterval(d time.Duration) time.Duration {
	d = clampInterval(d)
	s.mu.Lock()
	s.interval = d
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return d
}

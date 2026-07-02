// Package state holds the latest decoded telemetry per device and notifies
// listeners on every update. Safe for concurrent use.
package state

import (
	"sync"
	"time"
)

// Sample is the latest known telemetry for one device.
type Sample struct {
	SN        string             `json:"sn"`
	Name      string             `json:"name"`
	Fields    map[string]float64 `json:"fields"`
	UpdatedAt time.Time          `json:"updated_at"`
}

// Clone returns a deep copy safe to hand outside the store's lock.
func (s Sample) Clone() Sample {
	f := make(map[string]float64, len(s.Fields))
	for k, v := range s.Fields {
		f[k] = v
	}
	s.Fields = f
	return s
}

// Listener is called (synchronously) after each update with the merged sample.
type Listener func(Sample)

type Store struct {
	mu        sync.RWMutex
	samples   map[string]Sample
	listeners []Listener
}

func New() *Store {
	return &Store{samples: make(map[string]Sample)}
}

// Subscribe registers a listener. Call before Update traffic starts.
func (s *Store) Subscribe(l Listener) {
	s.mu.Lock()
	s.listeners = append(s.listeners, l)
	s.mu.Unlock()
}

// Update merges new fields into the device's sample and notifies listeners with
// the full merged snapshot. Empty field maps are ignored.
func (s *Store) Update(sn, name string, fields map[string]float64, at time.Time) {
	if len(fields) == 0 {
		return
	}
	s.mu.Lock()
	cur, ok := s.samples[sn]
	if !ok {
		cur = Sample{SN: sn, Name: name, Fields: make(map[string]float64)}
	}
	if name != "" {
		cur.Name = name
	}
	for k, v := range fields {
		cur.Fields[k] = v
	}
	cur.UpdatedAt = at
	s.samples[sn] = cur
	snapshot := cur.Clone()
	listeners := make([]Listener, len(s.listeners))
	copy(listeners, s.listeners)
	s.mu.Unlock()

	for _, l := range listeners {
		l(snapshot)
	}
}

// Get returns the sample for a device.
func (s *Store) Get(sn string) (Sample, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.samples[sn]
	if !ok {
		return Sample{}, false
	}
	return v.Clone(), true
}

// All returns a snapshot of every device sample.
func (s *Store) All() []Sample {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Sample, 0, len(s.samples))
	for _, v := range s.samples {
		out = append(out, v.Clone())
	}
	return out
}

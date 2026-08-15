package gui

import (
	"sync"
	"time"
)

type State struct {
	mu      sync.RWMutex
	values  map[string]any
	changed map[string]time.Time
	seq     uint64
}

func NewState() *State {
	return &State{values: map[string]any{}, changed: map[string]time.Time{}}
}

func (s *State) Get(node string) any {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.values[node]
}

func (s *State) Set(node string, v any) uint64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[node] = v
	s.changed[node] = time.Now()
	s.seq++
	return s.seq
}

func (s *State) Seq() uint64 {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.seq
}

func (s *State) Snapshot() map[string]any {
	if s == nil {
		return map[string]any{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make(map[string]any, len(s.values))
	for k, v := range s.values {
		out[k] = v
	}
	return out
}

func (s *State) SetDefaults(defaults map[string]any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range defaults {
		if _, exists := s.values[k]; !exists {
			s.values[k] = v
		}
	}
}

var (
	currentMu sync.RWMutex
	current   = NewState()
)

func Current() *State {
	currentMu.RLock()
	defer currentMu.RUnlock()
	return current
}

func SetCurrent(s *State) {
	currentMu.Lock()
	defer currentMu.Unlock()
	current = s
}

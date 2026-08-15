// Package gui holds a GUI's live state and the renderers that project a layout
// onto a surface.
//
// It knows nothing about the editor. The terminal renderer draws into a cell
// buffer and the browser renderer emits a page; both read the same layout out
// of the document, so a widget added later is added once and both views grow it.
package gui

import (
	"sync"
	"time"
)

// State is what the widgets currently hold.
//
// It sits beside the graph rather than inside it. A slider's position is not a
// property of the automation any more than a mouse position is -- the graph
// reads it the way it reads the host's disk usage, and the value has to outlive
// any single run so the widget still shows something between them.
//
// Keyed by node id: every input and display element mirrors exactly one node,
// and node ids are already unique within a document.
type State struct {
	mu      sync.RWMutex
	values  map[string]any
	changed map[string]time.Time
	seq     uint64 // bumped on every write, so a viewer can tell what it missed
}

// NewState returns an empty store.
func NewState() *State {
	return &State{values: map[string]any{}, changed: map[string]time.Time{}}
}

// Get reads a widget's value.
func (s *State) Get(node string) any {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.values[node]
}

// Set writes a widget's value and returns the new sequence number.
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

// Seq reports how many writes have happened, so a browser polling or streaming
// updates can tell whether anything moved without diffing every value.
func (s *State) Seq() uint64 {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.seq
}

// Snapshot copies the whole store, for rendering or for sending to a viewer.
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

// SetDefaults fills in values that have never been set, so a freshly opened GUI
// shows its configured starting positions rather than blanks.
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

// current is the store the running process uses.
//
// Published the way the host scan is, and for the same reason: a node body
// needs it, and threading it through RunCtx would widen an interface that is
// already carrying a lot.
var (
	currentMu sync.RWMutex
	current   = NewState()
)

// Current returns the process-wide state.
func Current() *State {
	currentMu.RLock()
	defer currentMu.RUnlock()
	return current
}

// SetCurrent replaces it, which the editor does when it opens a document.
func SetCurrent(s *State) {
	currentMu.Lock()
	defer currentMu.Unlock()
	current = s
}

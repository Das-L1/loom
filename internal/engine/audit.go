package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// AuditRecord is one mutating operation, as written to the trail.
type AuditRecord struct {
	At     time.Time      `json:"at"`
	Run    RunID          `json:"run"`
	Node   string         `json:"node"`
	Type   string         `json:"nodeType"`
	Action string         `json:"action"`
	Detail map[string]any `json:"detail,omitempty"`
}

// Audit is an append-only record of every mutating call the engine makes.
//
// Graphs run live against real infrastructure, so when a container stops
// unexpectedly the first question is what actually issued the command. The
// trail answers that without depending on the TUI still being open, and it is
// append-only so a later run cannot quietly rewrite the history of an earlier
// one.
type Audit struct {
	mu   sync.Mutex
	f    *os.File
	enc  *json.Encoder
	path string
}

// DefaultAuditPath returns the trail location, following the XDG state
// convention so it survives outside the project directory.
func DefaultAuditPath() string {
	if dir := os.Getenv("XDG_STATE_HOME"); dir != "" {
		return filepath.Join(dir, "loom", "audit.jsonl")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "loom-audit.jsonl"
	}
	return filepath.Join(home, ".local", "state", "loom", "audit.jsonl")
}

// OpenAudit opens or creates the trail.
func OpenAudit(path string) (*Audit, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &Audit{f: f, enc: json.NewEncoder(f), path: path}, nil
}

// Path reports where the trail is being written.
func (a *Audit) Path() string {
	if a == nil {
		return ""
	}
	return a.path
}

// Write appends a record. A nil Audit is a no-op so callers never have to guard.
func (a *Audit) Write(rec AuditRecord) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	rec.At = time.Now().UTC()
	// A failed audit write must not take down the run; the operation it
	// describes has usually already happened by this point.
	_ = a.enc.Encode(rec)
	_ = a.f.Sync()
}

// Close flushes and closes the trail.
func (a *Audit) Close() error {
	if a == nil || a.f == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.f.Close()
}

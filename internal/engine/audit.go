package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type AuditRecord struct {
	At     time.Time      `json:"at"`
	Run    RunID          `json:"run"`
	Node   string         `json:"node"`
	Type   string         `json:"nodeType"`
	Action string         `json:"action"`
	Detail map[string]any `json:"detail,omitempty"`
}

type Audit struct {
	mu   sync.Mutex
	f    *os.File
	enc  *json.Encoder
	path string
}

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

func (a *Audit) Path() string {
	if a == nil {
		return ""
	}
	return a.path
}

func (a *Audit) Write(rec AuditRecord) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	rec.At = time.Now().UTC()

	_ = a.enc.Encode(rec)
	_ = a.f.Sync()
}

func (a *Audit) Close() error {
	if a == nil || a.f == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.f.Close()
}

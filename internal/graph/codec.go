package graph

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// MaxBackups bounds the rolling autosave directory. The reference editor keeps
// 15 by default; matching that gives roughly an hour of history at the usual
// autosave interval, which is enough to undo a bad afternoon without turning
// the project directory into an archive.
const MaxBackups = 15

// Load reads a document from disk. A missing file yields a fresh document
// rather than an error, so `loom new-graph.json` just works.
func Load(path string) (*Document, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		d := NewDocument()
		d.path = path
		return d, nil
	}
	if err != nil {
		return nil, err
	}
	d, err := Parse(b)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	d.path = path
	return d, nil
}

// Parse decodes a document from bytes and brings it up to the shape the rest of
// the code assumes: at least one workspace, and no nil maps on any node.
//
// Separate from Load because a document does not always come from a file. A
// compiled panel carries its graph inside the executable, and it needs exactly
// the same normalisation -- a nil Options map is a panic either way.
func Parse(b []byte) (*Document, error) {
	var d Document
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	if len(d.Workspaces) == 0 {
		d.Workspaces = []*Workspace{NewWorkspace("Main")}
	}
	for _, w := range d.Workspaces {
		w.reindex()
		for _, n := range w.Nodes {
			if n.Options == nil {
				n.Options = map[string]any{}
			}
			if n.Consts == nil {
				n.Consts = map[string]any{}
			}
		}
	}
	return &d, nil
}

// Save writes the document atomically: encode to a temp file in the same
// directory, then rename over the target. A crash mid-write leaves the previous
// good file intact instead of a truncated one.
func (d *Document) Save() error {
	if d.path == "" {
		return fmt.Errorf("document has no path")
	}
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(d.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".loom-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op once the rename succeeds

	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, d.path)
}

// Backup writes a timestamped copy into <dir>/.loom-backups and prunes the
// oldest beyond MaxBackups.
func (d *Document) Backup() error {
	if d.path == "" {
		return nil
	}
	dir := filepath.Join(filepath.Dir(d.path), ".loom-backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	base := filepath.Base(d.path)
	name := fmt.Sprintf("%s.%s.bak", base, time.Now().UTC().Format("20060102T150405Z"))
	if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
		return err
	}
	return pruneBackups(dir, base)
}

func pruneBackups(dir, base string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var mine []string
	for _, e := range entries {
		if !e.IsDir() && len(e.Name()) > len(base) && e.Name()[:len(base)] == base {
			mine = append(mine, e.Name())
		}
	}
	if len(mine) <= MaxBackups {
		return nil
	}
	sort.Strings(mine) // timestamp format sorts lexicographically
	for _, name := range mine[:len(mine)-MaxBackups] {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

package graph

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

const MaxBackups = 15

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
	defer os.Remove(tmpName)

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
	sort.Strings(mine)
	for _, name := range mine[:len(mine)-MaxBackups] {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

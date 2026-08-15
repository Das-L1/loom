// Package file registers nodes that read and write files on the host.
//
// Automation ends up touching the filesystem constantly: reading a config a
// script wrote, appending to a report, checking whether a backup landed. Doing
// that through sys.command means quoting shell inside a graph, which is where
// automations go wrong.
package file

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Das-L1/loom/internal/registry"
)

func action(id, name, desc string) registry.Port {
	return registry.Port{ID: id, Name: name, Desc: desc, Types: []registry.PortType{registry.TypeAction}}
}

// path resolves the target from a wired value or the node's option.
func path(rc registry.RunCtx) (string, error) {
	p := strings.TrimSpace(rc.Opt("path").String())
	if v, err := rc.In("path"); err == nil && strings.TrimSpace(v.String()) != "" {
		p = strings.TrimSpace(v.String())
	}
	if p == "" {
		return "", fmt.Errorf("no path given")
	}
	return p, nil
}

func init() {
	registry.Register(&registry.NodeDef{
		Type:     "file.read",
		Name:     "Read File",
		Category: "Files",
		Desc:     "Reads a file's contents.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "path", Name: "Path", Types: []registry.PortType{registry.TypeText}},
		},
		Options: []registry.Option{
			{ID: "path", Name: "Path", Kind: registry.OptText, Default: ""},
			{ID: "missingOK", Name: "Allow Missing", Kind: registry.OptBool, Default: false,
				Desc: "Continue with empty contents instead of failing."},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "text", Name: "Text", Types: []registry.PortType{registry.TypeText}},
			{ID: "lines", Name: "Lines", Types: []registry.PortType{registry.TypeList}},
			{ID: "exists", Name: "Exists", Types: []registry.PortType{registry.TypeBool}},
			{ID: "size", Name: "Size", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			p, err := path(rc)
			if err != nil {
				return err
			}

			body, err := os.ReadFile(p)
			if err != nil {
				if os.IsNotExist(err) && rc.Opt("missingOK").Bool() {
					rc.Set("exists", false)
					rc.Set("text", "")
					rc.Set("size", 0)
					return rc.Next("action")
				}
				return err
			}

			rc.Set("exists", true)
			rc.Set("text", string(body))
			rc.Set("size", len(body))

			var lines []any
			for _, l := range strings.Split(strings.TrimRight(string(body), "\n"), "\n") {
				lines = append(lines, l)
			}
			rc.Set("lines", lines)
			rc.Log("read %d bytes from %s", len(body), p)
			return rc.Next("action")
		},
	})

	registry.Register(writeNode("file.write", "Write File",
		"Writes a file, replacing what was there.", false))
	registry.Register(writeNode("file.append", "Append To File",
		"Adds to the end of a file, creating it if needed.", true))

	registry.Register(&registry.NodeDef{
		Type:     "file.glob",
		Name:     "List Files",
		Category: "Files",
		Desc:     "Lists files matching a pattern, newest first.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "pattern", Name: "Pattern", Types: []registry.PortType{registry.TypeText}},
		},
		Options: []registry.Option{
			{ID: "pattern", Name: "Pattern", Kind: registry.OptText, Default: "/var/log/*.log",
				Desc: "A shell-style glob, for example /var/lib/vz/dump/*.tar.zst"},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "files", Name: "Files", Types: []registry.PortType{registry.TypeList}},
			{ID: "paths", Name: "Paths", Types: []registry.PortType{registry.TypeList}},
			{ID: "count", Name: "Count", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "newest", Name: "Newest", Types: []registry.PortType{registry.TypeText}},
			{ID: "totalSize", Name: "Total Size", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			pattern := strings.TrimSpace(rc.Opt("pattern").String())
			if v, err := rc.In("pattern"); err == nil && strings.TrimSpace(v.String()) != "" {
				pattern = strings.TrimSpace(v.String())
			}
			if pattern == "" {
				return fmt.Errorf("no pattern given")
			}

			matches, err := filepath.Glob(pattern)
			if err != nil {
				return fmt.Errorf("bad pattern %q: %w", pattern, err)
			}

			type entry struct {
				path string
				info os.FileInfo
			}
			var found []entry
			for _, m := range matches {
				if fi, err := os.Stat(m); err == nil && !fi.IsDir() {
					found = append(found, entry{m, fi})
				}
			}
			// Newest first: pruning old backups and finding the latest report
			// are the two things this is for, and both want that order.
			sort.Slice(found, func(i, j int) bool {
				return found[i].info.ModTime().After(found[j].info.ModTime())
			})

			var files, paths []any
			total := int64(0)
			for _, f := range found {
				total += f.info.Size()
				paths = append(paths, f.path)
				files = append(files, map[string]any{
					"path":     f.path,
					"name":     filepath.Base(f.path),
					"size":     f.info.Size(),
					"modified": f.info.ModTime().Format(time.RFC3339),
					"ageHours": time.Since(f.info.ModTime()).Hours(),
				})
			}

			rc.Set("files", files)
			rc.Set("paths", paths)
			rc.Set("count", len(found))
			rc.Set("totalSize", total)
			if len(found) > 0 {
				rc.Set("newest", found[0].path)
			}
			rc.Log("%d file(s) match %s", len(found), pattern)
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "file.delete",
		Name:     "Delete File",
		Category: "Files",
		Desc:     "Removes a file.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "path", Name: "Path", Types: []registry.PortType{registry.TypeText}},
		},
		Options: []registry.Option{
			{ID: "path", Name: "Path", Kind: registry.OptText, Default: ""},
			{ID: "missingOK", Name: "Allow Missing", Kind: registry.OptBool, Default: true},
		},
		Outputs: []registry.Port{action("action", "Action", "Continues.")},
		Run: func(rc registry.RunCtx) error {
			p, err := path(rc)
			if err != nil {
				return err
			}

			rc.Audit("delete-file", map[string]any{"path": p})
			if err := os.Remove(p); err != nil {
				if os.IsNotExist(err) && rc.Opt("missingOK").Bool() {
					return rc.Next("action")
				}
				return err
			}
			rc.Log("deleted %s", p)
			return rc.Next("action")
		},
	})
}

// writeNode builds the write and append nodes, which differ only in whether
// they truncate.
func writeNode(typ, name, desc string, appendMode bool) *registry.NodeDef {
	return &registry.NodeDef{
		Type:     typ,
		Name:     name,
		Category: "Files",
		Desc:     desc,
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "path", Name: "Path", Types: []registry.PortType{registry.TypeText}},
			{ID: "text", Name: "Text", Types: []registry.PortType{registry.TypeAny}},
		},
		Options: []registry.Option{
			{ID: "path", Name: "Path", Kind: registry.OptText, Default: ""},
			{ID: "text", Name: "Text", Kind: registry.OptCode, Default: ""},
			{ID: "newline", Name: "End With Newline", Kind: registry.OptBool, Default: true},
			{ID: "mkdirs", Name: "Create Directories", Kind: registry.OptBool, Default: false},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "path", Name: "Path", Types: []registry.PortType{registry.TypeText}},
			{ID: "written", Name: "Bytes Written", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			p, err := path(rc)
			if err != nil {
				return err
			}

			body := rc.Opt("text").String()
			if v, err := rc.In("text"); err == nil && !v.IsNil() {
				body = v.String()
			}
			if rc.Opt("newline").Bool() && !strings.HasSuffix(body, "\n") {
				body += "\n"
			}

			if rc.Opt("mkdirs").Bool() {
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					return err
				}
			}

			verb := "write-file"
			flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
			if appendMode {
				verb = "append-file"
				flags = os.O_CREATE | os.O_WRONLY | os.O_APPEND
			}
			rc.Audit(verb, map[string]any{"path": p, "bytes": len(body)})

			f, err := os.OpenFile(p, flags, 0o644)
			if err != nil {
				return err
			}
			defer f.Close()
			if _, err := f.WriteString(body); err != nil {
				return err
			}

			rc.Set("path", p)
			rc.Set("written", len(body))
			rc.Log("%s %d bytes to %s", strings.TrimSuffix(verb, "-file"), len(body), p)
			return rc.Next("action")
		},
	}
}

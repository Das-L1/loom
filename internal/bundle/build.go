package bundle

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Das-L1/loom/internal/graph"
)

func Build(doc *graph.Document, out string) (string, error) {
	payload, err := json.Marshal(doc)
	if err != nil {
		return "", err
	}

	exe, err := os.Executable()
	if err != nil {
		return "", err
	}

	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}

	if out == "" {
		out = DefaultName(doc.Path())
	}

	if same, err := sameFile(out, doc.Path()); err != nil {
		return "", err
	} else if same {
		return "", fmt.Errorf("that would overwrite the graph itself — choose another name")
	}

	if err := Write(exe, out, payload); err != nil {
		return "", err
	}
	return out, nil
}

func sameFile(a, b string) (bool, error) {
	if b == "" {
		return false, nil
	}
	sa, err := os.Stat(a)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	sb, err := os.Stat(b)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return os.SameFile(sa, sb), nil
}

func DefaultName(path string) string {
	if path == "" {
		return "panel"
	}
	dir, name := filepath.Split(path)

	stripped := false
	for _, ext := range []string{".loom.json", ".json", ".loom"} {
		if strings.HasSuffix(name, ext) {
			name = strings.TrimSuffix(name, ext)
			stripped = true
			break
		}
	}
	if name == "" || name == "." {
		return filepath.Join(dir, "panel")
	}

	if !stripped {
		name += "-panel"
	}
	return filepath.Join(dir, name)
}

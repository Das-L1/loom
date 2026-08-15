package bundle

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Das-L1/loom/internal/graph"
)

// Build writes a standalone executable for doc.
//
// It lives here rather than in the command, because the editor exports with
// ctrl+p and the CLI exports with `loom build`, and a panel that differed
// depending on which one produced it would be a bug waiting to be reported as
// a mystery.
//
// A layout is not required. A graph of io.stdin -> work -> io.stdout is a
// perfectly good program with nothing to show, and refusing to compile it would
// mean the only way to make a loom binary was to draw a face on it first.
func Build(doc *graph.Document, out string) (string, error) {
	payload, err := json.Marshal(doc)
	if err != nil {
		return "", err
	}

	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	// A symlinked loom would otherwise copy the link rather than the program.
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}

	if out == "" {
		out = DefaultName(doc.Path())
	}

	// Never write over the graph. This is not hypothetical: a file named `test`
	// has no extension to strip, so the default name came back equal to its
	// input and the export replaced the source with the binary built from it.
	// DefaultName no longer does that, and this refuses it for an explicit -o
	// as well, where the mistake is just as easy and just as unrecoverable.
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

// sameFile reports whether two paths name the same file, comparing what the
// filesystem thinks rather than the strings: `./test` and `test` are one file.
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

// DefaultName turns a graph's path into an executable name beside it, so the
// common case needs no argument at all.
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

	// With nothing to strip, the name is already taken by the graph. Returning
	// it unchanged meant the export overwrote its own source.
	if !stripped {
		name += "-panel"
	}
	return filepath.Join(dir, name)
}

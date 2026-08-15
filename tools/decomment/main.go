package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	write := flag.Bool("w", false, "rewrite files in place")
	flag.Parse()

	roots := flag.Args()
	if len(roots) == 0 {
		roots = []string{"."}
	}

	var changed, scanned int
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if name := d.Name(); name == ".git" || name == "vendor" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") {
				return nil
			}
			scanned++

			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out, err := strip(path, src)
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			if bytes.Equal(src, out) {
				return nil
			}
			changed++
			if !*write {
				fmt.Println(path)
				return nil
			}
			return os.WriteFile(path, out, 0o644)
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "decomment:", err)
			os.Exit(1)
		}
	}
	fmt.Fprintf(os.Stderr, "decomment: %d of %d files\n", changed, scanned)
}

func strip(path string, src []byte) ([]byte, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}

	for _, group := range f.Comments {
		for _, c := range group.List {
			if isDirective(c.Text) {
				return src, nil
			}
		}
	}

	f.Doc = nil
	ast.Inspect(f, func(n ast.Node) bool {
		switch t := n.(type) {
		case *ast.File:
			t.Doc = nil
		case *ast.GenDecl:
			t.Doc = nil
		case *ast.FuncDecl:
			t.Doc = nil
		case *ast.TypeSpec:
			t.Doc, t.Comment = nil, nil
		case *ast.ValueSpec:
			t.Doc, t.Comment = nil, nil
		case *ast.ImportSpec:
			t.Doc, t.Comment = nil, nil
		case *ast.Field:
			t.Doc, t.Comment = nil, nil
		}
		return true
	})
	f.Comments = nil

	var buf bytes.Buffer
	if err := format.Node(&buf, fset, f); err != nil {
		return nil, err
	}
	return format.Source(tidy(buf.Bytes()))
}

func isDirective(text string) bool {
	body := strings.TrimPrefix(text, "//")
	if body == text {
		return false
	}
	for _, p := range []string{"go:", "line ", "nolint", "lint:", "+build"} {
		if strings.HasPrefix(body, p) {
			return true
		}
	}
	return false
}

func tidy(src []byte) []byte {
	lines := strings.Split(string(src), "\n")
	out := make([]string, 0, len(lines))

	for i, line := range lines {
		blank := strings.TrimSpace(line) == ""
		if !blank {
			out = append(out, line)
			continue
		}
		if len(out) == 0 {
			continue
		}
		if strings.TrimSpace(out[len(out)-1]) == "" {
			continue
		}
		if strings.HasSuffix(strings.TrimSpace(out[len(out)-1]), "{") {
			continue
		}
		if next := nextNonBlank(lines, i+1); next != "" && strings.HasPrefix(next, "}") {
			continue
		}
		out = append(out, "")
	}
	return []byte(strings.Join(out, "\n"))
}

func nextNonBlank(lines []string, from int) string {
	for i := from; i < len(lines); i++ {
		if s := strings.TrimSpace(lines[i]); s != "" {
			return s
		}
	}
	return ""
}

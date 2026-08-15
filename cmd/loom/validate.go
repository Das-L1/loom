package main

import (
	"context"
	"fmt"
	"os"

	"github.com/ludwig/loom/internal/engine"
	"github.com/ludwig/loom/internal/graph"
	"github.com/ludwig/loom/internal/probe"
)

// validateGraph checks a graph without running it.
//
// Exposed on the command line as well as in the editor so a graph can be
// checked from a commit hook or before a deploy, where opening a TUI is not an
// option. The exit code is what matters there: non-zero when something would
// stop the graph running on this host.
func validateGraph(ctx context.Context, path string) error {
	doc, err := graph.Load(path)
	if err != nil {
		return err
	}

	info := probe.Scan(ctx)
	probe.SetCurrent(info)

	problems := 0
	errors := 0
	for _, ws := range doc.Workspaces {
		found := engine.Validate(ws, info.Caps)
		if len(found) == 0 {
			continue
		}
		fmt.Printf("%s\n", ws.Title)
		for _, p := range found {
			fmt.Printf("  %s\n", p)
			problems++
			if p.Severity == engine.Error {
				errors++
			}
		}
	}

	if problems == 0 {
		fmt.Printf("%s: no problems found\n", path)
		return nil
	}
	fmt.Fprintf(os.Stderr, "\n%d problem(s), %d of them blocking\n", problems, errors)
	if errors > 0 {
		return fmt.Errorf("graph has errors")
	}
	return nil
}

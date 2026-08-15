package main

import (
	"context"
	"fmt"
	"os"

	"github.com/Das-L1/loom/internal/engine"
	"github.com/Das-L1/loom/internal/probe"
)

func validateGraph(ctx context.Context, path string) error {
	doc, err := openGraph(path)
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

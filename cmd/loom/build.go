package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ludwig/loom/internal/bundle"
	"github.com/ludwig/loom/internal/engine"
	"github.com/ludwig/loom/internal/graph"
	"github.com/ludwig/loom/internal/probe"
	"github.com/ludwig/loom/internal/tui"
)

// buildApp compiles a graph into a standalone executable.
//
// "Compile" is the honest word for what it does even though no code is
// generated: the result is one file that runs the panel with nothing else
// installed. It is a copy of loom itself carrying the graph, which is why it
// needs no toolchain on the machine doing the building.
func buildApp(ctx context.Context, path, out string) error {
	// Load invents an empty document for a missing file, so that `loom
	// new-graph.json` opens the editor on a blank canvas. Building has no such
	// excuse: the answer to a typo'd filename is to say the file is missing,
	// not to report that it contains no panel.
	if _, err := os.Stat(path); err != nil {
		return err
	}

	doc, err := graph.Load(path)
	if err != nil {
		return err
	}
	ws := doc.Current()

	if !ws.HasGUI() || len(ws.GUI.Elements) == 0 {
		// Refusing here is kinder than shipping a binary that opens an empty
		// rectangle: without a layout there is nothing for anyone to use.
		return fmt.Errorf("%s has no panel to compile — open it, press ctrl+u, and place something", path)
	}

	// The same check the editor runs, so a broken graph fails at build time
	// rather than in front of whoever was handed the binary.
	info := probe.Scan(ctx)
	probe.SetCurrent(info)
	if problems := engine.Validate(ws, info.Caps); engine.HasErrors(problems) {
		var b strings.Builder
		fmt.Fprintf(&b, "%s has errors:\n", path)
		for _, p := range problems {
			if p.Severity == engine.Error {
				fmt.Fprintf(&b, "  %s\n", p)
			}
		}
		return fmt.Errorf("%s", strings.TrimRight(b.String(), "\n"))
	}

	out, err = bundle.Build(doc, out)
	if err != nil {
		return err
	}

	size := int64(0)
	if st, err := os.Stat(out); err == nil {
		size = st.Size()
	}
	fmt.Printf("built %s (%.1f MB) — %d elements, runs on its own\n",
		out, float64(size)/(1<<20), len(ws.GUI.Elements))
	return nil
}

// runApp is the entry point of a compiled panel.
func runApp(ctx context.Context, payload []byte) error {
	tui.ConfigureAppearance()

	doc, err := graph.Parse(payload)
	if err != nil {
		return fmt.Errorf("this panel's graph is corrupt: %w", err)
	}

	info := probe.Scan(ctx)
	probe.SetCurrent(info)

	// A panel is usually run by someone who is not root and may have no
	// writable audit path; that is not a reason to refuse to open.
	audit, err := engine.OpenAudit(engine.DefaultAuditPath())
	if err != nil {
		audit = nil
	} else {
		defer audit.Close()
	}

	p := tea.NewProgram(
		tui.NewApp(ctx, doc, info, audit),
		tea.WithContext(ctx),
		tea.WithAltScreen(),
		tea.WithMouseCellMotion(),
	)
	_, err = p.Run()
	return err
}

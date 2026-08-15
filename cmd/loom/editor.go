package main

import (
	"context"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Das-L1/loom/internal/engine"
	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/nodes/stdio"
	"github.com/Das-L1/loom/internal/probe"
	"github.com/Das-L1/loom/internal/tui"
)

// runEditor opens the interactive editor on a graph file.
func runEditor(ctx context.Context, path string) error {
	// Settle colour handling before the first frame, so a terminal that never
	// answers a background-colour query cannot stall startup.
	tui.ConfigureAppearance()

	// io.stdout must write to the run log rather than to the screen the editor
	// is drawing on.
	stdio.SetInteractive(true)

	doc, err := graph.Load(path)
	if err != nil {
		return err
	}

	// The scan runs before the program starts rather than as an Init command.
	// It settles in a couple of seconds, and having capabilities known by the
	// first frame means the palette never flickers from "nothing available" to
	// its real contents while the user is looking at it.
	info := probe.Scan(ctx)
	probe.SetCurrent(info)

	audit, err := engine.OpenAudit(engine.DefaultAuditPath())
	if err != nil {
		// An unwritable audit trail is worth saying out loud, but it is not a
		// reason to refuse to open a graph.
		fmt.Fprintln(stderr(), "loom: audit trail unavailable:", err)
	}
	defer audit.Close()

	model := tui.New(ctx, doc, info, audit)

	p := tea.NewProgram(
		model,
		tea.WithContext(ctx),
		tea.WithAltScreen(),
		// Cell motion, not all motion: the editor only needs to track the
		// pointer while a button is held, and requesting every idle movement
		// would flood an SSH link for no benefit.
		tea.WithMouseCellMotion(),
	)

	_, err = p.Run()
	return err
}

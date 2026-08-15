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

func runEditor(ctx context.Context, path string) error {
	tui.ConfigureAppearance()

	stdio.SetInteractive(true)

	doc, err := graph.Load(path)
	if err != nil {
		return err
	}

	info := probe.Scan(ctx)
	probe.SetCurrent(info)

	audit, err := engine.OpenAudit(engine.DefaultAuditPath())
	if err != nil {
		fmt.Fprintln(stderr(), "loom: audit trail unavailable:", err)
	}
	defer audit.Close()

	model := tui.New(ctx, doc, info, audit)

	p := tea.NewProgram(
		model,
		tea.WithContext(ctx),
		tea.WithAltScreen(),

		tea.WithMouseCellMotion(),
	)

	_, err = p.Run()
	return err
}

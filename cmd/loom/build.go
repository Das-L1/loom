package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Das-L1/loom/internal/bundle"
	"github.com/Das-L1/loom/internal/engine"
	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/nodes/stdio"
	"github.com/Das-L1/loom/internal/probe"
	"github.com/Das-L1/loom/internal/tui"
)

func buildApp(ctx context.Context, path, out string) error {
	doc, err := openGraph(path)
	if err != nil {
		return err
	}
	ws := doc.Current()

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

	shape := "a filter — pipe into it, read its stdout"
	if ws.HasGUI() && len(ws.GUI.Elements) > 0 {
		shape = fmt.Sprintf("a panel with %d element(s)", len(ws.GUI.Elements))
	}
	fmt.Printf("built %s (%.1f MB) — %s\n", out, float64(size)/(1<<20), shape)
	return nil
}

func runApp(ctx context.Context, payload []byte) error {
	doc, err := graph.Parse(payload)
	if err != nil {
		return fmt.Errorf("this panel's graph is corrupt: %w", err)
	}

	if !attachedToTerminal() {
		return runPanelHeadless(ctx, doc)
	}

	tui.ConfigureAppearance()

	stdio.SetInteractive(true)

	info := probe.Scan(ctx)
	probe.SetCurrent(info)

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

func attachedToTerminal() bool {
	info, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func runPanelHeadless(ctx context.Context, doc *graph.Document) error {
	ws := doc.Current()

	info := probe.Scan(ctx)
	probe.SetCurrent(info)

	audit, err := engine.OpenAudit(engine.DefaultAuditPath())
	if err == nil {
		defer audit.Close()
	} else {
		audit = nil
	}

	start, err := resolveStart(ws, "")
	if err != nil {
		return err
	}

	runner := engine.New(ws, info.Caps, audit)
	if _, err := runner.Start(ctx, start); err != nil {
		return err
	}

	for {
		select {
		case ev := <-runner.Events():
			switch e := ev.(type) {
			case engine.LogLine:
				fmt.Fprintf(os.Stderr, "%s: %s\n", label(ws, e.Node), e.Text)
			case engine.NodeFinished:
				if e.Err != nil {
					fmt.Fprintf(os.Stderr, "%s: %v\n", label(ws, e.Node), e.Err)
				}
			case engine.RunFinished:
				if e.Err != nil {
					return e.Err
				}
				return nil
			}
		case <-ctx.Done():
			runner.Cancel()
			return ctx.Err()
		}
	}
}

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
	"github.com/ludwig/loom/internal/nodes/stdio"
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
	// Say which of the two shapes it is, because they are used differently: one
	// is opened, the other is piped into.
	shape := "a filter — pipe into it, read its stdout"
	if ws.HasGUI() && len(ws.GUI.Elements) > 0 {
		shape = fmt.Sprintf("a panel with %d element(s)", len(ws.GUI.Elements))
	}
	fmt.Printf("built %s (%.1f MB) — %s\n", out, float64(size)/(1<<20), shape)
	return nil
}

// runApp is the entry point of a compiled panel.
//
// A panel has two shapes, chosen by what is on the other end of stdout. With a
// terminal there, it opens; in a pipeline it runs once and exits, so the same
// binary is both an interactive tool and something a script can call. Deciding
// by the terminal rather than by a flag is what lets a caller write
// `echo x | ./panel` without knowing the panel had a mode.
func runApp(ctx context.Context, payload []byte) error {
	doc, err := graph.Parse(payload)
	if err != nil {
		return fmt.Errorf("this panel's graph is corrupt: %w", err)
	}

	if !attachedToTerminal() {
		return runPanelHeadless(ctx, doc)
	}

	tui.ConfigureAppearance()

	// The nodes need to know a TUI owns the screen, or io.stdout draws over it.
	stdio.SetInteractive(true)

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

// attachedToTerminal reports whether stdout is a terminal rather than a pipe or
// a file. A character device is a terminal; everything else is a caller.
func attachedToTerminal() bool {
	info, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// runPanelHeadless executes a compiled panel once and exits, for a pipeline.
//
// Progress goes to stderr and nothing else touches stdout, so the only thing a
// caller reads is what io.stdout wrote. A panel whose progress chatter landed
// in the middle of its output would be unusable in a pipe, which is the whole
// point of this path.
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

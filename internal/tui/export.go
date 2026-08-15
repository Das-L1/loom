package tui

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ludwig/loom/internal/bundle"
	"github.com/ludwig/loom/internal/engine"
)

// exported reports the outcome of an export back into Update.
type exported struct {
	path  string
	size  int64
	panel bool
	err   error
}

// exportPanel writes the panel as a standalone executable beside its graph.
//
// It runs as a command rather than inline because it copies the whole program
// -- 13 MB -- and a frame skipped mid-keystroke reads as the editor hanging.
func (m *Model) exportPanel() tea.Cmd {
	ws := m.ws()

	// A graph with no layout still compiles. io.stdin -> work -> io.stdout is a
	// program with nothing to show, and it is the shape you want when something
	// else is calling it.
	panel := ws.HasGUI() && len(ws.GUI.Elements) > 0

	// The same check the CLI runs. Exporting a graph the host cannot run
	// produces a binary that fails in front of whoever was handed it, which is
	// the worst place to find out.
	if problems := engine.Validate(ws, m.caps.Caps); engine.HasErrors(problems) {
		for _, p := range problems {
			if p.Severity == engine.Error {
				return func() tea.Msg {
					return statusMsg("cannot export: " + p.Message + " — press ! for the full check")
				}
			}
		}
	}

	// Export what is on screen, including unsaved edits: the alternative is a
	// binary that quietly disagrees with the panel that was just tested.
	doc := m.doc
	return func() tea.Msg {
		path, err := bundle.Build(doc, "")
		if err != nil {
			return exported{err: err}
		}
		size := int64(0)
		if st, err := os.Stat(path); err == nil {
			size = st.Size()
		}
		return exported{path: path, size: size, panel: panel}
	}
}

// handleExported reports where the executable went.
func (m Model) handleExported(msg exported) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.err = msg.err
		m.logErrorf("export", "%v", msg.err)
		return m, nil
	}
	shape := "a filter — pipe into it"
	if msg.panel {
		shape = "runs on its own"
	}
	m.status = fmt.Sprintf("exported %s (%.1f MB) — %s",
		msg.path, float64(msg.size)/(1<<20), shape)
	m.logNodef("export", "%s", m.status)
	m.cache.dirty = true
	return m, nil
}

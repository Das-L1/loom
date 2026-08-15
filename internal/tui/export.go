package tui

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Das-L1/loom/internal/bundle"
	"github.com/Das-L1/loom/internal/engine"
)

type exported struct {
	path  string
	size  int64
	panel bool
	err   error
}

func (m *Model) exportPanel() tea.Cmd {
	ws := m.ws()

	panel := ws.HasGUI() && len(ws.GUI.Elements) > 0

	if problems := engine.Validate(ws, m.caps.Caps); engine.HasErrors(problems) {
		for _, p := range problems {
			if p.Severity == engine.Error {
				return func() tea.Msg {
					return statusMsg("cannot export: " + p.Message + " — press ! for the full check")
				}
			}
		}
	}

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

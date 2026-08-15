package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/Das-L1/loom/internal/canvas"
	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/gui"
	"github.com/Das-L1/loom/internal/registry"
	"github.com/Das-L1/loom/internal/theme"
)

type sidebarRow struct {
	heading string
	node    *graph.Node
	deco    string
	label   string
}

func (m *Model) sidebarRows() []sidebarRow {
	ws := m.ws()
	layout := ws.GUI
	var rows []sidebarRow

	var pending []*graph.Node
	for _, n := range ws.Nodes {
		if !strings.HasPrefix(n.Type, "gui.") {
			continue
		}
		if layout != nil && layout.Placed(n.ID) {
			continue
		}
		pending = append(pending, n)
	}

	rows = append(rows, sidebarRow{heading: "FROM AUTOMATION"})
	if len(pending) == 0 {
		if m.hasGUINodes() {
			rows = append(rows, sidebarRow{label: "all placed"})
		} else {
			rows = append(rows,
				sidebarRow{label: "no gui.* nodes yet"},
				sidebarRow{label: "add one on the graph"})
		}
	}
	for _, n := range pending {
		label := n.Title
		if label == "" {
			if def, ok := registry.Get(n.Type); ok {
				label = def.Name
			} else {
				label = n.Type
			}
		}

		if def, ok := registry.Get(n.Type); ok {
			if o, ok := def.OptionDef("label"); ok {
				if v, set := n.Options["label"]; set && fmt.Sprint(v) != "" {
					label = fmt.Sprint(v)
				} else if o.Default != nil && fmt.Sprint(o.Default) != "" {
					label = fmt.Sprint(o.Default)
				}
			}
		}
		rows = append(rows, sidebarRow{node: n, label: label})
	}

	rows = append(rows, sidebarRow{heading: "DECORATIVE"})
	for _, d := range gui.Decorative {
		rows = append(rows, sidebarRow{deco: d.Kind, label: d.Name})
	}
	return rows
}

func (r sidebarRow) placeable() bool { return r.node != nil || r.deco != "" }

func (m *Model) hasGUINodes() bool {
	for _, n := range m.ws().Nodes {
		if strings.HasPrefix(n.Type, "gui.") {
			return true
		}
	}
	return false
}

func (m *Model) guiLegend() string {
	ws := m.ws()
	if ws.GUI == nil {
		return "no layout"
	}
	if e := ws.GUI.Element(m.guiSel); e != nil {
		return fmt.Sprintf("%d,%d  %d×%d", e.X, e.Y, e.W, e.H)
	}
	n := len(ws.GUI.Elements)
	if n == 1 {
		return "1 element"
	}
	return fmt.Sprintf("%d elements", n)
}

func (m *Model) guiView() string {
	h := m.canvasRect.H

	sideW, layoutW, propW := m.guiColumns()

	cols := []string{}
	if sideW > 0 {
		cols = append(cols, m.guiSidebarView(sideW, h))
	}
	cols = append(cols, m.guiLayoutView(layoutW, h))
	if propW > 0 {
		cols = append(cols, m.guiPropsView(propW, h))
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, cols...)
}

func (m *Model) guiSidebarView(w, h int) string {
	rows := m.sidebarRows()
	inner := w - 2
	visible := innerRows(h)

	if m.guiSidebar < 0 {
		m.guiSidebar = 0
	}
	if m.guiSidebar >= len(rows) {
		m.guiSidebar = len(rows) - 1
	}

	if m.guiSidebar >= 0 && !rows[m.guiSidebar].placeable() {
		for i := range rows {
			j := (m.guiSidebar + i) % len(rows)
			if rows[j].placeable() {
				m.guiSidebar = j
				break
			}
		}
	}
	if m.guiSidebar < m.guiSideScroll {
		m.guiSideScroll = m.guiSidebar
	}
	if m.guiSidebar >= m.guiSideScroll+visible {
		m.guiSideScroll = m.guiSidebar - visible + 1
	}
	if m.guiSideScroll < 0 {
		m.guiSideScroll = 0
	}

	var lines []string
	for i := m.guiSideScroll; i < len(rows) && len(lines) < visible; i++ {
		r := rows[i]
		switch {
		case r.heading != "":
			lines = append(lines, theme.Dim.Render(truncate(r.heading, inner)))
		case !r.placeable():
			lines = append(lines, theme.Ghost.Render(truncate("  "+r.label, inner)))
		default:
			mark, style := "  ", theme.Title
			if i == m.guiSidebar && !m.guiLive {
				mark, style = "▸ ", theme.Selected
			}
			lines = append(lines, style.Render(truncate(mark+r.label, inner)))
		}
	}

	title := "elements"
	footer := ""
	if !m.guiLive {
		footer = "enter places"
	}
	return panel(title, lines, w, h, footer)
}

func (m *Model) guiLayoutView(w, h int) string {
	ws := m.ws()
	buf := canvas.NewBuffer(w, h)

	if ws.GUI != nil {
		gui.RenderTerminal(buf, ws.GUI, gui.Current(), gui.Opts{
			Node:     ws.Node,
			Def:      registry.Get,
			Selected: m.guiSel,
			Focused:  m.guiFocus,
			Editing:  m.guiEdit,
			Live:     m.guiLive,
			OffsetX:  m.guiScrollX,
			OffsetY:  m.guiScrollY,
			Tick:     m.frame,
			Busy:     m.stillWaiting,
		})
	}

	if ws.GUI == nil || len(ws.GUI.Elements) == 0 {
		hint := buf.Intern("gui.empty", theme.Ghost)
		buf.TextTrunc(2, h/2-1, "Nothing placed yet.", hint, w-4)
		buf.TextTrunc(2, h/2+1, "Pick something on the left and press enter.", hint, w-4)
		buf.TextTrunc(2, h/2+2, "Widgets come from gui.* nodes on the graph.", hint, w-4)
	}
	return buf.String()
}

func (m *Model) stillWaiting(id graph.NodeID) bool {
	if !m.running {
		return false
	}
	switch m.statuses[id] {
	case canvas.StatusOK, canvas.StatusFail:
		return false
	}
	return true
}

func (m *Model) guiPropsView(w, h int) string {
	inner := w - 2
	ws := m.ws()

	if ws.GUI == nil || m.guiSel == "" {
		return panel("element", []string{
			theme.Ghost.Render(truncate(" nothing selected", inner)),
			"",
			theme.Ghost.Render(truncate(" ⇧arrows move", inner)),
			theme.Ghost.Render(truncate(" ^→ ^← width", inner)),
			theme.Ghost.Render(truncate(" ^↑ ^↓ height", inner)),
			theme.Ghost.Render(truncate(" d removes it", inner)),
			"",
			theme.Ghost.Render(truncate(" ^e to use the panel", inner)),
		}, w, h, "")
	}

	e := ws.GUI.Element(m.guiSel)
	if e == nil {
		return panel("element", nil, w, h, "")
	}

	name := e.Kind
	if def, ok := registry.Get(e.Kind); ok {
		name = def.Name
	} else {
		for _, d := range gui.Decorative {
			if d.Kind == e.Kind {
				name = d.Name
			}
		}
	}

	lines := []string{
		theme.Dim.Render(truncate(" kind", inner)),
		"   " + theme.Title.Render(truncate(name, inner-3)),
		"",
		theme.Dim.Render(truncate(" position", inner)),
		"   " + theme.Title.Render(fmt.Sprintf("%d, %d", e.X, e.Y)),
		theme.Dim.Render(truncate(" size", inner)),
		"   " + theme.Title.Render(fmt.Sprintf("%d × %d", e.W, e.H)),
	}

	if e.Bound() {
		lines = append(lines, "", theme.Dim.Render(truncate(" wired to", inner)))
		if n := ws.Node(e.Node); n != nil {
			label := n.Title
			if label == "" {
				if def, ok := registry.Get(n.Type); ok {
					label = def.Name
				}
			}
			lines = append(lines,
				"   "+theme.Title.Render(truncate(label, inner-3)),
				"   "+theme.Ghost.Render(truncate(e.Kind, inner-3)))
		} else {
			lines = append(lines, "   "+theme.Failed.Render("node deleted"))
		}
	} else {
		lines = append(lines, "", theme.Dim.Render(truncate(" text", inner)),
			"   "+theme.Title.Render(truncate(e.Text, inner-3)),
			"", theme.Ghost.Render(truncate(" enter to edit", inner)))
	}

	return panel("element", lines, w, h, "")
}

func (m *Model) guiColumns() (side, layout, props int) {
	if m.appMode {
		return 0, m.w, 0
	}

	side, props = 24, 28
	if m.w < 90 {
		props = 0
	}
	if m.w < 60 {
		side = 0
	}
	layout = m.w - side - props
	if layout < 10 {
		return 0, m.w, 0
	}
	return side, layout, props
}

func (m *Model) guiSidebarRect() canvas.Rect {
	side, _, _ := m.guiColumns()
	if side == 0 {
		return canvas.Rect{}
	}
	return canvas.Rect{X: 0, Y: m.canvasRect.Y, W: side, H: m.canvasRect.H}
}

func (m *Model) guiLayoutRect() canvas.Rect {
	side, layout, _ := m.guiColumns()
	return canvas.Rect{X: side, Y: m.canvasRect.Y, W: layout, H: m.canvasRect.H}
}

package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/Das-L1/loom/internal/canvas"
	"github.com/Das-L1/loom/internal/engine"
	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/registry"
	"github.com/Das-L1/loom/internal/theme"
)

// View composes the frame.
//
// Only the canvas is rasterised by hand; everything else is Lip Gloss over
// plain strings. The canvas result is cached and reused when nothing has
// changed, which is what keeps a mouse drag from re-rendering the whole graph
// on every reported motion.
func (m Model) View() string {
	// Over SSH the size report can lag the first paint. Rendering a fixed
	// message beats rendering a zero-sized canvas full of index errors.
	if !m.ready || m.w < 20 || m.h < 8 {
		return "loom — waiting for terminal size…"
	}

	if m.mode == ModeHelp {
		return m.helpView()
	}

	body := m.bodyView()

	rows := []string{m.topBar(), body}
	if m.showLog && m.logvp.Height > 0 {
		rows = append(rows, m.logView())
	}
	rows = append(rows, m.statusBar())
	frame := strings.Join(rows, "\n")

	if m.mode == ModeResult && m.lastRun != nil {
		frame = overlay(frame, m.resultView(), m.w, m.h)
	}
	return frame
}

// resultView is the popup shown when a run ends: what the graph produced, or
// why it stopped.
func (m *Model) resultView() string {
	r := m.lastRun

	width := m.w * 2 / 3
	if width > 72 {
		width = 72
	}
	if width < 24 {
		width = 24
	}
	inner := width - 2

	var lines []string

	switch {
	case r.checked && len(r.problems) == 0:
		lines = append(lines, theme.Succeeded.Render(truncate(" the graph checks out", inner)))

	case r.checked:
		head := " problems found"
		if r.blocked {
			head = " this graph cannot run yet"
		}
		lines = append(lines, theme.Failed.Render(truncate(head, inner)), "")
		for _, p := range r.problems {
			style := theme.Failed
			mark := "✗ "
			if p.Severity == engine.Warning {
				style, mark = theme.Running, "! "
			}
			label := p.Label
			if label == "" {
				label = "graph"
			}
			lines = append(lines, style.Render(truncate(" "+mark+label, inner)))
			for _, l := range wrapText(p.Message, inner-4) {
				lines = append(lines, "   "+theme.Dim.Render(l))
			}
		}

	case r.err != nil:
		lines = append(lines, theme.Failed.Render(truncate(" run failed", inner)))
		for _, l := range wrapText(r.err.Error(), inner-2) {
			lines = append(lines, theme.Dim.Render(" "+l))
		}

	default:
		lines = append(lines, theme.Succeeded.Render(
			truncate(fmt.Sprintf(" finished in %s", r.duration.Round(time.Millisecond)), inner)))
	}

	if len(r.results) > 0 {
		lines = append(lines, "")
		// Sorted so the same graph always presents its results the same way.
		names := make([]string, 0, len(r.results))
		for k := range r.results {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			lines = append(lines, theme.Dim.Render(" "+truncate(k, inner-1)))
			for _, l := range wrapText(fmt.Sprint(r.results[k]), inner-4) {
				lines = append(lines, "   "+theme.Title.Render(l))
			}
		}
	} else if r.err == nil && !r.checked {
		lines = append(lines, "", theme.Ghost.Render(
			truncate(" no outputs — add an Output node to return values", inner)))
	}

	lines = append(lines, "", theme.Ghost.Render(truncate(" any key to dismiss · R to reopen", inner)))

	height := len(lines) + 2
	if max := m.h - 4; height > max {
		height = max
		lines = lines[:maxInt(0, height-2)]
	}
	return panel("result", lines, width, height, "")
}

// overlay centres a block over a frame, replacing the rows it covers.
//
// It works on whole lines rather than cells: the frame underneath is already
// styled text, and slicing into it by column would cut escape sequences in
// half. A popup that covers full rows avoids that entirely.
func overlay(frame, box string, w, h int) string {
	fl := strings.Split(frame, "\n")
	bl := strings.Split(box, "\n")
	if len(bl) == 0 || len(bl) > len(fl) {
		return frame
	}

	boxW := 0
	for _, l := range bl {
		if n := lipgloss.Width(l); n > boxW {
			boxW = n
		}
	}
	left := maxInt(0, (w-boxW)/2)
	top := maxInt(0, (h-len(bl))/2)
	pad := strings.Repeat(" ", left)

	for i, l := range bl {
		if top+i >= len(fl) {
			break
		}
		row := pad + l
		if gap := w - left - lipgloss.Width(l); gap > 0 {
			row += strings.Repeat(" ", gap)
		}
		fl[top+i] = row
	}
	return strings.Join(fl, "\n")
}

// wrapText breaks a string onto lines of at most w cells, splitting on spaces
// where it can and mid-word only when a single word is too long.
func wrapText(s string, w int) []string {
	if w <= 0 {
		return nil
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			switch {
			case line == "":
				line = word
			case lipgloss.Width(line)+1+lipgloss.Width(word) <= w:
				line += " " + word
			default:
				out = append(out, line)
				line = word
			}
			for lipgloss.Width(line) > w {
				out = append(out, truncate(line, w))
				line = string([]rune(line)[len([]rune(truncate(line, w))):])
			}
		}
		if line != "" {
			out = append(out, line)
		}
	}
	if len(out) > 8 {
		out = append(out[:8], "…")
	}
	return out
}

func (m *Model) bodyView() string {
	if m.viewingGUI {
		return m.guiView()
	}
	cols := []string{}
	if m.canvasRect.X > 0 {
		if m.railW > 0 {
			cols = append(cols, m.paletteRailView(m.railW, m.canvasRect.H))
		}
		cols = append(cols, m.paletteView(m.canvasRect.X-m.railW, m.canvasRect.H))
	}
	cols = append(cols, m.canvasView())
	if right := m.w - m.canvasRect.Right(); right > 0 {
		cols = append(cols, m.inspectorView(right, m.canvasRect.H))
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, cols...)
}

// canvasView returns the rasterised graph, re-rendering only when needed.
func (m *Model) canvasView() string {
	if !m.cache.dirty && m.cache.canvas != "" {
		return m.cache.canvas
	}

	buf := canvas.NewBuffer(m.canvasRect.W, m.canvasRect.H)

	// The buffer is its own coordinate space, so the scene's viewport is the
	// buffer's full extent; the panel offset is applied by Lip Gloss when the
	// columns are joined.
	view := canvas.Rect{X: 0, Y: 0, W: m.canvasRect.W, H: m.canvasRect.H}

	var drag *canvas.DragWire
	if m.mode == ModeDragWire {
		drag = &canvas.DragWire{
			Node:    m.drag.fromNode,
			Port:    m.drag.fromPort,
			IsInput: m.drag.fromInput,
			Type:    m.drag.portType,
			Cursor: canvas.Point{
				X: m.drag.cursor.X - m.canvasRect.X,
				Y: m.drag.cursor.Y - m.canvasRect.Y,
			},
		}
	}

	var selRect *canvas.Rect
	if m.mode == ModeSelect {
		ax, ay := m.cam.WorldToScreen(m.drag.bandWX, m.drag.bandWY, m.canvasRect)
		r := canvas.RectFromPoints(
			canvas.Point{X: ax - m.canvasRect.X, Y: ay - m.canvasRect.Y},
			canvas.Point{X: m.drag.cursor.X - m.canvasRect.X, Y: m.drag.cursor.Y - m.canvasRect.Y},
		)
		selRect = &r
	}

	canvas.Render(buf, canvas.Scene{
		WS:           m.ws(),
		Cam:          m.cam,
		View:         view,
		Index:        m.index,
		DefOf:        registry.Get,
		Status:       m.statusOf,
		Runnable:     m.runnable,
		Selected:     m.sel,
		Cursor:       m.cursor,
		SelectedNote: m.selNote,
		SelWire:      m.selWire,
		SelRect:      selRect,
		Drag:         drag,
		Frame:        m.frame,
		ShowGrid:     m.showGrid,
	})

	m.cache.canvas = buf.String()
	m.cache.dirty = false
	return m.cache.canvas
}

func (m *Model) topBar() string {
	// A compiled panel is titled by its layout, not by the file it was built
	// from -- which is a path on the machine that built it and means nothing on
	// the machine running it.
	if m.appMode {
		title := "loom"
		if ws := m.ws(); ws.GUI != nil && ws.GUI.Title != "" {
			title = ws.GUI.Title
		}
		return fit(theme.Title.Render(" "+title+" "), m.capBadges(), m.w)
	}

	name := m.doc.Path()
	if name == "" {
		name = "untitled"
	}
	if m.dirty {
		name += " •"
	}

	var tabs []string
	for i, ws := range m.doc.Workspaces {
		label := fmt.Sprintf(" %s ", ws.Title)
		if i == m.doc.Active {
			if !m.viewingGUI {
				tabs = append(tabs, theme.Selected.Render(label))
			} else {
				tabs = append(tabs, theme.Dim.Render(label))
			}
			if m.guiMode {
				if m.viewingGUI {
					tabs = append(tabs, theme.Selected.Render(" GUI "))
				} else {
					tabs = append(tabs, theme.Dim.Render(" GUI "))
				}
			}
		} else {
			tabs = append(tabs, theme.Dim.Render(label))
		}
	}

	left := theme.Title.Render(" loom ") + theme.Dim.Render(name) + "  " + strings.Join(tabs, "")
	right := m.capBadges()

	return fit(left, right, m.w)
}

// capBadges shows which infrastructure this host offers, so the reason a node
// pack is unavailable is visible without opening a menu.
func (m *Model) capBadges() string {
	badges := []struct {
		cap   registry.Capability
		label string
	}{
		{registry.CapProxmox, "pve"},
		{registry.CapDocker, "docker"},
		{registry.CapMQTT, "mqtt"},
		{registry.CapHomeAssistant, "hass"},
		{registry.CapOllama, "ollama"},
		{registry.CapGPU, "gpu"},
	}

	var out []string
	for _, b := range badges {
		if m.caps.Has(b.cap) {
			out = append(out, theme.Succeeded.Render(b.label))
		} else {
			out = append(out, theme.Ghost.Render(b.label))
		}
	}
	return strings.Join(out, theme.Ghost.Render("·")) + " "
}

func (m *Model) statusBar() string {
	// The mode indicator is editor vocabulary. A panel has one mode, so naming
	// it says nothing to whoever was handed the binary.
	mode := theme.Selected.Render(" " + m.mode.String() + " ")
	if m.appMode {
		mode = ""
	}

	// The camera legend belongs to the node canvas. The GUI surface pans but
	// never zooms, so reporting "1:2" there described a control that does not
	// exist; the useful reading is the selected element instead.
	pos := theme.Dim.Render(fmt.Sprintf(" %s ", canvas.Legend(m.cam, m.canvasRect)))
	if m.viewingGUI {
		pos = theme.Dim.Render(" " + m.guiLegend() + " ")
	}
	if m.appMode {
		// A panel's user is not editing a layout, so its element count is not
		// news to them.
		pos = ""
	}

	msg := m.status
	if m.err != nil {
		msg = "error: " + m.err.Error()
	}
	if m.running {
		msg = "running — c to cancel"
	}

	left := mode + pos + theme.Dim.Render(msg)
	right := theme.Ghost.Render(m.hints()) + " "
	return fit(left, right, m.w)
}

// hints describes the keys that work right now.
//
// Showing the canvas bindings in every mode was worse than showing nothing: it
// told the reader that a adds a node while a was being typed into a text field,
// so the editor looked broken rather than busy.
func (m *Model) hints() string {
	// The GUI tab has its own keys, and showing the canvas ones there was the
	// same lie the mode switch below exists to avoid: `a` does not add a node
	// on the layout, and `r` from the arrange surface is not the way to try it.
	if m.viewingGUI && m.mode == ModeNormal {
		if m.appMode {
			return "tab focus  ←→ adjust  enter press  ? help  q quit"
		}
		if m.guiLive {
			return "tab focus  ←→ adjust  space toggle  enter press  ^e arrange"
		}
		return "enter place  ⇧arrows move  ^arrows size  d remove  ^e use  ] graph"
	}

	switch m.mode {
	case ModeInspect:
		if m.inspector.editing {
			return "enter save  esc cancel"
		}
		return "tab field  enter edit  e $EDITOR  esc close  a/r/s still work"
	case ModePalette:
		return "type to filter  ↑↓ move  enter add  esc cancel"
	case ModeResult:
		return "any key to dismiss"
	case ModeConfirmQuit:
		return "y quit  s save and quit  any other key cancel"
	case ModeHelp:
		return "any key to return"
	case ModeDragWire:
		return "release on a port to connect"
	case ModeSelect:
		return "release to select"
	case ModeDragNode, ModePan:
		return "release to drop"
	}

	var hints []string
	for _, b := range m.keys.shortHelp() {
		hints = append(hints, b.Help().Key+" "+b.Help().Desc)
	}
	return strings.Join(hints, "  ")
}

func (m *Model) paletteView(w, h int) string {
	title := "palette"
	if m.palette.showAll {
		// Say so, because an entry that cannot run here is otherwise an
		// unexplained failure waiting to happen.
		title = "palette · all"
	}
	if m.palette.focused {
		title = "add " + m.palette.query + "▌"
	}

	inner := w - 2
	visible := innerRows(h)

	// Keep the highlighted entry on screen as the user arrows past the edge,
	// but leave the offset alone otherwise so a wheel scroll is not yanked back.
	if m.palette.focused {
		if m.palette.idx < m.palette.scroll {
			m.palette.scroll = m.palette.idx
		}
		if m.palette.idx >= m.palette.scroll+visible {
			m.palette.scroll = m.palette.idx - visible + 1
		}
	}
	m.palette.clampScroll(visible)

	var lines []string
	for i := m.palette.scroll; i < len(m.palette.rows) && len(lines) < visible; i++ {
		row := m.palette.rows[i]
		if row.heading != "" {
			lines = append(lines, theme.Dim.Render(truncate(strings.ToUpper(row.heading), inner)))
			continue
		}
		label := "  " + row.def.Name
		style := theme.Title
		if !m.palette.available(row.def) {
			style = theme.Unavailble
		}
		if i == m.palette.idx && m.palette.focused {
			style = theme.Selected
			label = "▸ " + row.def.Name
		}
		lines = append(lines, style.Render(truncate(label, inner)))
	}

	footer := m.palette.scrollHint(visible)
	if n := m.palette.hiddenCount(); n > 0 {
		footer = fmt.Sprintf("%d hidden ⌃a", n)
	}
	return panel(title, lines, w, h, footer)
}

// hiddenCount is how many registered nodes this host cannot run.
//
// It answers a question the filtered palette otherwise raises: a graph can
// contain a Docker node that is drawn on the canvas but appears nowhere in the
// palette, which reads as the editor being broken rather than as the host
// lacking Docker. Saying "8 hidden ⌃a" turns that into a fact with a way out.
func (p *paletteState) hiddenCount() int {
	if p.showAll {
		return 0
	}
	n := 0
	for _, d := range registry.All() {
		if !p.available(d) {
			n++
		}
	}
	return n
}

// scrollHint reports the marker drawn in the bottom border, so a list with more
// below it says so rather than looking like it simply ends there.
func (p *paletteState) scrollHint(visible int) string {
	max := p.maxScroll(visible)
	if max == 0 {
		return ""
	}
	switch {
	case p.scroll == 0:
		return "▾"
	case p.scroll >= max:
		return "▴"
	default:
		return "▴▾"
	}
}

// panel draws content inside a rounded bezel, with a title set into the top
// edge and an optional marker in the bottom edge.
//
// The border glyphs match the ones the canvas draws its nodes with, so the
// panels and the graph read as one surface rather than two.
func panel(title string, lines []string, w, h int, footer string) string {
	if w < 4 || h < 3 {
		// Too small for a bezel; fall back to bare content rather than
		// drawing a border with no room for anything inside it.
		return pad(strings.Join(lines, "\n"), w, h)
	}

	inner := w - 2
	bs := canvas.BorderRound
	border := theme.Border

	top := border.Render(string(bs.TL)+string(bs.H)) +
		theme.PanelHead.Render(" "+truncate(title, inner-3)+" ")
	top = top + border.Render(strings.Repeat(string(bs.H), maxInt(0, w-lipgloss.Width(top)-1))+string(bs.TR))

	bottomFill := inner
	bottom := border.Render(string(bs.BL))
	if footer != "" {
		mark := theme.Dim.Render(footer)
		bottom += border.Render(strings.Repeat(string(bs.H), maxInt(0, bottomFill-lipgloss.Width(mark)-1))) +
			mark + border.Render(string(bs.H))
	} else {
		bottom += border.Render(strings.Repeat(string(bs.H), bottomFill))
	}
	bottom += border.Render(string(bs.BR))

	side := border.Render(string(bs.V))
	out := make([]string, 0, h)
	out = append(out, top)
	for i := 0; i < innerRows(h); i++ {
		content := ""
		if i < len(lines) {
			content = lines[i]
		}
		gap := maxInt(0, inner-lipgloss.Width(content))
		out = append(out, side+content+strings.Repeat(" ", gap)+side)
	}
	out = append(out, bottom)
	return strings.Join(out, "\n")
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (m *Model) inspectorView(w, h int) string {
	s := &m.inspector
	inner := w - 2

	if !s.valid() {
		return panel("inspector",
			[]string{theme.Ghost.Render(truncate(" select a node", inner))}, w, h, "")
	}

	var lines []string
	lines = append(lines, theme.Ghost.Render(truncate(" "+wrapFirst(s.def.Desc, inner-1), inner)))
	lines = append(lines, "")

	if !m.runnable(s.def) {
		var missing []string
		for _, c := range s.def.Requires {
			if !m.caps.Has(c) {
				missing = append(missing, string(c))
			}
		}
		lines = append(lines,
			theme.Failed.Render(truncate(" needs "+strings.Join(missing, ", "), inner)), "")
	}

	for i, f := range s.fields {
		marker := "  "
		style := theme.Dim
		if i == s.idx && m.mode == ModeInspect {
			marker = "▸ "
			style = theme.Selected
		}
		lines = append(lines, style.Render(truncate(marker+f.name, inner)))

		val := s.value(f)
		// A discovered list carries its own labels, which the field itself
		// does not know about.
		if list, _ := m.choicesFor(f); len(list) > 0 {
			raw := s.rawValue(f)
			for _, c := range list {
				if c.Value == raw {
					val = c.Label
					break
				}
			}
		}
		if i == s.idx && s.editing {
			val = s.input.View()
		}
		if val == "" {
			val = theme.Ghost.Render("—")
		} else {
			val = theme.Title.Render(truncate(val, inner-4))
		}
		lines = append(lines, "    "+val)

		// Show how many entries the host offered, and say when the lookup is
		// still running rather than presenting an empty dropdown as fact.
		if i == s.idx {
			if list, loading := m.choicesFor(f); loading {
				lines = append(lines, "    "+theme.Ghost.Render("looking…"))
			} else if _, _, dynamic := m.dynamicFor(f); dynamic {
				if len(list) == 0 {
					lines = append(lines, "    "+theme.Ghost.Render("none found — enter to type one"))
				} else {
					lines = append(lines, "    "+theme.Ghost.Render(
						fmt.Sprintf("←/→ of %d · enter to type", len(list))))
				}
			}
		}
	}

	return panel(s.def.Name, lines, w, h, "")
}

func (m *Model) logView() string {
	note := ""
	if m.audit != nil && m.audit.Path() != "" {
		note = "audit " + m.audit.Path()
	}
	head := headerRule("run log", note, m.w)

	body := m.logvp.View()
	if strings.TrimSpace(body) == "" {
		body = theme.Ghost.Render("  nothing yet — press r to run, ! to check the graph")
	}

	// A viewport shorter than its content renders fewer lines than it was
	// given, which would silently shrink the whole frame and push the status
	// bar off the bottom of the terminal.
	return head + "\n" + padLines(body, m.logvp.Height, m.w)
}

// padLines forces text to exactly n lines, truncating each to w cells.
func padLines(s string, n, w int) string {
	if n <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = truncate(lines[i], w)
	}
	for len(lines) < n {
		lines = append(lines, "")
	}
	return strings.Join(lines[:n], "\n")
}

func (m *Model) helpView() string {
	var b strings.Builder
	b.WriteString(theme.Title.Render("loom — keys"))
	b.WriteString("\n\n")

	for _, group := range m.keys.fullHelp() {
		for _, bind := range group {
			h := bind.Help()
			b.WriteString(fmt.Sprintf("  %-12s %s\n", theme.Selected.Render(h.Key), theme.Dim.Render(h.Desc)))
		}
		b.WriteString("\n")
	}

	b.WriteString(theme.Dim.Render("  mouse: drag canvas to pan · drag node to move · drag port to wire · wheel to zoom\n"))
	b.WriteString(theme.Ghost.Render("\n  press any key to return"))
	return b.String()
}

// --- small helpers ---

// fit places left and right content on one row of exactly w cells.
func fit(left, right string, w int) string {
	lw, rw := lipgloss.Width(left), lipgloss.Width(right)
	if lw+rw >= w {
		return truncate(left, w)
	}
	return left + strings.Repeat(" ", w-lw-rw) + right
}

func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	// Cut by runes and re-measure, since styled strings carry escape codes
	// that must not be counted or sliced through.
	runes := []rune(s)
	for len(runes) > 0 && lipgloss.Width(string(runes)) > w {
		runes = runes[:len(runes)-1]
	}
	return string(runes)
}

func wrapFirst(s string, w int) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return truncate(s, w)
}

func pad(s string, w, h int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for len(lines) < h {
		lines = append(lines, "")
	}
	if len(lines) > h {
		lines = lines[:h]
	}
	return lipgloss.NewStyle().Width(w).MaxWidth(w).Render(strings.Join(lines, "\n"))
}

var _ = graph.NodeID("")

// paletteRailView draws the category index down the screen edge.
//
// It carries no border of its own: the palette's left edge already draws one,
// and two rules side by side read as a heavy double line rather than as two
// panels. The codes align with the palette's content rows, not with its border.
func (m *Model) paletteRailView(w, h int) string {
	cats := m.palette.categories()
	active := m.palette.activeCategory(innerRows(h))

	lines := make([]string, 0, h)
	lines = append(lines, strings.Repeat(" ", w)) // level with the palette's top border

	for _, c := range cats {
		if len(lines) >= h-1 {
			// Out of room. Say so rather than silently dropping categories the
			// reader has no way to know exist.
			lines = append(lines, theme.Ghost.Render(" ·"))
			break
		}
		on := c.name == active

		// A colour emoji renders in its own colours and ignores the foreground
		// the theme would set, so "where am I" cannot be a colour. It is a
		// marker in a column of its own, which is why the rail is three wide.
		mark := " "
		if on {
			mark = theme.Selected.Render("▎")
		}

		label := railLabel(c)
		if rail != railEmoji {
			style := theme.Dim
			if on {
				style = theme.Selected
			}
			label = style.Render(label)
		}
		lines = append(lines, mark+label)
	}

	for len(lines) < h {
		lines = append(lines, strings.Repeat(" ", w))
	}
	return strings.Join(lines[:h], "\n")
}

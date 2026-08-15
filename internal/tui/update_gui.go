package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/ludwig/loom/internal/canvas"
	"github.com/ludwig/loom/internal/graph"
	"github.com/ludwig/loom/internal/gui"
	"github.com/ludwig/loom/internal/registry"
)

// The GUI tab has two states, and conflating them was the root of most of what
// felt wrong: in ARRANGE a click picks an element up, in USE a click presses it.
// One surface cannot do both, because clicking a button would have to mean
// "select this" and "run the graph" at the same time.

// interactive reports whether a widget can be operated in USE.
//
// Sliders and choices were missing from the original list, so the two widgets
// most obviously meant to be dragged and cycled could not be touched at all.
func interactive(kind string) bool {
	switch kind {
	case "gui.input.text", "gui.input.number", "gui.input.toggle",
		"gui.input.slider", "gui.input.choice", "gui.button":
		return true
	}
	return false
}

// isControl reports whether a key is a command rather than a character, so a
// text field can own the letters without also swallowing ctrl+c or escape.
func isControl(msg tea.KeyMsg) bool {
	return msg.Type == tea.KeyEsc || strings.HasPrefix(msg.String(), "ctrl+")
}

func (m Model) guiKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := m.keys
	ws := m.ws()
	layout := ws.GUI

	// A field being typed into owns the keyboard, exactly as the inspector's
	// fields do. Without this the editor's own shortcuts fire mid-word: typing
	// "q" into a prompt quit, "s" saved, "?" opened help and "]" changed
	// workspace, all while the letter was apparently being typed.
	if typing := layout != nil && m.guiLive && m.guiFocus != ""; typing {
		if e := layout.Element(m.guiFocus); e != nil && isField(e.Kind) && !isControl(msg) {
			return m.guiUseKey(msg, layout)
		}
	}

	// A compiled panel answers only the keys that use it. The editor's keys are
	// not merely unhelpful there -- ctrl+u would drop the panel to a node canvas
	// with no way back, and ] would offer workspaces the panel does not have.
	if m.appMode {
		switch {
		case key.Matches(msg, k.Quit):
			return m, tea.Quit
		case key.Matches(msg, k.Help):
			m.mode = ModeHelp
			return m, nil
		}
		if layout == nil {
			return m, nil
		}
		return m.guiUseKey(msg, layout)
	}

	switch {
	case key.Matches(msg, k.ToggleGUI):
		m.toggleGUI()
		return m, nil

	case key.Matches(msg, k.NextWorkspace):
		m.switchWorkspace(m.doc.Active + 1)
		return m, nil

	case key.Matches(msg, k.Quit):
		if m.dirty {
			m.mode = ModeConfirmQuit
			return m, nil
		}
		return m, tea.Quit

	case key.Matches(msg, k.Save):
		return m, m.save()

	case key.Matches(msg, k.Export):
		return m, m.exportPanel()

	case key.Matches(msg, k.Help):
		m.mode = ModeHelp
		return m, nil

	case key.Matches(msg, k.ToggleGUILive):
		m.guiLive = !m.guiLive
		m.guiFocus, m.guiEdit = "", ""
		if m.guiLive {
			m.status = "using the panel — tab moves, enter presses"
		} else {
			m.status = "arranging — ⇧arrows move, ^arrows resize, d removes"
		}
		m.cache.dirty = true
		return m, nil

	case key.Matches(msg, k.Esc):
		switch {
		case m.guiEdit != "":
			m.guiEdit = ""
		case m.guiLive:
			m.guiLive = false
			m.guiFocus = ""
			m.status = "arranging"
		default:
			m.viewingGUI = false
		}
		m.cache.dirty = true
		return m, nil
	}

	if layout == nil {
		return m, nil
	}
	if m.guiLive {
		return m.guiUseKey(msg, layout)
	}
	return m.guiArrangeKey(msg, layout)
}

// --- arranging -----------------------------------------------------------

func (m Model) guiArrangeKey(msg tea.KeyMsg, layout *graph.GUILayout) (tea.Model, tea.Cmd) {
	k := m.keys
	rows := m.sidebarRows()

	switch {
	case key.Matches(msg, k.Up):
		m.moveSidebar(rows, -1)
	case key.Matches(msg, k.Down):
		m.moveSidebar(rows, 1)

	case key.Matches(msg, k.Inspect):
		if m.guiSel != "" {
			// Editing a decorative element's words is the only text a layout
			// carries of its own; a widget's caption belongs to its node.
			if e := layout.Element(m.guiSel); e != nil && !e.Bound() {
				return m, m.editElementText(e)
			}
		}
		// Not `rows[m.guiSidebar]` directly: the index can be sitting on a
		// heading before the first frame has snapped it, and pressing enter to
		// no effect is indistinguishable from a broken sidebar.
		if r, ok := placeableAt(rows, m.guiSidebar); ok {
			m.placeRow(r)
		}

	case key.Matches(msg, k.Delete):
		if m.guiSel != "" {
			m.beginEdit()
			layout.Remove(m.guiSel)
			m.guiSel = ""
			m.status = "removed from the layout — the node is untouched"
			m.touch()
		}

	case key.Matches(msg, k.NextNode), key.Matches(msg, k.PrevNode):
		m.cycleElement(layout, tabDelta(msg, k))

	case key.Matches(msg, k.MoveLeft):
		m.nudge(layout, -1, 0)
	case key.Matches(msg, k.MoveRight):
		m.nudge(layout, 1, 0)
	case key.Matches(msg, k.MoveUp):
		m.nudge(layout, 0, -1)
	case key.Matches(msg, k.MoveDown):
		m.nudge(layout, 0, 1)

	case key.Matches(msg, k.GUIWider):
		m.resize(layout, 2, 0)
	case key.Matches(msg, k.GUINarrower):
		m.resize(layout, -2, 0)
	case key.Matches(msg, k.GUITaller):
		m.resize(layout, 0, 1)
	case key.Matches(msg, k.GUIShorter):
		m.resize(layout, 0, -1)

	case key.Matches(msg, k.Undo):
		if m.hist.undoInto(m.ws()) {
			m.guiSel = ""
			m.afterHistoryStep("undo")
		}
	case key.Matches(msg, k.Run):
		return m, m.startRun()
	}

	m.cache.dirty = true
	return m, nil
}

func tabDelta(msg tea.KeyMsg, k keyMap) int {
	if key.Matches(msg, k.PrevNode) {
		return -1
	}
	return 1
}

// placeableAt returns the row at i, or the next one after it that can be
// placed, wrapping. It is what makes the sidebar cursor forgiving about landing
// on a heading.
func placeableAt(rows []sidebarRow, i int) (sidebarRow, bool) {
	if len(rows) == 0 || i < 0 {
		return sidebarRow{}, false
	}
	for n := 0; n < len(rows); n++ {
		r := rows[(i+n)%len(rows)]
		if r.placeable() {
			return r, true
		}
	}
	return sidebarRow{}, false
}

func (m *Model) moveSidebar(rows []sidebarRow, delta int) {
	if len(rows) == 0 {
		return
	}
	i := m.guiSidebar
	for n := 0; n < len(rows); n++ {
		i = (i + delta + len(rows)) % len(rows)
		if rows[i].placeable() {
			m.guiSidebar = i
			return
		}
	}
}

// placeRow puts a sidebar entry on the layout, below whatever is already there
// so a new element never lands hidden underneath an old one.
func (m *Model) placeRow(r sidebarRow) {
	if !r.placeable() {
		return
	}
	layout := m.ws().EnsureGUI()
	m.beginEdit()

	x, y := 2, 1
	for _, e := range layout.Elements {
		if e.Y+e.H+1 > y {
			y = e.Y + e.H + 1
		}
	}

	e := graph.GUIElement{X: x, Y: y}
	switch {
	case r.node != nil:
		e.Kind = r.node.Type
		e.Node = r.node.ID
		e.W, e.H = defaultSize(r.node.Type)
	default:
		e.Kind = r.deco
		e.Text = decoText(r.deco)
		e.W, e.H = defaultSize(r.deco)
	}

	placed := layout.Add(e)
	m.guiSel = placed.ID
	m.status = "placed — ⇧arrows move it, ^arrows resize"
	m.touch()
}

// defaultSize gives each kind a shape that fits what it draws, so a freshly
// placed widget is legible before anyone resizes it.
func defaultSize(kind string) (int, int) {
	switch kind {
	case gui.KindRule:
		return 40, 1
	case gui.KindLabel:
		return 30, 1
	case gui.KindHeading:
		return 30, 2
	case gui.KindBox:
		return 40, 8
	case "gui.button":
		return 20, 3
	case "gui.input.slider", "gui.display.gauge":
		return 40, 4
	case "gui.display.text":
		// Tall enough to wrap into, since what lands here is a paragraph far
		// more often than a word.
		return 48, 8
	default:
		return 34, 3
	}
}

func decoText(kind string) string {
	for _, d := range gui.Decorative {
		if d.Kind == kind {
			return d.Text
		}
	}
	return ""
}

func (m *Model) cycleElement(layout *graph.GUILayout, delta int) {
	if len(layout.Elements) == 0 {
		return
	}
	idx := -1
	for i, e := range layout.Elements {
		if e.ID == m.guiSel {
			idx = i
			break
		}
	}
	idx = (idx + delta + len(layout.Elements)) % len(layout.Elements)
	m.guiSel = layout.Elements[idx].ID
}

func (m *Model) nudge(layout *graph.GUILayout, dx, dy int) {
	e := layout.Element(m.guiSel)
	if e == nil {
		return
	}
	m.beginEdit()
	e.X += dx
	e.Y += dy
	if e.X < 0 {
		e.X = 0
	}
	if e.Y < 0 {
		e.Y = 0
	}
	m.touch()
}

func (m *Model) resize(layout *graph.GUILayout, dw, dh int) {
	e := layout.Element(m.guiSel)
	if e == nil {
		return
	}
	m.beginEdit()
	e.W += dw
	e.H += dh
	// A box smaller than its border has nothing to draw inside it.
	if e.W < 4 {
		e.W = 4
	}
	if e.H < 1 {
		e.H = 1
	}
	m.touch()
}

// --- using ---------------------------------------------------------------

func (m Model) guiUseKey(msg tea.KeyMsg, layout *graph.GUILayout) (tea.Model, tea.Cmd) {
	k := m.keys
	e := layout.Element(m.guiFocus)

	// A text field being typed into owns the keyboard, exactly as the
	// inspector's fields do.
	if e != nil && m.guiEdit != "" || (e != nil && isField(e.Kind) && m.guiFocus != "") {
		if handled, next, cmd := m.typeInto(e, msg); handled {
			return next, cmd
		}
	}

	switch {
	case key.Matches(msg, k.NextNode), key.Matches(msg, k.PrevNode):
		m.focusNext(layout, tabDelta(msg, k))
	case key.Matches(msg, k.Run):
		return m, m.startRun()
	}

	if e == nil {
		m.cache.dirty = true
		return m, nil
	}

	switch e.Kind {
	case "gui.button":
		if key.Matches(msg, k.Inspect) || msg.String() == " " {
			gui.Current().Set(string(e.Node)+":pressed", true)
			return m, m.startRunAt(e.Node)
		}

	case "gui.input.toggle":
		if key.Matches(msg, k.Inspect) || msg.String() == " " {
			cur := registry.V(gui.Current().Get(string(e.Node))).Bool()
			gui.Current().Set(string(e.Node), !cur)
		}

	case "gui.input.slider":
		if d := arrowDelta(msg, k); d != 0 {
			m.stepSlider(e, d)
		}

	case "gui.input.choice":
		if d := arrowDelta(msg, k); d != 0 {
			m.stepChoice(e, d)
		}
	}

	m.cache.dirty = true
	return m, nil
}

func isField(kind string) bool {
	return kind == "gui.input.text" || kind == "gui.input.number"
}

func arrowDelta(msg tea.KeyMsg, k keyMap) int {
	switch {
	case key.Matches(msg, k.Right):
		return 1
	case key.Matches(msg, k.Left):
		return -1
	}
	return 0
}

// typeInto edits a text or number field.
//
// The value is committed on enter and abandoned on escape, rather than written
// on every keystroke: the original wrote each character straight into the
// shared state, so a half-typed number was a real value the graph could read.
func (m Model) typeInto(e *graph.GUIElement, msg tea.KeyMsg) (bool, tea.Model, tea.Cmd) {
	if e == nil || !isField(e.Kind) {
		return false, m, nil
	}

	switch msg.Type {
	case tea.KeyEnter:
		m.commitField(e)
		m.cache.dirty = true
		return true, m, nil

	case tea.KeyRunes:
		if e.Kind == "gui.input.number" {
			// Only what can be part of a number, so the field cannot hold
			// something the graph will silently read as zero.
			for _, r := range msg.Runes {
				if !strings.ContainsRune("0123456789.-", r) {
					return true, m, nil
				}
			}
		}
		m.guiEdit += string(msg.Runes)
		m.cache.dirty = true
		return true, m, nil

	case tea.KeySpace:
		if e.Kind == "gui.input.text" {
			m.guiEdit += " "
			m.cache.dirty = true
		}
		return true, m, nil

	case tea.KeyBackspace, tea.KeyDelete:
		if r := []rune(m.guiEdit); len(r) > 0 {
			m.guiEdit = string(r[:len(r)-1])
		}
		m.cache.dirty = true
		return true, m, nil
	}
	return false, m, nil
}

// commitField writes the typed value, converting a number field to a number so
// the graph receives what its port promises.
func (m *Model) commitField(e *graph.GUIElement) {
	text := strings.TrimSpace(m.guiEdit)
	if e.Kind == "gui.input.number" {
		f, err := strconv.ParseFloat(text, 64)
		if err != nil {
			m.status = fmt.Sprintf("%q is not a number", text)
			return
		}
		gui.Current().Set(string(e.Node), f)
	} else {
		gui.Current().Set(string(e.Node), text)
	}
	m.guiEdit = ""
	m.status = "set"
}

func (m *Model) stepSlider(e *graph.GUIElement, dir int) {
	n := m.ws().Node(e.Node)
	if n == nil {
		return
	}
	opt := m.guiOpt(n, e)

	step := opt("step").Float()
	if step <= 0 {
		step = 1
	}
	lo, hi := opt("min").Float(), opt("max").Float()

	cur := gui.Current().Get(string(e.Node))
	v := registry.V(cur).Float()
	if cur == nil {
		v = opt("default").Float()
	}

	v += step * float64(dir)
	if v < lo {
		v = lo
	}
	if v > hi {
		v = hi
	}
	gui.Current().Set(string(e.Node), v)
}

func (m *Model) stepChoice(e *graph.GUIElement, dir int) {
	n := m.ws().Node(e.Node)
	if n == nil {
		return
	}
	opt := m.guiOpt(n, e)

	choices := guinodesChoices(opt("choices").String())
	if len(choices) == 0 {
		return
	}

	cur := registry.V(gui.Current().Get(string(e.Node))).String()
	idx := 0
	for i, c := range choices {
		if c == cur {
			idx = i
			break
		}
	}
	idx = (idx + dir + len(choices)) % len(choices)
	gui.Current().Set(string(e.Node), choices[idx])
}

// guiOpt reads a node option with its definition's default, which is the same
// resolution the renderer does.
func (m *Model) guiOpt(n *graph.Node, e *graph.GUIElement) func(string) registry.Value {
	return func(id string) registry.Value {
		if v, ok := n.Options[id]; ok && v != nil {
			return registry.V(v)
		}
		if def, ok := registry.Get(n.Type); ok {
			if o, ok := def.OptionDef(id); ok {
				return registry.V(o.Default)
			}
		}
		return registry.V(nil)
	}
}

func guinodesChoices(s string) []string {
	var out []string
	for _, c := range strings.Split(s, ",") {
		if c = strings.TrimSpace(c); c != "" {
			out = append(out, c)
		}
	}
	return out
}

// commitFocus writes an in-progress edit back before focus moves elsewhere.
//
// Dropping it was the whole failure of the first GUI anyone built: you type a
// prompt, tab to the button beside it, press it, and the graph runs with the
// field's previous value. The text you typed is still on screen throughout, so
// there is nothing to see -- the only symptom is the run failing for want of an
// input that is visibly right there. Enter is how you commit deliberately;
// moving on has to mean the same thing.
func (m *Model) commitFocus(layout *graph.GUILayout) {
	if m.guiEdit == "" {
		return
	}
	if cur := layout.Element(m.guiFocus); cur != nil && isField(cur.Kind) {
		m.commitField(cur)
	}
}

func (m *Model) focusNext(layout *graph.GUILayout, delta int) {
	var ids []string
	for _, e := range layout.Elements {
		if interactive(e.Kind) {
			ids = append(ids, e.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	idx := -1
	for i, id := range ids {
		if id == m.guiFocus {
			idx = i
			break
		}
	}
	m.commitFocus(layout)

	idx = (idx + delta + len(ids)) % len(ids)
	m.guiFocus = ids[idx]
	m.guiEdit = ""

	// Opening a field for typing starts from what it already holds.
	if e := layout.Element(m.guiFocus); e != nil && isField(e.Kind) {
		if v := gui.Current().Get(string(e.Node)); v != nil {
			m.guiEdit = registry.V(v).String()
		}
	}
}

// --- mouse ---------------------------------------------------------------

func (m Model) guiMouse(ev tea.MouseEvent) (tea.Model, tea.Cmd) {
	ws := m.ws()
	layout := ws.GUI
	if layout == nil {
		return m, nil
	}

	rect := m.guiLayoutRect()

	// The sidebar is a list, so the wheel scrolls it and a click picks a row.
	if side := m.guiSidebarRect(); side.Contains(ev.X, ev.Y) {
		rows := m.sidebarRows()
		switch {
		case ev.Button == tea.MouseButtonWheelDown:
			m.guiSideScroll++
		case ev.Button == tea.MouseButtonWheelUp:
			m.guiSideScroll--
		case ev.Action == tea.MouseActionPress && ev.Button == tea.MouseButtonLeft:
			i := ev.Y - side.Y - 1 + m.guiSideScroll
			if i >= 0 && i < len(rows) && rows[i].placeable() {
				m.guiSidebar = i
				m.placeRow(rows[i])
			}
		}
		if m.guiSideScroll < 0 {
			m.guiSideScroll = 0
		}
		m.cache.dirty = true
		return m, nil
	}

	if !rect.Contains(ev.X, ev.Y) {
		return m, nil
	}

	// Layout coordinates, which is where elements live. The original used the
	// node canvas's camera here, so a GUI drawn at any zoom but 1:1 could not
	// be clicked where it appeared.
	lx := ev.X - rect.X + m.guiScrollX
	ly := ev.Y - rect.Y + m.guiScrollY
	e := layout.At(lx, ly)

	if m.guiLive {
		if ev.Action != tea.MouseActionPress || ev.Button != tea.MouseButtonLeft || e == nil {
			return m, nil
		}
		if !interactive(e.Kind) {
			return m, nil
		}
		m.commitFocus(layout)
		m.guiFocus = e.ID
		m.guiEdit = ""

		switch e.Kind {
		case "gui.button":
			gui.Current().Set(string(e.Node)+":pressed", true)
			return m, m.startRunAt(e.Node)
		case "gui.input.toggle":
			cur := registry.V(gui.Current().Get(string(e.Node))).Bool()
			gui.Current().Set(string(e.Node), !cur)
		case "gui.input.slider":
			// Clicking along the track sets the value to where it was clicked,
			// which is what a slider is for.
			m.setSliderFromClick(e, lx, rect)
		case "gui.input.choice":
			m.stepChoice(e, 1)
		case "gui.input.text", "gui.input.number":
			if v := gui.Current().Get(string(e.Node)); v != nil {
				m.guiEdit = registry.V(v).String()
			}
		}
		m.cache.dirty = true
		return m, nil
	}

	// Arranging: press picks up, motion drags, release drops.
	switch ev.Action {
	case tea.MouseActionPress:
		if ev.Button != tea.MouseButtonLeft {
			return m, nil
		}
		if e == nil {
			m.guiSel = ""
			m.cache.dirty = true
			return m, nil
		}
		m.beginEdit()
		m.guiSel = e.ID
		m.guiDragging = true
		m.guiGrabX, m.guiGrabY = lx-e.X, ly-e.Y
		m.cache.dirty = true

	case tea.MouseActionMotion:
		if !m.guiDragging {
			return m, nil
		}
		if sel := layout.Element(m.guiSel); sel != nil {
			sel.X = maxInt(0, lx-m.guiGrabX)
			sel.Y = maxInt(0, ly-m.guiGrabY)
			m.dirty = true
			m.cache.dirty = true
		}

	case tea.MouseActionRelease:
		if m.guiDragging {
			m.guiDragging = false
			m.touch()
			m.finishEdit()
		}
	}
	return m, nil
}

func (m *Model) setSliderFromClick(e *graph.GUIElement, lx int, rect canvas.Rect) {
	n := m.ws().Node(e.Node)
	if n == nil {
		return
	}
	opt := m.guiOpt(n, e)
	lo, hi := opt("min").Float(), opt("max").Float()
	if hi <= lo {
		return
	}

	// The track is inset two cells either side, matching the renderer.
	trackX := e.X + 2
	trackW := e.W - 4
	if trackW <= 0 {
		return
	}
	pos := float64(lx-trackX) / float64(trackW)
	if pos < 0 {
		pos = 0
	}
	if pos > 1 {
		pos = 1
	}
	gui.Current().Set(string(e.Node), lo+(hi-lo)*pos)
}

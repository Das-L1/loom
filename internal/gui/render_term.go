package gui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/Das-L1/loom/internal/canvas"
	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/registry"
	"github.com/Das-L1/loom/internal/theme"
)

// Decorative element kinds. These exist only on the layout and mirror no node,
// so they carry their own text and need nothing from the graph.
const (
	KindLabel   = "deco.label"
	KindHeading = "deco.heading"
	KindBox     = "deco.box"
	KindRule    = "deco.rule"
)

// Decorative lists the kinds the sidebar offers, with the caption each starts
// life with.
var Decorative = []struct{ Kind, Name, Text string }{
	{KindHeading, "Heading", "Heading"},
	{KindLabel, "Label", "Some text"},
	{KindBox, "Group Box", "Group"},
	{KindRule, "Divider", ""},
}

// Opts is what the renderer needs besides the layout itself.
//
// The node lookup matters: a widget's label, range and unit are options on the
// node, not copies on the element. Passing a lookup keeps one source of truth,
// so changing a slider's maximum in the inspector changes the slider.
type Opts struct {
	Node func(graph.NodeID) *graph.Node
	Def  func(string) (*registry.NodeDef, bool)

	Selected string // element being arranged
	Focused  string // widget being used
	Editing  string // in-progress text, when Focused is a text field
	Live     bool   // using the GUI rather than arranging it

	// Scroll offset, in layout cells. The GUI pans but does not zoom: a panel
	// at 1:4 is unreadable, and sizes and positions must stay in one space.
	OffsetX, OffsetY int

	// Busy reports that a node has not yet produced its value in the run
	// currently in flight, and Tick advances the animation that says so.
	//
	// This has to come from the runtime rather than from the graph. A graph
	// cannot animate while it waits, because the engine runs one node at a
	// time: a node that spins waiting for its neighbour would simply stop the
	// neighbour from ever starting. Only the thing holding the frame loop can
	// show that something is in progress.
	Busy func(graph.NodeID) bool
	Tick int
}

// waiting reports whether an element is showing a value that has not arrived.
func (o Opts) waiting(e graph.GUIElement) bool {
	return o.Busy != nil && e.Bound() && o.Busy(e.Node)
}

// spinnerFrames is a braille spinner: one cell wide in every terminal that can
// draw it, and legible at small sizes where a slash-pipe spinner reads as noise.
var spinnerFrames = []rune{'⠋', '⠙', '⠹', '⠸', '⠼', '⠴', '⠦', '⠧', '⠇', '⠏'}

// spinner returns the current frame. The editor ticks at 33ms, which is far
// faster than anything should visibly spin, so the counter is divided down.
func spinner(tick int) string {
	if tick < 0 {
		tick = -tick
	}
	return string(spinnerFrames[(tick/3)%len(spinnerFrames)])
}

// dots cycles through "", ".", "..", "..." so a caption reads as waiting for
// something rather than stuck on it.
func dots(tick int) string {
	if tick < 0 {
		tick = -tick
	}
	return strings.Repeat(".", (tick/12)%4)
}

// busyLine is what a display shows instead of a value it is still waiting for.
func (o Opts) busyLine(e graph.GUIElement) string {
	word := o.Option(e, "busy").String()
	if strings.TrimSpace(word) == "" {
		word = "working"
	}
	return spinner(o.Tick) + " " + word + dots(o.Tick)
}

// Option reads a widget's setting from the node behind an element, falling back
// to the definition's default.
func (o Opts) Option(e graph.GUIElement, id string) registry.Value {
	if o.Node == nil || !e.Bound() {
		return registry.V(nil)
	}
	n := o.Node(e.Node)
	if n == nil {
		return registry.V(nil)
	}
	if v, ok := n.Options[id]; ok && v != nil {
		return registry.V(v)
	}
	if o.Def != nil {
		if def, ok := o.Def(n.Type); ok {
			if od, ok := def.OptionDef(id); ok {
				return registry.V(od.Default)
			}
		}
	}
	return registry.V(nil)
}

// Missing reports whether a bound element's node has been deleted, so the
// renderer can show it as broken rather than silently blank.
func (o Opts) Missing(e graph.GUIElement) bool {
	return e.Bound() && (o.Node == nil || o.Node(e.Node) == nil)
}

// RenderTerminal draws a layout into a cell buffer.
//
// This is one of two projections of the same layout; the other emits a page.
// Neither is the real GUI, so nothing here may reach back into the editor.
func RenderTerminal(buf *canvas.Buffer, layout *graph.GUILayout, st *State, o Opts) {
	if layout == nil {
		return
	}
	for _, e := range layout.Elements {
		r := canvas.Rect{
			X: e.X - o.OffsetX,
			Y: e.Y - o.OffsetY,
			W: maxI(e.W, 1),
			H: maxI(e.H, 1),
		}
		if !r.Intersects(canvas.Rect{X: 0, Y: 0, W: buf.W, H: buf.H}) {
			continue
		}
		drawElement(buf, e, r, st, o)
	}
}

func drawElement(buf *canvas.Buffer, e graph.GUIElement, r canvas.Rect, st *State, o Opts) {
	sel := e.ID == o.Selected
	focus := o.Live && e.ID == o.Focused

	if o.Missing(e) {
		st := buf.Intern("gui.broken", theme.Failed)
		buf.Box(r, canvas.BorderRound, st)
		buf.TextTrunc(r.X+1, r.Y+r.H/2, "node deleted", st, r.W-2)
		return
	}

	switch e.Kind {
	case KindLabel:
		buf.TextTrunc(r.X, r.Y, e.Text, buf.Intern("gui.label", theme.Title), r.W)
	case KindHeading:
		s := buf.Intern("gui.heading", theme.PanelHead)
		buf.TextTrunc(r.X, r.Y, e.Text, s, r.W)
		fillRow(buf, r.X, r.Y+1, r.W, '─', buf.Intern("gui.rule", theme.Border))
	case KindRule:
		fillRow(buf, r.X, r.Y, r.W, '─', buf.Intern("gui.rule", theme.Border))
	case KindBox:
		s := buf.Intern("gui.group", theme.Border)
		buf.Box(r, canvas.BorderRound, s)
		if e.Text != "" {
			buf.TextTrunc(r.X+2, r.Y, " "+e.Text+" ", buf.Intern("gui.grouptitle", theme.Dim), r.W-4)
		}
	default:
		drawWidget(buf, e, r, st, o, focus)
	}

	// The arrange marker goes on last so it is never painted over, and is drawn
	// as a corner rather than a full border so it cannot be mistaken for part
	// of the widget.
	if sel && !o.Live {
		s := buf.Intern("gui.selected", theme.Selected)
		buf.Set(r.X, r.Y, '┌', s)
		buf.Set(r.X+r.W-1, r.Y, '┐', s)
		buf.Set(r.X, r.Y+r.H-1, '└', s)
		buf.Set(r.X+r.W-1, r.Y+r.H-1, '┘', s)
	}
}

func drawWidget(buf *canvas.Buffer, e graph.GUIElement, r canvas.Rect, st *State, o Opts, focus bool) {
	kind := e.Kind
	label := o.Option(e, "label").String()
	value := st.Get(string(e.Node))

	border := theme.Border
	if focus {
		border = theme.Selected
	}
	bs := buf.Intern("gui.border", border)

	switch kind {
	case "gui.button":
		style := theme.Accented
		switch o.Option(e, "style").String() {
		case "good":
			style = theme.Succeeded
		case "warn":
			style = theme.Running
		case "bad":
			style = theme.Failed
		}
		if focus {
			style = style.Bold(true)
		}
		s := buf.Intern("gui.button."+o.Option(e, "style").String()+boolKey(focus), style)
		buf.Box(r, borderFor(focus), s)

		text := label
		if text == "" {
			text = "Run"
		}
		if focus {
			text = "▸ " + text
		}
		centre(buf, r, text, s)
		return

	case "gui.input.toggle":
		on := registry.V(value).Bool()
		mark, style := "○ off", theme.Dim
		if on {
			mark, style = "● on", theme.Succeeded
		}
		buf.Box(r, borderFor(focus), bs)
		buf.TextTrunc(r.X+2, r.Y+1, label, buf.Intern("gui.lbl", theme.Title), r.W-4)
		right(buf, r, mark, buf.Intern("gui.toggle"+boolKey(on), style))
		return

	case "gui.input.slider":
		lo := o.Option(e, "min").Float()
		hi := o.Option(e, "max").Float()
		val := registry.V(value).Float()
		if value == nil {
			val = o.Option(e, "default").Float()
		}
		pct := 0.0
		if hi > lo {
			pct = (val - lo) / (hi - lo)
		}

		buf.Box(r, borderFor(focus), bs)
		buf.TextTrunc(r.X+2, r.Y+1, label, buf.Intern("gui.lbl", theme.Title), r.W-4)

		reading := trimNum(val) + o.Option(e, "unit").String()
		right(buf, r, reading, buf.Intern("gui.val", theme.Title))

		// The track goes on its own row when the box is tall enough, so the
		// label and the value are not fighting it for space.
		row := r.Y + 2
		if r.H < 4 {
			row = r.Y + 1
		}
		drawBar(buf, r.X+2, row, r.W-4, pct, "gui.slider", theme.Accented)
		if focus {
			hint := buf.Intern("gui.hint", theme.Ghost)
			buf.TextTrunc(r.X+2, r.Y+r.H-1, " ←/→ ", hint, r.W-4)
		}
		return

	case "gui.input.choice":
		text := registry.V(value).String()
		if text == "" {
			text = o.Option(e, "default").String()
		}
		if text == "" {
			if cs := splitChoices(o.Option(e, "choices").String()); len(cs) > 0 {
				text = cs[0]
			}
		}
		buf.Box(r, borderFor(focus), bs)
		buf.TextTrunc(r.X+2, r.Y+1, label, buf.Intern("gui.lbl", theme.Title), r.W-4)
		right(buf, r, "◂ "+text+" ▸", buf.Intern("gui.val", theme.Title))
		return

	case "gui.input.text", "gui.input.number":
		text := registry.V(value).String()
		if value == nil {
			text = o.Option(e, "default").String()
		}
		if focus && o.Editing != "" {
			text = o.Editing
		}

		style := theme.Title
		if strings.TrimSpace(text) == "" {
			text = o.Option(e, "placeholder").String()
			style = theme.Ghost
		}
		if focus {
			text += "▌"
		}

		buf.Box(r, borderFor(focus), bs)
		buf.TextTrunc(r.X+2, r.Y+1, label, buf.Intern("gui.lbl", theme.Title), r.W-4)
		if unit := o.Option(e, "unit").String(); unit != "" && kind == "gui.input.number" {
			text += " " + unit
		}
		right(buf, r, text, buf.Intern("gui.field"+boolKey(style.String() == theme.Ghost.String()), style))
		return

	case "gui.display.gauge":
		if o.waiting(e) {
			buf.Box(r, canvas.BorderRound, bs)
			buf.TextTrunc(r.X+2, r.Y+1, captionOf(e, label), buf.Intern("gui.lbl", theme.Title), r.W-4)
			right(buf, r, o.busyLine(e), buf.Intern("gui.busy", theme.Ghost))
			return
		}
		m, _ := value.(map[string]any)
		pct := registry.V(m["percent"]).Float() / 100
		style := levelStyle(registry.V(m["level"]).String())

		buf.Box(r, canvas.BorderRound, bs)
		caption := label
		if caption == "" {
			caption = e.Text
		}
		buf.TextTrunc(r.X+2, r.Y+1, caption, buf.Intern("gui.lbl", theme.Title), r.W-4)

		reading := trimNum(registry.V(m["value"]).Float()) + registry.V(m["unit"]).String()
		if value == nil {
			reading = "—"
		}
		right(buf, r, reading, buf.Intern("gui.gaugeval", style))

		row := r.Y + 2
		if r.H < 4 {
			row = r.Y + 1
		}
		drawBar(buf, r.X+2, row, r.W-4, pct, "gui.gauge."+registry.V(m["level"]).String(), style)
		return

	case "gui.display.status":
		if o.waiting(e) {
			buf.Box(r, canvas.BorderRound, bs)
			buf.TextTrunc(r.X+2, r.Y+1, captionOf(e, label), buf.Intern("gui.lbl", theme.Title), r.W-4)
			right(buf, r, o.busyLine(e), buf.Intern("gui.busy", theme.Ghost))
			return
		}
		m, _ := value.(map[string]any)
		text := registry.V(m["text"]).String()
		style := levelStyle(registry.V(m["level"]).String())
		if value == nil {
			text, style = "—", theme.Ghost
		}

		buf.Box(r, canvas.BorderRound, bs)
		caption := label
		if caption == "" {
			caption = e.Text
		}
		buf.TextTrunc(r.X+2, r.Y+1, caption, buf.Intern("gui.lbl", theme.Title), r.W-4)
		right(buf, r, "● "+text, buf.Intern("gui.lamp"+registry.V(m["level"]).String(), style))
		return

	default: // gui.display.text, gui.display.number and anything new
		text := registry.V(value).String()
		if value == nil {
			text = "—"
		}
		buf.Box(r, canvas.BorderRound, bs)
		caption := label
		if caption == "" {
			caption = e.Text
		}

		// A text display is where a graph's output lands, and that output is
		// usually a paragraph -- an LLM answer, a command's stdout -- not a
		// word. On one right-aligned line all but the last few characters were
		// simply unreachable. Given the room, wrap it. Numbers keep the single
		// line, where right-aligned is what you want.
		if kind == "gui.display.text" {
			top, rows := r.Y+1, r.H-2
			if caption != "" {
				buf.TextTrunc(r.X+2, top, caption, buf.Intern("gui.lbl", theme.Title), r.W-4)
				top++
				rows--
			}
			if o.waiting(e) {
				// The previous run's answer must not sit there looking like
				// this run's, so the box says what it is doing instead.
				buf.TextTrunc(r.X+2, top, o.busyLine(e), buf.Intern("gui.busy", theme.Ghost), r.W-4)
				return
			}
			if rows >= 2 {
				st := buf.Intern("gui.val", theme.Title)
				lines := wrapText(text, r.W-4, rows+1)
				if len(lines) > rows {
					// Say that it was cut rather than ending mid-sentence as
					// though that were the whole answer.
					lines = lines[:rows]
					lines[rows-1] = ellipsise(lines[rows-1], r.W-4)
				}
				for i, l := range lines {
					buf.TextTrunc(r.X+2, top+i, l, st, r.W-4)
				}
				return
			}
		}

		if o.waiting(e) {
			text = o.busyLine(e)
		}
		if caption != "" {
			buf.TextTrunc(r.X+2, r.Y+1, caption, buf.Intern("gui.lbl", theme.Title), r.W-4)
			right(buf, r, text, buf.Intern("gui.val", theme.Title))
			return
		}
		centre(buf, r, text, buf.Intern("gui.val", theme.Title))
	}
}

// wrapText breaks a value across the lines a display has room for.
//
// canvas.WrapNote is close, but it measures in bytes and never splits a word:
// fine for prose someone typed into a note, wrong for whatever a graph
// produces. An LLM answer is full of multi-byte punctuation, which byte-counting
// wraps too early, and a URL or a hash is one "word" wider than the box, which
// no amount of word wrapping will fit.
func wrapText(text string, w, h int) []string {
	if w <= 0 || h <= 0 {
		return nil
	}

	var out []string
	full := false
	push := func(s string) {
		if full {
			return
		}
		out = append(out, s)
		full = len(out) >= h
	}

	for _, para := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			push("") // a blank line is a paragraph break, and worth keeping
			continue
		}

		line := ""
		for _, word := range words {
			for lipgloss.Width(word) > w {
				if line != "" {
					push(line)
					line = ""
				}
				head, rest := cutToWidth(word, w)
				push(head)
				word = rest
				if full {
					return out
				}
			}
			switch {
			case line == "":
				line = word
			case lipgloss.Width(line)+1+lipgloss.Width(word) <= w:
				line += " " + word
			default:
				push(line)
				line = word
			}
			if full {
				return out
			}
		}
		if line != "" {
			push(line)
		}
		if full {
			return out
		}
	}
	return out
}

// cutToWidth splits a string at a display width, taking at least one rune so a
// word wider than the box cannot loop forever.
func cutToWidth(s string, w int) (head, rest string) {
	width := 0
	for i, r := range s {
		rw := lipgloss.Width(string(r))
		if width+rw > w && i > 0 {
			return s[:i], s[i:]
		}
		width += rw
	}
	return s, ""
}

// ellipsise marks a line as continuing beyond what is shown.
func ellipsise(line string, w int) string {
	if w <= 1 {
		return line
	}
	if lipgloss.Width(line)+1 <= w {
		return line + "…"
	}
	head, _ := cutToWidth(line, w-1)
	return head + "…"
}

// captionOf is a display's heading: the node's label when it has one, and
// whatever was typed on the element when it does not.
func captionOf(e graph.GUIElement, label string) string {
	if label != "" {
		return label
	}
	return e.Text
}

// drawBar renders a proportion as a run of block characters.
func drawBar(buf *canvas.Buffer, x, y, w int, pct float64, key string, style lipgloss.Style) {
	if w <= 0 {
		return
	}
	if pct < 0 {
		pct = 0
	}
	if pct > 1 {
		pct = 1
	}
	filled := int(float64(w)*pct + 0.5)

	on := buf.Intern(key+".on", style)
	off := buf.Intern(key+".off", theme.Ghost)
	for i := 0; i < w; i++ {
		ch, s := '░', off
		if i < filled {
			ch, s = '█', on
		}
		buf.Set(x+i, y, ch, s)
	}
}

func borderFor(focus bool) canvas.BorderSet {
	if focus {
		return canvas.BorderThick
	}
	return canvas.BorderRound
}

func levelStyle(level string) lipgloss.Style {
	switch level {
	case "bad":
		return theme.Failed
	case "warn":
		return theme.Running
	case "good":
		return theme.Succeeded
	}
	return theme.Dim
}

// right places text against the inside of a box's right edge.
func right(buf *canvas.Buffer, r canvas.Rect, text string, s canvas.StyleID) {
	w := lipgloss.Width(text)
	if w > r.W-4 {
		w = r.W - 4
	}
	if w <= 0 {
		return
	}
	buf.TextTrunc(r.X+r.W-2-w, r.Y+1, text, s, w)
}

func centre(buf *canvas.Buffer, r canvas.Rect, text string, s canvas.StyleID) {
	w := lipgloss.Width(text)
	if w > r.W-2 {
		w = r.W - 2
	}
	if w <= 0 {
		return
	}
	buf.TextTrunc(r.X+(r.W-w)/2, r.Y+r.H/2, text, s, w)
}

func fillRow(buf *canvas.Buffer, x, y, w int, ch rune, s canvas.StyleID) {
	for i := 0; i < w; i++ {
		buf.Set(x+i, y, ch, s)
	}
}

// trimNum formats a number without a trailing .0, which is noise on a dial.
func trimNum(f float64) string {
	if f == float64(int64(f)) {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'f', 1, 64)
}

func splitChoices(s string) []string {
	var out []string
	for _, c := range strings.Split(s, ",") {
		if c = strings.TrimSpace(c); c != "" {
			out = append(out, c)
		}
	}
	return out
}

func boolKey(b bool) string { return fmt.Sprint(b) }

func maxI(a, b int) int {
	if a > b {
		return a
	}
	return b
}

package canvas

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/ludwig/loom/internal/graph"
	"github.com/ludwig/loom/internal/registry"
	"github.com/ludwig/loom/internal/theme"
)

// Status is a node's state within the current run.
type Status uint8

const (
	StatusIdle Status = iota
	StatusRunning
	StatusOK
	StatusFail
	StatusSkipped
)

func (s Status) glyph() rune {
	switch s {
	case StatusRunning:
		return '◐'
	case StatusOK:
		return '✓'
	case StatusFail:
		return '✗'
	case StatusSkipped:
		return '·'
	}
	return ' '
}

// DragWire describes a wire the user is currently pulling out of a port.
type DragWire struct {
	Node    graph.NodeID
	Port    string
	IsInput bool
	Cursor  Point // screen cell, follows the mouse
	Type    registry.PortType
}

// Scene is everything the renderer needs for one frame. Passing it as a value
// keeps the renderer a pure function of state, which is what makes the
// golden-frame tests possible.
type Scene struct {
	WS    *graph.Workspace
	Cam   Camera
	View  Rect
	Index *Index

	DefOf    func(string) (*registry.NodeDef, bool)
	Status   func(graph.NodeID) Status
	Runnable func(*registry.NodeDef) bool

	Selected map[graph.NodeID]bool
	Cursor   graph.NodeID

	// SelectedNote highlights an annotation the user has picked.
	SelectedNote string
	Drag         *DragWire

	// SelWire, when set, is drawn highlighted. It is compared by value
	// against the workspace's wires, so a selection left over from a wire
	// that no longer exists simply stops matching and draws as nothing.
	SelWire *graph.Wire

	// SelRect, when set, is a rubber-band rectangle in screen coordinates,
	// drawn dashed while the user is shift-dragging a group selection.
	SelRect *Rect

	Frame    int
	ShowGrid bool
}

type styles struct {
	border, borderSel, borderRun, borderFail       StyleID
	title, titleDim, meta, grid, unavailable, note StyleID
	status                                         [5]StyleID
	port                                           map[registry.PortType]StyleID
	accent                                         map[string]StyleID
}

func internStyles(b *Buffer) *styles {
	s := &styles{port: map[registry.PortType]StyleID{}}
	s.border = b.Intern("border", theme.Border)
	s.borderSel = b.Intern("borderSel", theme.Selected)
	s.borderRun = b.Intern("borderRun", theme.Running)
	s.borderFail = b.Intern("borderFail", theme.Failed)
	s.title = b.Intern("title", theme.Title)
	s.titleDim = b.Intern("titleDim", theme.Dim)
	s.meta = b.Intern("meta", theme.Dim)
	s.grid = b.Intern("grid", theme.Ghost)
	s.unavailable = b.Intern("unavail", theme.Unavailble)
	s.note = b.Intern("note", theme.Ghost)

	// Node accents are named, not raw colours, so a graph looks the same
	// wherever it is opened and degrades with the rest of the palette.
	s.accent = map[string]StyleID{
		"accent": b.Intern("accent:accent", lipgloss.NewStyle().Foreground(theme.Accent)),
		"good":   b.Intern("accent:good", lipgloss.NewStyle().Foreground(theme.Good)),
		"warn":   b.Intern("accent:warn", lipgloss.NewStyle().Foreground(theme.Warn)),
		"bad":    b.Intern("accent:bad", lipgloss.NewStyle().Foreground(theme.Bad)),
		"muted":  b.Intern("accent:muted", lipgloss.NewStyle().Foreground(theme.Muted)),
	}
	s.status = [5]StyleID{
		StatusIdle:    b.Intern("stIdle", theme.Dim),
		StatusRunning: b.Intern("stRun", theme.Running),
		StatusOK:      b.Intern("stOK", theme.Succeeded),
		StatusFail:    b.Intern("stFail", theme.Failed),
		StatusSkipped: b.Intern("stSkip", theme.Ghost),
	}
	for _, t := range []registry.PortType{
		registry.TypeAction, registry.TypeText, registry.TypeNumber,
		registry.TypeBool, registry.TypeList, registry.TypeObject, registry.TypeAny,
	} {
		s.port[t] = b.Intern("port:"+string(t), lipgloss.NewStyle().Foreground(theme.PortColor(t)))
	}
	return s
}

func (s *styles) portStyle(t registry.PortType) StyleID {
	if id, ok := s.port[t]; ok {
		return id
	}
	return s.port[registry.TypeAny]
}

// Render draws a whole frame into the buffer.
//
// Order is deliberate and is the classic painter's algorithm: grid, then wires,
// then nodes on top of them, then the in-flight drag above everything. Wires
// passing behind a node is the behaviour every graphical node editor has, and
// getting it by draw order alone means no clipping logic anywhere.
func Render(b *Buffer, sc Scene) {
	st := internStyles(b)
	view := sc.View

	if sc.ShowGrid {
		drawGrid(b, sc, st)
	}

	world := sc.Cam.VisibleWorld(view)
	nodes := sc.Index.Visible(world)

	// Notes sit under everything else: they annotate the graph rather than
	// take part in it, and a note drawn over a wire would look like a node
	// that swallowed it.
	drawNotes(b, sc, st)

	drawWires(b, sc, st)

	for _, n := range nodes {
		def, ok := sc.DefOf(n.Type)
		if !ok {
			continue
		}
		drawNode(b, sc, st, n, def)
	}

	if sc.SelRect != nil {
		b.Box(*sc.SelRect, BorderDashed, st.borderSel)
	}

	if sc.Drag != nil {
		drawDrag(b, sc, st)
	}
}

func drawGrid(b *Buffer, sc Scene, st *styles) {
	d := sc.Cam.Div()
	const spacing = 8 // world units between grid dots
	for sy := sc.View.Y; sy < sc.View.Bottom(); sy++ {
		for sx := sc.View.X; sx < sc.View.Right(); sx++ {
			wx, wy := sc.Cam.ScreenToWorld(sx, sy, sc.View)
			if mod(wx, spacing) < d && mod(wy, spacing) < d {
				b.Set(sx, sy, '·', st.grid)
			}
		}
	}
}

// drawNotes renders the annotation layer.
//
// Notes have lived in the file format since the beginning and were never drawn,
// which made every graph's explanation live outside it. They are deliberately
// quiet: a dim dashed box, so they read as margin notes rather than as nodes.
func drawNotes(b *Buffer, sc Scene, st *styles) {
	for _, note := range sc.WS.Notes {
		wr := NoteRect(note)
		sx, sy := sc.Cam.WorldToScreen(wr.X, wr.Y, sc.View)
		d := sc.Cam.Div()
		box := Rect{X: sx, Y: sy, W: ceilDiv(wr.W, d), H: ceilDiv(wr.H, d)}
		if !box.Intersects(sc.View) || box.W < 3 || box.H < 2 {
			continue
		}

		style := st.note
		if sc.SelectedNote == note.ID {
			style = st.borderSel
		}
		b.Box(box, BorderDashed, style)

		// Titles are worth showing even when the body will not fit.
		if sc.Cam.Zoom > LODTitles {
			continue
		}
		for i, line := range WrapNote(note.Text, box.W-2, box.H-2) {
			b.Text(box.X+1, box.Y+1+i, line, st.note, box.W-2)
		}
	}
}

// WrapNote breaks note text to the available box, on spaces where it can.
// Exported so the editor can size a note to the text it will actually show.
func WrapNote(text string, w, h int) []string {
	if w <= 0 || h <= 0 {
		return nil
	}
	var out []string
	for _, para := range strings.Split(text, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			switch {
			case line == "":
				line = word
			case len(line)+1+len(word) <= w:
				line += " " + word
			default:
				out = append(out, line)
				line = word
			}
			if len(out) >= h {
				return out[:h]
			}
		}
		if line != "" {
			out = append(out, line)
		}
		if len(out) >= h {
			return out[:h]
		}
	}
	return out
}

func drawWires(b *Buffer, sc Scene, st *styles) {
	layer := NewWireLayer(b.W, b.H)

	for _, wire := range sc.WS.Wires {
		fromNode := sc.WS.Node(wire.From.Node)
		toNode := sc.WS.Node(wire.To.Node)
		if fromNode == nil || toNode == nil {
			continue
		}
		fromDef, ok1 := sc.DefOf(fromNode.Type)
		toDef, ok2 := sc.DefOf(toNode.Type)
		if !ok1 || !ok2 {
			continue
		}

		srcW, ok1 := OutputAnchor(fromNode, fromDef, wire.From.Port)
		dstW, ok2 := InputAnchor(toNode, toDef, wire.To.Port)
		if !ok1 || !ok2 {
			continue
		}

		typ := registry.TypeAny
		if p, ok := fromNode.Output(fromDef, wire.From.Port); ok {
			typ = theme.PrimaryType(p.Types)
		}

		sx, sy := sc.Cam.WorldToScreen(srcW.X, srcW.Y, sc.View)
		dx, dy := sc.Cam.WorldToScreen(dstW.X, dstW.Y, sc.View)

		// A wire whose endpoints are both far off the same side of the viewport
		// can be skipped outright; the rest are clipped by the buffer.
		if (sx < sc.View.X-8 && dx < sc.View.X-8) || (sx > sc.View.Right()+8 && dx > sc.View.Right()+8) {
			continue
		}

		style := st.portStyle(typ)
		if sc.SelWire != nil && *sc.SelWire == wire {
			style = st.borderSel
		}

		animated := false
		if sc.Status != nil {
			animated = sc.Status(wire.From.Node) == StatusRunning || sc.Status(wire.To.Node) == StatusRunning
		}
		layer.Route(Point{sx, sy}, Point{dx, dy}, style, animated)
	}

	layer.Blit(b, sc.Frame)
}

func drawNode(b *Buffer, sc Scene, st *styles, n *graph.Node, def *registry.NodeDef) {
	wr := NodeRect(n, def)
	sx, sy := sc.Cam.WorldToScreen(wr.X, wr.Y, sc.View)
	d := sc.Cam.Div()
	sw, sh := ceilDiv(wr.W, d), ceilDiv(wr.H, d)
	box := Rect{X: sx, Y: sy, W: sw, H: sh}

	if !box.Intersects(sc.View) {
		return
	}

	status := StatusIdle
	if sc.Status != nil {
		status = sc.Status(n.ID)
	}
	selected := sc.Selected[n.ID]
	runnable := sc.Runnable == nil || sc.Runnable(def)

	// Map zoom: a node is too small for a box, so it becomes a single marker.
	// Showing something is what keeps the minimap-like view useful for
	// navigation rather than an empty field.
	if sc.Cam.Zoom > LODTitles || sw < 3 || sh < 2 {
		glyph := '▪'
		if selected {
			glyph = '▣'
		}
		style := st.border
		if selected {
			style = st.borderSel
		} else if status != StatusIdle {
			style = st.status[status]
		}
		b.Set(sx, sy, glyph, style)
		return
	}

	borderStyle := st.border
	if c, ok := st.accent[n.Color]; ok && n.Color != "" {
		borderStyle = c
	}
	borderSet := BorderRound
	switch {
	case status == StatusRunning:
		borderStyle, borderSet = st.borderRun, BorderDouble
	case status == StatusFail:
		borderStyle = st.borderFail
	case selected:
		borderStyle, borderSet = st.borderSel, BorderThick
	case !runnable:
		borderStyle = st.unavailable
	}

	b.Fill(Rect{X: box.X + 1, Y: box.Y + 1, W: box.W - 2, H: box.H - 2}, ' ', 0)
	b.Box(box, borderSet, borderStyle)

	// Title, inset so the border corners stay intact.
	title := n.Title
	if title == "" {
		title = def.Name
	}
	titleStyle := st.title
	if !runnable {
		titleStyle = st.unavailable
	}
	if n.ID == sc.Cursor {
		title = "▸" + title
	}
	b.TextTrunc(box.X+1, box.Y, title, titleStyle, box.W-3)

	if g := status.glyph(); g != ' ' {
		b.Set(box.Right()-2, box.Y, g, st.status[status])
	}

	drawPorts(b, sc, st, n, def, box, d)
}

func drawPorts(b *Buffer, sc Scene, st *styles, n *graph.Node, def *registry.NodeDef, box Rect, d int) {
	detailed := sc.Cam.Zoom == 0

	marker := func(connected bool) rune {
		if connected {
			return '◉'
		}
		return '○'
	}

	// Where each row's input label ends, so an output label can be placed
	// against the real obstacle rather than an assumed midpoint. Judging by
	// half the box width hid labels that fit perfectly well and kept others
	// that barely did, which read as the renderer dropping port names at random.
	inputEnd := map[int]int{}

	for i, p := range n.Inputs(def) {
		wy := n.Y + PortRowTop + i
		_, py := sc.Cam.WorldToScreen(n.X, wy, sc.View)
		if py <= box.Y || py >= box.Bottom()-1 {
			continue // collapsed into the border at this zoom
		}
		_, connected := sc.WS.SourceOf(graph.Endpoint{Node: n.ID, Port: p.ID})
		style := st.portStyle(theme.PrimaryType(p.Types))
		b.Set(box.X, py, marker(connected), style)

		if detailed {
			label := p.Name
			if p.Required && !connected {
				if _, has := n.Consts[p.ID]; !has {
					label += "*" // a required input with nothing feeding it
				}
			}
			used := b.Text(box.X+2, py, label, st.meta, box.W-4)
			inputEnd[py] = box.X + 2 + used
		}
	}

	for i, p := range n.Outputs(def) {
		wy := n.Y + PortRowTop + i
		_, py := sc.Cam.WorldToScreen(n.X, wy, sc.View)
		if py <= box.Y || py >= box.Bottom()-1 {
			continue
		}
		connected := len(sc.WS.TargetsOf(graph.Endpoint{Node: n.ID, Port: p.ID})) > 0
		style := st.portStyle(theme.PrimaryType(p.Types))
		b.Set(box.Right()-1, py, marker(connected), style)

		if detailed {
			// One space of clearance from the input label, and from the border
			// when the row has no input.
			limit := box.X + 1
			if end, ok := inputEnd[py]; ok {
				limit = end + 1
			}
			w := lipglossWidth(p.Name)
			if x := box.Right() - 2 - w; x >= limit {
				b.Text(x, py, p.Name, st.meta, w)
			}
		}
	}
	_ = d
}

func drawDrag(b *Buffer, sc Scene, st *styles) {
	dw := sc.Drag
	n := sc.WS.Node(dw.Node)
	if n == nil {
		return
	}
	def, ok := sc.DefOf(n.Type)
	if !ok {
		return
	}

	var anchor Point
	if dw.IsInput {
		anchor, ok = InputAnchor(n, def, dw.Port)
	} else {
		anchor, ok = OutputAnchor(n, def, dw.Port)
	}
	if !ok {
		return
	}

	ax, ay := sc.Cam.WorldToScreen(anchor.X, anchor.Y, sc.View)
	layer := NewWireLayer(b.W, b.H)
	style := st.portStyle(dw.Type)
	if dw.IsInput {
		layer.Route(dw.Cursor, Point{ax, ay}, style, true)
	} else {
		layer.Route(Point{ax, ay}, dw.Cursor, style, true)
	}
	layer.Blit(b, sc.Frame)
	b.Set(dw.Cursor.X, dw.Cursor.Y, '◈', style)
}

// Legend renders the status line fragment describing the camera, used by the
// TUI so the formatting lives next to the coordinate system it describes.
func Legend(cam Camera, view Rect) string {
	return fmt.Sprintf("%d,%d  %s(1:%d)", cam.X, cam.Y, cam.Name(), cam.Div())
}

func lipglossWidth(s string) int { return lipgloss.Width(s) }

func ceilDiv(a, b int) int {
	if b == 0 {
		return a
	}
	q := a / b
	if a%b != 0 {
		q++
	}
	return q
}

func mod(a, b int) int {
	m := a % b
	if m < 0 {
		m += b
	}
	return m
}

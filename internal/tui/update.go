package tui

import (
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Das-L1/loom/internal/canvas"
	"github.com/Das-L1/loom/internal/engine"
	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/registry"
	"github.com/Das-L1/loom/internal/theme"
)

// Update routes messages.
//
// The order below is deliberate. Resize comes first because every later handler
// depends on the layout being current. Engine events come next so a run keeps
// reporting even while the user is mid-drag. Only then does input get looked at.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.ready = true
		m.layout()
		return m, nil

	case engineMsg:
		return m.handleEngine(msg.ev)

	case tickMsg:
		m.renderScheduled = false
		m.frame++
		if m.running {
			// Keep the wire animation moving while a run is in flight.
			m.cache.dirty = true
			return m, frameTick()
		}
		return m, nil

	case autosaveMsg:
		if m.dirty && m.doc.Path() != "" {
			if err := m.doc.Backup(); err != nil {
				m.logErrorf("autosave", "%v", err)
			}
		}
		return m, autosaveTick()

	case statusMsg:
		m.status = string(msg)
		return m, nil

	case errMsg:
		m.err = msg.err
		m.logErrorf("", "%v", msg.err)
		return m, nil

	case codeEdited:
		return m.handleCodeEdited(msg)

	case noteEdited:
		return m.handleNoteEdited(msg)

	case elementEdited:
		return m.handleElementEdited(msg)

	case exported:
		return m.handleExported(msg)

	case choicesLoaded:
		m.choices.put(msg.key, msg.choices, msg.failed)
		if msg.failed {
			// Worth saying: an empty dropdown otherwise looks like a broken
			// field rather than a host with nothing to offer yet.
			m.status = "nothing found for " + msg.key.optionID + " — type a value instead"
		}
		return m, nil

	case tea.MouseMsg:
		if m.viewingGUI {
			return closeEdit(m.guiMouse(tea.MouseEvent(msg)))
		}
		return closeEdit(m.handleMouse(tea.MouseEvent(msg)))

	case tea.KeyMsg:
		// An overlay is answered before the surface beneath it, whichever that
		// is. The GUI tab sent every key to guiKey, which knows nothing about
		// modes, so the run result, the help page and the quit prompt all drew
		// over the panel and then swallowed every key -- including the one they
		// were telling you to press. guiKey opens two of them itself, so the
		// panel could reach states it had no way back out of.
		if m.viewingGUI && !m.mode.overlay() {
			return closeEdit(m.guiKey(msg))
		}
		return closeEdit(m.handleKey(msg))
	}

	return m, nil
}

// closeEdit finalises any undo entry the just-handled input opened. Routing
// both input paths through one place is what keeps the history complete without
// every action having to remember to close itself.
func closeEdit(model tea.Model, cmd tea.Cmd) (tea.Model, tea.Cmd) {
	if m, ok := model.(Model); ok {
		m.finishEdit()
		return m, cmd
	}
	return model, cmd
}

// --- engine events ---

func (m Model) handleEngine(ev any) (tea.Model, tea.Cmd) {
	// Every branch must re-arm the listener, so it is done once here.
	cmds := []tea.Cmd{listenEngine(m.runner)}

	switch e := ev.(type) {
	case engine.RunStarted:
		m.running = true
		m.statuses = map[graph.NodeID]canvas.Status{}
		m.status = "running"
		m.logRule("%s", e.Run)
		cmds = append(cmds, frameTick())

	case engine.NodeStarted:
		m.statuses[e.Node] = canvas.StatusRunning

	case engine.NodeFinished:
		if e.Err != nil {
			m.statuses[e.Node] = canvas.StatusFail
			m.logErrorf(m.label(e.Node), "%v", e.Err)
		} else {
			m.statuses[e.Node] = canvas.StatusOK
		}

	case engine.LogLine:
		m.logNodef(m.label(e.Node), "%s", e.Text)

	case engine.RunFinished:
		m.running = false
		m.lastRun = &runOutcome{results: e.Results, err: e.Err, duration: e.Duration}
		// Results first, then the divider that closes the run: a boundary
		// drawn before the run's own output puts them in the next run.
		names := make([]string, 0, len(e.Results))
		for k := range e.Results {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			m.logResultf(k, e.Results[k])
		}

		if e.Err != nil {
			m.status = "run failed"
			m.logRule("failed after %s", e.Duration.Round(time.Millisecond))
		} else {
			m.status = "run finished"
			m.logRule("finished in %s", e.Duration.Round(time.Millisecond))
		}
		// Surface the outcome rather than leaving it to be noticed in the log:
		// a run started with r is a deliberate act and deserves an answer.
		m.mode = ModeResult
	}

	m.cache.dirty = true
	return m, tea.Batch(cmds...)
}

// handleCodeEdited folds an external editor session back into the document and
// reshapes the node, so the ports match the code the moment the editor closes.
func (m Model) handleCodeEdited(msg codeEdited) (tea.Model, tea.Cmd) {
	defer os.Remove(msg.path)

	// Everything below repaints over whatever the editor left behind.
	//
	// Mouse reporting must be asked for again. tea.ExecProcess restores the
	// terminal to run the child process, and bubbletea's exec path re-enters
	// the alt screen but never re-sends the mouse-mode sequences. Without
	// this, every click and drag after closing $EDITOR fell through to the
	// terminal's own text selection, and the editor looked dead.
	returnFromEditor := tea.Batch(tea.ClearScreen, tea.EnableMouseCellMotion)

	m.cache.dirty = true

	// The external editor closing ends the inspector session. Staying in
	// ModeInspect would leave the Code field live, so the next enter or e
	// relaunched $EDITOR straight away -- which reads as the editor being
	// frozen, since the whole TUI suspends for the child process again.
	m.mode = ModeNormal

	if msg.err != nil {
		m.err = msg.err
		return m, returnFromEditor
	}

	body, err := os.ReadFile(msg.path)
	if err != nil {
		m.err = err
		return m, returnFromEditor
	}

	n := m.ws().Node(msg.node)
	if n == nil {
		return m, returnFromEditor
	}
	if n.Options == nil {
		n.Options = map[string]any{}
	}
	n.Options[msg.field.id] = string(body)
	m.err = nil // a completed edit resolves whatever the status bar was showing

	m.reshape(msg.node)
	if def, ok := registry.Get(n.Type); ok {
		// Rebuild the inspector: reshaping may have added or removed the
		// literal fields that unwired inputs get.
		m.inspector = newInspector(n, def)
	}
	m.touch()

	in, out := len(n.DynIn), len(n.DynOut)
	m.status = fmt.Sprintf("code saved — %d input(s), %d output(s)", in, out)
	return m, returnFromEditor
}

func (m *Model) label(id graph.NodeID) string {
	n := m.ws().Node(id)
	if n == nil {
		return string(id)
	}
	if n.Title != "" {
		return n.Title
	}
	if def, ok := registry.Get(n.Type); ok {
		return def.Name
	}
	return n.Type
}

// --- mouse ---

func (m Model) handleMouse(ev tea.MouseEvent) (tea.Model, tea.Cmd) {
	if !m.ready {
		return m, nil
	}

	// The wheel acts on whatever is under the pointer: it zooms the canvas, and
	// scrolls a panel. Making it always zoom would mean the palette, the one
	// list long enough to need scrolling, is the one place the wheel refuses to
	// do the obvious thing.
	if ev.Button == tea.MouseButtonWheelUp || ev.Button == tea.MouseButtonWheelDown {
		up := ev.Button == tea.MouseButtonWheelUp

		// The wheel over the rail scrolls the palette it indexes, because a
		// strip that ignored the wheel while sitting against a list that does
		// not would read as a dead column.
		if r := m.paletteRailRect(); r.Contains(ev.X, ev.Y) {
			delta := 3
			if up {
				delta = -3
			}
			m.palette.scrollBy(delta, innerRows(m.paletteRect().H))
			m.cache.dirty = true
			return m, nil
		}
		if r := m.paletteRect(); r.Contains(ev.X, ev.Y) {
			delta := 3 // a few rows per notch, as lists conventionally scroll
			if up {
				delta = -3
			}
			m.palette.scrollBy(delta, innerRows(r.H))
			return m, nil
		}

		if m.canvasRect.Contains(ev.X, ev.Y) {
			delta := 1 // wheel up zooms in, which means a smaller divisor
			if up {
				delta = -1
			}
			m.cam.ZoomBy(delta, ev.X, ev.Y, m.canvasRect)
			m.cache.dirty = true
		}
		return m, nil
	}

	switch ev.Action {
	case tea.MouseActionPress:
		return m.mousePress(ev)
	case tea.MouseActionMotion:
		return m.mouseMotion(ev)
	case tea.MouseActionRelease:
		return m.mouseRelease(ev)
	}
	return m, nil
}

func (m Model) mousePress(ev tea.MouseEvent) (tea.Model, tea.Cmd) {
	if ev.Button != tea.MouseButtonLeft {
		return m, nil
	}

	// Palette: clicking an entry drops that node onto the canvas. The bounds
	// come from the panel's own rect, so a click in the log area below it is
	// not mistaken for a click on whichever entry happens to share that row.
	if r := m.paletteRailRect(); r.Contains(ev.X, ev.Y) {
		if c, ok := m.railAt(ev.Y, r); ok {
			m.palette.scrollToCategory(c, innerRows(m.paletteRect().H))
			m.status = c.name
			m.cache.dirty = true
		}
		return m, nil
	}

	if r := m.paletteRect(); r.Contains(ev.X, ev.Y) {
		if def := m.palette.rowAt(ev.Y, r); def != nil {
			m.addNode(def)
		}
		return m, nil
	}

	if !m.canvasRect.Contains(ev.X, ev.Y) {
		return m, nil
	}

	wx, wy := m.cam.ScreenToWorld(ev.X, ev.Y, m.canvasRect)
	node := m.index.At(wx, wy)

	if node == nil {
		// Shift on bare canvas starts a rubber band rather than a pan, so a
		// group of nodes can be selected in one gesture.
		if ev.Shift {
			m.mode = ModeSelect
			m.drag = dragState{bandWX: wx, bandWY: wy, cursor: canvas.Point{X: ev.X, Y: ev.Y}}
			m.cache.dirty = true
			return m, nil
		}
		// A note is checked before a wire: it is a filled area rather than a
		// line, so a click inside one is unambiguous.
		if note, ok := canvas.NoteAt(m.ws(), wx, wy); ok {
			m.selNote = note.ID
			m.selWire = nil
			m.sel = map[graph.NodeID]bool{}
			m.status = "note selected — enter to edit, d to delete"
			m.mode = ModePan
			m.drag = dragState{panWX: wx, panWY: wy, cursor: canvas.Point{X: ev.X, Y: ev.Y}}
			m.cache.dirty = true
			return m, nil
		}
		m.selNote = ""

		// A click on a wire selects it, so it can be inspected and deleted.
		// The press still starts a pan, since a wire is not itself draggable
		// and dragging off a wire should move the view, not nothing.
		if w, ok := canvas.WireAt(m.ws(), registry.Get, wx, wy, m.cam.Div()); ok {
			m.selWire = &w
			m.sel = map[graph.NodeID]bool{}
			m.status = fmt.Sprintf("wire %s → %s — d to delete", m.label(w.From.Node)+"."+w.From.Port, m.label(w.To.Node)+"."+w.To.Port)
			m.cache.dirty = true
		} else if m.selWire != nil {
			m.selWire = nil
			m.cache.dirty = true
		}
		m.mode = ModePan
		m.drag = dragState{panWX: wx, panWY: wy, cursor: canvas.Point{X: ev.X, Y: ev.Y}}
		return m, nil
	}

	def, ok := registry.Get(node.Type)
	if !ok {
		return m, nil
	}

	// Shift on a node toggles its membership in the selection rather than
	// replacing the selection, which is how every desktop tool behaves and
	// therefore what a user's hands already know.
	if ev.Shift {
		if m.sel[node.ID] {
			delete(m.sel, node.ID)
		} else {
			m.sel[node.ID] = true
			m.cursor = node.ID
			m.inspector = newInspector(node, def)
		}
		m.selWire = nil
		m.status = fmt.Sprintf("%d node(s) selected", len(m.sel))
		if len(m.sel) == 0 {
			return m, nil
		}
	} else if !m.sel[node.ID] {
		// A plain click replaces the selection -- unless the node is already
		// part of one, in which case the click claims the group rather than
		// collapsing it, so a shift-selected group can still be dragged
		// without holding shift for the whole gesture.
		m.sel = map[graph.NodeID]bool{node.ID: true}
	}
	m.cursor = node.ID
	m.inspector = newInspector(node, def)
	m.selWire = nil // selecting a node supersedes a selected wire
	m.selNote = ""

	// Ports are only precise enough to grab at the two closest zoom levels.
	if m.cam.Zoom <= canvas.LODPorts {
		if portID, isInput, hit := canvas.PortAt(node, def, wx, wy); hit {
			var port registry.Port
			if isInput {
				port, _ = def.Input(portID)
			} else {
				port, _ = def.Output(portID)
			}
			m.mode = ModeDragWire
			m.drag = dragState{
				fromNode:  node.ID,
				fromPort:  portID,
				fromInput: isInput,
				portType:  theme.PrimaryType(port.Types),
				cursor:    canvas.Point{X: ev.X, Y: ev.Y},
			}
			m.cache.dirty = true
			return m, nil
		}
	}

	if node.Locked {
		m.status = "node is locked"
		m.cache.dirty = true
		return m, nil
	}

	// The drag carries the whole selection, so a group picked out with shift
	// can be repositioned in one gesture. Locked nodes are left out of the
	// starts map, which is what keeps them pinned.
	starts := map[graph.NodeID][2]int{}
	targets := m.sel
	if len(targets) == 0 {
		targets = map[graph.NodeID]bool{node.ID: true}
	}
	for id := range targets {
		if n := m.ws().Node(id); n != nil && !n.Locked {
			starts[id] = [2]int{n.X, n.Y}
		}
	}

	// Open the undo entry at the start of the gesture and leave it open until
	// the button comes up, so dragging five nodes across the canvas is one
	// undo step rather than one per reported motion.
	m.beginEdit()

	m.mode = ModeDragNode
	m.drag = dragState{
		baseWX: wx,
		baseWY: wy,
		starts: starts,
		cursor: canvas.Point{X: ev.X, Y: ev.Y},
	}
	m.ws().BringToFront(node.ID)
	m.cache.dirty = true
	return m, nil
}

// mouseMotion updates drag state cheaply and asks for at most one repaint per
// frame interval. The motion itself is always applied; only the rendering is
// rationed, so the drag never feels like it is dropping input.
func (m Model) mouseMotion(ev tea.MouseEvent) (tea.Model, tea.Cmd) {
	if m.mode == ModeNormal {
		return m, nil
	}

	m.drag.cursor = canvas.Point{X: ev.X, Y: ev.Y}
	wx, wy := m.cam.ScreenToWorld(ev.X, ev.Y, m.canvasRect)

	switch m.mode {
	case ModePan:
		// Hold the world point that was grabbed underneath the cursor.
		d := m.cam.Div()
		m.cam.X = m.drag.panWX - (ev.X-m.canvasRect.X)*d
		m.cam.Y = m.drag.panWY - (ev.Y-m.canvasRect.Y)*d

	case ModeDragNode:
		dx, dy := wx-m.drag.baseWX, wy-m.drag.baseWY
		for id, st := range m.drag.starts {
			if n := m.ws().Node(id); n != nil {
				n.X = st[0] + dx
				n.Y = st[1] + dy
			}
		}
		if len(m.drag.starts) > 0 {
			m.dirty = true
			m.index = canvas.BuildIndex(m.ws(), registry.Get)
		}
	}

	m.cache.dirty = true
	if m.renderScheduled {
		return m, nil
	}
	m.renderScheduled = true
	return m, frameTick()
}

func (m Model) mouseRelease(ev tea.MouseEvent) (tea.Model, tea.Cmd) {
	switch m.mode {
	case ModeDragWire:
		m.finishWire(ev)
	case ModeDragNode:
		// Snap on drop rather than during the drag: rounding while the pointer
		// moves makes the node stutter under the cursor.
		for id := range m.drag.starts {
			m.snapNode(m.ws().Node(id))
		}
		m.touch()
	case ModeSelect:
		m.finishBandSelect(ev)
	}
	m.mode = ModeNormal
	m.cache.dirty = true

	// The gesture is over, so the undo entry it opened can be closed. Update's
	// closeEdit skips drag modes, and by the time it runs the mode is already
	// back to Normal, so the entry would otherwise stay open until the next
	// keystroke and swallow whatever that did.
	m.finishEdit()
	return m, nil
}

// finishBandSelect folds the rubber band into the selection. Shift semantics
// are additive, so nodes already selected stay selected and the band adds to
// them rather than replacing them.
func (m *Model) finishBandSelect(ev tea.MouseEvent) {
	wx, wy := m.cam.ScreenToWorld(ev.X, ev.Y, m.canvasRect)
	r := canvas.Rect{
		X: min(m.drag.bandWX, wx),
		Y: min(m.drag.bandWY, wy),
		W: abs(m.drag.bandWX-wx) + 1,
		H: abs(m.drag.bandWY-wy) + 1,
	}
	for _, n := range m.index.InRect(r) {
		m.sel[n.ID] = true
		if m.cursor == "" {
			m.cursor = n.ID
		}
	}
	m.status = fmt.Sprintf("%d node(s) selected", len(m.sel))
}

// finishWire completes a connection if the release landed on a compatible port.
func (m *Model) finishWire(ev tea.MouseEvent) {
	m.beginEdit()
	if !m.canvasRect.Contains(ev.X, ev.Y) {
		return
	}
	wx, wy := m.cam.ScreenToWorld(ev.X, ev.Y, m.canvasRect)
	target := m.index.At(wx, wy)
	if target == nil {
		return
	}
	tdef, ok := registry.Get(target.Type)
	if !ok {
		return
	}
	portID, isInput, hit := canvas.PortAt(target, tdef, wx, wy)
	if !hit {
		return
	}

	// A wire always runs output -> input, whichever end the user grabbed first.
	if m.drag.fromInput == isInput {
		m.status = "connect an output to an input"
		return
	}

	from := graph.Endpoint{Node: m.drag.fromNode, Port: m.drag.fromPort}
	to := graph.Endpoint{Node: target.ID, Port: portID}
	if isInput {
		to = graph.Endpoint{Node: target.ID, Port: portID}
	} else {
		from, to = graph.Endpoint{Node: target.ID, Port: portID}, graph.Endpoint{Node: m.drag.fromNode, Port: m.drag.fromPort}
	}

	if from.Node == to.Node {
		m.status = "a node cannot wire into itself"
		return
	}

	srcNode, dstNode := m.ws().Node(from.Node), m.ws().Node(to.Node)
	if srcNode == nil || dstNode == nil {
		return
	}
	srcDef, _ := registry.Get(srcNode.Type)
	dstDef, _ := registry.Get(dstNode.Type)
	if srcDef == nil || dstDef == nil {
		return
	}
	outPort, ok1 := srcNode.Output(srcDef, from.Port)
	inPort, ok2 := dstNode.Input(dstDef, to.Port)
	if !ok1 || !ok2 {
		return
	}
	if !registry.Accepts(inPort.Types, theme.PrimaryType(outPort.Types)) {
		m.status = fmt.Sprintf("%s does not accept %s", inPort.Name, theme.PrimaryType(outPort.Types))
		return
	}

	// A data input takes exactly one source, so a new wire replaces the old.
	// Action inputs accept fan-in, since several branches may lead to the same
	// next step.
	if !inPort.IsAction() {
		m.ws().Disconnect(to)
	}

	m.ws().Connect(from, to)
	m.status = fmt.Sprintf("wired %s → %s", outPort.Name, inPort.Name)
	m.touch()
}

func (m *Model) nodeType(id graph.NodeID) string {
	if n := m.ws().Node(id); n != nil {
		return n.Type
	}
	return ""
}

// --- keys ---

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Modal states consume keys first; otherwise typing a node name in the
	// palette would pan the canvas.
	//
	// Only states that are genuinely typing-modal appear here. The inspector
	// used to, and it made the editor feel broken: with a node open, every key
	// went to the inspector, so pressing r appeared to do nothing at all rather
	// than run the graph. It now claims only the keys it uses and passes the
	// rest on.
	switch m.mode {
	case ModePalette:
		return m.paletteKey(msg)
	case ModeInspect:
		return m.inspectorKey(msg)
	case ModeHelp:
		m.mode = ModeNormal
		return m, nil
	case ModeResult:
		// Any key dismisses; the outcome stays available under R.
		m.mode = ModeNormal
		m.cache.dirty = true
		return m, nil
	case ModeConfirmQuit:
		switch msg.String() {
		case "y", "Y":
			return m, tea.Quit
		case "s", "S":
			if err := m.doc.Save(); err != nil {
				m.err = err
				m.mode = ModeNormal
				return m, nil
			}
			return m, tea.Quit
		default:
			m.mode = ModeNormal
			return m, nil
		}
	}

	return m.normalKey(msg)
}

// normalKey handles the editor's ordinary bindings. It is reachable from the
// inspector too, for any key the inspector does not use itself.
func (m Model) normalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := m.keys
	switch {
	case key.Matches(msg, k.Quit):
		if m.dirty {
			m.mode = ModeConfirmQuit
			return m, nil
		}
		return m, tea.Quit

	case key.Matches(msg, k.Help):
		m.mode = ModeHelp

	case key.Matches(msg, k.Up):
		m.cam.PanCells(0, -2)
		m.cache.dirty = true
	case key.Matches(msg, k.Down):
		m.cam.PanCells(0, 2)
		m.cache.dirty = true
	case key.Matches(msg, k.Left):
		m.cam.PanCells(-4, 0)
		m.cache.dirty = true
	case key.Matches(msg, k.Right):
		m.cam.PanCells(4, 0)
		m.cache.dirty = true

	case key.Matches(msg, k.MoveUp):
		m.moveSelected(0, -1)
	case key.Matches(msg, k.MoveDown):
		m.moveSelected(0, 1)
	case key.Matches(msg, k.MoveLeft):
		m.moveSelected(-2, 0)
	case key.Matches(msg, k.MoveRight):
		m.moveSelected(2, 0)

	case key.Matches(msg, k.ZoomIn):
		m.cam.ZoomBy(-1, m.canvasRect.X+m.canvasRect.W/2, m.canvasRect.Y+m.canvasRect.H/2, m.canvasRect)
		m.cache.dirty = true
	case key.Matches(msg, k.ZoomOut):
		m.cam.ZoomBy(1, m.canvasRect.X+m.canvasRect.W/2, m.canvasRect.Y+m.canvasRect.H/2, m.canvasRect)
		m.cache.dirty = true
	case key.Matches(msg, k.Home):
		m.fit()

	case key.Matches(msg, k.NextNode):
		m.cycleNode(1)
	case key.Matches(msg, k.PrevNode):
		m.cycleNode(-1)

	case key.Matches(msg, k.Inspect):
		// A selected note is prose, and goes to the same editor code does.
		if m.selNote != "" {
			return m, m.editNote(m.selNote)
		}
		if n := m.ws().Node(m.cursor); n != nil {
			if def, ok := registry.Get(n.Type); ok {
				m.inspector = newInspector(n, def)
				m.showInspector = true
				m.mode = ModeInspect
				m.layout()
				// Start discovery now, so a dropdown is populated by the time
				// the user arrows down to it.
				return m, m.ensureChoices()
			}
		}

	case key.Matches(msg, k.Add):
		m.mode = ModePalette
		m.showPalette = true
		m.palette.focus()
		m.layout()

	case key.Matches(msg, k.Delete):
		m.deleteSelected()

	case key.Matches(msg, k.Disconnect):
		m.disconnectSelected()

	case key.Matches(msg, k.Yank):
		m.yank()

	case key.Matches(msg, k.Paste):
		m.paste()

	case key.Matches(msg, k.Undo):
		if m.hist.undoInto(m.ws()) {
			m.afterHistoryStep("undo")
		} else {
			m.status = "nothing to undo"
		}

	case key.Matches(msg, k.Redo):
		if m.hist.redoInto(m.ws()) {
			m.afterHistoryStep("redo")
		} else {
			m.status = "nothing to redo"
		}

	case key.Matches(msg, k.ToggleSnap):
		m.snap = !m.snap
		if m.snap {
			m.status = "snapping to grid"
		} else {
			m.status = "free positioning"
		}

	case key.Matches(msg, k.AddNote):
		m.addNote()

	case key.Matches(msg, k.Validate):
		m.showProblems(engine.Validate(m.ws(), m.caps.Caps), false)

	case key.Matches(msg, k.Run):
		// Check before starting. A graph with an unwired required input used to
		// run several nodes deep and then stop with one message; now the whole
		// list arrives before anything has been touched.
		if problems := engine.Validate(m.ws(), m.caps.Caps); engine.HasErrors(problems) {
			m.showProblems(problems, true)
			return m, nil
		}
		return m, m.startRun()

	case key.Matches(msg, k.LastResult):
		if m.lastRun != nil {
			m.mode = ModeResult
		} else {
			m.status = "nothing has been run yet"
		}

	case key.Matches(msg, k.Cancel):
		if m.running {
			m.runner.Cancel()
			m.status = "cancelling"
		}

	case key.Matches(msg, k.Save):
		return m, m.save()

	case key.Matches(msg, k.Export):
		return m, m.exportPanel()

	case key.Matches(msg, k.TogglePalette):
		m.showPalette = !m.showPalette
		m.layout()
	case key.Matches(msg, k.ToggleInspector):
		m.showInspector = !m.showInspector
		m.layout()
	case key.Matches(msg, k.ToggleLog):
		m.showLog = !m.showLog
		m.layout()
	case key.Matches(msg, k.ToggleShowAll):
		m.palette.showAll = !m.palette.showAll
		m.palette.rebuild()
		if m.palette.showAll {
			m.status = "palette: showing every node, including ones this host cannot run"
		} else {
			m.status = "palette: showing only what this host can run"
		}

	case key.Matches(msg, k.ToggleGUI):
		m.toggleGUI()

	case key.Matches(msg, k.ToggleGrid):
		m.showGrid = !m.showGrid
		m.cache.dirty = true

	case key.Matches(msg, k.NextWorkspace):
		if m.guiMode && !m.viewingGUI {
			m.viewingGUI = true
			m.cache.dirty = true
		} else {
			m.switchWorkspace(m.doc.Active + 1)
		}
	case key.Matches(msg, k.NewWorkspace):
		m.doc.Workspaces = append(m.doc.Workspaces, graph.NewWorkspace(fmt.Sprintf("Tab %d", len(m.doc.Workspaces)+1)))
		m.switchWorkspace(len(m.doc.Workspaces) - 1)
		m.dirty = true

	case key.Matches(msg, k.Esc):
		m.mode = ModeNormal
		m.sel = map[graph.NodeID]bool{}
		m.selWire = nil
		m.cache.dirty = true
	}

	return m, nil
}

// toggleGUI switches GUI mode for the active workspace: growing a layout when
// there is none, or removing it when there is.
//
// The layout is the only thing toggled. Nodes stay on their canvases whatever
// state it is in, because removing a workspace's face is not a promise to
// delete the widgets that fed it.
// toggleGUI unlocks or hides the GUI surface for this workspace.
//
// It does not delete the layout. Locking used to set ws.GUI = nil and save,
// so pressing ctrl+u twice destroyed every element the user had placed. GUI
// mode is a view state; the layout is their work, and the two must not share
// a switch.
func (m *Model) toggleGUI() {
	ws := m.ws()
	m.guiMode = !m.guiMode

	if m.guiMode {
		ws.EnsureGUI()
		// Go there. Unlocking the tab without opening it meant ctrl+u appeared
		// to do nothing but change the palette: the user was left on the node
		// canvas, whose left panel is the node palette, and reasonably
		// concluded the GUI editor had no sidebar. ] still cycles between the
		// two surfaces afterwards.
		m.viewingGUI = true
		m.guiSel, m.guiFocus, m.guiEdit = "", "", ""
		m.status = "GUI tab — pick something on the left and press enter · ] returns to the graph"
	} else {
		m.viewingGUI = false
		if n := len(ws.GUI.Elements); n > 0 {
			m.status = fmt.Sprintf("GUI hidden — %d element(s) kept", n)
		} else {
			m.status = "GUI hidden"
		}
	}

	m.palette.showGUI = m.guiMode
	m.palette.rebuild()
	m.cache.dirty = true
	m.touch()
}

// --- actions ---

// moveSelected nudges every selected node, so a group picked with shift can be
// aligned one cell at a time with the keyboard.
// showProblems puts a validation report in the popup, reusing the result view
// so there is one place a graph reports on itself.
func (m *Model) showProblems(problems []engine.Problem, blockedRun bool) {
	if len(problems) == 0 {
		m.status = "no problems found"
		m.lastRun = &runOutcome{checked: true}
		m.mode = ModeResult
		return
	}

	m.lastRun = &runOutcome{problems: problems, checked: true, blocked: blockedRun}
	m.mode = ModeResult
	m.cache.dirty = true

	// Put the first offending node under the cursor, so dismissing the popup
	// leaves the user looking at what needs fixing.
	for _, p := range problems {
		if p.Severity == engine.Error && p.Node != "" {
			if n := m.ws().Node(p.Node); n != nil {
				m.cursor = n.ID
				m.sel = map[graph.NodeID]bool{n.ID: true}
				if r, ok := m.index.Rect(n.ID); ok {
					if vis := m.cam.VisibleWorld(m.canvasRect); !vis.Intersects(r) {
						m.cam.CenterOn(r.X+r.W/2, r.Y+r.H/2, m.canvasRect)
					}
				}
			}
			break
		}
	}
}

// afterHistoryStep resettles everything that points into the workspace once
// undo or redo has swapped its contents.
//
// The selection and the inspector can both be holding nodes that the restored
// revision does not contain, and an inspector bound to a deleted node is the
// kind of thing that only surfaces as a crash three keystrokes later.
func (m *Model) afterHistoryStep(what string) {
	m.hist.abandon() // the step itself must not become an undo entry

	ws := m.ws()
	for id := range m.sel {
		if ws.Node(id) == nil {
			delete(m.sel, id)
		}
	}
	if ws.Node(m.cursor) == nil {
		m.cursor = ""
		m.inspector = inspectorState{}
	} else if n := ws.Node(m.cursor); n != nil {
		if def, ok := registry.Get(n.Type); ok {
			m.inspector = newInspector(n, def)
		}
	}
	m.selWire = nil

	m.dirty = true
	m.reindex()
	m.status = what
}

func (m *Model) moveSelected(dx, dy int) {
	m.beginEdit()
	moved := false
	for id := range m.sel {
		if n := m.ws().Node(id); n != nil && !n.Locked {
			n.X += dx
			n.Y += dy
			moved = true
		}
	}
	if moved {
		m.touch()
	}
}

// addNode drops a new node at the centre of the view.
func (m *Model) addNode(def *registry.NodeDef) {
	m.beginEdit()

	wx, wy := m.cam.ScreenToWorld(
		m.canvasRect.X+m.canvasRect.W/2,
		m.canvasRect.Y+m.canvasRect.H/2,
		m.canvasRect)

	n := m.ws().AddNode(&graph.Node{Type: def.Type, X: wx, Y: wy})

	// Seed options with their defaults so a freshly placed node is runnable
	// without opening the inspector first.
	for _, o := range def.Options {
		if o.Default != nil {
			n.Options[o.ID] = o.Default
		}
	}
	// A script node's example code already reads and writes values, so its
	// ports exist from the moment it lands on the canvas.
	m.reshape(n.ID)
	m.snapNode(n)

	m.cursor = n.ID
	m.sel = map[graph.NodeID]bool{n.ID: true}
	m.selWire = nil
	m.inspector = newInspector(n, def)
	m.status = "added " + def.Name
	m.touch()
}

// deleteSelected removes the selected wire, or the selected nodes.
//
// A selected wire takes precedence: selecting one is a deliberate act aimed at
// that connection, and deleting whole nodes instead would be a nasty surprise.
func (m *Model) deleteSelected() {
	if m.deleteNote() {
		return
	}

	m.beginEdit()

	if m.selWire != nil {
		m.ws().RemoveWire(*m.selWire)
		m.selWire = nil
		m.status = "wire deleted"
		m.touch()
		return
	}

	if len(m.sel) == 0 {
		m.status = "nothing selected"
		return
	}
	n := len(m.sel)
	for id := range m.sel {
		m.ws().RemoveNode(id)
	}
	m.sel = map[graph.NodeID]bool{}
	m.cursor = ""
	m.inspector = inspectorState{}
	m.status = fmt.Sprintf("deleted %d node(s)", n)
	m.touch()
}

// disconnectSelected removes every wire touching the selection.
func (m *Model) disconnectSelected() {
	m.beginEdit()

	if m.selWire != nil {
		m.ws().RemoveWire(*m.selWire)
		m.selWire = nil
		m.status = "wire removed"
		m.touch()
		return
	}

	ws := m.ws()
	kept := ws.Wires[:0]
	removed := 0
	for _, w := range ws.Wires {
		if m.sel[w.From.Node] || m.sel[w.To.Node] {
			removed++
			continue
		}
		kept = append(kept, w)
	}
	ws.Wires = kept
	m.status = fmt.Sprintf("removed %d wire(s)", removed)
	m.touch()
}

func (m *Model) cycleNode(delta int) {
	ws := m.ws()
	if len(ws.Nodes) == 0 {
		return
	}
	idx := 0
	for i, n := range ws.Nodes {
		if n.ID == m.cursor {
			idx = i
			break
		}
	}
	idx = (idx + delta + len(ws.Nodes)) % len(ws.Nodes)
	n := ws.Nodes[idx]
	m.cursor = n.ID
	m.sel = map[graph.NodeID]bool{n.ID: true}
	if def, ok := registry.Get(n.Type); ok {
		m.inspector = newInspector(n, def)
	}

	// Bring the newly focused node into view rather than leaving the user to
	// hunt for where the selection went.
	if r, ok := m.index.Rect(n.ID); ok {
		vis := m.cam.VisibleWorld(m.canvasRect)
		if !vis.Intersects(r) {
			m.cam.CenterOn(r.X+r.W/2, r.Y+r.H/2, m.canvasRect)
		}
	}
	m.cache.dirty = true
}

func (m *Model) switchWorkspace(idx int) {
	// Save the camera with the tab being left, so returning to it looks the
	// way the user left it.
	ws := m.ws()
	ws.CamX, ws.CamY, ws.CamZoom = m.cam.X, m.cam.Y, m.cam.Zoom

	if idx < 0 || idx >= len(m.doc.Workspaces) {
		idx = 0
	}
	m.doc.Active = idx

	next := m.ws()
	m.cam = canvas.Camera{X: next.CamX, Y: next.CamY, Zoom: next.CamZoom}
	m.sel = map[graph.NodeID]bool{}
	m.cursor = ""
	m.runner.SetWorkspace(next)
	m.reindex()

	// GUI mode is a property of the workspace being looked at, not of the
	// editor: a tab that has a layout offers widgets, one that never had one
	// does not.
	m.guiMode = next.HasGUI()
	m.palette.showGUI = m.guiMode
	m.viewingGUI = false
	m.guiSel, m.guiFocus, m.guiEdit = "", "", ""
	m.palette.rebuild()
}

func (m *Model) save() tea.Cmd {
	ws := m.ws()
	ws.CamX, ws.CamY, ws.CamZoom = m.cam.X, m.cam.Y, m.cam.Zoom

	if err := m.doc.Save(); err != nil {
		return func() tea.Msg { return errMsg{err} }
	}
	m.dirty = false
	return func() tea.Msg { return statusMsg("saved " + m.doc.Path()) }
}

// startRun begins execution from the selected node, or from the only trigger
// when nothing is selected.
func (m *Model) startRun() tea.Cmd {
	if m.running {
		return func() tea.Msg { return statusMsg("a run is already in progress") }
	}

	// The graph's trigger is the default entry point. Starting from whatever
	// node happened to be selected meant that clicking a node and pressing r
	// ran a fragment of the graph, which looks indistinguishable from the run
	// not working. The selection is used only to choose between triggers, or
	// when there is no trigger at all.
	start := graph.NodeID("")
	selected := m.ws().Node(m.cursor)
	selectedIsTrigger := false
	if selected != nil {
		if def, ok := registry.Get(selected.Type); ok && def.IsTrigger() {
			selectedIsTrigger = true
		}
	}

	switch triggers := engine.Triggers(m.ws()); {
	case selectedIsTrigger:
		start = selected.ID
	case len(triggers) == 1:
		start = triggers[0].ID
	case len(triggers) > 1:
		return func() tea.Msg {
			return statusMsg("this graph has several triggers — select one and press r")
		}
	case selected != nil:
		// No trigger anywhere; run the selection so a half-built graph is
		// still testable.
		start = selected.ID
	default:
		return func() tea.Msg {
			return statusMsg("nothing to run — add a trigger node, or select a node first")
		}
	}

	return m.startRunAt(start)
}

// startRunAt runs from a named node, for when the interface already knows which
// trigger the user meant.
//
// Pressing a GUI button is exactly that: the button is a trigger, and it is the
// one that was pressed. Routing it through startRun's arbitration answered a
// panel with two buttons with "this graph has several triggers — select one and
// press r", which is advice about a surface the user is not looking at.
func (m *Model) startRunAt(start graph.NodeID) tea.Cmd {
	if m.running {
		return func() tea.Msg { return statusMsg("a run is already in progress") }
	}
	if start == "" {
		return func() tea.Msg { return statusMsg("nothing to run") }
	}
	if _, err := m.runner.Start(m.ctx, start); err != nil {
		return func() tea.Msg { return errMsg{err} }
	}
	return nil
}

// railAt maps a screen row in the category rail to the category drawn on it.
// The first row is blank, keeping the codes level with the palette's contents
// rather than its border.
func (m *Model) railAt(screenY int, rect canvas.Rect) (paletteCategory, bool) {
	i := screenY - rect.Y - 1
	if i < 0 {
		return paletteCategory{}, false
	}
	cats := m.palette.categories()
	if i >= len(cats) {
		return paletteCategory{}, false
	}
	return cats[i], true
}

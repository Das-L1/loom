// Package tui is the Bubble Tea application: the model, the message routing
// and the composed view.
package tui

import (
	"context"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Das-L1/loom/internal/canvas"
	"github.com/Das-L1/loom/internal/engine"
	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/probe"
	"github.com/Das-L1/loom/internal/registry"
)

// Mode is the interaction state machine. Keeping drag state in an explicit mode
// rather than in scattered booleans is what makes it possible to reason about
// which messages matter right now -- a mouse motion means something completely
// different mid-wire than it does over an idle canvas.
type Mode int

const (
	ModeNormal Mode = iota
	ModePan
	ModeDragNode
	ModeDragWire
	ModeSelect
	ModePalette
	ModeInspect
	ModeHelp
	ModeConfirmQuit
	ModeResult
)

// overlay reports whether the mode draws over whatever surface is beneath it
// and therefore owns the keyboard until it is dismissed. Both the graph and the
// GUI tab have to defer to these, or the overlay traps the input meant for it.
func (m Mode) overlay() bool {
	switch m {
	case ModeHelp, ModeConfirmQuit, ModeResult:
		return true
	}
	return false
}

func (m Mode) String() string {
	switch m {
	case ModePan:
		return "PAN"
	case ModeDragNode:
		return "MOVE"
	case ModeDragWire:
		return "WIRE"
	case ModeSelect:
		return "SELECT"
	case ModePalette:
		return "ADD"
	case ModeInspect:
		return "EDIT"
	case ModeHelp:
		return "HELP"
	case ModeConfirmQuit:
		return "QUIT?"
	case ModeResult:
		return "RESULT"
	}
	return "NORMAL"
}

// frameInterval caps how often the canvas is re-rasterised while dragging.
//
// Mouse motion arrives far faster than a remote terminal can absorb a repaint.
// Rendering every event makes dragging over SSH feel like wading; coalescing to
// a fixed frame budget makes it feel direct, and the difference is larger than
// any other single change in this file.
//
// A variable rather than a constant so LOOM_FRAME_MS can move it: 33ms suits a
// remote session, but a local terminal has room for 16ms and a poor link is
// better off at 100ms. See ConfigureAppearance.
var frameInterval = 33 * time.Millisecond

// autosaveInterval mirrors the reference editor's default.
const autosaveInterval = 5 * time.Minute

type dragState struct {
	// Node drag, single or group: the world point where the drag began and
	// every selected node's position at that moment. Each motion sets
	// node = start + (pointer - base), which moves the whole group rigidly
	// and cannot make a node jump under the cursor no matter where it was
	// grabbed.
	baseWX, baseWY int
	starts         map[graph.NodeID][2]int

	// Rubber-band selection: the world point where the band was anchored.
	bandWX, bandWY int

	// Wire drag: the port the wire is being pulled from.
	fromNode  graph.NodeID
	fromPort  string
	fromInput bool
	portType  registry.PortType

	// Pan: the world point under the cursor when panning began.
	panWX, panWY int

	cursor canvas.Point
}

// Model is the whole editor state.
type Model struct {
	ctx context.Context

	// terminal
	w, h  int
	ready bool

	// document
	doc   *graph.Document
	dirty bool

	// viewport and selection
	cam    canvas.Camera
	index  *canvas.Index
	sel    map[graph.NodeID]bool
	cursor graph.NodeID

	// selWire is the connection under selection, if any. It is a copy rather
	// than a pointer into the workspace's slice, so a wire removed elsewhere
	// cannot leave this dangling: it simply stops matching anything.
	selWire *graph.Wire

	// selNote is the annotation under selection, by id.
	selNote string

	// interaction
	mode Mode
	drag dragState
	keys keyMap

	// railW is the width of the palette's category rail, or zero when the
	// window cannot spare it. Held on the model because layout decides it and
	// both the view and hit-testing have to agree.
	railW int

	// panels
	showPalette   bool
	showInspector bool
	showLog       bool
	showGrid      bool
	// GUI surface state.
	//
	// guiMode unlocks the category and the tab; the layout is the user's work
	// and is never destroyed by toggling. guiLive separates arranging the panel
	// from using it, because one surface cannot have a click mean both "pick
	// this up" and "press this".
	guiMode    bool
	viewingGUI bool
	guiLive    bool

	// appMode is a compiled panel: the layout with no editor around it.
	//
	// It is the same model rather than a second program, because the widgets
	// and the run are the interesting part and having two implementations of
	// them would mean a panel behaves differently once compiled -- which is the
	// one thing a compiled panel must never do.
	appMode bool

	guiSel   string // element being arranged
	guiFocus string // widget being used
	guiEdit  string // in-progress text, committed on enter

	guiSidebar    int // selected sidebar row
	guiSideScroll int
	guiScrollX    int // layout pan, in layout cells
	guiScrollY    int

	guiDragging bool
	guiGrabX    int
	guiGrabY    int
	palette     *paletteState
	inspector   inspectorState
	logvp       viewport.Model
	logEntries  []logEntry
	logRendered []string

	// layout rects, recomputed on resize
	canvasRect canvas.Rect

	// runtime
	caps     *probe.Info
	runner   *engine.Runner
	audit    *engine.Audit
	running  bool
	statuses map[graph.NodeID]canvas.Status

	// lastRun holds what the most recent run produced, shown in the popup and
	// kept afterwards so it can be reopened.
	lastRun *runOutcome

	// render coalescing
	//
	// Bubble Tea's View has a value receiver, so anything View writes to the
	// model is thrown away. The cache therefore lives behind a pointer, shared
	// by every copy of the model, which is what lets a rendered canvas survive
	// from one frame to the next.
	cache           *renderCache
	renderScheduled bool
	frame           int

	// hist and clip sit behind pointers for the same reason cache does: Update
	// works on a copy of the model, and an undo stack that reset every frame
	// would be worse than none.
	hist *history
	clip *clipboard

	// choices caches the dropdown entries discovered from the host.
	choices *choiceCache

	// snap rounds node positions to a grid on drop. On by default, matching
	// the reference editor, because hand-aligned nodes drift by a cell and a
	// graph of near-aligned boxes reads as sloppier than one that is exact.
	snap bool

	status string
	err    error
}

type renderCache struct {
	canvas string
	dirty  bool
}

// runOutcome is what the results popup displays: either what a run produced,
// or what validation found. They share a popup because from the user's side
// they answer the same question — what happened when I pressed a key.
type runOutcome struct {
	results  map[string]any
	err      error
	duration time.Duration

	problems []engine.Problem
	checked  bool // this outcome came from validation rather than a run
	blocked  bool // validation stopped a run from starting
}

// reshape recomputes a node's own ports after its options change, and drops any
// wire left pointing at a port that no longer exists.
func (m *Model) reshape(id graph.NodeID) {
	n := m.ws().Node(id)
	if n == nil {
		return
	}
	def, ok := registry.Get(n.Type)
	if !ok || def.Reshape == nil {
		return
	}

	get := func(optID string) registry.Value {
		if v, ok := n.Options[optID]; ok && v != nil {
			return registry.V(v)
		}
		if o, ok := def.OptionDef(optID); ok {
			return registry.V(o.Default)
		}
		return registry.V(nil)
	}

	in, out := def.Reshape(get)
	m.ws().SetDynamicPorts(id, def, in, out)
	m.reindex()
}

// New builds a model for a document path.
func New(ctx context.Context, doc *graph.Document, caps *probe.Info, audit *engine.Audit) Model {
	m := Model{
		ctx:           ctx,
		doc:           doc,
		caps:          caps,
		audit:         audit,
		keys:          defaultKeys(),
		sel:           map[graph.NodeID]bool{},
		statuses:      map[graph.NodeID]canvas.Status{},
		showPalette:   true,
		showInspector: true,
		showLog:       true,
		showGrid:      true,
		cache:         &renderCache{dirty: true},
		hist:          &history{},
		clip:          &clipboard{},
		choices:       newChoiceCache(),
		snap:          true,
		status:        "ready",
	}

	ws := doc.Current()
	m.guiMode = ws.HasGUI()
	m.cam = canvas.Camera{X: ws.CamX, Y: ws.CamY, Zoom: ws.CamZoom}
	m.runner = engine.New(ws, caps.Caps, audit)
	m.palette = newPalette(caps)
	m.palette.showGUI = ws.HasGUI()
	m.palette.rebuild()
	m.reindex()
	return m
}

// NewApp is the model a compiled panel runs: the layout, used rather than
// arranged, with no editor around it.
//
// Everything it turns off is a panel, not a capability -- the widgets, the
// engine and the run are identical, so a panel behaves the same compiled as it
// did in the editor that produced it.
func NewApp(ctx context.Context, doc *graph.Document, caps *probe.Info, audit *engine.Audit) Model {
	m := New(ctx, doc, caps, audit)
	m.appMode = true
	m.guiMode = true
	m.viewingGUI = true
	m.guiLive = true
	m.showPalette = false
	m.showInspector = false
	m.showLog = false
	m.status = "tab moves · enter presses · q quits"
	doc.Current().EnsureGUI()
	return m
}

// Init starts the background work the editor needs.
//
// The engine listener is armed here and re-armed on every event received; a
// Bubble Tea channel subscription that forgets to re-arm silently delivers
// exactly one message and then goes quiet.
func (m Model) Init() tea.Cmd {
	return tea.Batch(
		listenEngine(m.runner),
		autosaveTick(),
	)
}

// --- messages ---

type engineMsg struct{ ev any }
type tickMsg time.Time
type autosaveMsg time.Time
type statusMsg string
type errMsg struct{ err error }

func listenEngine(r *engine.Runner) tea.Cmd {
	return func() tea.Msg {
		return engineMsg{ev: <-r.Events()}
	}
}

func frameTick() tea.Cmd {
	return tea.Tick(frameInterval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func autosaveTick() tea.Cmd {
	return tea.Tick(autosaveInterval, func(t time.Time) tea.Msg { return autosaveMsg(t) })
}

// --- helpers ---

func (m *Model) ws() *graph.Workspace { return m.doc.Current() }

func (m *Model) reindex() {
	m.index = canvas.BuildIndex(m.ws(), registry.Get)
	m.cache.dirty = true
}

func (m *Model) touch() {
	m.dirty = true
	m.reindex()
}

// beginEdit records the workspace before a change, for undo. It is called at
// each mutating site rather than inferred by diffing every frame: during a drag
// that would serialise the graph on every reported mouse motion.
func (m *Model) beginEdit() { m.hist.begin(m.ws()) }

// finishEdit closes an open edit once the gesture producing it is over.
//
// Drags are deliberately left open until the button comes up, so moving five
// nodes across the canvas is one undo step rather than one per motion event.
func (m *Model) finishEdit() {
	switch m.mode {
	case ModeDragNode, ModeDragWire, ModePan, ModeSelect:
		return
	}
	m.hist.finish(m.ws())
}

// runnable reports whether the host provides everything a node type needs.
func (m *Model) runnable(def *registry.NodeDef) bool {
	for _, c := range def.Requires {
		if !m.caps.Has(c) {
			return false
		}
	}
	return true
}

func (m *Model) statusOf(id graph.NodeID) canvas.Status {
	return m.statuses[id]
}

// layout divides the terminal between the panels.
//
// The canvas takes whatever is left, and panels are dropped rather than
// squeezed when the terminal is small: an 80-column SSH session is better
// served by a usable canvas than by three unreadable slivers.
func (m *Model) layout() {
	const (
		paletteW   = 22
		inspectorW = 30
		logH       = 8
		topH       = 1
		statusH    = 1
	)

	left, right, bottom := 0, 0, 0
	if m.showPalette && m.w >= 70 {
		// The rail is the palette's own index: two-letter category codes down
		// the screen edge. It only appears when the window is wide enough to
		// spare the columns, since the canvas is what they come out of.
		m.railW = 0
		if m.w >= 90 {
			m.railW = railWidth()
		}
		left = paletteW + m.railW
	} else {
		m.railW = 0
	}
	if m.showInspector && m.w >= 100 {
		right = inspectorW
	}
	if m.showLog && m.h >= 20 {
		bottom = logH
	}

	m.canvasRect = canvas.Rect{
		X: left,
		Y: topH,
		W: m.w - left - right,
		H: m.h - topH - statusH - bottom,
	}
	if m.canvasRect.W < 1 {
		m.canvasRect.W = 1
	}
	if m.canvasRect.H < 1 {
		m.canvasRect.H = 1
	}

	// The log panel spends one row on its heading, so the viewport gets the
	// rest. Handing it the full height would push the status bar off screen.
	m.logvp.Width = m.w
	m.logvp.Height = 0
	if bottom > 0 {
		m.logvp.Height = bottom - 1
	}
	m.cache.dirty = true

	// The log lays itself out in columns against the current width, so a
	// resize has to re-render it rather than leave yesterday's arithmetic on
	// screen.
	m.refreshLog()
}

// paletteRect returns the palette panel's screen region, or an empty rect when
// the panel is not showing. Deriving both side panels from the canvas rect
// keeps a single source of truth for the layout, so hit-testing and drawing
// cannot disagree about where a panel is.
func (m *Model) paletteRect() canvas.Rect {
	if m.canvasRect.X <= 0 {
		return canvas.Rect{}
	}
	return canvas.Rect{
		X: m.railW,
		Y: m.canvasRect.Y,
		W: m.canvasRect.X - m.railW,
		H: m.canvasRect.H,
	}
}

// paletteRailRect is the strip of category codes at the screen edge. It is
// empty when the window is too narrow to spare the columns.
func (m *Model) paletteRailRect() canvas.Rect {
	if m.railW <= 0 || m.canvasRect.X <= 0 {
		return canvas.Rect{}
	}
	return canvas.Rect{X: 0, Y: m.canvasRect.Y, W: m.railW, H: m.canvasRect.H}
}

// inspectorRect returns the inspector panel's screen region.
func (m *Model) inspectorRect() canvas.Rect {
	w := m.w - m.canvasRect.Right()
	if w <= 0 {
		return canvas.Rect{}
	}
	return canvas.Rect{X: m.canvasRect.Right(), Y: m.canvasRect.Y, W: w, H: m.canvasRect.H}
}

// fit frames the whole graph in the viewport, picking the closest zoom level
// that shows everything.
func (m *Model) fit() {
	ws := m.ws()
	if len(ws.Nodes) == 0 {
		m.cam = canvas.Camera{X: 0, Y: 0, Zoom: 1}
		m.cache.dirty = true
		return
	}

	minX, minY := 1<<30, 1<<30
	maxX, maxY := -(1 << 30), -(1 << 30)
	for _, n := range ws.Nodes {
		r, ok := m.index.Rect(n.ID)
		if !ok {
			continue
		}
		minX = min(minX, r.X)
		minY = min(minY, r.Y)
		maxX = max(maxX, r.Right())
		maxY = max(maxY, r.Bottom())
	}
	if minX > maxX {
		return
	}

	needW, needH := maxX-minX, maxY-minY
	m.cam.Zoom = 0
	for z := range canvas.ZoomDivisors {
		d := canvas.ZoomDivisors[z]
		if needW/d <= m.canvasRect.W && needH/d <= m.canvasRect.H {
			m.cam.Zoom = z
			break
		}
		m.cam.Zoom = z
	}
	m.cam.CenterOn((minX+maxX)/2, (minY+maxY)/2, m.canvasRect)
	m.cache.dirty = true
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

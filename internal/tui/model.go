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

var frameInterval = 33 * time.Millisecond

const autosaveInterval = 5 * time.Minute

type dragState struct {
	baseWX, baseWY int
	starts         map[graph.NodeID][2]int

	bandWX, bandWY int

	fromNode  graph.NodeID
	fromPort  string
	fromInput bool
	portType  registry.PortType

	panWX, panWY int

	cursor canvas.Point
}

type Model struct {
	ctx context.Context

	w, h  int
	ready bool

	doc   *graph.Document
	dirty bool

	cam    canvas.Camera
	index  *canvas.Index
	sel    map[graph.NodeID]bool
	cursor graph.NodeID

	selWire *graph.Wire

	selNote string

	mode Mode
	drag dragState
	keys keyMap

	railW int

	showPalette   bool
	showInspector bool
	showLog       bool
	showGrid      bool

	guiMode    bool
	viewingGUI bool
	guiLive    bool

	appMode bool

	guiSel   string
	guiFocus string
	guiEdit  string

	guiSidebar    int
	guiSideScroll int
	guiScrollX    int
	guiScrollY    int

	guiDragging bool
	guiGrabX    int
	guiGrabY    int
	palette     *paletteState
	inspector   inspectorState
	logvp       viewport.Model
	logEntries  []logEntry
	logRendered []string

	canvasRect canvas.Rect

	caps     *probe.Info
	runner   *engine.Runner
	audit    *engine.Audit
	running  bool
	statuses map[graph.NodeID]canvas.Status

	lastRun *runOutcome

	cache           *renderCache
	renderScheduled bool
	frame           int

	hist *history
	clip *clipboard

	choices *choiceCache

	snap bool

	status string
	err    error
}

type renderCache struct {
	canvas string
	dirty  bool
}

type runOutcome struct {
	results  map[string]any
	err      error
	duration time.Duration

	problems []engine.Problem
	checked  bool
	blocked  bool
}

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

func (m Model) Init() tea.Cmd {
	return tea.Batch(
		listenEngine(m.runner),
		autosaveTick(),
	)
}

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

func (m *Model) ws() *graph.Workspace { return m.doc.Current() }

func (m *Model) reindex() {
	m.index = canvas.BuildIndex(m.ws(), registry.Get)
	m.cache.dirty = true
}

func (m *Model) touch() {
	m.dirty = true
	m.reindex()
}

func (m *Model) beginEdit() { m.hist.begin(m.ws()) }

func (m *Model) finishEdit() {
	switch m.mode {
	case ModeDragNode, ModeDragWire, ModePan, ModeSelect:
		return
	}
	m.hist.finish(m.ws())
}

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

	m.logvp.Width = m.w
	m.logvp.Height = 0
	if bottom > 0 {
		m.logvp.Height = bottom - 1
	}
	m.cache.dirty = true

	m.refreshLog()
}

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

func (m *Model) paletteRailRect() canvas.Rect {
	if m.railW <= 0 || m.canvasRect.X <= 0 {
		return canvas.Rect{}
	}
	return canvas.Rect{X: 0, Y: m.canvasRect.Y, W: m.railW, H: m.canvasRect.H}
}

func (m *Model) inspectorRect() canvas.Rect {
	w := m.w - m.canvasRect.Right()
	if w <= 0 {
		return canvas.Rect{}
	}
	return canvas.Rect{X: m.canvasRect.Right(), Y: m.canvasRect.Y, W: w, H: m.canvasRect.H}
}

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

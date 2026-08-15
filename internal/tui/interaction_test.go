package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Das-L1/loom/internal/canvas"
	"github.com/Das-L1/loom/internal/engine"
	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/registry"

	_ "github.com/Das-L1/loom/internal/nodes/script"
)

func send(t *testing.T, m Model, msg tea.Msg) (Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	return next.(Model), cmd
}

func press(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func mouse(x, y int, action tea.MouseAction, button tea.MouseButton) tea.MouseMsg {
	return tea.MouseMsg(tea.MouseEvent{X: x, Y: y, Action: action, Button: button})
}

func mouseShift(x, y int, action tea.MouseAction, button tea.MouseButton) tea.MouseMsg {
	return tea.MouseMsg(tea.MouseEvent{X: x, Y: y, Action: action, Button: button, Shift: true})
}

func screenOf(m Model, wx, wy int) (int, int) {
	return m.cam.WorldToScreen(wx, wy, m.canvasRect)
}

func TestQuitOnCleanDocument(t *testing.T) {
	m := newTestModel(t, 120, 36)
	m.dirty = false

	_, cmd := send(t, m, press("q"))
	if cmd == nil {
		t.Fatal("q on a clean document produced no command")
	}
	if msg := cmd(); msg != tea.Quit() {
		t.Fatalf("q produced %T, want the quit message", msg)
	}
}

func TestQuitOnDirtyDocumentAsksFirst(t *testing.T) {
	m := newTestModel(t, 120, 36)
	m.dirty = true

	m, cmd := send(t, m, press("q"))
	if cmd != nil {
		t.Fatal("q on a dirty document quit without asking")
	}
	if m.mode != ModeConfirmQuit {
		t.Fatalf("mode is %v, want the quit confirmation", m.mode)
	}

	m, _ = send(t, m, press("n"))
	if m.mode != ModeNormal {
		t.Fatalf("declining the quit left mode %v", m.mode)
	}
}

func TestClickSelectsNodeAndStartsDrag(t *testing.T) {
	m := newTestModel(t, 140, 40)
	m.cam.Zoom = 0

	target := m.ws().Nodes[0]

	sx, sy := screenOf(m, target.X+6, target.Y)

	m, _ = send(t, m, mouse(sx, sy, tea.MouseActionPress, tea.MouseButtonLeft))

	if m.cursor != target.ID {
		t.Fatalf("clicking the node focused %q, want %q", m.cursor, target.ID)
	}
	if !m.sel[target.ID] {
		t.Error("clicking the node did not select it")
	}
	if m.mode != ModeDragNode {
		t.Fatalf("mode is %v, want a node drag", m.mode)
	}
}

func TestDraggingMovesNodeWithoutJumping(t *testing.T) {
	m := newTestModel(t, 140, 40)
	m.cam.Zoom = 0

	target := m.ws().Nodes[0]
	startX, startY := target.X, target.Y

	sx, sy := screenOf(m, target.X+6, target.Y+1)
	m, _ = send(t, m, mouse(sx, sy, tea.MouseActionPress, tea.MouseButtonLeft))
	m, _ = send(t, m, mouse(sx+10, sy+3, tea.MouseActionMotion, tea.MouseButtonLeft))

	moved := m.ws().Node(target.ID)
	wantX, wantY := startX+10*m.cam.Div(), startY+3*m.cam.Div()
	if moved.X != wantX || moved.Y != wantY {
		t.Fatalf("node moved to (%d,%d), want (%d,%d)", moved.X, moved.Y, wantX, wantY)
	}

	m, _ = send(t, m, mouse(sx+10, sy+3, tea.MouseActionRelease, tea.MouseButtonLeft))
	if m.mode != ModeNormal {
		t.Errorf("release left mode %v", m.mode)
	}
	if !m.dirty {
		t.Error("moving a node did not mark the document dirty")
	}
}

func TestDraggingEmptyCanvasPans(t *testing.T) {
	m := newTestModel(t, 140, 40)

	sx, sy := m.canvasRect.X+m.canvasRect.W-3, m.canvasRect.Bottom()-2
	before := m.cam

	m, _ = send(t, m, mouse(sx, sy, tea.MouseActionPress, tea.MouseButtonLeft))
	if m.mode != ModePan {
		t.Fatalf("mode is %v, want a pan", m.mode)
	}

	m, _ = send(t, m, mouse(sx-5, sy-2, tea.MouseActionMotion, tea.MouseButtonLeft))
	if m.cam.X == before.X && m.cam.Y == before.Y {
		t.Fatal("dragging empty canvas did not move the camera")
	}

	wx, wy := m.cam.ScreenToWorld(sx-5, sy-2, m.canvasRect)
	if wx != m.drag.panWX || wy != m.drag.panWY {
		t.Fatalf("grabbed world point drifted to (%d,%d), want (%d,%d)",
			wx, wy, m.drag.panWX, m.drag.panWY)
	}
}

func TestWheelZoomsAroundThePointer(t *testing.T) {
	m := newTestModel(t, 140, 40)
	m.cam.Zoom = 1

	sx, sy := m.canvasRect.X+20, m.canvasRect.Y+10
	wantX, wantY := m.cam.ScreenToWorld(sx, sy, m.canvasRect)

	m, _ = send(t, m, mouse(sx, sy, tea.MouseActionPress, tea.MouseButtonWheelUp))

	if m.cam.Zoom != 0 {
		t.Fatalf("wheel up moved to zoom %d, want 0", m.cam.Zoom)
	}
	gotX, gotY := m.cam.ScreenToWorld(sx, sy, m.canvasRect)
	if gotX != wantX || gotY != wantY {
		t.Fatalf("world point under pointer moved to (%d,%d), want (%d,%d)", gotX, gotY, wantX, wantY)
	}
}

func TestDragBetweenPortsCreatesAWire(t *testing.T) {
	m := newTestModel(t, 160, 44)
	m.cam.Zoom = 0

	ws := m.ws()

	var logNode, numNode *graph.Node
	for _, n := range ws.Nodes {
		switch n.Type {
		case "core.log":
			logNode = n
		case "core.number":
			numNode = n
		}
	}
	if logNode == nil || numNode == nil {
		t.Fatal("sample graph is missing the nodes this test needs")
	}

	numDef, _ := registry.Get(numNode.Type)
	logDef, _ := registry.Get(logNode.Type)

	src, ok := canvas.OutputAnchor(numNode, numDef, "value")
	if !ok {
		t.Fatal("no output anchor on the number node")
	}
	dst, ok := canvas.InputAnchor(logNode, logDef, "text")
	if !ok {
		t.Fatal("no input anchor on the log node")
	}

	before := len(ws.Wires)

	psx, psy := screenOf(m, src.X, src.Y)
	m, _ = send(t, m, mouse(psx, psy, tea.MouseActionPress, tea.MouseButtonLeft))
	if m.mode != ModeDragWire {
		t.Fatalf("pressing a port gave mode %v, want a wire drag", m.mode)
	}

	dsx, dsy := screenOf(m, dst.X, dst.Y)
	m, _ = send(t, m, mouse(dsx, dsy, tea.MouseActionMotion, tea.MouseButtonLeft))
	m, _ = send(t, m, mouse(dsx, dsy, tea.MouseActionRelease, tea.MouseButtonLeft))

	if got := len(m.ws().Wires); got != before+1 {
		t.Fatalf("wire count is %d, want %d — status was %q", got, before+1, m.status)
	}

	src2, connected := m.ws().SourceOf(graph.Endpoint{Node: logNode.ID, Port: "text"})
	if !connected {
		t.Fatal("the log node's text input has no source")
	}
	if src2.Node != numNode.ID || src2.Port != "value" {
		t.Fatalf("wire runs from %s, want %s.value", src2, numNode.ID)
	}
}

func TestIncompatiblePortsDoNotConnect(t *testing.T) {
	m := newTestModel(t, 160, 44)
	m.cam.Zoom = 0

	ws := m.ws()
	var trigger, logNode *graph.Node
	for _, n := range ws.Nodes {
		switch n.Type {
		case "core.trigger.manual":
			trigger = n
		case "core.log":
			logNode = n
		}
	}
	trigDef, _ := registry.Get(trigger.Type)
	logDef, _ := registry.Get(logNode.Type)

	src, _ := canvas.OutputAnchor(trigger, trigDef, "action")
	dst, _ := canvas.InputAnchor(logNode, logDef, "text")

	before := len(ws.Wires)

	psx, psy := screenOf(m, src.X, src.Y)
	dsx, dsy := screenOf(m, dst.X, dst.Y)
	m, _ = send(t, m, mouse(psx, psy, tea.MouseActionPress, tea.MouseButtonLeft))
	m, _ = send(t, m, mouse(dsx, dsy, tea.MouseActionRelease, tea.MouseButtonLeft))

	if got := len(m.ws().Wires); got != before {
		t.Fatalf("an action output was wired into a data input (wires %d -> %d)", before, got)
	}
}

func TestActionInputAcceptsSeveralSources(t *testing.T) {
	ws := graph.NewWorkspace("fanin")
	a := ws.AddNode(&graph.Node{Type: "core.trigger.manual", X: 0, Y: 0})
	b := ws.AddNode(&graph.Node{Type: "core.trigger.manual", X: 0, Y: 20})
	c := ws.AddNode(&graph.Node{Type: "core.log", X: 40, Y: 10})

	ws.Connect(graph.Endpoint{Node: a.ID, Port: "action"}, graph.Endpoint{Node: c.ID, Port: "action"})
	ws.Connect(graph.Endpoint{Node: b.ID, Port: "action"}, graph.Endpoint{Node: c.ID, Port: "action"})

	if len(ws.Wires) != 2 {
		t.Fatalf("action input kept %d wires, want 2", len(ws.Wires))
	}
}

func TestDataInputKeepsOnlyTheNewestSource(t *testing.T) {
	ws := graph.NewWorkspace("replace")
	n1 := ws.AddNode(&graph.Node{Type: "core.number", X: 0, Y: 0})
	n2 := ws.AddNode(&graph.Node{Type: "core.number", X: 0, Y: 20})
	lg := ws.AddNode(&graph.Node{Type: "core.log", X: 40, Y: 10})

	to := graph.Endpoint{Node: lg.ID, Port: "text"}
	ws.Connect(graph.Endpoint{Node: n1.ID, Port: "value"}, to)
	ws.Disconnect(to)
	ws.Connect(graph.Endpoint{Node: n2.ID, Port: "value"}, to)

	if len(ws.Wires) != 1 {
		t.Fatalf("data input kept %d wires, want 1", len(ws.Wires))
	}
	src, _ := ws.SourceOf(to)
	if src.Node != n2.ID {
		t.Fatalf("data input kept the old source %s", src.Node)
	}
}

func TestPaletteSearchAndInsert(t *testing.T) {
	m := newTestModel(t, 140, 40)
	before := len(m.ws().Nodes)

	m, _ = send(t, m, press("a"))
	if m.mode != ModePalette {
		t.Fatalf("mode is %v, want the palette", m.mode)
	}

	for _, r := range "snapshot" {
		m, _ = send(t, m, press(string(r)))
	}
	sel := m.palette.selected()
	if sel == nil {
		t.Fatal("searching for \"snapshot\" selected nothing")
	}

	m, _ = send(t, m, press("enter"))
	if got := len(m.ws().Nodes); got != before+1 {
		t.Fatalf("node count is %d, want %d", got, before+1)
	}
	if m.mode != ModeNormal {
		t.Errorf("inserting left mode %v", m.mode)
	}

	added := m.ws().Node(m.cursor)
	if added == nil || added.Type != sel.Type {
		t.Fatalf("added node is %v, want type %s", added, sel.Type)
	}

	if len(sel.Options) > 0 && len(added.Options) == 0 {
		t.Error("inserted node has no option defaults")
	}
}

func TestWheelScrollsPaletteInsteadOfZooming(t *testing.T) {
	m := newTestModel(t, 140, 40)
	r := m.paletteRect()
	if r.W == 0 {
		t.Fatal("palette is not showing at this size")
	}

	zoomBefore := m.cam.Zoom
	x, y := r.X+2, r.Y+3

	m, _ = send(t, m, mouse(x, y, tea.MouseActionPress, tea.MouseButtonWheelDown))
	if m.palette.scroll == 0 {
		t.Fatal("wheel over the palette did not scroll it")
	}
	if m.cam.Zoom != zoomBefore {
		t.Fatalf("wheel over the palette changed canvas zoom to %d", m.cam.Zoom)
	}

	down := m.palette.scroll
	m, _ = send(t, m, mouse(x, y, tea.MouseActionPress, tea.MouseButtonWheelUp))
	if m.palette.scroll >= down {
		t.Fatalf("wheel up did not scroll back (%d then %d)", down, m.palette.scroll)
	}
}

func TestPaletteScrollClampsAtBothEnds(t *testing.T) {
	m := newTestModel(t, 140, 40)
	r := m.paletteRect()
	visible := innerRows(r.H)

	for i := 0; i < 200; i++ {
		m.palette.scrollBy(3, visible)
	}
	if got, want := m.palette.scroll, m.palette.maxScroll(visible); got != want {
		t.Fatalf("scrolled to %d, want a maximum of %d", got, want)
	}

	for i := 0; i < 200; i++ {
		m.palette.scrollBy(-3, visible)
	}
	if m.palette.scroll != 0 {
		t.Fatalf("scrolled up to %d, want 0", m.palette.scroll)
	}
}

func TestWheelOverCanvasStillZooms(t *testing.T) {
	m := newTestModel(t, 140, 40)
	before := m.palette.scroll

	m, _ = send(t, m, mouse(m.canvasRect.X+5, m.canvasRect.Y+5, tea.MouseActionPress, tea.MouseButtonWheelUp))
	if m.cam.Zoom != 0 {
		t.Fatalf("wheel over the canvas gave zoom %d, want 0", m.cam.Zoom)
	}
	if m.palette.scroll != before {
		t.Error("wheel over the canvas scrolled the palette")
	}
}

func TestPaletteClickAddsTheRowUnderThePointer(t *testing.T) {
	m := newTestModel(t, 140, 40)
	r := m.paletteRect()
	visible := innerRows(r.H)
	m.palette.scrollBy(5, visible)

	var wantDef *registry.NodeDef
	var clickY int
	for y := r.Y + 1; y < r.Bottom()-1; y++ {
		if def := m.palette.rowAt(y, r); def != nil {
			wantDef, clickY = def, y
			break
		}
	}
	if wantDef == nil {
		t.Fatal("no palette entry visible to click")
	}

	before := len(m.ws().Nodes)
	m, _ = send(t, m, mouse(r.X+3, clickY, tea.MouseActionPress, tea.MouseButtonLeft))

	if got := len(m.ws().Nodes); got != before+1 {
		t.Fatalf("node count is %d, want %d", got, before+1)
	}
	if added := m.ws().Node(m.cursor); added == nil || added.Type != wantDef.Type {
		t.Fatalf("clicking added %v, want type %s", added, wantDef.Type)
	}
}

func TestPaletteBorderClicksAddNothing(t *testing.T) {
	m := newTestModel(t, 140, 40)
	r := m.paletteRect()
	before := len(m.ws().Nodes)

	for _, y := range []int{r.Y, r.Bottom() - 1} {
		m, _ = send(t, m, mouse(r.X+3, y, tea.MouseActionPress, tea.MouseButtonLeft))
	}
	if got := len(m.ws().Nodes); got != before {
		t.Fatalf("clicking the palette border added %d node(s)", got-before)
	}
}

func TestClickBelowPaletteIsNotAPaletteClick(t *testing.T) {
	m := newTestModel(t, 140, 40)
	r := m.paletteRect()
	before := len(m.ws().Nodes)

	m, _ = send(t, m, mouse(r.X+3, r.Bottom()+1, tea.MouseActionPress, tea.MouseButtonLeft))

	if got := len(m.ws().Nodes); got != before {
		t.Fatalf("a click below the palette added %d node(s)", got-before)
	}
}

func TestScriptNodeGetsPortsFromItsCode(t *testing.T) {
	m := newTestModel(t, 140, 40)

	def, ok := registry.Get("script.python")
	if !ok {
		t.Fatal("the python script node is not registered")
	}
	m.addNode(def)

	n := m.ws().Node(m.cursor)
	if n == nil {
		t.Fatal("node was not added")
	}

	if len(n.DynIn) == 0 {
		t.Fatal("script node has no detected inputs")
	}
	if _, ok := n.Input(def, "name"); !ok {
		t.Errorf("no input for inp[\"name\"]; got %v", portIDs(n.DynIn))
	}
	for _, want := range []string{"greeting", "length"} {
		if _, ok := n.Output(def, want); !ok {
			t.Errorf("no output for out[%q]; got %v", want, portIDs(n.DynOut))
		}
	}

	if _, ok := n.Input(def, "action"); !ok {
		t.Error("script node lost its action input")
	}
}

func TestRewritingScriptPrunesWiresToVanishedPorts(t *testing.T) {
	m := newTestModel(t, 140, 40)

	pyDef, _ := registry.Get("script.python")
	m.addNode(pyDef)
	script := m.ws().Node(m.cursor)

	lg := m.ws().AddNode(&graph.Node{Type: "core.log", X: script.X + 60, Y: script.Y})
	m.ws().Connect(
		graph.Endpoint{Node: script.ID, Port: "greeting"},
		graph.Endpoint{Node: lg.ID, Port: "text"})

	if _, ok := m.ws().SourceOf(graph.Endpoint{Node: lg.ID, Port: "text"}); !ok {
		t.Fatal("test setup failed to create the wire")
	}

	script.Options["code"] = `out["other"] = 1`
	m.reshape(script.ID)

	if _, ok := script.Output(pyDef, "greeting"); ok {
		t.Error("the removed output is still a port")
	}
	if _, ok := script.Output(pyDef, "other"); !ok {
		t.Error("the new output did not appear")
	}
	if _, ok := m.ws().SourceOf(graph.Endpoint{Node: lg.ID, Port: "text"}); ok {
		t.Error("a wire to a port that no longer exists survived the rewrite")
	}
}

func portIDs(ps []registry.Port) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.ID
	}
	return out
}

func TestRunResultsOpenThePopup(t *testing.T) {
	m := newTestModel(t, 120, 36)

	m, _ = send(t, m, engineMsg{ev: engine.RunFinished{
		Run:      "test",
		Duration: 1500 * time.Millisecond,
		Results:  map[string]any{"summary": "6 of 8 running", "busiest": "ollama"},
	}})

	if m.mode != ModeResult {
		t.Fatalf("mode is %v, want the result popup", m.mode)
	}

	out := m.View()
	for _, want := range []string{"summary", "6 of 8 running", "busiest", "ollama"} {
		if !strings.Contains(out, want) {
			t.Errorf("popup does not show %q", want)
		}
	}

	m, _ = send(t, m, press("x"))
	if m.mode != ModeNormal {
		t.Fatalf("a key did not dismiss the popup (mode %v)", m.mode)
	}
	m, _ = send(t, m, press("R"))
	if m.mode != ModeResult {
		t.Fatal("R did not reopen the last result")
	}
}

func TestFailedRunPopupShowsTheError(t *testing.T) {
	m := newTestModel(t, 120, 36)

	m, _ = send(t, m, engineMsg{ev: engine.RunFinished{
		Run: "test",
		Err: errors.New("container 102 refused to start"),
	}})

	out := m.View()
	if !strings.Contains(out, "failed") {
		t.Error("popup does not say the run failed")
	}
	if !strings.Contains(out, "refused to start") {
		t.Error("popup does not carry the error text")
	}
}

func TestPopupKeepsTheFrameSize(t *testing.T) {
	for _, size := range []struct{ w, h int }{{80, 24}, {120, 36}, {200, 50}} {
		m := newTestModel(t, size.w, size.h)
		m, _ = send(t, m, engineMsg{ev: engine.RunFinished{
			Run:     "test",
			Results: map[string]any{"a": strings.Repeat("long value ", 20)},
		}})

		lines := strings.Split(m.View(), "\n")
		if len(lines) != size.h {
			t.Errorf("%dx%d: popup frame has %d lines, want %d", size.w, size.h, len(lines), size.h)
		}
		for i, l := range lines {
			if got := lipgloss.Width(l); got > size.w {
				t.Errorf("%dx%d: popup line %d is %d wide, want at most %d", size.w, size.h, i, got, size.w)
			}
		}
	}
}

func TestInspectorDoesNotSwallowEditorKeys(t *testing.T) {
	m := newTestModel(t, 140, 40)

	m, _ = send(t, m, press("tab"))
	m, _ = send(t, m, press("enter"))
	if m.mode != ModeInspect {
		t.Fatalf("mode is %v, want the inspector", m.mode)
	}

	m, _ = send(t, m, press("a"))
	if m.mode != ModePalette {
		t.Fatalf("a in the inspector gave mode %v, want the palette", m.mode)
	}
	m, _ = send(t, m, press("esc"))

	m, _ = send(t, m, press("tab"))
	m, _ = send(t, m, press("enter"))
	before := m.showLog
	m, _ = send(t, m, press("o"))
	if m.showLog == before {
		t.Error("o in the inspector did not toggle the log panel")
	}
}

func TestInspectorConsumesKeysWhileTyping(t *testing.T) {
	m := newTestModel(t, 140, 40)

	m, _ = send(t, m, press("tab"))
	m, _ = send(t, m, press("enter"))
	m, _ = send(t, m, press("enter"))
	if !m.inspector.editing {
		t.Fatal("enter did not open the field for editing")
	}

	m, _ = send(t, m, press("a"))
	if m.mode == ModePalette {
		t.Fatal("typing a into a text field opened the palette")
	}
	if !strings.Contains(m.inspector.input.Value(), "a") {
		t.Errorf("the typed character did not reach the field (value %q)", m.inspector.input.Value())
	}
}

func TestCodeEditReturnsToAUsableEditor(t *testing.T) {
	m := newTestModel(t, 140, 40)

	pyDef, _ := registry.Get("script.python")
	m.addNode(pyDef)
	node := m.ws().Node(m.cursor)

	m.mode = ModeInspect
	m.inspector = newInspector(node, pyDef)

	tmp := filepath.Join(t.TempDir(), "edited.py")
	if err := os.WriteFile(tmp, []byte(`out["fresh"] = inp["seed"]`), 0o600); err != nil {
		t.Fatal(err)
	}

	m, _ = send(t, m, codeEdited{
		node:  node.ID,
		field: field{kind: fieldOption, id: "code", name: "Code", optKind: registry.OptCode},
		path:  tmp,
	})

	if _, ok := node.Output(pyDef, "fresh"); !ok {
		t.Errorf("ports did not follow the edited code; outputs %v", portIDs(node.DynOut))
	}

	if m.mode != ModeNormal {
		t.Fatalf("after editing code, mode is %v, want normal", m.mode)
	}

	m, _ = send(t, m, press("a"))
	if m.mode != ModePalette {
		t.Fatalf("after editing code, a gave mode %v — the editor is stuck", m.mode)
	}
	m, _ = send(t, m, press("esc"))

	m, cmd := send(t, m, press("enter"))
	if cmd != nil {
		t.Fatal("enter after returning from $EDITOR relaunched the external editor")
	}
	if m.mode != ModeInspect {
		t.Fatalf("enter opened %v, want the inspector", m.mode)
	}
}

func TestPaletteUnfocusClearsTheFilter(t *testing.T) {
	m := newTestModel(t, 140, 40)

	m, _ = send(t, m, press("a"))
	for _, r := range "snapshot" {
		m, _ = send(t, m, press(string(r)))
	}
	filtered := len(m.palette.rows)

	m, _ = send(t, m, press("esc"))
	if m.palette.query != "" {
		t.Fatalf("query survived esc: %q", m.palette.query)
	}
	if got := len(m.palette.rows); got <= filtered {
		t.Fatalf("palette still shows %d rows after esc, want the unfiltered list back", got)
	}
}

func TestRunStartsFromTheTriggerNotTheSelection(t *testing.T) {
	m := newTestModel(t, 140, 40)

	var trigger, logNode *graph.Node
	for _, n := range m.ws().Nodes {
		switch n.Type {
		case "core.trigger.manual":
			trigger = n
		case "core.log":
			logNode = n
		}
	}
	if trigger == nil || logNode == nil {
		t.Fatal("sample graph is missing the nodes this test needs")
	}

	m.cursor = logNode.ID
	m.sel = map[graph.NodeID]bool{logNode.ID: true}

	cmd := m.startRun()
	if cmd != nil {
		if msg, ok := cmd().(statusMsg); ok {
			t.Fatalf("run refused to start: %s", string(msg))
		}
	}

	for i := 0; i < 50 && !m.runner.Running(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case ev := <-m.runner.Events():
		started, ok := ev.(engine.RunStarted)
		if !ok {
			t.Fatalf("first event was %T, want RunStarted", ev)
		}
		if started.Start != trigger.ID {
			t.Fatalf("run started at %s, want the trigger %s", started.Start, trigger.ID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no run started")
	}
	m.runner.Cancel()
}

func TestHintsFollowTheMode(t *testing.T) {
	m := newTestModel(t, 140, 40)

	if got := m.hints(); !strings.Contains(got, "add node") {
		t.Errorf("normal hints are %q", got)
	}

	m.mode = ModeInspect
	if got := m.hints(); !strings.Contains(got, "esc") || strings.Contains(got, "add node") {
		t.Errorf("inspector hints are %q, want inspector keys", got)
	}

	m.mode = ModePalette
	if got := m.hints(); !strings.Contains(got, "filter") {
		t.Errorf("palette hints are %q", got)
	}

	m.mode = ModeResult
	if got := m.hints(); !strings.Contains(got, "dismiss") {
		t.Errorf("result hints are %q", got)
	}
}

func TestClickSelectsWireAndDeleteRemovesIt(t *testing.T) {
	m := newTestModel(t, 140, 40)
	m.cam.Zoom = 0

	ws := m.ws()
	if len(ws.Wires) == 0 {
		t.Fatal("sample graph has no wires")
	}
	wire := ws.Wires[0]

	srcNode := ws.Node(wire.From.Node)
	dstNode := ws.Node(wire.To.Node)
	srcDef, _ := registry.Get(srcNode.Type)
	dstDef, _ := registry.Get(dstNode.Type)
	src, ok := canvas.OutputAnchor(srcNode, srcDef, wire.From.Port)
	if !ok {
		t.Fatal("no anchor for the wire's source port")
	}
	dst, ok := canvas.InputAnchor(dstNode, dstDef, wire.To.Port)
	if !ok {
		t.Fatal("no anchor for the wire's target port")
	}

	midX := src.X + (dst.X-src.X)/2
	if midX <= srcNode.X+20 {
		t.Skipf("sample wire has no exposed run (src %d, dst %d)", src.X, dst.X)
	}

	sx, sy := screenOf(m, midX, src.Y)
	m, _ = send(t, m, mouse(sx, sy, tea.MouseActionPress, tea.MouseButtonLeft))

	if m.selWire == nil {
		t.Fatal("clicking the wire did not select it")
	}
	if *m.selWire != wire {
		t.Fatalf("selected wire is %v, want %v", *m.selWire, wire)
	}

	m, _ = send(t, m, mouse(sx, sy, tea.MouseActionRelease, tea.MouseButtonLeft))

	before := len(m.ws().Wires)
	m, _ = send(t, m, press("d"))
	if got := len(m.ws().Wires); got != before-1 {
		t.Fatalf("wire count is %d, want %d", got, before-1)
	}
	for _, w := range m.ws().Wires {
		if w == wire {
			t.Fatal("the clicked wire survived deletion")
		}
	}
	if m.selWire != nil {
		t.Error("deleting the wire left it selected")
	}
}

func TestClickingEmptyCanvasDeselectsWire(t *testing.T) {
	m := newTestModel(t, 140, 40)
	m.cam.Zoom = 0

	wire := m.ws().Wires[0]
	m.selWire = &wire

	sx, sy := m.canvasRect.X+m.canvasRect.W-3, m.canvasRect.Bottom()-2
	m, _ = send(t, m, mouse(sx, sy, tea.MouseActionPress, tea.MouseButtonLeft))

	if m.selWire != nil {
		t.Fatal("a click on empty canvas left the wire selected")
	}
}

func TestShiftDragSelectsAndDeletesAGroup(t *testing.T) {
	m := newTestModel(t, 160, 44)
	m.cam.Zoom = 0

	ws := m.ws()
	if len(ws.Nodes) < 2 {
		t.Fatal("sample graph needs at least two nodes for a group test")
	}

	first, ok := m.index.Rect(ws.Nodes[0].ID)
	if !ok {
		t.Fatal("first node is not in the index")
	}
	last, ok := m.index.Rect(ws.Nodes[len(ws.Nodes)-1].ID)
	if !ok {
		t.Fatal("last node is not in the index")
	}

	var x0, y0 int
	found := false
	for off := 3; off <= 12; off++ {
		candX, candY := first.X-off, first.Y-off
		if m.index.At(candX, candY) != nil {
			continue
		}
		sx, sy := screenOf(m, candX, candY)
		if !m.canvasRect.Contains(sx, sy) {
			continue
		}
		x0, y0, found = sx, sy, true
		break
	}
	if !found {
		t.Skip("no empty space near the first node to anchor a band")
	}
	x1, y1 := screenOf(m, last.Right()+2, last.Bottom()+2)

	m, _ = send(t, m, mouseShift(x0, y0, tea.MouseActionPress, tea.MouseButtonLeft))
	if m.mode != ModeSelect {
		t.Fatalf("shift+press on empty space gave mode %v, want a band", m.mode)
	}
	m, _ = send(t, m, mouseShift(x1, y1, tea.MouseActionMotion, tea.MouseButtonLeft))
	m, _ = send(t, m, mouseShift(x1, y1, tea.MouseActionRelease, tea.MouseButtonLeft))

	if m.mode != ModeNormal {
		t.Fatalf("release left mode %v", m.mode)
	}
	if got := len(m.sel); got < 2 {
		t.Fatalf("band selected %d node(s), want at least 2", got)
	}

	for id := range m.sel {
		if m.ws().Node(id) == nil {
			t.Error("selection contains a node that does not exist")
		}
	}
	before := len(m.ws().Nodes)
	selCount := len(m.sel)
	m, _ = send(t, m, press("d"))
	if got := len(m.ws().Nodes); got != before-selCount {
		t.Fatalf("node count is %d, want %d", got, before-selCount)
	}
}

func TestDraggingOneNodeMovesTheWholeSelection(t *testing.T) {
	m := newTestModel(t, 160, 44)
	m.cam.Zoom = 0

	m.snap = false

	ws := m.ws()
	a, b := ws.Nodes[0], ws.Nodes[1]
	ax, ay := a.X, a.Y
	bx, by := b.X, b.Y
	m.sel = map[graph.NodeID]bool{a.ID: true, b.ID: true}

	r, _ := m.index.Rect(a.ID)
	sx, sy := screenOf(m, r.X+4, r.Y)
	m, _ = send(t, m, mouse(sx, sy, tea.MouseActionPress, tea.MouseButtonLeft))
	m, _ = send(t, m, mouse(sx+5, sy+2, tea.MouseActionMotion, tea.MouseButtonLeft))
	m, _ = send(t, m, mouse(sx+5, sy+2, tea.MouseActionRelease, tea.MouseButtonLeft))

	d := m.cam.Div()
	if a.X != ax+5*d || a.Y != ay+2*d {
		t.Fatalf("dragged node moved to (%d,%d), want (%d,%d)", a.X, a.Y, ax+5*d, ay+2*d)
	}
	if b.X != bx+5*d || b.Y != by+2*d {
		t.Fatalf("group member moved to (%d,%d), want (%d,%d)", b.X, b.Y, bx+5*d, by+2*d)
	}
}

func TestShiftClickTogglesSelection(t *testing.T) {
	m := newTestModel(t, 160, 44)
	m.cam.Zoom = 0

	ws := m.ws()
	a, b := ws.Nodes[0], ws.Nodes[1]

	sx, sy := screenOf(m, a.X+6, a.Y)
	m, _ = send(t, m, mouse(sx, sy, tea.MouseActionPress, tea.MouseButtonLeft))
	m, _ = send(t, m, mouse(sx, sy, tea.MouseActionRelease, tea.MouseButtonLeft))
	if len(m.sel) != 1 || !m.sel[a.ID] {
		t.Fatalf("plain click selected %v", m.sel)
	}

	sx, sy = screenOf(m, b.X+6, b.Y)
	m, _ = send(t, m, mouseShift(sx, sy, tea.MouseActionPress, tea.MouseButtonLeft))
	m, _ = send(t, m, mouseShift(sx, sy, tea.MouseActionRelease, tea.MouseButtonLeft))
	if len(m.sel) != 2 || !m.sel[a.ID] || !m.sel[b.ID] {
		t.Fatalf("shift+click gave selection %v, want both nodes", m.sel)
	}

	m, _ = send(t, m, mouseShift(sx, sy, tea.MouseActionPress, tea.MouseButtonLeft))
	m, _ = send(t, m, mouseShift(sx, sy, tea.MouseActionRelease, tea.MouseButtonLeft))
	if m.sel[b.ID] {
		t.Fatalf("second shift+click kept the node selected: %v", m.sel)
	}
}

func TestSnapRoundsToTheGrid(t *testing.T) {
	cases := []struct{ in, grid, want int }{
		{0, 4, 0}, {1, 4, 0}, {2, 4, 4}, {5, 4, 4}, {6, 4, 8},
		{-1, 4, 0}, {-2, 4, -4}, {-5, 4, -4},
		{3, 2, 4}, {3, 1, 3},
	}
	for _, c := range cases {
		if got := snapTo(c.in, c.grid); got != c.want {
			t.Errorf("snapTo(%d, %d) = %d, want %d", c.in, c.grid, got, c.want)
		}
	}
}

func TestDropSnapsNodeToGrid(t *testing.T) {
	m := newTestModel(t, 160, 44)
	m.cam.Zoom = 0
	m.snap = true

	a := m.ws().Nodes[0]
	a.X, a.Y = 5, 5

	r, _ := m.index.Rect(a.ID)
	_ = r
	m.sel = map[graph.NodeID]bool{a.ID: true}
	m.drag.starts = map[graph.NodeID][2]int{a.ID: {a.X, a.Y}}
	m.mode = ModeDragNode
	m, _ = send(t, m, mouse(20, 10, tea.MouseActionRelease, tea.MouseButtonLeft))

	if a.X%snapX != 0 || a.Y%snapY != 0 {
		t.Fatalf("dropped node sits at (%d,%d), off the %dx%d grid", a.X, a.Y, snapX, snapY)
	}
}

func TestUndoRestoresDeletedNodes(t *testing.T) {
	m := newTestModel(t, 140, 40)

	before := len(m.ws().Nodes)
	wiresBefore := len(m.ws().Wires)

	var target *graph.Node
	for _, n := range m.ws().Nodes {
		if n.Type == "core.compare" {
			target = n
		}
	}
	m.cursor = target.ID
	m.sel = map[graph.NodeID]bool{target.ID: true}

	m, _ = send(t, m, press("d"))
	if len(m.ws().Nodes) != before-1 {
		t.Fatalf("delete left %d nodes, want %d", len(m.ws().Nodes), before-1)
	}

	m, _ = send(t, m, press("u"))
	if got := len(m.ws().Nodes); got != before {
		t.Fatalf("undo left %d nodes, want %d", got, before)
	}
	if got := len(m.ws().Wires); got != wiresBefore {
		t.Fatalf("undo left %d wires, want %d", got, wiresBefore)
	}
	if m.ws().Node(target.ID) == nil {
		t.Error("the deleted node did not come back with its id")
	}
}

func TestRedoReappliesAnUndoneEdit(t *testing.T) {
	m := newTestModel(t, 140, 40)
	before := len(m.ws().Nodes)

	def, _ := registry.Get("core.log")
	m.addNode(def)
	m.finishEdit()
	if len(m.ws().Nodes) != before+1 {
		t.Fatal("add did not take")
	}

	m, _ = send(t, m, press("u"))
	if len(m.ws().Nodes) != before {
		t.Fatalf("undo left %d nodes, want %d", len(m.ws().Nodes), before)
	}

	m, _ = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlR})
	if len(m.ws().Nodes) != before+1 {
		t.Fatalf("redo left %d nodes, want %d", len(m.ws().Nodes), before+1)
	}
}

func TestDragIsASingleUndoStep(t *testing.T) {
	m := newTestModel(t, 160, 44)
	m.cam.Zoom = 0
	m.snap = false

	a := m.ws().Nodes[0]
	startX := a.X
	m.sel = map[graph.NodeID]bool{a.ID: true}

	r, _ := m.index.Rect(a.ID)
	sx, sy := screenOf(m, r.X+4, r.Y)
	m, _ = send(t, m, mouse(sx, sy, tea.MouseActionPress, tea.MouseButtonLeft))
	for i := 1; i <= 6; i++ {
		m, _ = send(t, m, mouse(sx+i, sy, tea.MouseActionMotion, tea.MouseButtonLeft))
	}
	m, _ = send(t, m, mouse(sx+6, sy, tea.MouseActionRelease, tea.MouseButtonLeft))

	if a.X == startX {
		t.Fatal("the drag did not move the node")
	}
	if got := len(m.hist.undo); got != 1 {
		t.Fatalf("the drag produced %d undo entries, want 1", got)
	}

	m, _ = send(t, m, press("u"))
	if m.ws().Nodes[0].X != startX {
		t.Fatalf("one undo left the node at %d, want %d", m.ws().Nodes[0].X, startX)
	}
}

func TestNoOpKeysDoNotFillTheHistory(t *testing.T) {
	m := newTestModel(t, 140, 40)
	m.sel = map[graph.NodeID]bool{}
	m.cursor = ""

	for i := 0; i < 5; i++ {
		m, _ = send(t, m, press("d"))
		m, _ = send(t, m, press("x"))
	}
	if got := len(m.hist.undo); got != 0 {
		t.Fatalf("no-op keys pushed %d undo entries", got)
	}
}

func TestYankAndPasteDuplicatesTheFragment(t *testing.T) {
	m := newTestModel(t, 160, 44)

	ws := m.ws()
	var cmp, yes *graph.Node
	for _, n := range ws.Nodes {
		switch n.Type {
		case "core.compare":
			cmp = n
		case "core.log":
			yes = n
		}
	}
	if cmp == nil || yes == nil {
		t.Fatal("sample graph is missing the nodes this test needs")
	}

	nodesBefore := len(ws.Nodes)
	m.sel = map[graph.NodeID]bool{cmp.ID: true, yes.ID: true}
	internal := len(ws.WiresAmong(m.sel))
	if internal == 0 {
		t.Fatal("the two chosen nodes are not wired to each other")
	}

	m, _ = send(t, m, press("y"))
	m, _ = send(t, m, press("P"))

	if got := len(m.ws().Nodes); got != nodesBefore+2 {
		t.Fatalf("paste left %d nodes, want %d", got, nodesBefore+2)
	}

	if m.ws().Node(cmp.ID) == nil || m.ws().Node(yes.ID) == nil {
		t.Fatal("paste disturbed the original nodes")
	}

	if got := len(m.ws().WiresAmong(m.sel)); got != internal {
		t.Fatalf("pasted copy has %d internal wires, want %d", got, internal)
	}
	for id := range m.sel {
		if id == cmp.ID || id == yes.ID {
			t.Fatal("selection after paste still contains an original node")
		}
	}
}

func TestPasteWithEmptyClipboardIsHarmless(t *testing.T) {
	m := newTestModel(t, 140, 40)
	before := len(m.ws().Nodes)
	m, _ = send(t, m, press("P"))
	if got := len(m.ws().Nodes); got != before {
		t.Fatalf("pasting an empty clipboard added %d node(s)", got-before)
	}
}

func TestDeleteRemovesNodeAndItsWires(t *testing.T) {
	m := newTestModel(t, 140, 40)

	var compare *graph.Node
	for _, n := range m.ws().Nodes {
		if n.Type == "core.compare" {
			compare = n
		}
	}
	if compare == nil {
		t.Fatal("sample graph has no compare node")
	}

	m.cursor = compare.ID
	m.sel = map[graph.NodeID]bool{compare.ID: true}
	m, _ = send(t, m, press("d"))

	if m.ws().Node(compare.ID) != nil {
		t.Fatal("node survived deletion")
	}
	for _, w := range m.ws().Wires {
		if w.From.Node == compare.ID || w.To.Node == compare.ID {
			t.Fatalf("wire %v -> %v outlived its node", w.From, w.To)
		}
	}
}

func TestTabCyclesFocus(t *testing.T) {
	m := newTestModel(t, 140, 40)
	m, _ = send(t, m, press("tab"))
	first := m.cursor
	if first == "" {
		t.Fatal("tab focused nothing")
	}
	m, _ = send(t, m, press("tab"))
	if m.cursor == first {
		t.Fatal("tab did not advance focus")
	}
}

func TestWorkspaceTabsKeepTheirCamera(t *testing.T) {
	m := newTestModel(t, 140, 40)

	m.cam.X, m.cam.Y = 111, 222
	m, _ = send(t, m, press("n"))
	if len(m.doc.Workspaces) != 2 {
		t.Fatalf("document has %d workspaces, want 2", len(m.doc.Workspaces))
	}

	m.cam.X, m.cam.Y = 333, 444
	m, _ = send(t, m, press("]"))
	if m.doc.Active != 0 {
		t.Fatalf("active workspace is %d, want 0", m.doc.Active)
	}
	if m.cam.X != 111 || m.cam.Y != 222 {
		t.Fatalf("returning to the first tab restored camera (%d,%d), want (111,222)", m.cam.X, m.cam.Y)
	}
}

func TestPaletteRailJumpsToCategory(t *testing.T) {
	m := newTestModel(t, 120, 30)
	m.palette.showAll = true
	m.palette.rebuild()

	cats := m.palette.categories()
	if len(cats) < 5 {
		t.Fatalf("only %d categories; the rail is not worth testing", len(cats))
	}

	seen := map[string]string{}
	for _, c := range cats {
		if prev, dup := seen[c.code]; dup {
			t.Errorf("code %q is shared by %q and %q", c.code, prev, c.name)
		}
		seen[c.code] = c.name
	}

	last := cats[len(cats)-1]
	rect := m.paletteRailRect()
	if rect.W == 0 {
		t.Fatal("no rail at 120 columns")
	}
	m, _ = send(t, m, tea.MouseMsg{
		X: rect.X, Y: rect.Y + 1 + len(cats) - 1,
		Action: tea.MouseActionPress, Button: tea.MouseButtonLeft,
	})

	visible := innerRows(m.paletteRect().H)
	if last.row < m.palette.scroll || last.row >= m.palette.scroll+visible {
		t.Errorf("%s is at row %d, window is [%d,%d)",
			last.name, last.row, m.palette.scroll, m.palette.scroll+visible)
	}
	if got := m.palette.activeCategory(innerRows(m.paletteRect().H)); got != last.name {
		t.Errorf("rail marks %q as active, want %q", got, last.name)
	}
}

func TestRailDoesNotMoveTheSelection(t *testing.T) {
	m := newTestModel(t, 120, 30)
	m.palette.showAll = true
	m.palette.rebuild()

	before := m.palette.idx
	cats := m.palette.categories()
	rect := m.paletteRailRect()
	m, _ = send(t, m, tea.MouseMsg{
		X: rect.X, Y: rect.Y + 1 + len(cats) - 1,
		Action: tea.MouseActionPress, Button: tea.MouseButtonLeft,
	})

	if m.palette.idx != before {
		t.Errorf("selection moved from %d to %d", before, m.palette.idx)
	}
}

func TestRailYieldsOnNarrowTerminals(t *testing.T) {
	for _, tc := range []struct {
		w    int
		rail bool
	}{{120, true}, {90, true}, {89, false}, {72, false}} {
		m := newTestModel(t, tc.w, 30)
		if got := m.paletteRailRect().W > 0; got != tc.rail {
			t.Errorf("at %d columns rail=%v, want %v", tc.w, got, tc.rail)
		}

		for i, l := range strings.Split(m.View(), "\n") {
			if lipgloss.Width(l) > tc.w {
				t.Fatalf("at %d columns line %d is %d wide", tc.w, i, lipgloss.Width(l))
			}
		}
	}
}

func TestRailEmojiAreTwoCells(t *testing.T) {
	for name, e := range categoryEmoji {
		if w := lipgloss.Width(e); w != 2 {
			t.Errorf("%s: %q measures %d cells, want 2 — add or remove U+FE0F", name, e, w)
		}
	}
	for name, r := range categoryIcons {
		if w := lipgloss.Width(string(r)); w != 1 {
			t.Errorf("%s: %q measures %d cells, want 1", name, string(r), w)
		}
	}
}

func TestEveryCategoryHasARailEntry(t *testing.T) {
	m := newTestModel(t, 120, 30)
	m.palette.showAll = true
	m.palette.rebuild()

	for _, c := range m.palette.categories() {
		if _, ok := categoryEmoji[c.name]; !ok {
			t.Errorf("no emoji for category %q", c.name)
		}
		if _, ok := categoryIcons[c.name]; !ok {
			t.Errorf("no glyph for category %q", c.name)
		}
	}
}

func TestRailModesAllFitTheFrame(t *testing.T) {
	defer func() { rail = railEmoji }()
	for _, mode := range []railMode{railEmoji, railGlyph, railLetters} {
		rail = mode
		for _, w := range []int{90, 120, 200} {
			m := newTestModel(t, w, 30)
			m.palette.showAll = true
			m.palette.rebuild()
			m.cache.dirty = true

			for i, l := range strings.Split(m.View(), "\n") {
				if got := lipgloss.Width(l); got > w {
					t.Errorf("mode %d at %d cols: line %d is %d wide", mode, w, i, got)
				}
			}
		}
	}
}

package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/ludwig/loom/internal/bundle"
	"github.com/ludwig/loom/internal/canvas"
	"github.com/ludwig/loom/internal/engine"
	"github.com/ludwig/loom/internal/graph"
	"github.com/ludwig/loom/internal/gui"
	"github.com/ludwig/loom/internal/registry"

	guinodes "github.com/ludwig/loom/internal/nodes/gui"
)

func pressCtrlU() tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyCtrlU} }

// The GUI category must be invisible until the workspace has a layout, and
// ctrl+u is what grows one.
func TestGUICategoryGatedBehindGUIMode(t *testing.T) {
	m := newTestModel(t, 140, 40)

	if _, ok := registry.Get("gui.input.number"); !ok {
		t.Fatal("gui nodes are not registered — blank-import them in the test build")
	}

	for _, r := range m.palette.rows {
		if r.heading == guinodes.Category {
			t.Fatal("GUI category is visible without a layout")
		}
	}

	m, _ = send(t, m, pressCtrlU())

	found := false
	for _, r := range m.palette.rows {
		if r.heading == guinodes.Category {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("ctrl+u did not reveal the GUI category")
	}
	if !m.ws().HasGUI() {
		t.Fatal("ctrl+u did not create the layout")
	}
	if !m.dirty {
		t.Error("enabling GUI mode did not mark the document dirty")
	}

	// And back off again.
	m, _ = send(t, m, pressCtrlU())
	for _, r := range m.palette.rows {
		if r.heading == guinodes.Category {
			t.Fatal("GUI category survived turning GUI mode off")
		}
	}

	// Hiding must not destroy the layout. It used to: ctrl+u set ws.GUI = nil
	// and saved, so pressing it twice deleted every element the user had
	// placed. GUI mode is a view state and the layout is their work.
	if !m.ws().HasGUI() {
		t.Fatal("turning GUI mode off deleted the layout")
	}
	if m.viewingGUI {
		t.Error("turning GUI mode off left the GUI tab open")
	}
}

// The layout, and everything on it, must survive being hidden and shown again.
func TestHidingGUIKeepsPlacedElements(t *testing.T) {
	m := newTestModel(t, 140, 40)
	m, _ = send(t, m, pressCtrlU())

	def, _ := registry.Get("gui.input.slider")
	m.addNode(def)
	node := m.ws().Node(m.cursor)

	m.placeRow(sidebarRow{node: node, label: "Slider"})
	if got := len(m.ws().GUI.Elements); got != 1 {
		t.Fatalf("placed %d element(s), want 1", got)
	}
	placedID := m.ws().GUI.Elements[0].ID

	m, _ = send(t, m, pressCtrlU()) // hide
	m, _ = send(t, m, pressCtrlU()) // show again

	if got := len(m.ws().GUI.Elements); got != 1 {
		t.Fatalf("after hiding and showing, %d element(s) remain, want 1", got)
	}
	if m.ws().GUI.Elements[0].ID != placedID {
		t.Error("the element came back as a different one")
	}
}

// GUI mode follows the workspace: a tab with a layout offers widgets, one
// without does not.
func TestGUIModeFollowsTheWorkspace(t *testing.T) {
	m := newTestModel(t, 140, 40)

	m, _ = send(t, m, pressCtrlU()) // tab 1 gets a layout, and opens it
	m, _ = send(t, m, press("]"))   // back to the graph surface
	if m.viewingGUI {
		t.Fatal("] did not return to the graph")
	}

	m, _ = send(t, m, press("n")) // new tab, no layout
	if m.palette.showGUI {
		t.Fatal("a fresh tab still shows the GUI category")
	}

	m, _ = send(t, m, press("]")) // wrap back to the first
	if !m.palette.showGUI {
		t.Fatal("returning to the tab with a layout hid the GUI category")
	}
}

// A gui.button placed on the canvas is a runnable trigger, identified the same
// way every trigger is: no action input, one action output.
func TestGUIButtonIsATrigger(t *testing.T) {
	def, ok := registry.Get("gui.button")
	if !ok {
		t.Fatal("gui.button is not registered")
	}
	if !def.IsTrigger() {
		t.Fatal("gui.button is not recognised as a trigger")
	}

	m := newTestModel(t, 140, 40)
	ws := m.ws()
	for _, n := range ws.Nodes {
		if d, ok := registry.Get(n.Type); ok && d.IsTrigger() {
			ws.RemoveNode(n.ID)
		}
	}
	btn := ws.AddNode(&graph.Node{Type: "gui.button", X: 0, Y: 0})

	triggers := engine.Triggers(ws)
	if len(triggers) != 1 || triggers[0].ID != btn.ID {
		t.Fatalf("triggers are %v, want exactly the button", triggers)
	}
}

// The layout must survive save and reload, since it is part of the document.
func TestGUILayoutRoundTrips(t *testing.T) {
	ws := graph.NewWorkspace("panel")
	ws.EnsureGUI()
	added := ws.GUI.Add(graph.GUIElement{
		Kind: "gui.input.slider", Node: "n1", X: 2, Y: 3, W: 24, H: 3, Text: "Volume",
	})

	snap := ws.Snapshot()
	restored := graph.NewWorkspace("other")
	if err := restored.Restore(snap); err != nil {
		t.Fatal(err)
	}

	if !restored.HasGUI() {
		t.Fatal("the layout was lost through a save cycle")
	}
	e := restored.GUI.Element(added.ID)
	if e == nil || e.Node != "n1" || e.Text != "Volume" {
		t.Fatalf("element did not round-trip: %+v", e)
	}
	if !restored.GUI.Placed("n1") {
		t.Error("Placed did not find the round-tripped element")
	}
}

// A widget input with nothing in the state store answers with its configured
// starting value rather than zero.
func TestGUIInputFallsBackToDefault(t *testing.T) {
	ws := graph.NewWorkspace("gui")
	n := ws.AddNode(&graph.Node{Type: "gui.input.number",
		Options: map[string]any{"default": 42}})
	tr := ws.AddNode(&graph.Node{Type: "core.trigger.manual"})
	out := ws.AddNode(&graph.Node{Type: "core.output",
		Options: map[string]any{"name": "value"}})
	ws.Connect(
		graph.Endpoint{Node: tr.ID, Port: "action"},
		graph.Endpoint{Node: out.ID, Port: "action"})
	ws.Connect(
		graph.Endpoint{Node: n.ID, Port: "value"},
		graph.Endpoint{Node: out.ID, Port: "value"})
	r := engine.New(ws, map[registry.Capability]bool{}, nil)

	results := runAndWait(t, r, tr.ID)
	if got := results["value"]; got != 42.0 && got != 42 {
		t.Fatalf("input answered %v (%T), want 42", got, got)
	}
}

// A display writes what it was given into the state store, keyed by node id,
// which is the contract both renderers depend on.
func TestGUIDisplayWritesState(t *testing.T) {
	gui.SetCurrent(gui.NewState()) // isolate from other tests

	ws := graph.NewWorkspace("gui")
	n := ws.AddNode(&graph.Node{Type: "gui.display.text",
		Consts: map[string]any{"value": "all good"}})
	r := engine.New(ws, map[registry.Capability]bool{}, nil)

	if err := runAndExpectOK(t, r, n.ID); err != nil {
		t.Fatalf("display run failed: %v", err)
	}

	if got := gui.Current().Get(string(n.ID)); got != "all good" {
		t.Fatalf("display wrote %v, want \"all good\"", got)
	}
}

// runAndWait runs a graph and returns whatever Output nodes collected.
func runAndWait(t *testing.T, r *engine.Runner, start graph.NodeID) map[string]any {
	t.Helper()
	results := make(chan map[string]any, 1)
	errs := make(chan error, 1)
	go func() {
		for ev := range r.Events() {
			if fin, ok := ev.(engine.RunFinished); ok {
				results <- fin.Results
				errs <- fin.Err
				return
			}
		}
	}()
	if _, err := r.Start(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	return <-results
}

func runAndExpectOK(t *testing.T, r *engine.Runner, start graph.NodeID) error {
	t.Helper()
	runAndWait(t, r, start)
	return nil
}

// TestDumpGUI prints the GUI tab, so the surface can be eyeballed without a
// terminal session.
func TestDumpGUI(t *testing.T) {
	if os.Getenv("LOOM_DUMP") == "" {
		t.Skip("set LOOM_DUMP=1 to print a frame")
	}

	m := newTestModel(t, 132, 32)
	m, _ = send(t, m, pressCtrlU())

	// A panel with one of each shape, as someone would actually build it.
	place := func(typ, label string, x, y int) {
		def, ok := registry.Get(typ)
		if !ok {
			t.Fatalf("%s not registered", typ)
		}
		m.addNode(def)
		n := m.ws().Node(m.cursor)
		n.Options["label"] = label
		m.placeRow(sidebarRow{node: n, label: label})
		e := m.ws().GUI.Element(m.guiSel)
		e.X, e.Y = x, y
	}

	place("gui.input.slider", "Memory", 2, 3)
	place("gui.input.toggle", "Autostart", 2, 8)
	place("gui.input.text", "Hostname", 2, 12)
	place("gui.display.gauge", "Disk", 44, 3)
	place("gui.display.status", "Gateway", 44, 8)
	place("gui.button", "Apply", 44, 12)

	// Decorative, which no node backs.
	m.placeRow(sidebarRow{deco: gui.KindHeading, label: "Heading"})
	h := m.ws().GUI.Element(m.guiSel)
	h.X, h.Y, h.W, h.Text = 2, 1, 76, "Container settings"

	// Values a run would have produced.
	for _, e := range m.ws().GUI.Elements {
		n := m.ws().Node(e.Node)
		if n == nil {
			continue
		}
		switch n.Type {
		case "gui.input.slider":
			gui.Current().Set(string(e.Node), 4096.0)
			n.Options["max"], n.Options["unit"] = 8192, "MB"
		case "gui.input.toggle":
			gui.Current().Set(string(e.Node), true)
		case "gui.input.text":
			gui.Current().Set(string(e.Node), "beammp")
		case "gui.display.gauge":
			gui.Current().Set(string(e.Node), map[string]any{
				"value": 42.8, "percent": 42.8, "unit": "%", "level": "good"})
		case "gui.display.status":
			gui.Current().Set(string(e.Node), map[string]any{
				"text": "0.8ms", "level": "good"})
		}
	}

	m.guiSel = ""
	m.cache.dirty = true
	t.Log("\n=== arranging ===\n" + m.View())

	m.guiLive = true
	for _, e := range m.ws().GUI.Elements {
		if e.Kind == "gui.button" {
			m.guiFocus = e.ID
		}
	}
	m.cache.dirty = true
	t.Log("\n=== using ===\n" + m.View())
}

// guiWith returns a model on the GUI tab with one widget placed.
func guiWith(t *testing.T, typ string) (Model, *graph.GUIElement) {
	t.Helper()
	gui.SetCurrent(gui.NewState())

	m := newTestModel(t, 132, 32)
	m, _ = send(t, m, pressCtrlU())

	def, ok := registry.Get(typ)
	if !ok {
		t.Fatalf("%s not registered", typ)
	}
	m.addNode(def)
	m.placeRow(sidebarRow{node: m.ws().Node(m.cursor), label: typ})

	e := m.ws().GUI.Element(m.guiSel)
	if e == nil {
		t.Fatal("nothing was placed")
	}
	return m, e
}

// Placing from the sidebar is the only way anything reaches the layout, and it
// did not exist: nothing in the editor created a GUIElement at all.
func TestSidebarPlacesAWidget(t *testing.T) {
	m := newTestModel(t, 132, 32)
	m, _ = send(t, m, pressCtrlU())

	def, _ := registry.Get("gui.input.slider")
	m.addNode(def)
	node := m.ws().Node(m.cursor)

	rows := m.sidebarRows()
	var idx int
	for i, r := range rows {
		if r.node != nil && r.node.ID == node.ID {
			idx = i
		}
	}
	if idx == 0 {
		t.Fatal("the placed node is not offered in the sidebar")
	}
	m.guiSidebar = idx

	m, _ = send(t, m, press("enter"))
	if got := len(m.ws().GUI.Elements); got != 1 {
		t.Fatalf("enter placed %d element(s), want 1", got)
	}
	if m.ws().GUI.Elements[0].Node != node.ID {
		t.Error("the placed element is not bound to the node it came from")
	}

	// And it should stop being offered once it is on the layout.
	for _, r := range m.sidebarRows() {
		if r.node != nil && r.node.ID == node.ID {
			t.Error("an already-placed widget is still offered in the sidebar")
		}
	}
}

// Sizing: right and up mean more, left and down mean less.
func TestResizeKeys(t *testing.T) {
	m, e := guiWith(t, "gui.button")
	w0, h0 := e.W, e.H

	m, _ = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlRight})
	if e.W <= w0 {
		t.Errorf("ctrl+right gave width %d, want more than %d", e.W, w0)
	}
	m, _ = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlLeft})
	if e.W != w0 {
		t.Errorf("ctrl+left did not undo the widening: %d, want %d", e.W, w0)
	}
	m, _ = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlUp})
	if e.H <= h0 {
		t.Errorf("ctrl+up gave height %d, want more than %d", e.H, h0)
	}
	m, _ = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlDown})
	if e.H != h0 {
		t.Errorf("ctrl+down did not undo the heightening: %d, want %d", e.H, h0)
	}
}

// A slider could not be operated at all: it was missing from the interactive
// list, so the widget most obviously meant to be dragged was inert.
func TestSliderSteps(t *testing.T) {
	m, e := guiWith(t, "gui.input.slider")
	n := m.ws().Node(e.Node)
	n.Options["min"], n.Options["max"], n.Options["step"], n.Options["default"] = 0, 100, 5, 50

	m.guiLive = true
	m.guiFocus = e.ID

	m, _ = send(t, m, press("right"))
	if got := gui.Current().Get(string(e.Node)); got != 55.0 {
		t.Fatalf("right gave %v, want 55", got)
	}
	m, _ = send(t, m, press("left"))
	m, _ = send(t, m, press("left"))
	if got := gui.Current().Get(string(e.Node)); got != 45.0 {
		t.Fatalf("two lefts gave %v, want 45", got)
	}

	// And it must not run past its range.
	for i := 0; i < 50; i++ {
		m, _ = send(t, m, press("left"))
	}
	if got := gui.Current().Get(string(e.Node)); got != 0.0 {
		t.Fatalf("clamped low at %v, want 0", got)
	}
}

func TestChoiceCycles(t *testing.T) {
	m, e := guiWith(t, "gui.input.choice")
	m.ws().Node(e.Node).Options["choices"] = "alpha, beta, gamma"

	m.guiLive = true
	m.guiFocus = e.ID

	m, _ = send(t, m, press("right"))
	first := gui.Current().Get(string(e.Node))
	m, _ = send(t, m, press("right"))
	second := gui.Current().Get(string(e.Node))

	if first == second {
		t.Fatalf("the choice did not move: %v then %v", first, second)
	}
	for _, got := range []any{first, second} {
		if got != "alpha" && got != "beta" && got != "gamma" {
			t.Fatalf("choice landed on %v, which is not one of its options", got)
		}
	}
}

// A number field must commit a number, not the raw keystrokes. Writing every
// character straight into the store meant a half-typed value was a real one the
// graph could read.
func TestNumberFieldCommitsOnEnter(t *testing.T) {
	m, e := guiWith(t, "gui.input.number")
	m.guiLive = true
	m.guiFocus = e.ID

	for _, r := range "12" {
		m, _ = send(t, m, press(string(r)))
	}
	if got := gui.Current().Get(string(e.Node)); got != nil {
		t.Fatalf("a half-typed value reached the graph as %v", got)
	}

	m, _ = send(t, m, press("3"))
	m, _ = send(t, m, press("enter"))

	got := gui.Current().Get(string(e.Node))
	if f, ok := got.(float64); !ok || f != 123 {
		t.Fatalf("committed %v (%T), want the number 123", got, got)
	}
}

// Arranging and using must stay apart: a click cannot mean both "pick this up"
// and "press this".
func TestArrangeAndUseAreSeparate(t *testing.T) {
	m, e := guiWith(t, "gui.button")

	if m.guiLive {
		t.Fatal("the GUI tab opened in use mode")
	}
	m, _ = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlE})
	if !m.guiLive {
		t.Fatal("ctrl+e did not switch to using the panel")
	}
	m, _ = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlE})
	if m.guiLive {
		t.Fatal("ctrl+e did not switch back to arranging")
	}
	_ = e
}

// Deleting an element must leave its node alone: the layout says where a widget
// is, not whether it exists.
func TestRemovingElementKeepsTheNode(t *testing.T) {
	m, e := guiWith(t, "gui.input.toggle")
	node := e.Node

	m, _ = send(t, m, press("d"))
	if len(m.ws().GUI.Elements) != 0 {
		t.Fatal("d did not remove the element")
	}
	if m.ws().Node(node) == nil {
		t.Fatal("removing the element deleted the node behind it")
	}
	// And it comes back on offer.
	found := false
	for _, r := range m.sidebarRows() {
		if r.node != nil && r.node.ID == node {
			found = true
		}
	}
	if !found {
		t.Error("the freed widget is not offered in the sidebar again")
	}
}

// The GUI tab must fill the frame. It used to return only the canvas rect,
// which is narrower whenever a side panel is open, so every row came out short.
func TestGUITabFillsTheFrame(t *testing.T) {
	for _, size := range []struct{ w, h int }{{80, 24}, {132, 32}, {200, 50}} {
		m := newTestModel(t, size.w, size.h)
		m, _ = send(t, m, pressCtrlU())
		m.cache.dirty = true

		lines := strings.Split(m.View(), "\n")
		if len(lines) != size.h {
			t.Errorf("%dx%d: %d lines, want %d", size.w, size.h, len(lines), size.h)
		}
		for i, l := range lines {
			if got := lipgloss.Width(l); got > size.w {
				t.Errorf("%dx%d: line %d is %d wide, want at most %d", size.w, size.h, i, got, size.w)
			}
		}
	}
}

// ctrl+u must land you on the GUI tab, looking at the elements sidebar.
//
// It used to only unlock the category, leaving the user on the node canvas
// with the node palette on the left -- which reads exactly like a GUI editor
// that has no sidebar, because it is not the GUI editor at all.
func TestCtrlUOpensTheGUITab(t *testing.T) {
	m := newTestModel(t, 132, 32)

	if m.viewingGUI {
		t.Fatal("the editor started on the GUI tab")
	}

	m, _ = send(t, m, pressCtrlU())

	if !m.viewingGUI {
		t.Fatal("ctrl+u did not open the GUI tab")
	}

	out := m.View()
	if !strings.Contains(out, "elements") {
		t.Error("the elements sidebar is not on screen after ctrl+u")
	}
	if !strings.Contains(out, "FROM AUTOMATION") {
		t.Error("the sidebar has no automation section")
	}
	if !strings.Contains(out, "DECORATIVE") {
		t.Error("the sidebar has no decorative section")
	}
	if strings.Contains(out, "palette") {
		t.Error("the node palette is still showing, so this is the graph surface")
	}

	// ] moves back to the graph, and the node palette returns.
	m, _ = send(t, m, press("]"))
	if m.viewingGUI {
		t.Fatal("] did not leave the GUI tab")
	}
	if !strings.Contains(m.View(), "palette") {
		t.Error("the node palette did not come back")
	}
}

// An overlay drawn over the panel has to be dismissible from the panel.
//
// Every key on the GUI tab went to guiKey, which knows nothing about modes, so
// the run result, help and the quit prompt all appeared over the layout and
// then swallowed the very key they were telling you to press. guiKey opens two
// of them itself, so the panel could reach states with no way back out.
func TestOverlaysAreDismissibleFromTheGUITab(t *testing.T) {
	for _, tc := range []struct {
		name string
		open func(*Model)
	}{
		{"help", func(m *Model) { m.mode = ModeHelp }},
		{"result", func(m *Model) { m.mode = ModeResult }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, live := range []bool{false, true} {
				m := newTestModel(t, 132, 32)
				m, _ = send(t, m, pressCtrlU())
				m.guiLive = live
				tc.open(&m)

				m, _ = send(t, m, press("x"))

				if m.mode != ModeNormal {
					t.Errorf("live=%v: still in %v after a keypress", live, m.mode)
				}
				if !m.viewingGUI {
					t.Errorf("live=%v: dismissing it left the GUI tab", live)
				}
			}
		})
	}
}

// ? opens help from the GUI tab, so ? must also be escapable from there --
// the pair is what made this reachable in the first place.
func TestHelpOpenedFromTheGUITabCloses(t *testing.T) {
	m := newTestModel(t, 132, 32)
	m, _ = send(t, m, pressCtrlU())

	m, _ = send(t, m, press("?"))
	if m.mode != ModeHelp {
		t.Fatalf("? did not open help, mode is %v", m.mode)
	}

	m, _ = send(t, m, press("x"))
	if m.mode != ModeNormal {
		t.Fatalf("help would not close, mode is %v", m.mode)
	}
}

// The first panel anyone builds is a text field beside a button: type a
// prompt, press send. Moving focus used to discard what was typed, so the run
// went out with the field's previous value while the text sat on screen.
func TestMovingOnCommitsWhatWasTyped(t *testing.T) {
	for _, how := range []string{"tab", "click"} {
		t.Run(how, func(t *testing.T) {
			gui.SetCurrent(gui.NewState())
			m := newTestModel(t, 132, 32)
			m, _ = send(t, m, pressCtrlU())

			field := addAndPlace(t, &m, "gui.input.text", 2, 2)
			button := addAndPlace(t, &m, "gui.button", 2, 8)

			m.guiLive = true
			m.guiFocus = field.ID
			for _, r := range "hello" {
				m, _ = send(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
			}

			// Straight to the button, without pressing enter first.
			switch how {
			case "tab":
				m, _ = send(t, m, press("tab"))
			case "click":
				rect := m.guiLayoutRect()
				m, _ = send(t, m, tea.MouseMsg{
					X: rect.X + button.X + 2, Y: rect.Y + button.Y + 1,
					Action: tea.MouseActionPress, Button: tea.MouseButtonLeft,
				})
			}

			got := registry.V(gui.Current().Get(string(field.Node))).String()
			if got != "hello" {
				t.Fatalf("after %s the node sees %q, want %q", how, got, "hello")
			}
		})
	}
}

// addAndPlace adds a gui.* node and puts it on the layout at a fixed spot.
func addAndPlace(t *testing.T, m *Model, typ string, x, y int) *graph.GUIElement {
	t.Helper()
	def, ok := registry.Get(typ)
	if !ok {
		t.Fatalf("%s not registered", typ)
	}
	m.addNode(def)
	m.placeRow(sidebarRow{node: m.ws().Node(m.cursor), label: typ})
	e := m.ws().GUI.Element(m.guiSel)
	if e == nil {
		t.Fatalf("%s was not placed", typ)
	}
	e.X, e.Y = x, y
	return e
}

// A panel with two buttons is the ordinary case, and each button is a trigger.
// Pressing one has to run that one, not ask which trigger was meant.
func TestPressingAButtonRunsThatButton(t *testing.T) {
	gui.SetCurrent(gui.NewState())
	m := newTestModel(t, 132, 32)
	m, _ = send(t, m, pressCtrlU())

	def, ok := registry.Get("gui.button")
	if !ok {
		t.Fatal("gui.button not registered")
	}
	var ids []graph.NodeID
	for i := 0; i < 2; i++ {
		m.addNode(def)
		n := m.ws().Node(m.cursor)
		ids = append(ids, n.ID)
		m.placeRow(sidebarRow{node: n, label: "Button"})
	}

	// The sample graph already has a manual trigger, so this is a graph with
	// three of them -- precisely the case that used to be refused.
	if got := len(engine.Triggers(m.ws())); got < 3 {
		t.Fatalf("expected several triggers, got %d", got)
	}

	m.guiLive = true
	m.guiFocus = m.ws().GUI.Elements[1].ID
	m2, cmd := send(t, m, press("enter"))

	if cmd != nil {
		if msg := cmd(); msg != nil {
			if s, ok := msg.(statusMsg); ok && strings.Contains(string(s), "several triggers") {
				t.Fatal("pressing a button asked which trigger was meant")
			}
		}
	}
	if !registry.V(gui.Current().Get(string(ids[1]) + ":pressed")).Bool() {
		t.Error("the pressed button was not recorded")
	}
	_ = m2
}

// The sidebar cursor starts on a heading, and a heading cannot be placed. If
// enter does nothing there, the very first key anyone presses on the GUI tab
// appears to do nothing at all.
func TestEnterPlacesWithoutMovingFirst(t *testing.T) {
	m := newTestModel(t, 132, 32)
	m, _ = send(t, m, pressCtrlU())

	m, _ = send(t, m, press("enter"))

	ws := m.ws()
	if ws.GUI == nil || len(ws.GUI.Elements) != 1 {
		t.Fatalf("enter placed nothing; layout has %d elements", len(ws.GUI.Elements))
	}
	if m.guiSel == "" {
		t.Error("what was placed is not selected")
	}
}

// The first thing anyone sees is the GUI tab on a graph with no gui.* nodes,
// so that frame has to explain itself rather than report "all placed" -- which
// is true only in the sense that nothing exists.
func TestEmptyGUITabExplainsItself(t *testing.T) {
	m := newTestModel(t, 132, 32)
	m, _ = send(t, m, pressCtrlU())
	m.cache.dirty = true
	out := m.View()

	for _, want := range []string{
		"no gui.* nodes yet",
		"add one on the graph",
		"Nothing placed yet",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the empty GUI tab never says %q", want)
		}
	}
	if strings.Contains(out, "all placed") {
		t.Error(`an empty graph claims "all placed"`)
	}

	// The canvas legend describes a zoom the GUI surface does not have.
	if strings.Contains(out, "1:2") {
		t.Error("the GUI tab is still reporting the node canvas zoom")
	}
	if strings.Contains(out, "add node") {
		t.Error("the GUI tab is still offering the node canvas keys")
	}
}

// A compiled panel is the layout and nothing else. The editor's furniture is
// not merely unhelpful there: ctrl+u would drop the panel onto a node canvas
// with no way back, and the sidebar offers to place elements into a layout
// that has already been built.
func TestAppModeIsJustThePanel(t *testing.T) {
	m := newTestModel(t, 100, 30)
	m, _ = send(t, m, pressCtrlU())
	addAndPlace(t, &m, "gui.button", 2, 2)

	app := NewApp(context.Background(), m.doc, m.caps, nil)
	u, _ := app.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	app = u.(Model)
	out := app.View()

	for _, gone := range []string{"FROM AUTOMATION", "DECORATIVE", "palette", "inspector", "run log"} {
		if strings.Contains(out, gone) {
			t.Errorf("a compiled panel is still showing %q", gone)
		}
	}
	if !app.guiLive {
		t.Error("a panel opened in arrange mode rather than ready to use")
	}

	// Every line still has to fit the terminal exactly.
	lines := strings.Split(out, "\n")
	if len(lines) != 30 {
		t.Errorf("rendered %d lines, want 30", len(lines))
	}
	for i, l := range lines {
		if got := lipgloss.Width(l); got > 100 {
			t.Errorf("line %d is %d wide, want at most 100", i, got)
		}
	}
}

// The editor's shortcuts must not reach a compiled panel.
func TestAppModeIgnoresEditorKeys(t *testing.T) {
	m := newTestModel(t, 100, 30)
	m, _ = send(t, m, pressCtrlU())
	addAndPlace(t, &m, "gui.button", 2, 2)

	app := NewApp(context.Background(), m.doc, m.caps, nil)
	u, _ := app.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	app = u.(Model)

	for _, k := range []string{"ctrl+u", "]", "a", "d"} {
		app, _ = send(t, app, press(k))
		if !app.viewingGUI || !app.guiLive {
			t.Fatalf("%q took the panel out of use mode", k)
		}
	}
	if n := len(app.ws().Nodes); n != len(m.ws().Nodes) {
		t.Errorf("the panel's graph changed: %d nodes, was %d", n, len(m.ws().Nodes))
	}
}

// Letters belong to a focused text field, including the ones the editor binds.
// Typing "q" into a prompt used to quit, and "s" used to save.
func TestTypingDoesNotTriggerEditorShortcuts(t *testing.T) {
	gui.SetCurrent(gui.NewState())
	m := newTestModel(t, 132, 32)
	m, _ = send(t, m, pressCtrlU())
	field := addAndPlace(t, &m, "gui.input.text", 2, 2)

	m.guiLive = true
	m.guiFocus = field.ID
	for _, r := range "qs?]" {
		m, _ = send(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m, _ = send(t, m, press("enter"))

	if got := registry.V(gui.Current().Get(string(field.Node))).String(); got != "qs?]" {
		t.Fatalf("the field holds %q, want %q", got, "qs?]")
	}
	if m.mode != ModeNormal {
		t.Errorf("typing left the editor in %v", m.mode)
	}
}

// Stage 3: a panel must repaint while a run is in flight, or a display that
// updates during the run is updating something nobody is looking at.
func TestPanelRepaintsDuringARun(t *testing.T) {
	gui.SetCurrent(gui.NewState())
	m := newTestModel(t, 100, 30)
	m, _ = send(t, m, pressCtrlU())

	display := addAndPlace(t, &m, "gui.display.text", 2, 2)
	display.W, display.H = 60, 6
	m.ws().Node(display.Node).Options["label"] = "Response"
	m.ws().Node(display.Node).Options["busy"] = "Thinking"
	gui.Current().Set(string(display.Node), "last time's answer")

	// Mid-run: the node has not reported back yet.
	m.running = true
	m.statuses = map[graph.NodeID]canvas.Status{}
	m.cache.dirty = true

	out := m.View()
	if !strings.Contains(out, "Thinking") {
		t.Errorf("no progress shown during the run:\n%s", out)
	}
	if strings.Contains(out, "last time's answer") {
		t.Error("the previous run's answer is still on screen")
	}

	// The frame ticker has to keep re-arming, or the animation freezes on
	// whichever frame it happened to reach.
	before := m.frame
	next, cmd := send(t, m, tickMsg(time.Now()))
	if cmd == nil {
		t.Fatal("the frame ticker stopped while a run was in flight")
	}
	if next.frame == before {
		t.Error("the frame counter did not advance")
	}

	// The value lands, and the display goes back to showing it.
	next.statuses[display.Node] = canvas.StatusOK
	gui.Current().Set(string(display.Node), "this time's answer")
	next.running = false
	next.cache.dirty = true

	out = next.View()
	if !strings.Contains(out, "this time's answer") {
		t.Errorf("the arrived value is not shown:\n%s", out)
	}
	if strings.Contains(out, "Thinking") {
		t.Error("still claiming to be working after the run finished")
	}
}

// ctrl+p exports the panel, from either surface, and refuses when there is
// nothing to export rather than writing a binary that opens an empty box.
func TestExportKey(t *testing.T) {
	t.Run("exports a graph with no layout as a filter", func(t *testing.T) {
		// io.stdin -> work -> io.stdout is a program with nothing to show, and
		// refusing it would mean the only way to make a loom binary was to draw
		// a face on it first.
		m := newTestModel(t, 100, 30)

		_, cmd := send(t, m, tea.KeyMsg{Type: tea.KeyCtrlP})
		if cmd == nil {
			t.Fatal("ctrl+p did nothing at all")
		}
		if msg, ok := cmd().(statusMsg); ok && strings.Contains(string(msg), "nothing to export") {
			t.Fatal("refused to export a graph that has no panel")
		}
	})

	t.Run("works from the graph surface too", func(t *testing.T) {
		m := newTestModel(t, 100, 30)
		m, _ = send(t, m, pressCtrlU())
		addAndPlace(t, &m, "gui.button", 2, 2)
		m, _ = send(t, m, press("]")) // back to the graph
		if m.viewingGUI {
			t.Fatal("still on the GUI tab")
		}

		_, cmd := send(t, m, tea.KeyMsg{Type: tea.KeyCtrlP})
		if cmd == nil {
			t.Fatal("ctrl+p is not wired on the graph surface")
		}
		// It must not be the refusal: there is a panel to export.
		if msg, ok := cmd().(statusMsg); ok && strings.Contains(string(msg), "nothing to export") {
			t.Fatal("refused to export a panel that has an element on it")
		}
	})
}

// The export writes a runnable binary carrying the panel as it stands, unsaved
// edits included -- a binary that disagreed with the panel just tested would be
// worse than no binary.
func TestExportProducesARunnablePanel(t *testing.T) {
	m := newTestModel(t, 100, 30)
	m, _ = send(t, m, pressCtrlU())
	addAndPlace(t, &m, "gui.display.text", 2, 2)

	dir := t.TempDir()
	out := filepath.Join(dir, "panel")
	if _, err := bundle.Build(m.doc, out); err != nil {
		t.Fatal(err)
	}

	payload, err := bundle.Read(out)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := graph.Parse(payload)
	if err != nil {
		t.Fatal(err)
	}
	if !doc.Current().HasGUI() || len(doc.Current().GUI.Elements) != 1 {
		t.Fatal("the exported panel does not carry the layout")
	}
}

package tui

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/ludwig/loom/internal/engine"
	"github.com/ludwig/loom/internal/graph"
	"github.com/ludwig/loom/internal/probe"
	"github.com/ludwig/loom/internal/registry"

	// Every pack is registered so the palette under test matches the one the
	// real binary builds, including the entries this host cannot run.
	_ "github.com/ludwig/loom/internal/nodes/ai"
	_ "github.com/ludwig/loom/internal/nodes/core"
	_ "github.com/ludwig/loom/internal/nodes/docker"
	_ "github.com/ludwig/loom/internal/nodes/homeauto"
	_ "github.com/ludwig/loom/internal/nodes/proxmox"
)

// sampleDoc builds a small but representative graph: a trigger, a branch fed by
// a pulled value, and two consequences.
func sampleDoc() *graph.Document {
	doc := graph.NewDocument()
	ws := doc.Current()

	trig := ws.AddNode(&graph.Node{Type: "core.trigger.manual", X: 4, Y: 4})
	val := ws.AddNode(&graph.Node{Type: "core.number", X: 4, Y: 14, Options: map[string]any{"value": 42}})
	cmp := ws.AddNode(&graph.Node{Type: "core.compare", X: 34, Y: 4, Options: map[string]any{"op": "gt"}})
	yes := ws.AddNode(&graph.Node{Type: "core.log", X: 70, Y: 2})
	no := ws.AddNode(&graph.Node{Type: "core.delay", X: 70, Y: 12})

	ws.Connect(graph.Endpoint{Node: trig.ID, Port: "action"}, graph.Endpoint{Node: cmp.ID, Port: "action"})
	ws.Connect(graph.Endpoint{Node: val.ID, Port: "value"}, graph.Endpoint{Node: cmp.ID, Port: "a"})
	ws.Connect(graph.Endpoint{Node: cmp.ID, Port: "true"}, graph.Endpoint{Node: yes.ID, Port: "action"})
	ws.Connect(graph.Endpoint{Node: cmp.ID, Port: "false"}, graph.Endpoint{Node: no.ID, Port: "action"})

	return doc
}

func newTestModel(t *testing.T, w, h int) Model {
	t.Helper()

	caps := &probe.Info{Caps: map[registry.Capability]bool{
		registry.CapProxmox: true,
		registry.CapOllama:  true,
	}}

	m := New(context.Background(), sampleDoc(), caps, nil)
	updated, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return updated.(Model)
}

// Every frame must occupy exactly the terminal it was given. A view one column
// too wide wraps, and a wrapped canvas corrupts every row below it -- the kind
// of failure that only shows up at one specific window size.
func TestFrameFitsTheTerminalExactly(t *testing.T) {
	for _, size := range []struct{ w, h int }{
		{80, 24}, {100, 30}, {200, 50}, {120, 40},
	} {
		m := newTestModel(t, size.w, size.h)
		out := m.View()
		lines := strings.Split(out, "\n")

		if len(lines) != size.h {
			t.Errorf("%dx%d: rendered %d lines, want %d", size.w, size.h, len(lines), size.h)
		}
		for i, line := range lines {
			if got := lipgloss.Width(line); got > size.w {
				t.Errorf("%dx%d: line %d is %d cells wide, want at most %d",
					size.w, size.h, i, got, size.w)
			}
		}
	}
}

// The canvas must survive a terminal too small for the panels it would like to
// show. Over SSH an 80x24 window is common and must not be a crash.
func TestTinyTerminalDoesNotPanic(t *testing.T) {
	for _, size := range []struct{ w, h int }{
		{20, 8}, {40, 10}, {60, 15}, {80, 20},
	} {
		m := newTestModel(t, size.w, size.h)
		_ = m.View() // panics fail the test on their own
	}
}

func TestCanvasDrawsNodesAndWires(t *testing.T) {
	m := newTestModel(t, 140, 40)

	// Detail zoom, and with the side panels closed, so the assertions below can
	// only be satisfied by the canvas. Left open, a node name also appears in
	// the palette and the test passes without the graph being drawn at all.
	m.cam.Zoom = 0
	m.showPalette, m.showInspector = false, false
	m.layout()

	out := m.View()

	for _, want := range []string{"Manual Trigger", "Compare", "Log", "Wait"} {
		if !strings.Contains(out, want) {
			t.Errorf("frame does not contain node %q", want)
		}
	}

	// Box drawing for the node borders and at least one wire glyph.
	if !strings.ContainsAny(out, "╭╮╰╯") {
		t.Error("frame contains no node borders")
	}
	if !strings.ContainsAny(out, "─│") {
		t.Error("frame contains no wires")
	}
	if !strings.ContainsAny(out, "◉○") {
		t.Error("frame contains no port markers")
	}
}

// Zooming out must keep the frame valid; the level-of-detail switch is where
// geometry assumptions tend to break.
func TestEveryZoomLevelRenders(t *testing.T) {
	m := newTestModel(t, 120, 36)
	for z := 0; z < 4; z++ {
		m.cam.Zoom = z
		m.cache.dirty = true
		out := m.View()
		if len(strings.Split(out, "\n")) != 36 {
			t.Errorf("zoom %d: wrong height", z)
		}
	}
}

// The palette lists what this host can run, and nothing else.
func TestPaletteHidesNodesThisHostCannotRun(t *testing.T) {
	// The test model's capabilities hold only Proxmox and Ollama.
	m := newTestModel(t, 140, 40)

	for _, row := range m.palette.rows {
		if row.def != nil && !m.palette.available(row.def) {
			t.Errorf("palette lists %q, which this host cannot run", row.def.Type)
		}
	}

	var sawProxmox bool
	for _, row := range m.palette.rows {
		if row.def != nil && row.def.Category == "Proxmox" {
			sawProxmox = true
		}
		if row.def != nil && row.def.Category == "Docker" {
			t.Fatal("a Docker node is listed without the Docker capability")
		}
	}
	if !sawProxmox {
		t.Error("Proxmox nodes are missing even though the capability is present")
	}
}

// A category with nothing runnable in it must not leave an empty heading
// behind, which would read as a list that failed to load.
func TestPaletteDropsEmptyCategories(t *testing.T) {
	m := newTestModel(t, 140, 40)

	for i, row := range m.palette.rows {
		if row.heading == "" {
			continue
		}
		if i+1 >= len(m.palette.rows) || m.palette.rows[i+1].def == nil {
			t.Errorf("category %q has no entries under it", row.heading)
		}
	}
}

// ctrl+a is the escape hatch: it must bring back everything.
func TestShowAllRevealsUnavailableNodes(t *testing.T) {
	m := newTestModel(t, 140, 40)

	before := len(m.palette.rows)
	m.palette.showAll = true
	m.palette.rebuild()

	if len(m.palette.rows) <= before {
		t.Fatalf("show-all listed %d rows, no more than the %d filtered ones", len(m.palette.rows), before)
	}

	var sawDocker bool
	for _, row := range m.palette.rows {
		if row.def != nil && row.def.Category == "Docker" {
			sawDocker = true
		}
	}
	if !sawDocker {
		t.Error("show-all still hides the Docker nodes")
	}
}

// Hiding applies to the palette, not to work that already exists: a graph
// written on a better equipped host must stay openable and legible here.
func TestUnavailableNodeStillRendersOnTheCanvas(t *testing.T) {
	m := newTestModel(t, 140, 40)
	m.cam.Zoom = 0
	m.showPalette, m.showInspector = false, false
	m.layout()

	def, ok := registry.Get("docker.list")
	if !ok {
		t.Fatal("docker.list is not registered")
	}
	if m.runnable(def) {
		t.Fatal("test model unexpectedly has the Docker capability")
	}

	m.addNode(def)
	if n := m.ws().Node(m.cursor); n != nil {
		n.X, n.Y = 10, 10
	}
	m.reindex()

	if out := m.View(); !strings.Contains(out, "List Containers") {
		t.Error("a node whose capability is missing was not drawn on the canvas")
	}
}

// TestDumpFrame writes a frame to stdout under -v, so the layout can be
// eyeballed without starting a terminal session.
func TestDumpFrame(t *testing.T) {
	if os.Getenv("LOOM_DUMP") == "" {
		t.Skip("set LOOM_DUMP=1 to print a frame")
	}
	m := newTestModel(t, 140, 40)
	if z := os.Getenv("LOOM_ZOOM"); z != "" {
		m.cam.Zoom = int(z[0] - '0')
		m.cache.dirty = true
	}
	t.Log("\n" + m.View())
}

// TestDumpScript prints a frame containing a script node and the result popup,
// so both can be eyeballed without a terminal session.
func TestDumpScript(t *testing.T) {
	if os.Getenv("LOOM_DUMP") == "" {
		t.Skip("set LOOM_DUMP=1 to print a frame")
	}

	caps := &probe.Info{Caps: map[registry.Capability]bool{
		registry.CapPython: true,
		registry.CapNode:   true,
	}}
	doc := graph.NewDocument()
	m := New(context.Background(), doc, caps, nil)
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 150, Height: 34})
	m = updated.(Model)
	m.cam.Zoom = 0

	pyDef, _ := registry.Get("script.python")
	m.addNode(pyDef)
	py := m.ws().Node(m.cursor)
	py.X, py.Y = 6, 4

	jsDef, _ := registry.Get("script.javascript")
	m.addNode(jsDef)
	js := m.ws().Node(m.cursor)
	js.X, js.Y = 60, 4

	outDef, _ := registry.Get("core.output")
	m.addNode(outDef)
	out := m.ws().Node(m.cursor)
	out.X, out.Y = 112, 4

	m.ws().Connect(graph.Endpoint{Node: py.ID, Port: "action"}, graph.Endpoint{Node: js.ID, Port: "action"})
	m.ws().Connect(graph.Endpoint{Node: py.ID, Port: "greeting"}, graph.Endpoint{Node: js.ID, Port: "name"})
	m.ws().Connect(graph.Endpoint{Node: js.ID, Port: "action"}, graph.Endpoint{Node: out.ID, Port: "action"})
	m.ws().Connect(graph.Endpoint{Node: js.ID, Port: "greeting"}, graph.Endpoint{Node: out.ID, Port: "value"})
	m.reindex()
	m.sel = map[graph.NodeID]bool{}

	t.Log("\n=== canvas with script nodes ===\n" + m.View())

	m2, _ := m.Update(engineMsg{ev: engine.RunFinished{
		Run:      "demo",
		Duration: 1429 * time.Millisecond,
		Results: map[string]any{
			"summary": "6 of 8 running, 669.0 GiB allocated",
			"idle":    "idle: beammp, minecraft",
			"busiest": "ollama",
		},
	}})
	t.Log("\n=== result popup ===\n" + m2.(Model).View())
}

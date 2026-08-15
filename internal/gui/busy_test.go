package gui

import (
	"strings"
	"testing"

	"github.com/Das-L1/loom/internal/canvas"
	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/registry"
)

// render draws one element and returns the frame, so a display can be inspected
// without a terminal.
func render(t *testing.T, e graph.GUIElement, st *State, o Opts, w, h int) string {
	t.Helper()
	if o.Node == nil {
		o.Node = func(id graph.NodeID) *graph.Node {
			return &graph.Node{ID: id, Type: e.Kind,
				Options: map[string]any{"label": "Response", "busy": "Thinking"}}
		}
	}
	o.Def = registry.Get
	buf := canvas.NewBuffer(w, h)
	RenderTerminal(buf, &graph.GUILayout{W: w, H: h, Elements: []graph.GUIElement{e}}, st, o)
	return buf.String()
}

// While a run is in flight, a display waiting for its value must say so rather
// than show the answer to the previous question.
func TestWaitingDisplayShowsProgressNotTheOldValue(t *testing.T) {
	st := NewState()
	st.Set("n1", "the previous answer")

	e := graph.GUIElement{ID: "e1", Kind: "gui.display.text", Node: "n1", X: 0, Y: 0, W: 40, H: 6}
	out := render(t, e, st, Opts{
		Busy: func(graph.NodeID) bool { return true },
		Tick: 0,
	}, 42, 8)

	if strings.Contains(out, "previous answer") {
		t.Error("the last run's answer is still on screen while this one runs")
	}
	if !strings.Contains(out, "Thinking") {
		t.Errorf("no progress shown:\n%s", out)
	}
}

// Once the value arrives the display goes back to showing it.
func TestSettledDisplayShowsTheValue(t *testing.T) {
	st := NewState()
	st.Set("n1", "42 is the answer")

	e := graph.GUIElement{ID: "e1", Kind: "gui.display.text", Node: "n1", X: 0, Y: 0, W: 40, H: 6}
	out := render(t, e, st, Opts{Busy: func(graph.NodeID) bool { return false }}, 42, 8)

	if !strings.Contains(out, "42 is the answer") {
		t.Errorf("the value is not shown:\n%s", out)
	}
	if strings.Contains(out, "Thinking") {
		t.Error("still claiming to be working after the value arrived")
	}
}

// The animation has to actually move, or it reads as a frozen program.
func TestTheAnimationAdvances(t *testing.T) {
	e := graph.GUIElement{ID: "e1", Kind: "gui.display.text", Node: "n1", X: 0, Y: 0, W: 40, H: 6}
	busy := func(graph.NodeID) bool { return true }

	seen := map[string]bool{}
	for tick := 0; tick < 60; tick++ {
		out := render(t, e, NewState(), Opts{Busy: busy, Tick: tick}, 42, 8)
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, "Thinking") {
				seen[strings.TrimSpace(line)] = true
			}
		}
	}
	if len(seen) < 4 {
		t.Errorf("only %d distinct frames in 60 ticks; the animation is barely moving", len(seen))
	}
}

// Every display kind has to show progress, not just the text one -- a gauge
// that keeps last run's number while this run computes is telling a lie.
func TestEveryDisplayKindShowsProgress(t *testing.T) {
	for _, kind := range []string{
		"gui.display.text", "gui.display.number", "gui.display.gauge", "gui.display.status",
	} {
		t.Run(kind, func(t *testing.T) {
			st := NewState()
			st.Set("n1", map[string]any{"value": 99.0, "percent": 99.0, "text": "stale", "level": "bad"})

			e := graph.GUIElement{ID: "e1", Kind: kind, Node: "n1", X: 0, Y: 0, W: 40, H: 5}
			out := render(t, e, st, Opts{
				Node: func(id graph.NodeID) *graph.Node {
					return &graph.Node{ID: id, Type: kind,
						Options: map[string]any{"label": "L", "busy": "Thinking"}}
				},
				Busy: func(graph.NodeID) bool { return true },
			}, 42, 7)

			if !strings.Contains(out, "Thinking") {
				t.Errorf("%s shows no progress:\n%s", kind, out)
			}
			if strings.Contains(out, "99") || strings.Contains(out, "stale") {
				t.Errorf("%s is still showing the previous run's value:\n%s", kind, out)
			}
		})
	}
}

// A display with no run in flight must never animate.
func TestNothingAnimatesWhenIdle(t *testing.T) {
	e := graph.GUIElement{ID: "e1", Kind: "gui.display.text", Node: "n1", X: 0, Y: 0, W: 40, H: 6}
	out := render(t, e, NewState(), Opts{}, 42, 8) // Busy nil: no run
	if strings.Contains(out, "Thinking") || strings.Contains(out, "working") {
		t.Errorf("an idle panel is claiming to be busy:\n%s", out)
	}
}

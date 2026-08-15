package engine

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ludwig/loom/internal/graph"
	"github.com/ludwig/loom/internal/registry"
)

// order records the sequence nodes actually executed in, which is the thing
// most worth asserting about an execution engine.
var (
	orderMu sync.Mutex
	order   []string
)

func record(s string) {
	orderMu.Lock()
	defer orderMu.Unlock()
	order = append(order, s)
}

func resetOrder() {
	orderMu.Lock()
	defer orderMu.Unlock()
	order = nil
}

func snapshot() []string {
	orderMu.Lock()
	defer orderMu.Unlock()
	return append([]string(nil), order...)
}

func actionPort(id string) registry.Port {
	return registry.Port{ID: id, Name: id, Types: []registry.PortType{registry.TypeAction}}
}

func init() {
	registry.Register(&registry.NodeDef{
		Type:    "test.trigger",
		Name:    "Trigger",
		Outputs: []registry.Port{actionPort("action")},
		Run: func(rc registry.RunCtx) error {
			record("trigger")
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:    "test.step",
		Name:    "Step",
		Inputs:  []registry.Port{actionPort("action")},
		Options: []registry.Option{{ID: "label", Name: "Label", Kind: registry.OptText, Default: "step"}},
		Outputs: []registry.Port{actionPort("action")},
		Run: func(rc registry.RunCtx) error {
			record(rc.Opt("label").String())
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:   "test.branch",
		Name:   "Branch",
		Inputs: []registry.Port{actionPort("action"), {ID: "cond", Name: "Cond", Types: []registry.PortType{registry.TypeBool}}},
		Outputs: []registry.Port{
			actionPort("true"),
			actionPort("false"),
		},
		Run: func(rc registry.RunCtx) error {
			v, err := rc.In("cond")
			if err != nil {
				return err
			}
			record("branch")
			if v.Bool() {
				return rc.Next("true")
			}
			return rc.Next("false")
		},
	})

	// A pure data source: no action input, so the engine may evaluate it on
	// demand when something pulls from it.
	registry.Register(&registry.NodeDef{
		Type:    "test.value",
		Name:    "Value",
		Options: []registry.Option{{ID: "value", Name: "Value", Kind: registry.OptText, Default: ""}},
		Outputs: []registry.Port{{ID: "value", Name: "Value", Types: []registry.PortType{registry.TypeAny}}},
		Run: func(rc registry.RunCtx) error {
			record("pull")
			rc.Set("value", rc.Opt("value").String())
			return nil
		},
	})

	// Two nodes that pull from each other, to exercise cycle detection.
	registry.Register(&registry.NodeDef{
		Type:    "test.echo",
		Name:    "Echo",
		Inputs:  []registry.Port{{ID: "in", Name: "In", Types: []registry.PortType{registry.TypeAny}}},
		Outputs: []registry.Port{{ID: "out", Name: "Out", Types: []registry.PortType{registry.TypeAny}}},
		Run: func(rc registry.RunCtx) error {
			v, err := rc.In("in")
			if err != nil {
				return err
			}
			rc.Set("out", v.Raw())
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:   "test.sink",
		Name:   "Sink",
		Inputs: []registry.Port{actionPort("action"), {ID: "in", Name: "In", Types: []registry.PortType{registry.TypeAny}}},
		Run: func(rc registry.RunCtx) error {
			v, err := rc.In("in")
			if err != nil {
				return err
			}
			record("sink:" + v.String())
			return nil
		},
	})
}

func newWS() *graph.Workspace { return graph.NewWorkspace("test") }

func add(ws *graph.Workspace, id, typ string, opts map[string]any) *graph.Node {
	n := &graph.Node{ID: graph.NodeID(id), Type: typ, Options: opts, Consts: map[string]any{}}
	return ws.AddNode(n)
}

// runGraph executes a workspace and waits for the run to finish, returning the
// terminal error.
func runGraph(t *testing.T, ws *graph.Workspace, start string) error {
	t.Helper()
	resetOrder()

	r := New(ws, map[registry.Capability]bool{}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := r.Start(ctx, graph.NodeID(start)); err != nil {
		return err
	}

	for {
		select {
		case ev := <-r.Events():
			if fin, ok := ev.(RunFinished); ok {
				return fin.Err
			}
		case <-ctx.Done():
			t.Fatal("run did not finish")
		}
	}
}

func TestControlFlowsForwardInOrder(t *testing.T) {
	ws := newWS()
	add(ws, "t", "test.trigger", nil)
	add(ws, "a", "test.step", map[string]any{"label": "a"})
	add(ws, "b", "test.step", map[string]any{"label": "b"})
	ws.Connect(graph.Endpoint{Node: "t", Port: "action"}, graph.Endpoint{Node: "a", Port: "action"})
	ws.Connect(graph.Endpoint{Node: "a", Port: "action"}, graph.Endpoint{Node: "b", Port: "action"})

	if err := runGraph(t, ws, "t"); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	want := []string{"trigger", "a", "b"}
	if got := snapshot(); !equal(got, want) {
		t.Fatalf("executed %v, want %v", got, want)
	}
}

// Only the taken branch may run. If both ran, a graph that stops a container on
// the false path would stop it regardless of the condition.
func TestOnlyTheTakenBranchRuns(t *testing.T) {
	for _, tc := range []struct {
		cond string
		want []string
	}{
		{"true", []string{"trigger", "pull", "branch", "yes"}},
		{"", []string{"trigger", "pull", "branch", "no"}},
	} {
		ws := newWS()
		add(ws, "t", "test.trigger", nil)
		add(ws, "c", "test.value", map[string]any{"value": tc.cond})
		add(ws, "br", "test.branch", nil)
		add(ws, "y", "test.step", map[string]any{"label": "yes"})
		add(ws, "n", "test.step", map[string]any{"label": "no"})

		ws.Connect(graph.Endpoint{Node: "t", Port: "action"}, graph.Endpoint{Node: "br", Port: "action"})
		ws.Connect(graph.Endpoint{Node: "c", Port: "value"}, graph.Endpoint{Node: "br", Port: "cond"})
		ws.Connect(graph.Endpoint{Node: "br", Port: "true"}, graph.Endpoint{Node: "y", Port: "action"})
		ws.Connect(graph.Endpoint{Node: "br", Port: "false"}, graph.Endpoint{Node: "n", Port: "action"})

		if err := runGraph(t, ws, "t"); err != nil {
			t.Fatalf("cond %q: run failed: %v", tc.cond, err)
		}
		if got := snapshot(); !equal(got, tc.want) {
			t.Fatalf("cond %q: executed %v, want %v", tc.cond, got, tc.want)
		}
	}
}

// A pure data node feeding two consumers must still run once. Re-running it
// would double any side effect and, for infrastructure queries, double the cost.
func TestPulledValuesAreMemoisedPerRun(t *testing.T) {
	ws := newWS()
	add(ws, "t", "test.trigger", nil)
	add(ws, "v", "test.value", map[string]any{"value": "x"})
	add(ws, "s1", "test.sink", nil)
	add(ws, "s2", "test.sink", nil)

	ws.Connect(graph.Endpoint{Node: "t", Port: "action"}, graph.Endpoint{Node: "s1", Port: "action"})
	ws.Connect(graph.Endpoint{Node: "v", Port: "value"}, graph.Endpoint{Node: "s1", Port: "in"})
	ws.Connect(graph.Endpoint{Node: "v", Port: "value"}, graph.Endpoint{Node: "s2", Port: "in"})

	// s2 is reached by wiring it after s1 in the action chain.
	ws.Connect(graph.Endpoint{Node: "t", Port: "action"}, graph.Endpoint{Node: "s2", Port: "action"})

	if err := runGraph(t, ws, "t"); err != nil {
		t.Fatalf("run failed: %v", err)
	}

	got := snapshot()
	pulls := 0
	for _, s := range got {
		if s == "pull" {
			pulls++
		}
	}
	if pulls != 1 {
		t.Fatalf("data node ran %d times, want 1 (sequence %v)", pulls, got)
	}
	if !contains(got, "sink:x") {
		t.Fatalf("sink did not receive the pulled value (sequence %v)", got)
	}
}

// A loop in the data wires must be reported, not hung on.
func TestDataCycleIsDetected(t *testing.T) {
	ws := newWS()
	add(ws, "t", "test.trigger", nil)
	add(ws, "e1", "test.echo", nil)
	add(ws, "e2", "test.echo", nil)
	add(ws, "s", "test.sink", nil)

	ws.Connect(graph.Endpoint{Node: "t", Port: "action"}, graph.Endpoint{Node: "s", Port: "action"})
	ws.Connect(graph.Endpoint{Node: "e1", Port: "out"}, graph.Endpoint{Node: "s", Port: "in"})
	ws.Connect(graph.Endpoint{Node: "e2", Port: "out"}, graph.Endpoint{Node: "e1", Port: "in"})
	ws.Connect(graph.Endpoint{Node: "e1", Port: "out"}, graph.Endpoint{Node: "e2", Port: "in"})

	err := runGraph(t, ws, "t")
	if err == nil {
		t.Fatal("expected a cycle error")
	}
	if !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("error %q does not mention a cycle", err)
	}
}

// An endless action loop must terminate on the step budget rather than run
// until the user notices.
func TestRunawayLoopHitsStepLimit(t *testing.T) {
	ws := newWS()
	add(ws, "t", "test.trigger", nil)
	add(ws, "a", "test.step", map[string]any{"label": "a"})
	ws.Connect(graph.Endpoint{Node: "t", Port: "action"}, graph.Endpoint{Node: "a", Port: "action"})
	ws.Connect(graph.Endpoint{Node: "a", Port: "action"}, graph.Endpoint{Node: "a", Port: "action"})

	err := runGraph(t, ws, "t")
	if err == nil {
		t.Fatal("expected a step limit error")
	}
	if !strings.Contains(err.Error(), "steps") {
		t.Fatalf("error %q does not mention the step limit", err)
	}
}

// A node whose capability is missing must fail loudly rather than be skipped;
// silently doing nothing is the worst possible outcome for an automation graph.
func TestMissingCapabilityFailsTheRun(t *testing.T) {
	registry.Register(&registry.NodeDef{
		Type:     "test.needsdocker",
		Name:     "Needs Docker",
		Requires: []registry.Capability{registry.CapDocker},
		Inputs:   []registry.Port{actionPort("action")},
		Run: func(rc registry.RunCtx) error {
			record("should-not-run")
			return nil
		},
	})

	ws := newWS()
	add(ws, "t", "test.trigger", nil)
	add(ws, "d", "test.needsdocker", nil)
	ws.Connect(graph.Endpoint{Node: "t", Port: "action"}, graph.Endpoint{Node: "d", Port: "action"})

	err := runGraph(t, ws, "t")
	if err == nil {
		t.Fatal("expected a capability error")
	}
	if contains(snapshot(), "should-not-run") {
		t.Fatal("node body ran despite a missing capability")
	}
}

func TestRequiredInputWithNothingSupplyingItFails(t *testing.T) {
	registry.Register(&registry.NodeDef{
		Type:   "test.requires",
		Name:   "Requires",
		Inputs: []registry.Port{actionPort("action"), {ID: "need", Name: "Need", Types: []registry.PortType{registry.TypeText}, Required: true}},
		Run: func(rc registry.RunCtx) error {
			_, err := rc.In("need")
			return err
		},
	})

	ws := newWS()
	add(ws, "t", "test.trigger", nil)
	add(ws, "r", "test.requires", nil)
	ws.Connect(graph.Endpoint{Node: "t", Port: "action"}, graph.Endpoint{Node: "r", Port: "action"})

	if err := runGraph(t, ws, "t"); err == nil {
		t.Fatal("expected an error for the unsupplied required input")
	}
}

// A literal typed into the inspector stands in for a wire.
func TestConstantSuppliesAnUnwiredInput(t *testing.T) {
	ws := newWS()
	add(ws, "t", "test.trigger", nil)
	s := add(ws, "s", "test.sink", nil)
	s.Consts["in"] = "literal"
	ws.Connect(graph.Endpoint{Node: "t", Port: "action"}, graph.Endpoint{Node: "s", Port: "action"})

	if err := runGraph(t, ws, "t"); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if !contains(snapshot(), "sink:literal") {
		t.Fatalf("constant was not used (sequence %v)", snapshot())
	}
}

// A node reading a loop variable must be recomputed on every iteration.
//
// Memoisation makes a pure data node run once per run, which is right for a
// constant and badly wrong inside a loop: the first item's value would be
// reported for every pass, and the loop would look like it worked.
func TestLoopBodyRecomputesDerivedValues(t *testing.T) {
	registry.Register(&registry.NodeDef{
		Type:    "test.loop",
		Name:    "Loop",
		Inputs:  []registry.Port{actionPort("action")},
		Options: []registry.Option{{ID: "items", Name: "Items", Kind: registry.OptText, Default: ""}},
		Outputs: []registry.Port{
			actionPort("loop"),
			{ID: "item", Name: "Item", Types: []registry.PortType{registry.TypeAny}},
		},
		Run: func(rc registry.RunCtx) error {
			for _, item := range strings.Split(rc.Opt("items").String(), ",") {
				rc.Set("item", item)
				if err := rc.Next("loop"); err != nil {
					return err
				}
			}
			return nil
		},
	})

	// test.echo is pure, so its output is exactly what memoisation would pin.
	registry.Register(&registry.NodeDef{
		Type:    "test.upper",
		Name:    "Upper",
		Inputs:  []registry.Port{{ID: "in", Name: "In", Types: []registry.PortType{registry.TypeAny}}},
		Outputs: []registry.Port{{ID: "out", Name: "Out", Types: []registry.PortType{registry.TypeAny}}},
		Run: func(rc registry.RunCtx) error {
			v, err := rc.In("in")
			if err != nil {
				return err
			}
			rc.Set("out", strings.ToUpper(v.String()))
			return nil
		},
	})

	ws := newWS()
	add(ws, "t", "test.trigger", nil)
	add(ws, "l", "test.loop", map[string]any{"items": "alpha,beta,gamma"})
	add(ws, "u", "test.upper", nil)
	add(ws, "s", "test.sink", nil)

	ws.Connect(graph.Endpoint{Node: "t", Port: "action"}, graph.Endpoint{Node: "l", Port: "action"})
	ws.Connect(graph.Endpoint{Node: "l", Port: "loop"}, graph.Endpoint{Node: "s", Port: "action"})
	ws.Connect(graph.Endpoint{Node: "l", Port: "item"}, graph.Endpoint{Node: "u", Port: "in"})
	ws.Connect(graph.Endpoint{Node: "u", Port: "out"}, graph.Endpoint{Node: "s", Port: "in"})

	if err := runGraph(t, ws, "t"); err != nil {
		t.Fatalf("run failed: %v", err)
	}

	want := []string{"trigger", "sink:ALPHA", "sink:BETA", "sink:GAMMA"}
	if got := snapshot(); !equal(got, want) {
		t.Fatalf("loop produced %v, want %v", got, want)
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func contains(hay []string, needle string) bool {
	for _, s := range hay {
		if s == needle {
			return true
		}
	}
	return false
}

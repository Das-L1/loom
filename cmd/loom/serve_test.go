package main

import (
	"context"
	"io"
	"log"
	"sync"
	"testing"
	"time"

	"github.com/ludwig/loom/internal/engine"
	"github.com/ludwig/loom/internal/graph"
	"github.com/ludwig/loom/internal/registry"
)

// slowStep blocks long enough that a second event is guaranteed to arrive while
// the first run is still going.
var stepDelay = 150 * time.Millisecond

var (
	ranMu sync.Mutex
	ran   []string
)

func record(s string) {
	ranMu.Lock()
	defer ranMu.Unlock()
	ran = append(ran, s)
}

func recorded() []string {
	ranMu.Lock()
	defer ranMu.Unlock()
	return append([]string(nil), ran...)
}

func init() {
	registry.Register(&registry.NodeDef{
		Type:     "servetest.trigger",
		Name:     "Serve Test Trigger",
		Category: "Triggers",
		Options:  []registry.Option{{ID: "tag", Name: "Tag", Kind: registry.OptText, Default: "t"}},
		Outputs: []registry.Port{
			{ID: "action", Name: "Action", Types: []registry.PortType{registry.TypeAction}},
			{ID: "payload", Name: "Payload", Types: []registry.PortType{registry.TypeAny}},
		},
		Run: func(rc registry.RunCtx) error { return rc.Next("action") },
	})

	registry.Register(&registry.NodeDef{
		Type:     "servetest.slow",
		Name:     "Slow Step",
		Category: "Core",
		Inputs: []registry.Port{
			{ID: "action", Name: "Action", Types: []registry.PortType{registry.TypeAction}},
			{ID: "payload", Name: "Payload", Types: []registry.PortType{registry.TypeAny}},
		},
		Run: func(rc registry.RunCtx) error {
			v, _ := rc.In("payload")
			record(v.String())
			select {
			case <-time.After(stepDelay):
			case <-rc.Ctx().Done():
			}
			return nil
		},
	})
}

// testServer builds a daemon over one workspace holding two triggers, which is
// the shape that used to lose events.
func testServer(t *testing.T) (*server, *bound, *bound) {
	t.Helper()

	ws := graph.NewWorkspace("Test")
	t1 := ws.AddNode(&graph.Node{Type: "servetest.trigger", Options: map[string]any{"tag": "one"}})
	t2 := ws.AddNode(&graph.Node{Type: "servetest.trigger", Options: map[string]any{"tag": "two"}})
	step := ws.AddNode(&graph.Node{Type: "servetest.slow"})

	for _, tn := range []*graph.Node{t1, t2} {
		ws.Connect(graph.Endpoint{Node: tn.ID, Port: "action"}, graph.Endpoint{Node: step.ID, Port: "action"})
	}
	// Only the first trigger feeds the payload. The second run therefore pulls
	// from a trigger that did not start it, which is exactly the case that used
	// to re-execute that trigger and fire an extra run.
	ws.Connect(graph.Endpoint{Node: t1.ID, Port: "payload"}, graph.Endpoint{Node: step.ID, Port: "payload"})

	caps := map[registry.Capability]bool{}
	runner := engine.New(ws, caps, nil)
	queue := &runQueue{}

	s := &server{logger: log.New(io.Discard, "", 0)}
	go drainEvents(runner, s.logger, ws)

	defOf := func(n *graph.Node) *registry.NodeDef {
		d, _ := registry.Get(n.Type)
		return d
	}
	b1 := &bound{file: "test.json", ws: ws, node: t1, def: defOf(t1), runner: runner, queue: queue}
	b2 := &bound{file: "test.json", ws: ws, node: t2, def: defOf(t2), runner: runner, queue: queue}
	s.bounds = []*bound{b1, b2}

	ranMu.Lock()
	ran = nil
	ranMu.Unlock()

	return s, b1, b2
}

// The regression: two triggers in one workspace share a Runner, and the second
// event used to be answered "accepted" and then discarded, because the engine
// refused a concurrent run and fire() only logged it.
func TestSecondEventIsQueuedNotDropped(t *testing.T) {
	s, b1, b2 := testServer(t)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	s.fire(ctx, b1, map[string]any{"payload": "first"})
	// Arrives while the first run is still in its slow step.
	time.Sleep(20 * time.Millisecond)
	s.fire(ctx, b2, map[string]any{"payload": "second"})

	s.waitIdle(10 * time.Second)

	got := recorded()
	if len(got) != 2 {
		t.Fatalf("%d run(s) happened, want 2 — an event was dropped: %v", len(got), got)
	}
	// Serialised, and in arrival order.
	if got[0] != "first" {
		t.Fatalf("runs happened as %v, want the first payload first", got)
	}
	// The second run pulls from a trigger that did not start it, so its payload
	// is unset rather than borrowed -- and crucially it is one run, not two.
	if got[1] != "" {
		t.Fatalf("second run saw %q, want an unset payload", got[1])
	}
}

// Serialised must mean one at a time, not all at once.
func TestRunsOfOneWorkspaceDoNotOverlap(t *testing.T) {
	s, b1, b2 := testServer(t)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	start := time.Now()
	s.fire(ctx, b1, map[string]any{"payload": "a"})
	s.fire(ctx, b2, map[string]any{"payload": "b"})
	s.waitIdle(10 * time.Second)

	// Two runs each holding the step for stepDelay cannot finish in less than
	// two of them if they were genuinely serialised.
	if elapsed := time.Since(start); elapsed < 2*stepDelay {
		t.Fatalf("two runs finished in %s, less than the %s two serialised runs need — they overlapped",
			elapsed, 2*stepDelay)
	}
}

// A different workspace has its own Runner and its own queue, so a graph
// sitting in a delay must not hold up an unrelated one.
func TestDifferentWorkspacesRunConcurrently(t *testing.T) {
	sA, a, _ := testServer(t)
	_, bOther, _ := testServer(t)

	// Give the second trigger its own queue and runner, as load() does.
	sA.bounds = append(sA.bounds, bOther)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	start := time.Now()
	sA.fire(ctx, a, map[string]any{"payload": "a"})
	sA.fire(ctx, bOther, map[string]any{"payload": "b"})
	sA.waitIdle(10 * time.Second)

	// Back to back these would take at least two step delays plus two settles;
	// overlapped they take about one of each. The threshold sits between.
	if elapsed := time.Since(start); elapsed >= 2*stepDelay+150*time.Millisecond {
		t.Fatalf("independent workspaces took %s, as if serialised", elapsed)
	}
}

// The queue is bounded: a runaway topic must not grow memory without limit.
func TestQueueIsBounded(t *testing.T) {
	s, b1, _ := testServer(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	for i := 0; i < queueDepth+20; i++ {
		s.fire(ctx, b1, map[string]any{"payload": "x"})
	}

	b1.queue.mu.Lock()
	waiting := len(b1.queue.pending)
	b1.queue.mu.Unlock()

	if waiting > queueDepth {
		t.Fatalf("%d events queued, above the cap of %d", waiting, queueDepth)
	}
	cancel()
}

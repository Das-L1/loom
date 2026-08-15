package engine

import (
	"context"
	"fmt"
	"math/rand"
	"sync"
	"time"

	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/registry"
)

// MaxSteps bounds how many nodes a single run may execute. A graph with a loop
// in it is a legitimate thing to build; a graph that loops forever is not
// something the user should have to notice by watching their homelab churn.
const MaxSteps = 10000

// Runner executes graphs and reports progress on a channel.
type Runner struct {
	ws     *graph.Workspace
	caps   map[registry.Capability]bool
	events chan any
	audit  *Audit

	mu     sync.RWMutex
	states map[graph.NodeID]NodeState
	cancel context.CancelFunc
	active RunID
}

// New creates a runner over a workspace.
func New(ws *graph.Workspace, caps map[registry.Capability]bool, audit *Audit) *Runner {
	return &Runner{
		ws:     ws,
		caps:   caps,
		events: make(chan any, 256),
		audit:  audit,
		states: map[graph.NodeID]NodeState{},
	}
}

// Events is the stream the TUI listens on.
func (r *Runner) Events() <-chan any { return r.events }

// SetWorkspace points the runner at a different workspace, used when the user
// switches tabs.
func (r *Runner) SetWorkspace(ws *graph.Workspace) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ws = ws
}

// State reports a node's state in the current run.
func (r *Runner) State(id graph.NodeID) NodeState {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.states[id]
}

// Running reports whether a run is in flight.
func (r *Runner) Running() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cancel != nil
}

// Cancel stops the current run.
func (r *Runner) Cancel() {
	r.mu.Lock()
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (r *Runner) setState(id graph.NodeID, s NodeState) {
	r.mu.Lock()
	r.states[id] = s
	r.mu.Unlock()
}

func (r *Runner) emit(ctx context.Context, ev any) {
	select {
	case r.events <- ev:
	case <-ctx.Done():
	}
}

// Start executes the graph from the given node in a background goroutine.
//
// Only one run is allowed at a time. Concurrent runs against the same
// infrastructure would interleave their mutations, and the resulting audit
// trail would be far harder to read back than the feature is worth.
func (r *Runner) Start(parent context.Context, start graph.NodeID) (RunID, error) {
	return r.StartWith(parent, start, nil)
}

// StartWith executes the graph from a node, pre-loading that node's outputs.
//
// This is how an event reaches a graph. The daemon seeds the trigger's output
// ports with the message it received, so the trigger node itself does nothing
// but hand control on, and the payload arrives downstream through the ordinary
// pull path rather than through a side channel the rest of the engine would
// have to know about.
func (r *Runner) StartWith(parent context.Context, start graph.NodeID, seed map[string]any) (RunID, error) {
	r.mu.Lock()
	if r.cancel != nil {
		r.mu.Unlock()
		return "", fmt.Errorf("a run is already in progress")
	}
	ctx, cancel := context.WithCancel(parent)
	r.cancel = cancel
	id := RunID(fmt.Sprintf("run-%d-%04d", time.Now().Unix(), rand.Intn(10000)))
	r.active = id
	r.states = map[graph.NodeID]NodeState{}
	ws := r.ws
	r.mu.Unlock()

	// Nodes whose ports follow their options (scripts, templates) are reshaped
	// before anything runs. The TUI keeps DynIn in step as the user edits, but
	// a graph written by hand or by another tool arrives without it, and its
	// wires would otherwise point at ports the engine does not believe in.
	reshapeAll(ws)

	go func() {
		began := time.Now()
		r.emit(ctx, RunStarted{Run: id, Start: start, At: began})

		rn := &run{
			id:      id,
			runner:  r,
			ws:      ws,
			ctx:     ctx,
			outputs: map[graph.Endpoint]registry.Value{},
			pulling: map[graph.NodeID]bool{},
			vars:    map[string]registry.Value{},
			results: map[string]any{},
		}
		for port, v := range seed {
			rn.outputs[graph.Endpoint{Node: start, Port: port}] = registry.V(v)
		}
		err := rn.exec(start)

		r.emit(ctx, RunFinished{
			Run:      id,
			Err:      err,
			Duration: time.Since(began),
			Results:  rn.snapshotResults(),
		})

		r.mu.Lock()
		r.cancel = nil
		r.mu.Unlock()
		cancel()
	}()

	return id, nil
}

// run is the state of one execution.
type run struct {
	id      RunID
	runner  *Runner
	ws      *graph.Workspace
	ctx     context.Context
	outputs map[graph.Endpoint]registry.Value
	pulling map[graph.NodeID]bool
	steps   int

	varsMu sync.Mutex
	vars   map[string]registry.Value

	resultsMu sync.Mutex
	results   map[string]any
}

// snapshotResults copies the collected results so the caller cannot race with a
// run that is still finishing.
func (rn *run) snapshotResults() map[string]any {
	rn.resultsMu.Lock()
	defer rn.resultsMu.Unlock()
	if len(rn.results) == 0 {
		return nil
	}
	out := make(map[string]any, len(rn.results))
	for k, v := range rn.results {
		out[k] = v
	}
	return out
}

func (rn *run) exec(id graph.NodeID) error {
	if err := rn.ctx.Err(); err != nil {
		return err
	}
	rn.steps++
	if rn.steps > MaxSteps {
		return fmt.Errorf("run exceeded %d steps; check the graph for a runaway loop", MaxSteps)
	}

	node := rn.ws.Node(id)
	if node == nil {
		return fmt.Errorf("node %s no longer exists", id)
	}
	def, ok := registry.Get(node.Type)
	if !ok {
		return fmt.Errorf("node %s has unknown type %q", id, node.Type)
	}

	if missing := rn.runner.missingCaps(def); len(missing) > 0 {
		err := fmt.Errorf("%s requires %v, which this host does not provide", def.Name, missing)
		rn.runner.setState(id, StateFail)
		rn.runner.emit(rn.ctx, NodeFinished{Run: rn.id, Node: id, Err: err})
		return err
	}

	rn.runner.setState(id, StateRunning)
	rn.runner.emit(rn.ctx, NodeStarted{Run: rn.id, Node: id})

	nc := &nodeCtx{run: rn, node: node, def: def}
	err := def.Run(nc)

	if err != nil {
		rn.runner.setState(id, StateFail)
	} else {
		rn.runner.setState(id, StateOK)
	}
	rn.runner.emit(rn.ctx, NodeFinished{Run: rn.id, Node: id, Err: err})
	return err
}

// valueOf resolves an output endpoint, evaluating the producing node if it is a
// pure data source that has not run yet.
//
// A node that sits in the action chain is not evaluated here: its outputs only
// become meaningful once control actually reaches it, and running it early
// would fire side effects out of order.
func (rn *run) valueOf(src graph.Endpoint) (registry.Value, error) {
	if v, ok := rn.outputs[src]; ok {
		return v, nil
	}

	node := rn.ws.Node(src.Node)
	if node == nil {
		return registry.V(nil), fmt.Errorf("wire references missing node %s", src.Node)
	}
	def, ok := registry.Get(node.Type)
	if !ok {
		return registry.V(nil), fmt.Errorf("node %s has unknown type %q", src.Node, node.Type)
	}

	// A node may be evaluated on demand only if it takes no part in control
	// flow at all -- neither accepting it nor emitting it.
	//
	// Testing only for action inputs was not enough. A trigger has none, so it
	// looked pure, and pulling a value from one executed it -- whereupon its
	// Run called Next and fired its entire downstream chain. A graph with two
	// triggers where one reads the other's payload would run the wrong branch,
	// silently, because a pull had pushed control.
	pure := true
	for _, p := range node.Inputs(def) {
		if p.IsAction() {
			pure = false
			break
		}
	}
	if pure {
		for _, p := range node.Outputs(def) {
			if p.IsAction() {
				pure = false
				break
			}
		}
	}
	if !pure {
		// Not yet reached by control flow; its outputs are simply unset.
		return registry.V(nil), nil
	}

	if rn.pulling[src.Node] {
		return registry.V(nil), fmt.Errorf("cycle in data wires through node %s", src.Node)
	}
	rn.pulling[src.Node] = true
	defer delete(rn.pulling, src.Node)

	if missing := rn.runner.missingCaps(def); len(missing) > 0 {
		return registry.V(nil), fmt.Errorf("%s requires %v, which this host does not provide", def.Name, missing)
	}

	nc := &nodeCtx{run: rn, node: node, def: def}
	if err := def.Run(nc); err != nil {
		return registry.V(nil), fmt.Errorf("%s: %w", def.Name, err)
	}
	return rn.outputs[src], nil
}

// invalidateDownstream drops memoised outputs of every node fed, directly or
// indirectly, by the given endpoint.
//
// The visited set guards against data wires that loop back on themselves; such
// a graph is rejected when it is pulled, but invalidation runs before that and
// must not spin on it.
func (rn *run) invalidateDownstream(src graph.Endpoint, visited map[graph.NodeID]bool) {
	for _, target := range rn.ws.TargetsOf(src) {
		if visited[target.Node] {
			continue
		}
		visited[target.Node] = true

		node := rn.ws.Node(target.Node)
		if node == nil {
			continue
		}
		def, ok := registry.Get(node.Type)
		if !ok {
			continue
		}

		for _, out := range node.Outputs(def) {
			ep := graph.Endpoint{Node: target.Node, Port: out.ID}
			if _, cached := rn.outputs[ep]; !cached {
				continue
			}
			delete(rn.outputs, ep)
			rn.invalidateDownstream(ep, visited)
		}
	}
}

func (r *Runner) missingCaps(def *registry.NodeDef) []registry.Capability {
	var missing []registry.Capability
	for _, c := range def.Requires {
		if !r.caps[c] {
			missing = append(missing, c)
		}
	}
	return missing
}

// reshapeAll recomputes every node's dynamic ports from its current options.
// For a graph the TUI saved this is a no-op; for one that came from elsewhere
// it is what makes the wires the author drew resolve to real ports.
func reshapeAll(ws *graph.Workspace) {
	for _, n := range ws.Nodes {
		def, ok := registry.Get(n.Type)
		if !ok || def.Reshape == nil {
			continue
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
		ws.SetDynamicPorts(n.ID, def, in, out)
	}
}

// Triggers returns the entry-point nodes of a workspace, which is what the
// "run" command offers when the user has not selected a node.
func Triggers(ws *graph.Workspace) []*graph.Node {
	var out []*graph.Node
	for _, n := range ws.Nodes {
		if def, ok := registry.Get(n.Type); ok && def.IsTrigger() {
			out = append(out, n)
		}
	}
	return out
}

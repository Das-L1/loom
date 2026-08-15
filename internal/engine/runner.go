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

const MaxSteps = 10000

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

func New(ws *graph.Workspace, caps map[registry.Capability]bool, audit *Audit) *Runner {
	return &Runner{
		ws:     ws,
		caps:   caps,
		events: make(chan any, 256),
		audit:  audit,
		states: map[graph.NodeID]NodeState{},
	}
}

func (r *Runner) Events() <-chan any { return r.events }

func (r *Runner) SetWorkspace(ws *graph.Workspace) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ws = ws
}

func (r *Runner) State(id graph.NodeID) NodeState {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.states[id]
}

func (r *Runner) Running() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cancel != nil
}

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

func (r *Runner) Start(parent context.Context, start graph.NodeID) (RunID, error) {
	return r.StartWith(parent, start, nil)
}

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

func Triggers(ws *graph.Workspace) []*graph.Node {
	var out []*graph.Node
	for _, n := range ws.Nodes {
		if def, ok := registry.Get(n.Type); ok && def.IsTrigger() {
			out = append(out, n)
		}
	}
	return out
}

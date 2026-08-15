package graph

import (
	"encoding/json"
	"fmt"
	"math/rand"

	"github.com/Das-L1/loom/internal/registry"
)

type NodeID string

type Endpoint struct {
	Node NodeID `json:"node"`
	Port string `json:"port"`
}

func (e Endpoint) String() string { return fmt.Sprintf("%s.%s", e.Node, e.Port) }

type Wire struct {
	From Endpoint `json:"from"`
	To   Endpoint `json:"to"`
}

type Node struct {
	ID    NodeID `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title,omitempty"`

	X int `json:"x"`
	Y int `json:"y"`
	Z int `json:"z,omitempty"`
	W int `json:"w,omitempty"`
	H int `json:"h,omitempty"`

	Color  string `json:"color,omitempty"`
	Locked bool   `json:"locked,omitempty"`

	Options map[string]any `json:"options,omitempty"`

	Consts map[string]any `json:"consts,omitempty"`

	DynIn  []registry.Port `json:"dynIn,omitempty"`
	DynOut []registry.Port `json:"dynOut,omitempty"`
}

func (n *Node) Inputs(def *registry.NodeDef) []registry.Port {
	if len(n.DynIn) == 0 {
		return def.Inputs
	}
	out := make([]registry.Port, 0, len(def.Inputs)+len(n.DynIn))
	return append(append(out, def.Inputs...), n.DynIn...)
}

func (n *Node) Outputs(def *registry.NodeDef) []registry.Port {
	if len(n.DynOut) == 0 {
		return def.Outputs
	}
	out := make([]registry.Port, 0, len(def.Outputs)+len(n.DynOut))
	return append(append(out, def.Outputs...), n.DynOut...)
}

func (n *Node) Input(def *registry.NodeDef, id string) (registry.Port, bool) {
	for _, p := range n.Inputs(def) {
		if p.ID == id {
			return p, true
		}
	}
	return registry.Port{}, false
}

func (n *Node) Output(def *registry.NodeDef, id string) (registry.Port, bool) {
	for _, p := range n.Outputs(def) {
		if p.ID == id {
			return p, true
		}
	}
	return registry.Port{}, false
}

func (w *Workspace) SetDynamicPorts(id NodeID, def *registry.NodeDef, in, out []registry.Port) {
	n := w.Node(id)
	if n == nil {
		return
	}
	n.DynIn, n.DynOut = in, out

	valid := map[string]bool{}
	for _, p := range n.Inputs(def) {
		valid["in:"+p.ID] = true
	}
	for _, p := range n.Outputs(def) {
		valid["out:"+p.ID] = true
	}

	kept := w.Wires[:0]
	for _, wire := range w.Wires {
		if wire.To.Node == id && !valid["in:"+wire.To.Port] {
			continue
		}
		if wire.From.Node == id && !valid["out:"+wire.From.Port] {
			continue
		}
		kept = append(kept, wire)
	}
	w.Wires = kept
}

type Note struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	X     int    `json:"x"`
	Y     int    `json:"y"`
	W     int    `json:"w"`
	H     int    `json:"h"`
	Color string `json:"color,omitempty"`
}

type Workspace struct {
	ID    string     `json:"id"`
	Title string     `json:"title"`
	Nodes []*Node    `json:"nodes"`
	Wires []Wire     `json:"wires"`
	Notes []Note     `json:"notes,omitempty"`
	GUI   *GUILayout `json:"gui,omitempty"`

	CamX    int `json:"camX"`
	CamY    int `json:"camY"`
	CamZoom int `json:"camZoom"`

	index map[NodeID]*Node
}

type Document struct {
	Version    int          `json:"version"`
	Workspaces []*Workspace `json:"workspaces"`
	Active     int          `json:"active"`

	path string
}

func NewDocument() *Document {
	return &Document{
		Version:    1,
		Workspaces: []*Workspace{NewWorkspace("Main")},
	}
}

func NewWorkspace(title string) *Workspace {
	return &Workspace{
		ID:      randID(10),
		Title:   title,
		CamZoom: 1,
		index:   map[NodeID]*Node{},
	}
}

func (d *Document) Path() string { return d.path }

func (d *Document) SetPath(p string) { d.path = p }

func (d *Document) Current() *Workspace {
	if len(d.Workspaces) == 0 {
		d.Workspaces = append(d.Workspaces, NewWorkspace("Main"))
	}
	if d.Active < 0 || d.Active >= len(d.Workspaces) {
		d.Active = 0
	}
	return d.Workspaces[d.Active]
}

func (w *Workspace) Node(id NodeID) *Node {
	if w.index == nil {
		w.reindex()
	}
	return w.index[id]
}

func (w *Workspace) reindex() {
	w.index = make(map[NodeID]*Node, len(w.Nodes))
	for _, n := range w.Nodes {
		w.index[n.ID] = n
	}
}

func (w *Workspace) AddNode(n *Node) *Node {
	if n.ID == "" {
		n.ID = NodeID(randID(8))
	}
	if n.Options == nil {
		n.Options = map[string]any{}
	}
	if n.Consts == nil {
		n.Consts = map[string]any{}
	}
	w.Nodes = append(w.Nodes, n)
	if w.index == nil {
		w.reindex()
	} else {
		w.index[n.ID] = n
	}
	return n
}

func (w *Workspace) RemoveNode(id NodeID) {
	for i, n := range w.Nodes {
		if n.ID == id {
			w.Nodes = append(w.Nodes[:i], w.Nodes[i+1:]...)
			break
		}
	}
	delete(w.index, id)
	kept := w.Wires[:0]
	for _, wire := range w.Wires {
		if wire.From.Node != id && wire.To.Node != id {
			kept = append(kept, wire)
		}
	}
	w.Wires = kept
}

func (w *Workspace) Connect(from, to Endpoint) {
	wire := Wire{From: from, To: to}
	for _, existing := range w.Wires {
		if existing == wire {
			return
		}
	}
	w.Wires = append(w.Wires, wire)
}

func (w *Workspace) Disconnect(to Endpoint) {
	kept := w.Wires[:0]
	for _, wire := range w.Wires {
		if wire.To != to {
			kept = append(kept, wire)
		}
	}
	w.Wires = kept
}

func (w *Workspace) RemoveWire(target Wire) {
	kept := w.Wires[:0]
	for _, wire := range w.Wires {
		if wire != target {
			kept = append(kept, wire)
		}
	}
	w.Wires = kept
}

func (w *Workspace) SourceOf(in Endpoint) (Endpoint, bool) {
	for _, wire := range w.Wires {
		if wire.To == in {
			return wire.From, true
		}
	}
	return Endpoint{}, false
}

func (w *Workspace) TargetsOf(out Endpoint) []Endpoint {
	var res []Endpoint
	for _, wire := range w.Wires {
		if wire.From == out {
			res = append(res, wire.To)
		}
	}
	return res
}

func (w *Workspace) BringToFront(id NodeID) {
	max := 0
	for _, n := range w.Nodes {
		if n.Z > max {
			max = n.Z
		}
	}
	if n := w.Node(id); n != nil {
		n.Z = max + 1
	}
}

func (w *Workspace) Snapshot() []byte {
	b, err := json.Marshal(w)
	if err != nil {
		return nil
	}
	return b
}

func (w *Workspace) Restore(b []byte) error {
	var restored Workspace
	if err := json.Unmarshal(b, &restored); err != nil {
		return err
	}
	w.ID, w.Title = restored.ID, restored.Title
	w.Nodes, w.Wires, w.Notes = restored.Nodes, restored.Wires, restored.Notes
	w.GUI = restored.GUI
	w.CamX, w.CamY, w.CamZoom = restored.CamX, restored.CamY, restored.CamZoom
	for _, n := range w.Nodes {
		if n.Options == nil {
			n.Options = map[string]any{}
		}
		if n.Consts == nil {
			n.Consts = map[string]any{}
		}
	}
	w.reindex()
	return nil
}

func CloneNodes(nodes []*Node, wires []Wire) ([]*Node, []Wire) {
	idMap := make(map[NodeID]NodeID, len(nodes))
	clones := make([]*Node, 0, len(nodes))

	for _, n := range nodes {
		clone := *n
		clone.ID = NodeID(randID(8))
		clone.Options = map[string]any{}
		clone.Consts = map[string]any{}
		for k, v := range n.Options {
			clone.Options[k] = v
		}
		for k, v := range n.Consts {
			clone.Consts[k] = v
		}
		clone.DynIn = append([]registry.Port(nil), n.DynIn...)
		clone.DynOut = append([]registry.Port(nil), n.DynOut...)

		idMap[n.ID] = clone.ID
		clones = append(clones, &clone)
	}

	var kept []Wire
	for _, w := range wires {
		from, okFrom := idMap[w.From.Node]
		to, okTo := idMap[w.To.Node]
		if !okFrom || !okTo {
			continue
		}
		kept = append(kept, Wire{
			From: Endpoint{Node: from, Port: w.From.Port},
			To:   Endpoint{Node: to, Port: w.To.Port},
		})
	}
	return clones, kept
}

func (w *Workspace) WiresAmong(ids map[NodeID]bool) []Wire {
	var out []Wire
	for _, wire := range w.Wires {
		if ids[wire.From.Node] && ids[wire.To.Node] {
			out = append(out, wire)
		}
	}
	return out
}

func NewNoteID() string { return randID(8) }

const idAlphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

func randID(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = idAlphabet[rand.Intn(len(idAlphabet))]
	}
	return string(b)
}

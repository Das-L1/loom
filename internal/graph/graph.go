// Package graph holds the document model: the nodes, wires and notes the user
// arranges on the canvas, independent of how they are drawn or executed.
package graph

import (
	"encoding/json"
	"fmt"
	"math/rand"

	"github.com/ludwig/loom/internal/registry"
)

// NodeID identifies a node instance within a workspace.
type NodeID string

// Endpoint is one side of a wire: a specific port on a specific node.
type Endpoint struct {
	Node NodeID `json:"node"`
	Port string `json:"port"`
}

func (e Endpoint) String() string { return fmt.Sprintf("%s.%s", e.Node, e.Port) }

// Wire connects an output endpoint to an input endpoint.
//
// Both action (control) and data connections are wires; which one it is follows
// from the port types, not from a flag here. That keeps the canvas model simple
// and lets the renderer colour by type without special cases.
type Wire struct {
	From Endpoint `json:"from"`
	To   Endpoint `json:"to"`
}

// Node is one instance placed on the canvas.
type Node struct {
	ID    NodeID `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title,omitempty"` // user rename; empty means use the def name

	// Position and size are in world units. The camera divides these down to
	// terminal cells, so world units stay stable across zoom levels.
	X int `json:"x"`
	Y int `json:"y"`
	Z int `json:"z,omitempty"`
	W int `json:"w,omitempty"`
	H int `json:"h,omitempty"`

	Color  string `json:"color,omitempty"`
	Locked bool   `json:"locked,omitempty"`

	// Options are inspector settings keyed by option id.
	Options map[string]any `json:"options,omitempty"`

	// Consts are literal values for inputs that have no incoming wire. This is
	// what lets a user type "60" into a delay node instead of wiring a number
	// node into it for every trivial constant.
	Consts map[string]any `json:"consts,omitempty"`

	// DynIn and DynOut are ports this instance has beyond those its definition
	// declares. A script node derives them from the code the user wrote, so two
	// instances of the same type can have completely different ports. They are
	// saved with the document, so a graph opens with its wiring intact even
	// before the script that produced those ports has been re-examined.
	DynIn  []registry.Port `json:"dynIn,omitempty"`
	DynOut []registry.Port `json:"dynOut,omitempty"`
}

// Inputs returns the node's effective input ports: those of its definition
// followed by any it grew itself.
func (n *Node) Inputs(def *registry.NodeDef) []registry.Port {
	if len(n.DynIn) == 0 {
		return def.Inputs
	}
	out := make([]registry.Port, 0, len(def.Inputs)+len(n.DynIn))
	return append(append(out, def.Inputs...), n.DynIn...)
}

// Outputs returns the node's effective output ports.
func (n *Node) Outputs(def *registry.NodeDef) []registry.Port {
	if len(n.DynOut) == 0 {
		return def.Outputs
	}
	out := make([]registry.Port, 0, len(def.Outputs)+len(n.DynOut))
	return append(append(out, def.Outputs...), n.DynOut...)
}

// Input looks up an effective input port by id.
func (n *Node) Input(def *registry.NodeDef, id string) (registry.Port, bool) {
	for _, p := range n.Inputs(def) {
		if p.ID == id {
			return p, true
		}
	}
	return registry.Port{}, false
}

// Output looks up an effective output port by id.
func (n *Node) Output(def *registry.NodeDef, id string) (registry.Port, bool) {
	for _, p := range n.Outputs(def) {
		if p.ID == id {
			return p, true
		}
	}
	return registry.Port{}, false
}

// SetDynamicPorts replaces the instance's own ports and removes any wire left
// pointing at a port that no longer exists.
//
// Rewriting a script is allowed to delete ports, and a wire to a vanished port
// would otherwise sit in the document as an invisible connection that fails
// only when the graph is run.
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

// Note is a free-floating comment box on the canvas.
type Note struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	X     int    `json:"x"`
	Y     int    `json:"y"`
	W     int    `json:"w"`
	H     int    `json:"h"`
	Color string `json:"color,omitempty"`
}

// Workspace is one tab: an independent graph with its own saved camera.
type Workspace struct {
	ID    string     `json:"id"`
	Title string     `json:"title"`
	Nodes []*Node    `json:"nodes"`
	Wires []Wire     `json:"wires"`
	Notes []Note     `json:"notes,omitempty"`
	GUI   *GUILayout `json:"gui,omitempty"`

	// Saved camera, so reopening a document returns to where the user was.
	CamX    int `json:"camX"`
	CamY    int `json:"camY"`
	CamZoom int `json:"camZoom"`

	index map[NodeID]*Node
}

// Document is the whole file: a set of workspaces plus which one is active.
type Document struct {
	Version    int          `json:"version"`
	Workspaces []*Workspace `json:"workspaces"`
	Active     int          `json:"active"`

	path string
}

// NewDocument returns a document with one empty workspace.
func NewDocument() *Document {
	return &Document{
		Version:    1,
		Workspaces: []*Workspace{NewWorkspace("Main")},
	}
}

// NewWorkspace returns an empty workspace at the default zoom level.
func NewWorkspace(title string) *Workspace {
	return &Workspace{
		ID:      randID(10),
		Title:   title,
		CamZoom: 1, // L1 "Normal"
		index:   map[NodeID]*Node{},
	}
}

// Path reports where the document was loaded from or will be saved to.
func (d *Document) Path() string { return d.path }

// SetPath sets the save location.
func (d *Document) SetPath(p string) { d.path = p }

// Current returns the active workspace, clamping a stale index.
func (d *Document) Current() *Workspace {
	if len(d.Workspaces) == 0 {
		d.Workspaces = append(d.Workspaces, NewWorkspace("Main"))
	}
	if d.Active < 0 || d.Active >= len(d.Workspaces) {
		d.Active = 0
	}
	return d.Workspaces[d.Active]
}

// Node looks up a node by id.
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

// AddNode places a node and returns it.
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

// RemoveNode deletes a node and every wire touching it.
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

// Connect adds a wire, ignoring an exact duplicate.
//
// Fan-in is allowed here because it is meaningful for control flow: several
// branches converging on the same next step is ordinary graph shape. Data
// inputs are different -- two sources would make the pulled value ambiguous --
// so callers wiring a data port call Disconnect first. Deciding that here would
// require the graph package to know port types, which is the registry's job.
func (w *Workspace) Connect(from, to Endpoint) {
	wire := Wire{From: from, To: to}
	for _, existing := range w.Wires {
		if existing == wire {
			return
		}
	}
	w.Wires = append(w.Wires, wire)
}

// Disconnect removes any wire feeding the given input endpoint.
func (w *Workspace) Disconnect(to Endpoint) {
	kept := w.Wires[:0]
	for _, wire := range w.Wires {
		if wire.To != to {
			kept = append(kept, wire)
		}
	}
	w.Wires = kept
}

// RemoveWire deletes one specific wire.
func (w *Workspace) RemoveWire(target Wire) {
	kept := w.Wires[:0]
	for _, wire := range w.Wires {
		if wire != target {
			kept = append(kept, wire)
		}
	}
	w.Wires = kept
}

// SourceOf returns the output endpoint feeding an input, if any.
func (w *Workspace) SourceOf(in Endpoint) (Endpoint, bool) {
	for _, wire := range w.Wires {
		if wire.To == in {
			return wire.From, true
		}
	}
	return Endpoint{}, false
}

// TargetsOf returns every input endpoint fed by an output.
func (w *Workspace) TargetsOf(out Endpoint) []Endpoint {
	var res []Endpoint
	for _, wire := range w.Wires {
		if wire.From == out {
			res = append(res, wire.To)
		}
	}
	return res
}

// BringToFront raises a node above the others in draw order.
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

// Snapshot serialises the workspace for the undo history.
//
// Undo is snapshot-based rather than a log of inverse operations. A workspace
// is already JSON and measures in kilobytes, and a snapshot cannot drift out of
// step with the model the way a hand-written inverse for every edit eventually
// does.
func (w *Workspace) Snapshot() []byte {
	b, err := json.Marshal(w)
	if err != nil {
		return nil
	}
	return b
}

// Restore replaces the workspace's contents in place.
//
// In place matters: the runner and the TUI both hold this pointer, so swapping
// it for a fresh value would leave them driving the previous revision.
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

// CloneNodes copies nodes with fresh ids, keeping any wire that runs between
// two of them and dropping wires that reach outside the set.
//
// This is what paste needs, and it is here rather than in the TUI so the id
// remapping lives next to the id generator it has to stay consistent with.
func CloneNodes(nodes []*Node, wires []Wire) ([]*Node, []Wire) {
	idMap := make(map[NodeID]NodeID, len(nodes))
	clones := make([]*Node, 0, len(nodes))

	for _, n := range nodes {
		clone := *n // shallow copy; the maps and slices below are replaced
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
			continue // one end is outside the copied set
		}
		kept = append(kept, Wire{
			From: Endpoint{Node: from, Port: w.From.Port},
			To:   Endpoint{Node: to, Port: w.To.Port},
		})
	}
	return clones, kept
}

// WiresAmong returns the wires whose both ends are in the given set.
func (w *Workspace) WiresAmong(ids map[NodeID]bool) []Wire {
	var out []Wire
	for _, wire := range w.Wires {
		if ids[wire.From.Node] && ids[wire.To.Node] {
			out = append(out, wire)
		}
	}
	return out
}

// NewNoteID returns an id for a fresh annotation.
func NewNoteID() string { return randID(8) }

const idAlphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

func randID(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = idAlphabet[rand.Intn(len(idAlphabet))]
	}
	return string(b)
}

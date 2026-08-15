package tui

import (
	"fmt"

	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/registry"
)

// Grid the canvas snaps to, in world units. X is coarser than Y because nodes
// are far wider than they are tall, so a column of them lines up on a multiple
// of four while their rows still land on every second unit.
const (
	snapX = 4
	snapY = 2
)

func snapTo(v, grid int) int {
	if grid <= 1 {
		return v
	}
	// Round to nearest, biased consistently for negatives so a node does not
	// shift direction as it crosses the origin.
	if v >= 0 {
		return ((v + grid/2) / grid) * grid
	}
	return -(((-v + grid/2) / grid) * grid)
}

// snapNode rounds a node onto the grid, when snapping is on.
func (m *Model) snapNode(n *graph.Node) {
	if n == nil || !m.snap {
		return
	}
	n.X = snapTo(n.X, snapX)
	n.Y = snapTo(n.Y, snapY)
}

// clipboard holds a copied fragment of a graph: nodes plus the wires that run
// between them. Wires leaving the fragment are dropped at copy time, since
// there is nothing for them to reconnect to on paste.
type clipboard struct {
	nodes []*graph.Node
	wires []graph.Wire
}

func (c *clipboard) empty() bool { return len(c.nodes) == 0 }

// yank copies the current selection.
func (m *Model) yank() {
	if len(m.sel) == 0 {
		m.status = "nothing selected to copy"
		return
	}

	var nodes []*graph.Node
	for _, n := range m.ws().Nodes {
		if m.sel[n.ID] {
			nodes = append(nodes, n)
		}
	}
	if len(nodes) == 0 {
		return
	}

	// Copy through CloneNodes so the clipboard holds independent nodes: the
	// originals can then be edited, or deleted, without changing what a later
	// paste produces.
	cloned, wires := graph.CloneNodes(nodes, m.ws().WiresAmong(m.sel))
	m.clip.nodes, m.clip.wires = cloned, wires

	m.status = fmt.Sprintf("copied %d node(s)", len(cloned))
}

// paste drops a fresh copy of the clipboard at the centre of the view, keeping
// the fragment's internal shape.
//
// Paste goes to the current workspace, which is the point of having it: moving
// a working fragment between tabs is the job duplicate could never do.
func (m *Model) paste() {
	if m.clip.empty() {
		m.status = "clipboard is empty"
		return
	}

	m.beginEdit()

	// Offset the fragment so its top-left lands at the middle of the viewport,
	// rather than dropping it back exactly where it was copied from where it
	// would hide under the original.
	minX, minY := 1<<30, 1<<30
	for _, n := range m.clip.nodes {
		minX = min(minX, n.X)
		minY = min(minY, n.Y)
	}
	atX, atY := m.cam.ScreenToWorld(
		m.canvasRect.X+m.canvasRect.W/2,
		m.canvasRect.Y+m.canvasRect.H/2,
		m.canvasRect)

	nodes, wires := graph.CloneNodes(m.clip.nodes, m.clip.wires)
	ws := m.ws()

	m.sel = map[graph.NodeID]bool{}
	for _, n := range nodes {
		n.X += atX - minX
		n.Y += atY - minY
		m.snapNode(n)
		ws.AddNode(n)
		m.sel[n.ID] = true
		m.cursor = n.ID
	}
	for _, w := range wires {
		ws.Connect(w.From, w.To)
	}

	// Ports derived from a script's source are stored on the node, but a paste
	// is a good moment to re-derive them in case the definition has changed.
	for _, n := range nodes {
		if def, ok := registry.Get(n.Type); ok && def.Reshape != nil {
			m.reshape(n.ID)
		}
	}

	m.status = fmt.Sprintf("pasted %d node(s)", len(nodes))
	m.touch()
}

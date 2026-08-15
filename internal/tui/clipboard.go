package tui

import (
	"fmt"

	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/registry"
)

const (
	snapX = 4
	snapY = 2
)

func snapTo(v, grid int) int {
	if grid <= 1 {
		return v
	}

	if v >= 0 {
		return ((v + grid/2) / grid) * grid
	}
	return -(((-v + grid/2) / grid) * grid)
}

func (m *Model) snapNode(n *graph.Node) {
	if n == nil || !m.snap {
		return
	}
	n.X = snapTo(n.X, snapX)
	n.Y = snapTo(n.Y, snapY)
}

type clipboard struct {
	nodes []*graph.Node
	wires []graph.Wire
}

func (c *clipboard) empty() bool { return len(c.nodes) == 0 }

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

	cloned, wires := graph.CloneNodes(nodes, m.ws().WiresAmong(m.sel))
	m.clip.nodes, m.clip.wires = cloned, wires

	m.status = fmt.Sprintf("copied %d node(s)", len(cloned))
}

func (m *Model) paste() {
	if m.clip.empty() {
		m.status = "clipboard is empty"
		return
	}

	m.beginEdit()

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

	for _, n := range nodes {
		if def, ok := registry.Get(n.Type); ok && def.Reshape != nil {
			m.reshape(n.ID)
		}
	}

	m.status = fmt.Sprintf("pasted %d node(s)", len(nodes))
	m.touch()
}

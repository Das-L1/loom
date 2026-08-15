package canvas

import (
	"github.com/mattn/go-runewidth"

	"github.com/ludwig/loom/internal/graph"
	"github.com/ludwig/loom/internal/registry"
)

// Node box geometry, in world units. At zoom level 0 one world unit is one
// terminal cell, so these numbers are also the on-screen size when fully zoomed
// in -- which makes them easy to reason about while tuning.
const (
	MinNodeW = 16
	MaxNodeW = 44
	// PortRowTop is the first row inside the box that can hold a port, leaving
	// room for the top border and the title.
	PortRowTop = 2
)

// Size returns the world-space size of a node, honouring an explicit size set
// by the user and otherwise deriving one from the definition's labels.
func Size(n *graph.Node, def *registry.NodeDef) (w, h int) {
	if n.W > 0 && n.H > 0 {
		return n.W, n.H
	}
	inputs, outputs := n.Inputs(def), n.Outputs(def)

	rows := len(inputs)
	if len(outputs) > rows {
		rows = len(outputs)
	}

	title := n.Title
	if title == "" {
		title = def.Name
	}
	need := runewidth.StringWidth(title) + 6 // borders, spacing, status glyph

	for i := 0; i < rows; i++ {
		row := 4 // two port markers plus their padding
		if i < len(inputs) {
			row += runewidth.StringWidth(inputs[i].Name) + 1
		}
		if i < len(outputs) {
			row += runewidth.StringWidth(outputs[i].Name) + 1
		}
		if row > need {
			need = row
		}
	}

	w = clamp(need, MinNodeW, MaxNodeW)
	h = PortRowTop + rows + 1
	if h < 4 {
		h = 4
	}
	return w, h
}

// Rect returns a node's world-space rectangle.
func NodeRect(n *graph.Node, def *registry.NodeDef) Rect {
	w, h := Size(n, def)
	return Rect{X: n.X, Y: n.Y, W: w, H: h}
}

// InputAnchor returns the world point where a wire meets the given input port.
func InputAnchor(n *graph.Node, def *registry.NodeDef, portID string) (Point, bool) {
	for i, p := range n.Inputs(def) {
		if p.ID == portID {
			return Point{X: n.X, Y: n.Y + PortRowTop + i}, true
		}
	}
	return Point{}, false
}

// OutputAnchor returns the world point where a wire leaves the given output.
func OutputAnchor(n *graph.Node, def *registry.NodeDef, portID string) (Point, bool) {
	w, _ := Size(n, def)
	for i, p := range n.Outputs(def) {
		if p.ID == portID {
			return Point{X: n.X + w - 1, Y: n.Y + PortRowTop + i}, true
		}
	}
	return Point{}, false
}

// PortAt reports which port, if any, sits at a world point inside a node.
// The returned bool distinguishes inputs from outputs.
//
// Ports are only addressable at the two closest zoom levels; the caller checks
// that, because at map zoom a whole node is a couple of cells and demanding
// port precision from the user would be a cruel joke.
func PortAt(n *graph.Node, def *registry.NodeDef, wx, wy int) (portID string, isInput bool, ok bool) {
	w, _ := Size(n, def)
	row := wy - n.Y - PortRowTop
	if row < 0 {
		return "", false, false
	}

	// A click within this many world units of the edge counts as the port,
	// giving a forgiving target without swallowing clicks meant for the body.
	const grab = 2

	inputs, outputs := n.Inputs(def), n.Outputs(def)
	if wx <= n.X+grab && row < len(inputs) {
		return inputs[row].ID, true, true
	}
	if wx >= n.X+w-1-grab && row < len(outputs) {
		return outputs[row].ID, false, true
	}
	return "", false, false
}

// NoteRect returns a note's world rectangle, defaulting the size for notes
// created without one.
func NoteRect(n graph.Note) Rect {
	w, h := n.W, n.H
	if w <= 0 {
		w = 40
	}
	if h <= 0 {
		h = 6
	}
	return Rect{X: n.X, Y: n.Y, W: w, H: h}
}

// NoteAt returns the topmost note covering a world point.
//
// A linear scan rather than an index: notes are annotations, and a canvas with
// enough of them to need bucketing has a different problem.
func NoteAt(ws *graph.Workspace, wx, wy int) (graph.Note, bool) {
	for i := len(ws.Notes) - 1; i >= 0; i-- {
		if NoteRect(ws.Notes[i]).Contains(wx, wy) {
			return ws.Notes[i], true
		}
	}
	return graph.Note{}, false
}

// Index is a bucketed spatial index over node rectangles.
//
// It is rebuilt only when the document changes, not per frame, and it turns
// mouse hit-testing from a scan of every node into a lookup of the handful
// sharing a bucket -- which matters once a graph outgrows a single screen.
type Index struct {
	bucket int
	cells  map[[2]int][]*graph.Node
	rects  map[graph.NodeID]Rect
	order  []*graph.Node
}

const bucketSize = 32

// BuildIndex indexes every node in a workspace.
func BuildIndex(ws *graph.Workspace, defOf func(string) (*registry.NodeDef, bool)) *Index {
	ix := &Index{
		bucket: bucketSize,
		cells:  map[[2]int][]*graph.Node{},
		rects:  map[graph.NodeID]Rect{},
	}
	for _, n := range ws.Nodes {
		def, ok := defOf(n.Type)
		if !ok {
			continue
		}
		r := NodeRect(n, def)
		ix.rects[n.ID] = r
		ix.order = append(ix.order, n)
		for by := floorDiv(r.Y, ix.bucket); by <= floorDiv(r.Bottom()-1, ix.bucket); by++ {
			for bx := floorDiv(r.X, ix.bucket); bx <= floorDiv(r.Right()-1, ix.bucket); bx++ {
				key := [2]int{bx, by}
				ix.cells[key] = append(ix.cells[key], n)
			}
		}
	}
	return ix
}

// Rect returns a node's indexed rectangle.
func (ix *Index) Rect(id graph.NodeID) (Rect, bool) {
	r, ok := ix.rects[id]
	return r, ok
}

// At returns the topmost node covering a world point.
func (ix *Index) At(wx, wy int) *graph.Node {
	key := [2]int{floorDiv(wx, ix.bucket), floorDiv(wy, ix.bucket)}
	var best *graph.Node
	for _, n := range ix.cells[key] {
		r := ix.rects[n.ID]
		if !r.Contains(wx, wy) {
			continue
		}
		if best == nil || n.Z >= best.Z {
			best = n
		}
	}
	return best
}

// Visible returns the nodes intersecting a world rectangle, in draw order
// (ascending z, so later nodes paint over earlier ones).
func (ix *Index) Visible(world Rect) []*graph.Node {
	var out []*graph.Node
	for _, n := range ix.order {
		if ix.rects[n.ID].Intersects(world) {
			out = append(out, n)
		}
	}
	sortByZ(out)
	return out
}

// InRect returns every node fully or partly inside a world rectangle, used for
// rubber-band selection.
func (ix *Index) InRect(world Rect) []*graph.Node {
	return ix.Visible(world)
}

func sortByZ(ns []*graph.Node) {
	// Insertion sort: node counts on one screen are small, and this keeps the
	// relative order of equal-z nodes stable so redraws do not flicker.
	for i := 1; i < len(ns); i++ {
		for j := i; j > 0 && ns[j-1].Z > ns[j].Z; j-- {
			ns[j-1], ns[j] = ns[j], ns[j-1]
		}
	}
}

// RectFromPoints returns the smallest rect covering two points, edges
// inclusive. Either point may be any corner, which is what a rubber band dragged
// in any direction needs.
func RectFromPoints(a, b Point) Rect {
	return Rect{
		X: minI(a.X, b.X),
		Y: minI(a.Y, b.Y),
		W: maxI(a.X, b.X) - minI(a.X, b.X) + 1,
		H: maxI(a.Y, b.Y) - minI(a.Y, b.Y) + 1,
	}
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

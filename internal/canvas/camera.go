// Package canvas renders a node graph into a terminal cell grid, and maps
// between world coordinates and screen cells.
package canvas

// A terminal cell cannot be subdivided, so there is no continuous zoom to be
// had. Zoom is therefore a small set of discrete levels, each defined by how
// many world units collapse into one cell. Keeping that a divisor rather than a
// float scale means every transform is integer arithmetic: no accumulated
// rounding drift while panning, and no shimmering as boxes snap between cells.
var ZoomDivisors = []int{1, 2, 4, 8}

// ZoomNames label the levels in the status bar.
var ZoomNames = []string{"detail", "normal", "overview", "map"}

// Level-of-detail thresholds, expressed as zoom indices.
const (
	// LODPorts is the highest zoom index at which individual ports are still
	// addressable. Above it a port would be less than a cell tall, so clicking
	// selects the node instead of starting a wire.
	LODPorts = 1
	// LODTitles is the highest zoom index that still draws node titles.
	LODTitles = 2
)

// Rect is an axis-aligned rectangle, used for both screen regions (in cells)
// and world regions (in world units).
type Rect struct {
	X, Y, W, H int
}

// Contains reports whether a point lies inside the rectangle.
func (r Rect) Contains(x, y int) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// Intersects reports whether two rectangles overlap at all.
func (r Rect) Intersects(o Rect) bool {
	return r.X < o.X+o.W && o.X < r.X+r.W && r.Y < o.Y+o.H && o.Y < r.Y+r.H
}

// Right returns the exclusive right edge.
func (r Rect) Right() int { return r.X + r.W }

// Bottom returns the exclusive bottom edge.
func (r Rect) Bottom() int { return r.Y + r.H }

// Camera maps world coordinates onto a screen viewport.
//
// X and Y are the world coordinates shown at the viewport's top-left cell.
// Zoom is an index into ZoomDivisors -- never a scale factor.
type Camera struct {
	X, Y int
	Zoom int
}

// Div returns the world-units-per-cell divisor for the current zoom level.
func (c Camera) Div() int {
	z := c.Zoom
	if z < 0 {
		z = 0
	}
	if z >= len(ZoomDivisors) {
		z = len(ZoomDivisors) - 1
	}
	return ZoomDivisors[z]
}

// Name returns the human-readable zoom level name.
func (c Camera) Name() string {
	z := c.Zoom
	if z < 0 {
		z = 0
	}
	if z >= len(ZoomNames) {
		z = len(ZoomNames) - 1
	}
	return ZoomNames[z]
}

// WorldToScreen converts a world point to a cell in the viewport. The result
// may fall outside the viewport; callers cull.
func (c Camera) WorldToScreen(wx, wy int, view Rect) (int, int) {
	d := c.Div()
	return view.X + floorDiv(wx-c.X, d), view.Y + floorDiv(wy-c.Y, d)
}

// ScreenToWorld converts a viewport cell to a world point.
//
// ScreenToWorld followed by WorldToScreen is exactly the identity at every zoom
// level, which is what makes mouse hit-testing reliable. The reverse round trip
// is lossy above zoom 0, as it must be: several world units share one cell.
func (c Camera) ScreenToWorld(sx, sy int, view Rect) (int, int) {
	d := c.Div()
	return c.X + (sx-view.X)*d, c.Y + (sy-view.Y)*d
}

// VisibleWorld returns the world rectangle currently covered by the viewport,
// used to cull nodes before drawing.
func (c Camera) VisibleWorld(view Rect) Rect {
	d := c.Div()
	return Rect{X: c.X, Y: c.Y, W: view.W * d, H: view.H * d}
}

// ZoomBy changes the zoom level while holding the world point under the given
// screen cell fixed. Without this anchoring, zooming appears to fling the graph
// sideways -- the single detail that makes zoom feel right in every node editor
// worth using.
func (c *Camera) ZoomBy(delta, sx, sy int, view Rect) {
	wx, wy := c.ScreenToWorld(sx, sy, view)

	z := c.Zoom + delta
	if z < 0 {
		z = 0
	}
	if z >= len(ZoomDivisors) {
		z = len(ZoomDivisors) - 1
	}
	if z == c.Zoom {
		return
	}
	c.Zoom = z

	d := c.Div()
	c.X = wx - (sx-view.X)*d
	c.Y = wy - (sy-view.Y)*d
}

// PanCells moves the camera by a number of screen cells, so a keypress pans the
// same visible distance regardless of zoom level.
func (c *Camera) PanCells(dx, dy int) {
	d := c.Div()
	c.X += dx * d
	c.Y += dy * d
}

// CenterOn places a world point at the middle of the viewport.
func (c *Camera) CenterOn(wx, wy int, view Rect) {
	d := c.Div()
	c.X = wx - (view.W/2)*d
	c.Y = wy - (view.H/2)*d
}

// floorDiv divides rounding toward negative infinity, so that world coordinates
// left of the camera map to cells left of the viewport instead of folding back
// across zero the way Go's truncating division would.
func floorDiv(a, b int) int {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

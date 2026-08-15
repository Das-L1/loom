package canvas

var ZoomDivisors = []int{1, 2, 4, 8}

var ZoomNames = []string{"detail", "normal", "overview", "map"}

const (
	LODPorts = 1

	LODTitles = 2
)

type Rect struct {
	X, Y, W, H int
}

func (r Rect) Contains(x, y int) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

func (r Rect) Intersects(o Rect) bool {
	return r.X < o.X+o.W && o.X < r.X+r.W && r.Y < o.Y+o.H && o.Y < r.Y+r.H
}

func (r Rect) Right() int { return r.X + r.W }

func (r Rect) Bottom() int { return r.Y + r.H }

type Camera struct {
	X, Y int
	Zoom int
}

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

func (c Camera) WorldToScreen(wx, wy int, view Rect) (int, int) {
	d := c.Div()
	return view.X + floorDiv(wx-c.X, d), view.Y + floorDiv(wy-c.Y, d)
}

func (c Camera) ScreenToWorld(sx, sy int, view Rect) (int, int) {
	d := c.Div()
	return c.X + (sx-view.X)*d, c.Y + (sy-view.Y)*d
}

func (c Camera) VisibleWorld(view Rect) Rect {
	d := c.Div()
	return Rect{X: c.X, Y: c.Y, W: view.W * d, H: view.H * d}
}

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

func (c *Camera) PanCells(dx, dy int) {
	d := c.Div()
	c.X += dx * d
	c.Y += dy * d
}

func (c *Camera) CenterOn(wx, wy int, view Rect) {
	d := c.Div()
	c.X = wx - (view.W/2)*d
	c.Y = wy - (view.H/2)*d
}

func floorDiv(a, b int) int {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

package canvas

import "testing"

var testViews = []Rect{
	{X: 0, Y: 0, W: 80, H: 24},
	{X: 20, Y: 1, W: 120, H: 40},
	{X: 3, Y: 2, W: 200, H: 50},
}

// The whole mouse story rests on this: whatever cell the user clicks must
// convert to a world point that converts back to the very same cell. If that
// ever drifts, hit-testing lands on the wrong node and nothing above it can
// compensate.
func TestScreenWorldRoundTripIsExact(t *testing.T) {
	for _, view := range testViews {
		for zoom := range ZoomDivisors {
			for _, cam := range []Camera{
				{X: 0, Y: 0, Zoom: zoom},
				{X: 37, Y: -19, Zoom: zoom},
				{X: -1000, Y: 640, Zoom: zoom},
			} {
				for sy := view.Y; sy < view.Bottom(); sy++ {
					for sx := view.X; sx < view.Right(); sx++ {
						wx, wy := cam.ScreenToWorld(sx, sy, view)
						gx, gy := cam.WorldToScreen(wx, wy, view)
						if gx != sx || gy != sy {
							t.Fatalf("cam%+v view%+v: cell (%d,%d) -> world (%d,%d) -> cell (%d,%d)",
								cam, view, sx, sy, wx, wy, gx, gy)
						}
					}
				}
			}
		}
	}
}

// Negative world coordinates are ordinary: the user can pan the graph anywhere.
// Truncating division would fold coordinates just left of the camera back onto
// the wrong side, putting nodes a cell off exactly where the origin sits.
func TestWorldToScreenIsMonotonic(t *testing.T) {
	view := Rect{X: 0, Y: 0, W: 80, H: 24}
	for zoom := range ZoomDivisors {
		cam := Camera{X: 0, Y: 0, Zoom: zoom}
		prev, _ := cam.WorldToScreen(-50, 0, view)
		for wx := -49; wx <= 50; wx++ {
			got, _ := cam.WorldToScreen(wx, 0, view)
			if got < prev {
				t.Fatalf("zoom %d: world %d mapped to cell %d after %d", zoom, wx, got, prev)
			}
			prev = got
		}
	}
}

// Zooming anchored on a point is what makes the gesture feel controlled rather
// than like the graph jumping away from the cursor.
func TestZoomHoldsPointUnderCursor(t *testing.T) {
	view := Rect{X: 5, Y: 2, W: 100, H: 30}
	for _, anchor := range []struct{ x, y int }{{5, 2}, {40, 15}, {104, 31}} {
		for _, delta := range []int{1, -1} {
			cam := Camera{X: 100, Y: 100, Zoom: 1}
			wantX, wantY := cam.ScreenToWorld(anchor.x, anchor.y, view)

			cam.ZoomBy(delta, anchor.x, anchor.y, view)

			gotX, gotY := cam.ScreenToWorld(anchor.x, anchor.y, view)
			if gotX != wantX || gotY != wantY {
				t.Fatalf("anchor (%d,%d) delta %d: world moved from (%d,%d) to (%d,%d)",
					anchor.x, anchor.y, delta, wantX, wantY, gotX, gotY)
			}
		}
	}
}

func TestZoomClampsAtEnds(t *testing.T) {
	view := Rect{X: 0, Y: 0, W: 80, H: 24}

	cam := Camera{Zoom: 0}
	cam.ZoomBy(-3, 10, 10, view)
	if cam.Zoom != 0 {
		t.Fatalf("zooming past the closest level reached %d", cam.Zoom)
	}

	cam = Camera{Zoom: len(ZoomDivisors) - 1}
	cam.ZoomBy(3, 10, 10, view)
	if cam.Zoom != len(ZoomDivisors)-1 {
		t.Fatalf("zooming past the furthest level reached %d", cam.Zoom)
	}
}

// Panning by cells must cover the same visible ground at any zoom, otherwise a
// keypress crawls when zoomed out and lurches when zoomed in.
func TestPanCellsMovesOneCellPerStep(t *testing.T) {
	view := Rect{X: 0, Y: 0, W: 80, H: 24}
	for zoom := range ZoomDivisors {
		cam := Camera{Zoom: zoom}
		before, _ := cam.WorldToScreen(0, 0, view)
		cam.PanCells(3, 0)
		after, _ := cam.WorldToScreen(0, 0, view)
		if before-after != 3 {
			t.Fatalf("zoom %d: panning 3 cells shifted the origin by %d cells", zoom, before-after)
		}
	}
}

func TestFloorDiv(t *testing.T) {
	cases := []struct{ a, b, want int }{
		{7, 2, 3}, {-7, 2, -4}, {-1, 2, -1}, {0, 2, 0}, {8, 4, 2}, {-8, 4, -2},
	}
	for _, c := range cases {
		if got := floorDiv(c.a, c.b); got != c.want {
			t.Errorf("floorDiv(%d,%d) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

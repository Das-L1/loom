package canvas

import (
	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/registry"
)

type Point struct{ X, Y int }

const (
	dirN uint8 = 1 << iota
	dirS
	dirE
	dirW
)

var junction = [16]rune{
	0:                         ' ',
	dirN:                      '╵',
	dirS:                      '╷',
	dirN | dirS:               '│',
	dirE:                      '╶',
	dirN | dirE:               '╰',
	dirS | dirE:               '╭',
	dirN | dirS | dirE:        '├',
	dirW:                      '╴',
	dirN | dirW:               '╯',
	dirS | dirW:               '╮',
	dirN | dirS | dirW:        '┤',
	dirE | dirW:               '─',
	dirN | dirE | dirW:        '┴',
	dirS | dirE | dirW:        '┬',
	dirN | dirS | dirE | dirW: '┼',
}

type WireLayer struct {
	w, h  int
	mask  []uint8
	style []StyleID

	anim []bool

	usedCols map[int]int
}

func NewWireLayer(w, h int) *WireLayer {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	return &WireLayer{
		w:        w,
		h:        h,
		mask:     make([]uint8, w*h),
		style:    make([]StyleID, w*h),
		anim:     make([]bool, w*h),
		usedCols: map[int]int{},
	}
}

func (l *WireLayer) mark(x, y int, d uint8, st StyleID, animated bool) {
	if x < 0 || y < 0 || x >= l.w || y >= l.h {
		return
	}
	i := y*l.w + x
	l.mask[i] |= d
	l.style[i] = st
	if animated {
		l.anim[i] = true
	}
}

const stub = 2

func (l *WireLayer) Route(src, dst Point, st StyleID, animated bool) {
	pts := l.polyline(src, dst)
	for i := 0; i+1 < len(pts); i++ {
		l.segment(pts[i], pts[i+1], st, animated)
	}
}

func (l *WireLayer) polyline(src, dst Point) []Point {
	if src.Y == dst.Y && dst.X >= src.X {
		return []Point{src, dst}
	}

	if dst.X > src.X+2*stub {
		mid := l.claimColumn((src.X + dst.X) / 2)
		return []Point{
			src,
			{mid, src.Y},
			{mid, dst.Y},
			dst,
		}
	}

	exitX := l.claimColumn(src.X + stub)
	entryX := l.claimColumn(dst.X - stub)
	midY := (src.Y + dst.Y) / 2
	if abs(src.Y-dst.Y) < 2 {
		midY = src.Y + stub + 1
	}
	return []Point{
		src,
		{exitX, src.Y},
		{exitX, midY},
		{entryX, midY},
		{entryX, dst.Y},
		dst,
	}
}

func (l *WireLayer) claimColumn(x int) int {
	for off := 0; off < 8; off++ {
		for _, c := range [2]int{x + off, x - off} {
			if l.usedCols[c] == 0 {
				l.usedCols[c]++
				return c
			}
			if off == 0 {
				break
			}
		}
	}
	l.usedCols[x]++
	return x
}

func (l *WireLayer) segment(a, b Point, st StyleID, animated bool) {
	switch {
	case a.Y == b.Y:
		x0, x1 := a.X, b.X
		if x0 > x1 {
			x0, x1 = x1, x0
		}
		for x := x0; x <= x1; x++ {
			var d uint8
			if x > x0 {
				d |= dirW
			}
			if x < x1 {
				d |= dirE
			}
			l.mark(x, a.Y, d, st, animated)
		}
	case a.X == b.X:
		y0, y1 := a.Y, b.Y
		if y0 > y1 {
			y0, y1 = y1, y0
		}
		for y := y0; y <= y1; y++ {
			var d uint8
			if y > y0 {
				d |= dirN
			}
			if y < y1 {
				d |= dirS
			}
			l.mark(a.X, y, d, st, animated)
		}
	}
}

func (l *WireLayer) Blit(b *Buffer, frame int) {
	for y := 0; y < l.h; y++ {
		for x := 0; x < l.w; x++ {
			i := y*l.w + x
			m := l.mask[i]
			if m == 0 {
				continue
			}
			r := junction[m]
			if l.anim[i] && isStraight(m) && (x+y+frame)%4 == 0 {
				r = '·'
			}
			b.Set(x, y, r, l.style[i])
		}
	}
}

func isStraight(m uint8) bool {
	return m == (dirE|dirW) || m == (dirN|dirS)
}

func wirePath(src, dst Point) []Point {
	if src.Y == dst.Y && dst.X >= src.X {
		return []Point{src, dst}
	}
	if dst.X > src.X+2*stub {
		mid := (src.X + dst.X) / 2
		return []Point{src, {mid, src.Y}, {mid, dst.Y}, dst}
	}
	exitX := src.X + stub
	entryX := dst.X - stub
	midY := (src.Y + dst.Y) / 2
	if abs(src.Y-dst.Y) < 2 {
		midY = src.Y + stub + 1
	}
	return []Point{src, {exitX, src.Y}, {exitX, midY}, {entryX, midY}, {entryX, dst.Y}, dst}
}

func distToSegment(p, a, b Point) int {
	cx := clamp(p.X, minI(a.X, b.X), maxI(a.X, b.X))
	cy := clamp(p.Y, minI(a.Y, b.Y), maxI(a.Y, b.Y))
	return abs(p.X-cx) + abs(p.Y-cy)
}

func minI(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxI(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func WireAt(ws *graph.Workspace, defOf func(string) (*registry.NodeDef, bool), wx, wy, tol int) (graph.Wire, bool) {
	p := Point{X: wx, Y: wy}
	var best graph.Wire
	bestDist := tol + 1
	for i := range ws.Wires {
		wire := ws.Wires[i]
		fromNode := ws.Node(wire.From.Node)
		toNode := ws.Node(wire.To.Node)
		if fromNode == nil || toNode == nil {
			continue
		}
		fromDef, ok1 := defOf(fromNode.Type)
		toDef, ok2 := defOf(toNode.Type)
		if !ok1 || !ok2 {
			continue
		}
		src, ok1 := OutputAnchor(fromNode, fromDef, wire.From.Port)
		dst, ok2 := InputAnchor(toNode, toDef, wire.To.Port)
		if !ok1 || !ok2 {
			continue
		}

		pts := wirePath(src, dst)
		for j := 0; j+1 < len(pts); j++ {
			if d := distToSegment(p, pts[j], pts[j+1]); d < bestDist {
				bestDist = d
				best = wire
			}
		}
	}
	return best, bestDist <= tol
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

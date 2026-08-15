package canvas

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

// StyleID indexes a Buffer's style table. Cells store an id rather than a
// lipgloss.Style because Style is a large struct and the canvas allocates one
// cell per terminal character -- a 200x50 canvas is 10,000 of them, redrawn on
// every frame.
type StyleID uint16

// contRune marks the second half of a double-width character. It is never
// emitted; the renderer skips it because the preceding wide rune already
// covers that column.
const contRune rune = 0

// Cell is one character position on the canvas.
type Cell struct {
	R rune
	S StyleID
}

// Buffer is a fixed-size grid of styled cells with painter's-algorithm drawing.
//
// Lip Gloss composes blocks; it cannot place overlapping content at arbitrary
// positions, which is exactly what a node canvas needs (wires pass under nodes,
// nodes overlap each other). So the canvas paints into this grid and hands Lip
// Gloss a finished string.
type Buffer struct {
	W, H   int
	cells  []Cell
	styles []lipgloss.Style
	byName map[string]StyleID
}

// NewBuffer returns a cleared buffer of the given size. Style id 0 is always
// the zero style, so a freshly cleared buffer renders as plain spaces.
func NewBuffer(w, h int) *Buffer {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	b := &Buffer{
		W:      w,
		H:      h,
		cells:  make([]Cell, w*h),
		styles: []lipgloss.Style{lipgloss.NewStyle()},
		byName: map[string]StyleID{"": 0},
	}
	b.Clear()
	return b
}

// Clear resets every cell to an unstyled space.
func (b *Buffer) Clear() {
	for i := range b.cells {
		b.cells[i] = Cell{R: ' ', S: 0}
	}
}

// Intern registers a named style and returns its id, reusing the id if the name
// was already registered. Names keep the call sites readable and make the
// interning cheap, since lipgloss.Style is not comparable.
func (b *Buffer) Intern(name string, s lipgloss.Style) StyleID {
	if id, ok := b.byName[name]; ok {
		return id
	}
	id := StyleID(len(b.styles))
	b.styles = append(b.styles, s)
	b.byName[name] = id
	return id
}

// Lookup returns a previously interned style id.
func (b *Buffer) Lookup(name string) StyleID {
	return b.byName[name]
}

// Set writes a rune, handling double-width characters by reserving the
// following column. Out-of-bounds writes are dropped, which lets drawing code
// clip by simply not caring.
func (b *Buffer) Set(x, y int, r rune, s StyleID) {
	if y < 0 || y >= b.H || x < 0 || x >= b.W {
		return
	}
	b.cells[y*b.W+x] = Cell{R: r, S: s}
	if runewidth.RuneWidth(r) == 2 && x+1 < b.W {
		b.cells[y*b.W+x+1] = Cell{R: contRune, S: s}
	}
}

// At reads a cell, returning a blank for out-of-bounds coordinates.
func (b *Buffer) At(x, y int) Cell {
	if y < 0 || y >= b.H || x < 0 || x >= b.W {
		return Cell{R: ' '}
	}
	return b.cells[y*b.W+x]
}

// Text draws a string left-to-right, clipped to the buffer and to maxW cells.
// It returns the number of cells advanced.
func (b *Buffer) Text(x, y int, s string, st StyleID, maxW int) int {
	if maxW <= 0 {
		return 0
	}
	used := 0
	for _, r := range s {
		w := runewidth.RuneWidth(r)
		if w == 0 {
			continue
		}
		if used+w > maxW {
			break
		}
		b.Set(x+used, y, r, st)
		used += w
	}
	return used
}

// TextTrunc draws a string, appending a single-cell ellipsis when it does not
// fit. Node titles are the main consumer: at low zoom there is rarely room for
// the whole name, and a hard cut reads as a bug.
func (b *Buffer) TextTrunc(x, y int, s string, st StyleID, maxW int) {
	if maxW <= 0 {
		return
	}
	if runewidth.StringWidth(s) <= maxW {
		b.Text(x, y, s, st, maxW)
		return
	}
	b.Text(x, y, runewidth.Truncate(s, maxW-1, ""), st, maxW-1)
	b.Set(x+maxW-1, y, '…', st)
}

// Fill paints a solid rectangle.
func (b *Buffer) Fill(r Rect, ch rune, st StyleID) {
	for y := r.Y; y < r.Bottom(); y++ {
		for x := r.X; x < r.Right(); x++ {
			b.Set(x, y, ch, st)
		}
	}
}

// BorderSet is the six glyphs needed to stroke a rectangle.
type BorderSet struct {
	TL, TR, BL, BR, H, V rune
}

var (
	// BorderRound is the default node border.
	BorderRound = BorderSet{'╭', '╮', '╰', '╯', '─', '│'}
	// BorderThick marks selection without changing the box's footprint, which
	// would otherwise make selection shift the layout.
	BorderThick = BorderSet{'┏', '┓', '┗', '┛', '━', '┃'}
	// BorderDouble marks the node currently executing.
	BorderDouble = BorderSet{'╔', '╗', '╚', '╝', '═', '║'}
	// BorderDashed strokes the rubber-band selection rectangle; dashed so it
	// reads as a transient gesture rather than an object on the canvas.
	BorderDashed = BorderSet{'┌', '┐', '└', '┘', '╌', '┊'}
)

// Box strokes a rectangle border. Boxes smaller than 2x2 are skipped rather
// than drawn degenerate.
func (b *Buffer) Box(r Rect, bs BorderSet, st StyleID) {
	if r.W < 2 || r.H < 2 {
		return
	}
	right, bottom := r.Right()-1, r.Bottom()-1
	for x := r.X + 1; x < right; x++ {
		b.Set(x, r.Y, bs.H, st)
		b.Set(x, bottom, bs.H, st)
	}
	for y := r.Y + 1; y < bottom; y++ {
		b.Set(r.X, y, bs.V, st)
		b.Set(right, y, bs.V, st)
	}
	b.Set(r.X, r.Y, bs.TL, st)
	b.Set(right, r.Y, bs.TR, st)
	b.Set(r.X, bottom, bs.BL, st)
	b.Set(right, bottom, bs.BR, st)
}

// String serialises the buffer to an ANSI string.
//
// Cells are batched into runs sharing a style id, so a row of plain box-drawing
// characters costs one escape sequence rather than one per character. That is a
// local nicety and a remote necessity: over SSH the difference is the gap
// between a canvas that tracks the mouse and one that lags behind it.
func (b *Buffer) String() string {
	var sb strings.Builder
	sb.Grow(b.W * b.H * 2)

	var run strings.Builder
	for y := 0; y < b.H; y++ {
		run.Reset()
		cur := StyleID(0)
		first := true

		flush := func() {
			if run.Len() == 0 {
				return
			}
			if cur == 0 {
				sb.WriteString(run.String())
			} else {
				sb.WriteString(b.styles[cur].Render(run.String()))
			}
			run.Reset()
		}

		for x := 0; x < b.W; x++ {
			c := b.cells[y*b.W+x]
			if c.R == contRune {
				continue // covered by the preceding double-width rune
			}
			if first || c.S != cur {
				flush()
				cur = c.S
				first = false
			}
			run.WriteRune(c.R)
		}
		flush()

		if y < b.H-1 {
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

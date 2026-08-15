package canvas

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

type StyleID uint16

const contRune rune = 0

type Cell struct {
	R rune
	S StyleID
}

type Buffer struct {
	W, H   int
	cells  []Cell
	styles []lipgloss.Style
	byName map[string]StyleID
}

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

func (b *Buffer) Clear() {
	for i := range b.cells {
		b.cells[i] = Cell{R: ' ', S: 0}
	}
}

func (b *Buffer) Intern(name string, s lipgloss.Style) StyleID {
	if id, ok := b.byName[name]; ok {
		return id
	}
	id := StyleID(len(b.styles))
	b.styles = append(b.styles, s)
	b.byName[name] = id
	return id
}

func (b *Buffer) Lookup(name string) StyleID {
	return b.byName[name]
}

func (b *Buffer) Set(x, y int, r rune, s StyleID) {
	if y < 0 || y >= b.H || x < 0 || x >= b.W {
		return
	}
	b.cells[y*b.W+x] = Cell{R: r, S: s}
	if runewidth.RuneWidth(r) == 2 && x+1 < b.W {
		b.cells[y*b.W+x+1] = Cell{R: contRune, S: s}
	}
}

func (b *Buffer) At(x, y int) Cell {
	if y < 0 || y >= b.H || x < 0 || x >= b.W {
		return Cell{R: ' '}
	}
	return b.cells[y*b.W+x]
}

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

func (b *Buffer) Fill(r Rect, ch rune, st StyleID) {
	for y := r.Y; y < r.Bottom(); y++ {
		for x := r.X; x < r.Right(); x++ {
			b.Set(x, y, ch, st)
		}
	}
}

type BorderSet struct {
	TL, TR, BL, BR, H, V rune
}

var (
	BorderRound = BorderSet{'╭', '╮', '╰', '╯', '─', '│'}

	BorderThick = BorderSet{'┏', '┓', '┗', '┛', '━', '┃'}

	BorderDouble = BorderSet{'╔', '╗', '╚', '╝', '═', '║'}

	BorderDashed = BorderSet{'┌', '┐', '└', '┘', '╌', '┊'}
)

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
				continue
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

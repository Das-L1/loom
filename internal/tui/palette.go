package tui

import (
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ludwig/loom/internal/canvas"
	"github.com/ludwig/loom/internal/probe"
	"github.com/ludwig/loom/internal/registry"

	guinodes "github.com/ludwig/loom/internal/nodes/gui"
)

// paletteRow is one visual line: either a category heading or a node entry.
// Keeping headings in the same slice as entries is what lets a mouse click map
// straight from a screen row to whatever is on it.
type paletteRow struct {
	heading string
	def     *registry.NodeDef
}

type paletteState struct {
	rows    []paletteRow
	query   string
	idx     int
	scroll  int
	focused bool
	caps    *probe.Info

	// showAll suspends capability filtering, listing every registered node
	// including the ones this host cannot run.
	showAll bool

	// showGUI reveals the GUI widget category. Widgets are meaningless
	// without a layout to place them on, so the category stays hidden until
	// the workspace grows one.
	showGUI bool
}

// newPalette returns a pointer because the view adjusts the scroll offset while
// rendering, and Bubble Tea's View gets a copy of the model.
func newPalette(caps *probe.Info) *paletteState {
	p := &paletteState{caps: caps}
	p.rebuild()
	return p
}

func (p *paletteState) focus() { p.focused = true; p.query = ""; p.rebuild() }

// unfocus drops the filter along with the focus: a palette that still showed
// only the last search's matches after esc looks emptied, and a list a few
// rows long cannot scroll, which reads as the panel being broken.
func (p *paletteState) unfocus() {
	p.focused = false
	p.query = ""
	p.rebuild()
}

// rebuild regroups the palette under the current filter.
//
// The palette lists what this host can actually run. A node whose capabilities
// are missing is dropped, and a category left with nothing in it disappears
// with its entries, so the list describes this machine rather than every
// machine. showAll suspends that, for when the question is what the editor is
// capable of rather than what it can do here.
//
// This applies only to the palette. A node already placed on a canvas is still
// drawn when its capability is absent, because a graph written on a better
// equipped host has to stay openable and legible on this one.
func (p *paletteState) rebuild() {
	q := strings.ToLower(strings.TrimSpace(p.query))

	byCat := map[string][]*registry.NodeDef{}
	for _, d := range registry.All() {
		if d.Category == guinodes.Category && !p.showGUI {
			continue
		}
		if !p.showAll && !p.available(d) {
			continue
		}
		if q != "" &&
			!strings.Contains(strings.ToLower(d.Name), q) &&
			!strings.Contains(strings.ToLower(d.Category), q) &&
			!strings.Contains(strings.ToLower(d.Type), q) {
			continue
		}
		byCat[d.Category] = append(byCat[d.Category], d)
	}

	cats := make([]string, 0, len(byCat))
	for c := range byCat {
		cats = append(cats, c)
	}
	sort.Slice(cats, func(i, j int) bool {
		ai, aj := p.categoryAvailable(byCat[cats[i]]), p.categoryAvailable(byCat[cats[j]])
		if ai != aj {
			return ai
		}
		return cats[i] < cats[j]
	})

	p.rows = p.rows[:0]
	for _, c := range cats {
		p.rows = append(p.rows, paletteRow{heading: c})
		for _, d := range byCat[c] {
			p.rows = append(p.rows, paletteRow{def: d})
		}
	}

	if p.idx >= len(p.rows) {
		p.idx = len(p.rows) - 1
	}
	if p.idx < 0 {
		p.idx = 0
	}
	p.skipHeadings(1)
}

func (p *paletteState) categoryAvailable(defs []*registry.NodeDef) bool {
	for _, d := range defs {
		if p.available(d) {
			return true
		}
	}
	return false
}

func (p *paletteState) available(d *registry.NodeDef) bool {
	for _, c := range d.Requires {
		if !p.caps.Has(c) {
			return false
		}
	}
	return true
}

// skipHeadings nudges the cursor off a heading in the given direction, so
// arrowing through the palette never parks on an unselectable line.
func (p *paletteState) skipHeadings(dir int) {
	for p.idx >= 0 && p.idx < len(p.rows) && p.rows[p.idx].def == nil {
		p.idx += dir
	}
	if p.idx < 0 {
		p.idx = 0
		for p.idx < len(p.rows) && p.rows[p.idx].def == nil {
			p.idx++
		}
	}
	if p.idx >= len(p.rows) {
		p.idx = len(p.rows) - 1
		for p.idx >= 0 && p.rows[p.idx].def == nil {
			p.idx--
		}
	}
}

func (p *paletteState) move(delta int) {
	if len(p.rows) == 0 {
		return
	}
	p.idx += delta
	if p.idx < 0 {
		p.idx = 0
	}
	if p.idx >= len(p.rows) {
		p.idx = len(p.rows) - 1
	}
	p.skipHeadings(sign(delta))
}

// InnerRows is how many entries fit in a panel of the given total height,
// after the bezel takes a row top and bottom.
func innerRows(h int) int {
	if h < 3 {
		return 0
	}
	return h - 2
}

// maxScroll is the furthest the list can travel while still filling the panel,
// so scrolling stops with content on screen rather than running off into blank
// space below the last entry.
func (p *paletteState) maxScroll(visible int) int {
	if visible <= 0 {
		return 0
	}
	if n := len(p.rows) - visible; n > 0 {
		return n
	}
	return 0
}

// scrollBy moves the view without moving the selection, which is what a wheel
// is expected to do: look around, then decide.
func (p *paletteState) scrollBy(delta, visible int) {
	p.scroll += delta
	p.clampScroll(visible)
}

func (p *paletteState) clampScroll(visible int) {
	if max := p.maxScroll(visible); p.scroll > max {
		p.scroll = max
	}
	if p.scroll < 0 {
		p.scroll = 0
	}
}

// rowAt maps a screen row inside the panel to a palette entry, accounting for
// the bezel and the current scroll offset.
func (p *paletteState) rowAt(screenY int, rect canvas.Rect) *registry.NodeDef {
	// The top border occupies rect.Y and the bottom border rect.Bottom()-1.
	if screenY <= rect.Y || screenY >= rect.Bottom()-1 {
		return nil
	}
	return p.at(screenY - rect.Y - 1)
}

func (p *paletteState) selected() *registry.NodeDef {
	if p.idx < 0 || p.idx >= len(p.rows) {
		return nil
	}
	return p.rows[p.idx].def
}

// at maps a visual row offset, already adjusted for scrolling by the caller's
// header rows, to a node definition.
func (p *paletteState) at(row int) *registry.NodeDef {
	i := row + p.scroll
	if i < 0 || i >= len(p.rows) {
		return nil
	}
	return p.rows[i].def
}

// paletteKey handles input while the palette has focus.
func (m Model) paletteKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.palette.unfocus()
		m.mode = ModeNormal
		return m, nil

	case "enter":
		if def := m.palette.selected(); def != nil {
			m.addNode(def)
			m.palette.unfocus()
			m.mode = ModeNormal
		}
		return m, nil

	case "up":
		m.palette.move(-1)
		return m, nil
	case "down":
		m.palette.move(1)
		return m, nil
	case "pgup":
		m.palette.move(-10)
		return m, nil
	case "pgdown":
		m.palette.move(10)
		return m, nil

	case "backspace":
		if n := len(m.palette.query); n > 0 {
			m.palette.query = m.palette.query[:n-1]
			m.palette.rebuild()
		}
		return m, nil
	}

	// Any printable key extends the filter, so the palette is search-first.
	if len(msg.Runes) == 1 {
		m.palette.query += string(msg.Runes)
		m.palette.rebuild()
	}
	return m, nil
}

func sign(x int) int {
	if x < 0 {
		return -1
	}
	return 1
}

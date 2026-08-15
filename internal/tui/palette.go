package tui

import (
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Das-L1/loom/internal/canvas"
	"github.com/Das-L1/loom/internal/probe"
	"github.com/Das-L1/loom/internal/registry"

	guinodes "github.com/Das-L1/loom/internal/nodes/gui"
)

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

	showAll bool

	showGUI bool
}

func newPalette(caps *probe.Info) *paletteState {
	p := &paletteState{caps: caps}
	p.rebuild()
	return p
}

func (p *paletteState) focus() { p.focused = true; p.query = ""; p.rebuild() }

func (p *paletteState) unfocus() {
	p.focused = false
	p.query = ""
	p.rebuild()
}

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

func innerRows(h int) int {
	if h < 3 {
		return 0
	}
	return h - 2
}

func (p *paletteState) maxScroll(visible int) int {
	if visible <= 0 {
		return 0
	}
	if n := len(p.rows) - visible; n > 0 {
		return n
	}
	return 0
}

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

func (p *paletteState) rowAt(screenY int, rect canvas.Rect) *registry.NodeDef {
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

func (p *paletteState) at(row int) *registry.NodeDef {
	i := row + p.scroll
	if i < 0 || i >= len(p.rows) {
		return nil
	}
	return p.rows[i].def
}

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

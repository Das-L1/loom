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

	// jumped is the category the rail was last used to reach.
	//
	// It is tracked rather than derived from the scroll offset because the
	// offset cannot always honour the request: the last category can never be
	// scrolled to the top, since there are not enough rows below it. Deriving
	// the highlight from the offset therefore marked a different category than
	// the one just clicked.
	jumped string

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
	p.jumped = "" // the list changed under it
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
	p.jumped = "" // scrolling away means you are browsing, not sitting where you jumped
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

// paletteCategory is one entry in the rail beside the palette: a category, the
// short code that stands for it, and the row its heading sits on.
type paletteCategory struct {
	name string
	code string
	row  int
}

// categories lists the headings currently in the palette, in display order.
//
// It reads them back out of the rows rather than keeping a second list,
// because the rows are already rebuilt whenever the filter or the host's
// capabilities change and a parallel list would drift from them.
func (p *paletteState) categories() []paletteCategory {
	taken := map[string]bool{}
	var out []paletteCategory
	for i, r := range p.rows {
		if r.heading == "" {
			continue
		}
		out = append(out, paletteCategory{
			name: r.heading,
			code: categoryCode(r.heading, taken),
			row:  i,
		})
	}
	return out
}

// categoryCode abbreviates a category to two letters: initials for a name of
// several words, the first two letters otherwise. Codes are deduplicated
// against the ones already issued, so "Proxmox" and "Program I/O" cannot both
// answer to PR.
func categoryCode(name string, taken map[string]bool) string {
	fields := strings.Fields(name)
	cand := ""
	switch {
	case len(fields) >= 2:
		cand = fields[0][:1] + fields[1][:1]
	case len(name) >= 2:
		cand = name[:2]
	default:
		cand = name + name
	}
	cand = strings.ToUpper(cand)

	if !taken[cand] {
		taken[cand] = true
		return cand
	}
	for i := 1; i < len(name); i++ {
		alt := strings.ToUpper(name[:1] + name[i:i+1])
		if !taken[alt] {
			taken[alt] = true
			return alt
		}
	}
	taken[cand] = true
	return cand
}

// activeCategory reports which category the palette is currently showing the
// top of, so the rail can mark where you are rather than only where you can go.
func (p *paletteState) activeCategory(visible int) string {
	if p.jumped != "" {
		for _, c := range p.categories() {
			if c.name == p.jumped && c.row >= p.scroll && c.row < p.scroll+visible {
				return p.jumped
			}
		}
	}

	// Otherwise it is whichever category encloses the top of the window.
	name := ""
	for _, r := range p.rows[:min(p.scroll+1, len(p.rows))] {
		if r.heading != "" {
			name = r.heading
		}
	}
	return name
}

// scrollToCategory puts a category's heading at the top of the palette.
//
// It deliberately does not move the selection: the rail is for browsing, and
// yanking the cursor across the list would mean a glance at another category
// changed what enter would add.
func (p *paletteState) scrollToCategory(c paletteCategory, visible int) {
	p.scroll = c.row
	p.clampScroll(visible)
	p.jumped = c.name
}

// railMode selects what the category rail draws.
//
// It is configurable because the three options fail differently. Emoji are the
// most recognisable and the least portable; letters always render; the
// geometric glyphs sit in between. LOOM_RAIL picks, alongside LOOM_THEME and
// LOOM_COLOR.
type railMode int

const (
	railEmoji railMode = iota
	railGlyph
	railLetters
)

var rail = railEmoji

// SetRailMode is called from ConfigureAppearance for LOOM_RAIL.
func SetRailMode(name string) {
	switch name {
	case "emoji":
		rail = railEmoji
	case "glyph", "glyphs":
		rail = railGlyph
	case "letters", "letter", "text":
		rail = railLetters
	}
}

// categoryEmoji maps a category to a two-cell emoji.
//
// Every entry here must measure exactly two cells, and TestRailEmojiAreTwoCells
// enforces it. The width is not a property of the picture but of the codepoint
// sequence: the same screen glyph measures one cell without U+FE0F and two with
// it, so a plausible-looking substitution can silently shift every column to
// the right of the rail. Where a variation selector is present below, it is
// load-bearing rather than decorative.
var categoryEmoji = map[string]string{
	"Core":            "🧩",
	"Values":          "🔢",
	"Triggers":        "⚡",
	"Proxmox":         "🖥️",
	"Docker":          "🐳",
	"Home Automation": "🏠",
	"Local AI":        "🧠",
	"ChatGPT":         "💬",
	"Files":           "📁",
	"Network":         "🌐",
	"System":          "⚙️",
	"Script":          "📜",
	"Program I/O":     "🔀",
	"GUI":             "🪟",
}

// categoryIcons maps a category to a single-cell glyph.
//
// Nerd Font icons are deliberately absent: they live in a private use area and
// render as tofu for anyone without a patched font, which over SSH is most
// people. These come from Geometric Shapes, Arrows and Miscellaneous Technical,
// which are text-default and present in ordinary terminal fonts.
var categoryIcons = map[string]rune{
	"Core":            '◆',
	"Values":          '▪',
	"Triggers":        '▸',
	"Proxmox":         '▤',
	"Docker":          '▦',
	"Home Automation": '⌂',
	"Local AI":        '◈',
	"ChatGPT":         '◐',
	"Files":           '▭',
	"Network":         '⇄',
	"System":          '⊞',
	"Script":          'λ',
	"Program I/O":     '⇅',
	"GUI":             '◫',
}

// railLabel is what the rail draws for a category, falling back to its letter
// code so a pack added later still gets a usable entry rather than a blank one.
func railLabel(c paletteCategory) string {
	switch rail {
	case railEmoji:
		if e, ok := categoryEmoji[c.name]; ok {
			return e
		}
		return c.code
	case railGlyph:
		if r, ok := categoryIcons[c.name]; ok {
			return string(r)
		}
		return "●"
	}
	return c.code
}

// railWidth is the columns the rail needs, including the column the active
// marker occupies.
func railWidth() int {
	if rail == railGlyph {
		return 2
	}
	return 3
}

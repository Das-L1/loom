package tui

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/registry"
)

// fieldKind separates a node's own settings from literal values typed into
// unwired inputs. Both are edited in the same panel because from the user's
// side they are the same act -- filling in a blank -- even though one is stored
// on the node and the other stands in for a missing wire.
type fieldKind int

const (
	fieldOption fieldKind = iota
	fieldConst
	fieldTitle
	fieldColor
	fieldLocked
)

// nodeColors are the accents a node can be given. They are named rather than
// free-form so a graph looks the same on any terminal, and they map onto the
// theme's palette instead of raw escape codes.
var nodeColors = []registry.Choice{
	{Value: "", Label: "Default"},
	{Value: "accent", Label: "Blue"},
	{Value: "good", Label: "Green"},
	{Value: "warn", Label: "Amber"},
	{Value: "bad", Label: "Red"},
	{Value: "muted", Label: "Grey"},
}

type field struct {
	kind    fieldKind
	id      string
	name    string
	optKind registry.OptionKind
	choices []registry.Choice
}

type inspectorState struct {
	node    *graph.Node
	def     *registry.NodeDef
	fields  []field
	idx     int
	editing bool
	input   textinput.Model
}

func newInspector(n *graph.Node, def *registry.NodeDef) inspectorState {
	ins := inspectorState{node: n, def: def}

	ins.fields = append(ins.fields, field{kind: fieldTitle, id: "title", name: "Title", optKind: registry.OptText})

	for _, o := range def.Options {
		ins.fields = append(ins.fields, field{
			kind: fieldOption, id: o.ID, name: o.Name,
			optKind: o.Kind, choices: o.Choices,
		})
	}

	// Only data inputs get a literal field; wiring is the only way to supply
	// control flow, and offering a text box for it would be nonsense.
	for _, p := range n.Inputs(def) {
		if p.IsAction() {
			continue
		}
		ins.fields = append(ins.fields, field{
			kind: fieldConst, id: p.ID, name: p.Name, optKind: registry.OptText,
		})
	}

	// Colour and lock have been in the file format from the start with no way
	// to set them. They go last, after the node's own settings, because they
	// are about presentation rather than behaviour.
	ins.fields = append(ins.fields,
		field{kind: fieldColor, id: "color", name: "Colour", optKind: registry.OptSelect, choices: nodeColors},
		field{kind: fieldLocked, id: "locked", name: "Locked", optKind: registry.OptBool},
	)

	ti := textinput.New()
	ti.Prompt = ""
	ti.CharLimit = 512
	ins.input = ti
	return ins
}

func (s *inspectorState) valid() bool { return s.node != nil && s.def != nil }

// value renders a field's current value for display.
func (s *inspectorState) value(f field) string {
	switch f.kind {
	case fieldTitle:
		if s.node.Title == "" {
			return s.def.Name
		}
		return s.node.Title
	case fieldOption:
		if v, ok := s.node.Options[f.id]; ok && v != nil {
			return maskSecret(f, labelFor(f, fmt.Sprint(v)))
		}
		if o, ok := s.def.OptionDef(f.id); ok && o.Default != nil {
			return maskSecret(f, labelFor(f, fmt.Sprint(o.Default)))
		}
		return ""
	case fieldConst:
		if v, ok := s.node.Consts[f.id]; ok && v != nil {
			return fmt.Sprint(v)
		}
		return ""
	case fieldColor:
		return labelFor(f, s.node.Color)
	case fieldLocked:
		if s.node.Locked {
			return "yes — the node cannot be dragged"
		}
		return "no"
	}
	return ""
}

// maskSecret hides a secret's value unless it is a reference.
//
// A reference is shown in full and is the whole point of the feature: seeing
// env:HASS_TOKEN tells the reader where the credential comes from. A literal is
// masked, both so it does not sit on screen and so the difference between the
// two is obvious at a glance.
func maskSecret(f field, shown string) string {
	if f.optKind != registry.OptSecret || shown == "" {
		return shown
	}
	if strings.HasPrefix(shown, "env:") || strings.HasPrefix(shown, "file:") {
		return shown
	}
	return "•••• (stored in this file)"
}

// labelFor shows a select option's human label rather than its stored value.
func labelFor(f field, raw string) string {
	for _, c := range f.choices {
		if c.Value == raw {
			return c.Label
		}
	}
	return raw
}

func (s *inspectorState) rawValue(f field) string {
	switch f.kind {
	case fieldTitle:
		return s.node.Title
	case fieldOption:
		if v, ok := s.node.Options[f.id]; ok && v != nil {
			return fmt.Sprint(v)
		}
		if o, ok := s.def.OptionDef(f.id); ok && o.Default != nil {
			return fmt.Sprint(o.Default)
		}
	case fieldConst:
		if v, ok := s.node.Consts[f.id]; ok && v != nil {
			return fmt.Sprint(v)
		}
	case fieldColor:
		return s.node.Color
	case fieldLocked:
		if s.node.Locked {
			return "true"
		}
		return "false"
	}
	return ""
}

func (s *inspectorState) set(f field, raw string) {
	switch f.kind {
	case fieldTitle:
		s.node.Title = raw
	case fieldOption:
		// Numbers and booleans are stored typed rather than as strings, so a
		// graph file round-trips through JSON without every option becoming
		// text on the second load.
		switch f.optKind {
		case registry.OptInt:
			if n, err := strconv.ParseFloat(strings.TrimSpace(raw), 64); err == nil {
				s.node.Options[f.id] = n
			}
		case registry.OptBool:
			s.node.Options[f.id] = raw == "true"
		default:
			s.node.Options[f.id] = raw
		}
	case fieldConst:
		if strings.TrimSpace(raw) == "" {
			delete(s.node.Consts, f.id)
		} else {
			s.node.Consts[f.id] = raw
		}
	case fieldColor:
		s.node.Color = raw
	case fieldLocked:
		s.node.Locked = truthy(raw)
	}
}

// cycleField steps a field through its choices, using the host-discovered list
// when the option has one.
//
// It sits on the Model rather than on inspectorState because only the Model
// holds the cache the discovered entries live in.
func (m *Model) cycleField(f field, delta int) {
	s := &m.inspector

	list, loading := m.choicesFor(f)
	if len(list) == 0 {
		if loading {
			m.status = "still looking…"
			return
		}
		// Fall through: bools and the presentation fields have no list.
		s.cycleChoice(f, delta)
		return
	}

	cur := s.rawValue(f)
	i := -1
	for j, c := range list {
		if c.Value == cur {
			i = j
			break
		}
	}
	if i < 0 {
		// The stored value is not among the discovered entries -- a model that
		// has since been removed, or a name typed by hand. Stepping from the
		// start keeps that value reachable rather than silently replacing it
		// with whatever happened to be first.
		i = 0
		if delta < 0 {
			i = len(list) - 1
		}
	} else {
		i = (i + delta + len(list)) % len(list)
	}

	if f.kind == fieldOption {
		s.node.Options[f.id] = list[i].Value
		return
	}
	s.set(f, list[i].Value)
}

// cycleChoice steps a select or bool field without opening a text editor,
// which is faster than typing for the fields that have a fixed set of answers.
func (s *inspectorState) cycleChoice(f field, delta int) {
	// The presentation fields live on the node itself rather than in its
	// options map, so they cycle here instead of through Options.
	switch f.kind {
	case fieldLocked:
		s.node.Locked = !s.node.Locked
		return
	case fieldColor:
		cur := s.node.Color
		i := 0
		for j, c := range nodeColors {
			if c.Value == cur {
				i = j
				break
			}
		}
		s.node.Color = nodeColors[(i+delta+len(nodeColors))%len(nodeColors)].Value
		return
	}

	switch f.optKind {
	case registry.OptBool:
		s.node.Options[f.id] = !truthy(s.rawValue(f))
	case registry.OptSelect:
		if len(f.choices) == 0 {
			return
		}
		cur := s.rawValue(f)
		i := 0
		for j, c := range f.choices {
			if c.Value == cur {
				i = j
				break
			}
		}
		i = (i + delta + len(f.choices)) % len(f.choices)
		s.node.Options[f.id] = f.choices[i].Value
	}
}

func truthy(s string) bool {
	return s == "true" || s == "1" || s == "yes"
}

// inspectorKey handles input while the inspector has focus.
func (m Model) inspectorKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := &m.inspector
	if !s.valid() {
		m.mode = ModeNormal
		return m.normalKey(msg)
	}

	// While a text field is open the inspector really is modal: the keystrokes
	// are the value being typed.
	if s.editing {
		switch msg.String() {
		case "enter":
			m.beginEdit()
			s.set(s.fields[s.idx], s.input.Value())
			s.editing = false
			s.input.Blur()
			m.reshape(s.node.ID)
			m.touch()
			return m, nil
		case "esc":
			s.editing = false
			s.input.Blur()
			return m, nil
		}
		var cmd tea.Cmd
		s.input, cmd = s.input.Update(msg)
		return m, cmd
	}

	if len(s.fields) == 0 {
		if msg.String() == "esc" {
			m.mode = ModeNormal
			return m, nil
		}
		return m.normalKey(msg)
	}
	f := s.fields[s.idx]

	// Browsing fields is not typing, so the inspector takes only the keys it
	// needs and lets everything else reach the editor. Add, run and save keep
	// working with a node open, which is how it looks like it should behave.
	switch msg.String() {
	case "esc", "up", "down", "tab", "shift+tab", "left", "right", " ", "enter", "e":
	default:
		return m.normalKey(msg)
	}

	switch msg.String() {
	case "esc":
		m.mode = ModeNormal
		m.cache.dirty = true

	case "up", "shift+tab":
		s.idx = (s.idx - 1 + len(s.fields)) % len(s.fields)
		return m, m.ensureChoices()
	case "down", "tab":
		s.idx = (s.idx + 1) % len(s.fields)
		return m, m.ensureChoices()

	case "left":
		m.beginEdit()
		m.cycleField(f, -1)
		m.reshape(s.node.ID)
		m.touch()
	case "right", " ":
		m.beginEdit()
		m.cycleField(f, 1)
		m.reshape(s.node.ID)
		m.touch()

	case "enter", "e":
		// Fixed-answer fields cycle instead of opening an editor. A combo is
		// deliberately not one of them: its list is a convenience, and enter
		// is how you name something the host has not got yet.
		if f.optKind == registry.OptSelect || f.optKind == registry.OptBool {
			m.beginEdit()
			m.cycleField(f, 1)
			m.reshape(s.node.ID)
			m.touch()
			return m, nil
		}
		// Code goes to a real editor. A single-line text field is no place to
		// write a program, and the ports depend on getting it right.
		if f.optKind == registry.OptCode {
			return m, m.editCode(f)
		}
		s.input.SetValue(s.rawValue(f))
		s.input.CursorEnd()
		s.editing = true
		return m, s.input.Focus()
	}

	return m, nil
}

// codeEdited carries the result of an external editor session back into Update.
type codeEdited struct {
	node  graph.NodeID
	field field
	path  string
	err   error
}

// editCode suspends the TUI, opens the option's contents in $EDITOR, and reads
// the file back when the editor exits.
func (m *Model) editCode(f field) tea.Cmd {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		// Present on essentially every Linux host, and the one editor a user
		// who has expressed no preference is most likely to escape from.
		editor = "nano"
	}

	node := m.inspector.node.ID
	ext := ".txt"
	switch m.inspector.def.Type {
	case "script.python":
		ext = ".py"
	case "script.javascript":
		ext = ".js"
	}

	tmp, err := os.CreateTemp("", "loom-*"+ext)
	if err != nil {
		return func() tea.Msg { return errMsg{err} }
	}
	path := tmp.Name()
	if _, err := tmp.WriteString(m.inspector.rawValue(f)); err != nil {
		tmp.Close()
		return func() tea.Msg { return errMsg{err} }
	}
	tmp.Close()

	cmd := exec.Command(editor, path)
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		return codeEdited{node: node, field: f, path: path, err: err}
	})
}

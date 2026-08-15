package tui

import (
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Das-L1/loom/internal/canvas"
	"github.com/Das-L1/loom/internal/graph"
)

// addNote drops an annotation at the centre of the view and opens it for
// editing straight away, since an empty note is of no use to anyone.
func (m *Model) addNote() {
	m.beginEdit()

	wx, wy := m.cam.ScreenToWorld(
		m.canvasRect.X+m.canvasRect.W/2,
		m.canvasRect.Y+m.canvasRect.H/2,
		m.canvasRect)

	note := graph.Note{
		ID:   graph.NewNoteID(),
		Text: "",
		X:    snapTo(wx, snapX),
		Y:    snapTo(wy, snapY),
		W:    40,
		H:    6,
	}
	ws := m.ws()
	ws.Notes = append(ws.Notes, note)

	m.selNote = note.ID
	m.sel = map[graph.NodeID]bool{}
	m.selWire = nil
	m.status = "note added — enter to write it"
	m.touch()
}

// noteEdited carries an external editor session for a note back into Update.
type noteEdited struct {
	id   string
	path string
	err  error
}

// editNote opens a note's text in $EDITOR.
//
// Notes are prose, and prose has the same problem code does: a single-line
// field is the wrong shape for it. This reuses the mechanism the Code option
// already established rather than inventing a second one.
func (m *Model) editNote(id string) tea.Cmd {
	ws := m.ws()
	var text string
	found := false
	for _, n := range ws.Notes {
		if n.ID == id {
			text, found = n.Text, true
			break
		}
	}
	if !found {
		return nil
	}

	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "nano"
	}

	tmp, err := os.CreateTemp("", "loom-note-*.md")
	if err != nil {
		return func() tea.Msg { return errMsg{err} }
	}
	path := tmp.Name()
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		return func() tea.Msg { return errMsg{err} }
	}
	tmp.Close()

	return tea.ExecProcess(exec.Command(editor, path), func(err error) tea.Msg {
		return noteEdited{id: id, path: path, err: err}
	})
}

// handleNoteEdited folds the edited text back into the document.
func (m Model) handleNoteEdited(msg noteEdited) (tea.Model, tea.Cmd) {
	defer os.Remove(msg.path)

	// Mouse reporting has to be asked for again after the terminal was handed
	// to a child process, exactly as the code editor path does.
	back := tea.Batch(tea.ClearScreen, tea.EnableMouseCellMotion)
	m.cache.dirty = true

	if msg.err != nil {
		m.err = msg.err
		return m, back
	}
	body, err := os.ReadFile(msg.path)
	if err != nil {
		m.err = err
		return m, back
	}

	m.beginEdit()
	ws := m.ws()
	for i := range ws.Notes {
		if ws.Notes[i].ID != msg.id {
			continue
		}
		ws.Notes[i].Text = string(body)

		// Grow the box to fit what was written, so a long note is not silently
		// clipped to the size it happened to be created at.
		lines := canvas.NoteRect(ws.Notes[i])
		if want := len(canvasWrap(string(body), lines.W-2)) + 2; want > ws.Notes[i].H {
			ws.Notes[i].H = want
		}
		break
	}
	m.finishEdit()
	m.touch()
	m.status = "note saved"
	return m, back
}

// canvasWrap mirrors the renderer's wrapping so the stored height matches what
// will actually be drawn.
func canvasWrap(text string, w int) []string {
	return canvas.WrapNote(text, w, 1<<20)
}

// deleteNote removes the selected annotation.
func (m *Model) deleteNote() bool {
	if m.selNote == "" {
		return false
	}
	m.beginEdit()
	ws := m.ws()
	for i, n := range ws.Notes {
		if n.ID == m.selNote {
			ws.Notes = append(ws.Notes[:i], ws.Notes[i+1:]...)
			break
		}
	}
	m.selNote = ""
	m.status = "note deleted"
	m.touch()
	return true
}

// elementEdited carries an external editor session for a decorative element.
type elementEdited struct {
	id   string
	path string
	err  error
}

// editElementText opens a decorative element's words in $EDITOR.
//
// Reuses the mechanism notes and code fields already established rather than
// inventing a third: a heading is prose, and prose has the same problem in a
// single-line field that code does.
func (m *Model) editElementText(e *graph.GUIElement) tea.Cmd {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "nano"
	}

	tmp, err := os.CreateTemp("", "loom-element-*.txt")
	if err != nil {
		return func() tea.Msg { return errMsg{err} }
	}
	path := tmp.Name()
	if _, err := tmp.WriteString(e.Text); err != nil {
		tmp.Close()
		return func() tea.Msg { return errMsg{err} }
	}
	tmp.Close()

	id := e.ID
	return tea.ExecProcess(exec.Command(editor, path), func(err error) tea.Msg {
		return elementEdited{id: id, path: path, err: err}
	})
}

// handleElementEdited folds the edited words back into the layout.
func (m Model) handleElementEdited(msg elementEdited) (tea.Model, tea.Cmd) {
	defer os.Remove(msg.path)

	back := tea.Batch(tea.ClearScreen, tea.EnableMouseCellMotion)
	m.cache.dirty = true

	if msg.err != nil {
		m.err = msg.err
		return m, back
	}
	body, err := os.ReadFile(msg.path)
	if err != nil {
		m.err = err
		return m, back
	}

	ws := m.ws()
	if ws.GUI == nil {
		return m, back
	}
	if e := ws.GUI.Element(msg.id); e != nil {
		m.beginEdit()
		e.Text = strings.TrimRight(string(body), "\n")
		m.finishEdit()
		m.touch()
		m.status = "text saved"
	}
	return m, back
}

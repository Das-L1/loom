package tui

import "github.com/charmbracelet/bubbles/key"

// keyMap holds every binding. Grouping them here rather than matching string
// literals inside Update keeps the help panel and the behaviour from drifting
// apart, since both read from the same definitions.
type keyMap struct {
	Up, Down, Left, Right key.Binding
	MoveUp, MoveDown      key.Binding
	MoveLeft, MoveRight   key.Binding
	ZoomIn, ZoomOut       key.Binding
	Home                  key.Binding

	NextNode, PrevNode key.Binding
	Inspect            key.Binding
	Add                key.Binding
	Delete             key.Binding
	Disconnect         key.Binding
	Yank               key.Binding
	Paste              key.Binding
	Undo               key.Binding
	Redo               key.Binding
	ToggleSnap         key.Binding

	Run        key.Binding
	Cancel     key.Binding
	Save       key.Binding
	LastResult key.Binding
	EditCode   key.Binding
	Validate   key.Binding
	AddNote    key.Binding

	TogglePalette   key.Binding
	ToggleInspector key.Binding
	ToggleLog       key.Binding
	Export          key.Binding
	ToggleGrid      key.Binding
	ToggleShowAll   key.Binding
	ToggleGUI       key.Binding
	ToggleGUILive   key.Binding
	GUIWider        key.Binding
	GUINarrower     key.Binding
	GUITaller       key.Binding
	GUIShorter      key.Binding

	NextWorkspace key.Binding
	NewWorkspace  key.Binding

	Help key.Binding
	Esc  key.Binding
	Quit key.Binding
}

func defaultKeys() keyMap {
	return keyMap{
		Up:    key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "pan up")),
		Down:  key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "pan down")),
		Left:  key.NewBinding(key.WithKeys("left", "h"), key.WithHelp("←/h", "pan left")),
		Right: key.NewBinding(key.WithKeys("right", "l"), key.WithHelp("→/l", "pan right")),

		MoveUp:    key.NewBinding(key.WithKeys("shift+up", "K"), key.WithHelp("⇧↑", "move node")),
		MoveDown:  key.NewBinding(key.WithKeys("shift+down", "J"), key.WithHelp("⇧↓", "move node")),
		MoveLeft:  key.NewBinding(key.WithKeys("shift+left", "H"), key.WithHelp("⇧←", "move node")),
		MoveRight: key.NewBinding(key.WithKeys("shift+right", "L"), key.WithHelp("⇧→", "move node")),

		ZoomIn:  key.NewBinding(key.WithKeys("+", "="), key.WithHelp("+", "zoom in")),
		ZoomOut: key.NewBinding(key.WithKeys("-", "_"), key.WithHelp("-", "zoom out")),
		Home:    key.NewBinding(key.WithKeys("0"), key.WithHelp("0", "fit graph")),

		NextNode:   key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "next node")),
		PrevNode:   key.NewBinding(key.WithKeys("shift+tab"), key.WithHelp("⇧tab", "prev node")),
		Inspect:    key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "inspect")),
		Add:        key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "add node")),
		Delete:     key.NewBinding(key.WithKeys("d", "delete"), key.WithHelp("d", "delete node")),
		Disconnect: key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "unwire node")),
		Yank:       key.NewBinding(key.WithKeys("y"), key.WithHelp("y", "copy selection")),
		Paste:      key.NewBinding(key.WithKeys("P"), key.WithHelp("P", "paste")),
		Undo:       key.NewBinding(key.WithKeys("u"), key.WithHelp("u", "undo")),
		Redo:       key.NewBinding(key.WithKeys("ctrl+r"), key.WithHelp("ctrl+r", "redo")),
		ToggleSnap: key.NewBinding(key.WithKeys("ctrl+g"), key.WithHelp("ctrl+g", "snap to grid")),

		Run:        key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "run")),
		Cancel:     key.NewBinding(key.WithKeys("c"), key.WithHelp("c", "cancel run")),
		Save:       key.NewBinding(key.WithKeys("s", "ctrl+s"), key.WithHelp("s", "save")),
		LastResult: key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "last result")),
		Validate:   key.NewBinding(key.WithKeys("!"), key.WithHelp("!", "check the graph")),
		AddNote:    key.NewBinding(key.WithKeys("N"), key.WithHelp("N", "add a note")),
		EditCode:   key.NewBinding(key.WithKeys("e"), key.WithHelp("e", "edit a code field in $EDITOR (in the inspector)")),

		TogglePalette:   key.NewBinding(key.WithKeys("p"), key.WithHelp("p", "palette")),
		ToggleInspector: key.NewBinding(key.WithKeys("i"), key.WithHelp("i", "inspector")),
		ToggleLog:       key.NewBinding(key.WithKeys("o"), key.WithHelp("o", "log")),
		ToggleGrid:      key.NewBinding(key.WithKeys("g"), key.WithHelp("g", "grid")),
		ToggleShowAll:   key.NewBinding(key.WithKeys("ctrl+a"), key.WithHelp("ctrl+a", "show nodes this host can't run")),
		ToggleGUI:       key.NewBinding(key.WithKeys("ctrl+u"), key.WithHelp("ctrl+u", "GUI mode on/off")),
		ToggleGUILive:   key.NewBinding(key.WithKeys("ctrl+e"), key.WithHelp("ctrl+e", "arrange / use the panel")),
		Export:          key.NewBinding(key.WithKeys("ctrl+p"), key.WithHelp("ctrl+p", "export the panel as one executable")),
		GUIWider:        key.NewBinding(key.WithKeys("ctrl+right"), key.WithHelp("^→", "wider")),
		GUINarrower:     key.NewBinding(key.WithKeys("ctrl+left"), key.WithHelp("^←", "narrower")),
		GUITaller:       key.NewBinding(key.WithKeys("ctrl+up"), key.WithHelp("^↑", "taller")),
		GUIShorter:      key.NewBinding(key.WithKeys("ctrl+down"), key.WithHelp("^↓", "shorter")),

		NextWorkspace: key.NewBinding(key.WithKeys("]", "pgdown"), key.WithHelp("]/pgdn", "next tab")),
		NewWorkspace:  key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "new tab")),

		Help: key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "help")),
		Esc:  key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "back")),
		Quit: key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q", "quit")),
	}
}

// shortHelp is the hint strip in the status bar.
func (k keyMap) shortHelp() []key.Binding {
	return []key.Binding{k.Add, k.Inspect, k.Run, k.Save, k.Help, k.Quit}
}

// fullHelp is the help overlay, grouped by what the user is trying to do.
func (k keyMap) fullHelp() [][]key.Binding {
	return [][]key.Binding{
		{k.Up, k.Down, k.Left, k.Right, k.ZoomIn, k.ZoomOut, k.Home},
		{k.NextNode, k.PrevNode, k.Inspect, k.Add, k.Delete, k.Disconnect},
		{k.Yank, k.Paste, k.Undo, k.Redo, k.ToggleSnap},
		{k.MoveUp, k.MoveDown, k.MoveLeft, k.MoveRight},
		{k.Run, k.Cancel, k.LastResult, k.Save, k.EditCode},
		{k.NextWorkspace, k.NewWorkspace},
		{k.TogglePalette, k.ToggleInspector, k.ToggleLog, k.ToggleGrid, k.ToggleShowAll, k.ToggleGUI, k.Export, k.Help, k.Quit},
	}
}

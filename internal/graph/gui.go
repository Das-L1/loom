package graph

// The GUI layout is document data, deliberately.
//
// Two renderers project it -- one into terminal cells, one into a web page --
// and neither is the real one. Keeping the layout here, next to the nodes it
// describes, is what lets a renderer live in a package that knows nothing about
// the editor.

// GUIElement is one thing on the layout.
type GUIElement struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`

	// Node is the gui.* node this element mirrors. Empty for decoration, which
	// exists only on the layout and takes no part in the graph.
	Node NodeID `json:"node,omitempty"`

	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`

	Text  string `json:"text,omitempty"`  // caption, or the decorative text itself
	Style string `json:"style,omitempty"` // reuses the node accent names
}

// Bound reports whether the element is backed by a node.
func (e GUIElement) Bound() bool { return e.Node != "" }

// GUILayout is a workspace's face.
type GUILayout struct {
	Title    string       `json:"title,omitempty"`
	W        int          `json:"w"`
	H        int          `json:"h"`
	Elements []GUIElement `json:"elements,omitempty"`
}

// Default design size, in GUI cells. Chosen to fit an 80-column terminal with
// the editor's panels open, so a layout built in the TUI is not immediately too
// wide for the surface it was built on.
const (
	DefaultGUIWidth  = 64
	DefaultGUIHeight = 24
)

// NewGUILayout returns an empty layout.
func NewGUILayout(title string) *GUILayout {
	return &GUILayout{Title: title, W: DefaultGUIWidth, H: DefaultGUIHeight}
}

// EnsureGUI creates the workspace's layout if it does not have one, and returns
// it. A document only grows the section once someone asks for it.
func (w *Workspace) EnsureGUI() *GUILayout {
	if w.GUI == nil {
		title := w.Title
		if title == "" {
			title = "Panel"
		}
		w.GUI = NewGUILayout(title)
	}
	return w.GUI
}

// HasGUI reports whether the workspace has a layout with anything on it.
func (w *Workspace) HasGUI() bool { return w.GUI != nil }

// Element looks up an element by id.
func (l *GUILayout) Element(id string) *GUIElement {
	for i := range l.Elements {
		if l.Elements[i].ID == id {
			return &l.Elements[i]
		}
	}
	return nil
}

// Add places an element, giving it an id if it has none.
func (l *GUILayout) Add(e GUIElement) *GUIElement {
	if e.ID == "" {
		e.ID = randID(8)
	}
	if e.W <= 0 {
		e.W = 20
	}
	if e.H <= 0 {
		e.H = 3
	}
	l.Elements = append(l.Elements, e)
	return &l.Elements[len(l.Elements)-1]
}

// Remove deletes an element. The node behind a bound element is left alone:
// removing something from the layout says where it is not, not what it is.
func (l *GUILayout) Remove(id string) {
	for i, e := range l.Elements {
		if e.ID == id {
			l.Elements = append(l.Elements[:i], l.Elements[i+1:]...)
			return
		}
	}
}

// Placed reports whether a node already has an element on the layout, so the
// sidebar can offer only what is not yet placed.
func (l *GUILayout) Placed(node NodeID) bool {
	for _, e := range l.Elements {
		if e.Node == node {
			return true
		}
	}
	return false
}

// At returns the topmost element covering a point in layout coordinates.
func (l *GUILayout) At(x, y int) *GUIElement {
	for i := len(l.Elements) - 1; i >= 0; i-- {
		e := &l.Elements[i]
		if x >= e.X && x < e.X+e.W && y >= e.Y && y < e.Y+e.H {
			return e
		}
	}
	return nil
}

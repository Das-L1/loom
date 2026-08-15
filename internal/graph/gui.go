package graph

type GUIElement struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`

	Node NodeID `json:"node,omitempty"`

	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`

	Text  string `json:"text,omitempty"`
	Style string `json:"style,omitempty"`
}

func (e GUIElement) Bound() bool { return e.Node != "" }

type GUILayout struct {
	Title    string       `json:"title,omitempty"`
	W        int          `json:"w"`
	H        int          `json:"h"`
	Elements []GUIElement `json:"elements,omitempty"`
}

const (
	DefaultGUIWidth  = 64
	DefaultGUIHeight = 24
)

func NewGUILayout(title string) *GUILayout {
	return &GUILayout{Title: title, W: DefaultGUIWidth, H: DefaultGUIHeight}
}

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

func (w *Workspace) HasGUI() bool { return w.GUI != nil }

func (l *GUILayout) Element(id string) *GUIElement {
	for i := range l.Elements {
		if l.Elements[i].ID == id {
			return &l.Elements[i]
		}
	}
	return nil
}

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

func (l *GUILayout) Remove(id string) {
	for i, e := range l.Elements {
		if e.ID == id {
			l.Elements = append(l.Elements[:i], l.Elements[i+1:]...)
			return
		}
	}
}

func (l *GUILayout) Placed(node NodeID) bool {
	for _, e := range l.Elements {
		if e.Node == node {
			return true
		}
	}
	return false
}

func (l *GUILayout) At(x, y int) *GUIElement {
	for i := len(l.Elements) - 1; i >= 0; i-- {
		e := &l.Elements[i]
		if x >= e.X && x < e.X+e.W && y >= e.Y && y < e.Y+e.H {
			return e
		}
	}
	return nil
}

package tui

import (
	"context"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ludwig/loom/internal/registry"
)

// choiceTTL is how long a discovered list is trusted before it is fetched
// again. Long enough that arrowing through a node's fields does not re-query a
// daemon per keystroke, short enough that a model pulled or a container started
// a minute ago shows up without restarting the editor.
const choiceTTL = 60 * time.Second

// choiceTimeout bounds one lookup. These are live queries against daemons that
// may be busy or gone; a dropdown that never resolves is worse than one that
// says it found nothing.
const choiceTimeout = 5 * time.Second

type choiceKey struct {
	nodeType string
	optionID string
}

type choiceEntry struct {
	choices []registry.Choice
	at      time.Time
	loading bool
	failed  bool
}

// choiceCache holds discovered dropdown entries.
//
// It lives behind a pointer on the Model for the same reason the render cache
// does: Update works on a copy, so anything stored by value would be discarded
// and every keystroke would re-query the host.
type choiceCache struct {
	mu sync.Mutex
	m  map[choiceKey]*choiceEntry
}

func newChoiceCache() *choiceCache {
	return &choiceCache{m: map[choiceKey]*choiceEntry{}}
}

func (c *choiceCache) get(k choiceKey) (*choiceEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[k]
	if !ok {
		return nil, false
	}
	// A copy, so the caller cannot race the loader that is about to replace it.
	cp := *e
	return &cp, true
}

// needsLoad reports whether a lookup should be started, and marks it as running
// so that arrowing onto a field twice does not fire two queries.
func (c *choiceCache) needsLoad(k choiceKey) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	e, ok := c.m[k]
	if ok && e.loading {
		return false
	}
	if ok && !e.failed && time.Since(e.at) < choiceTTL {
		return false
	}
	c.m[k] = &choiceEntry{choices: existing(e), loading: true, at: time.Now()}
	return true
}

// existing keeps the previous answer visible while a refresh runs, so a field
// does not blink back to empty every time its list goes stale.
func existing(e *choiceEntry) []registry.Choice {
	if e == nil {
		return nil
	}
	return e.choices
}

func (c *choiceCache) put(k choiceKey, choices []registry.Choice, failed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[k] = &choiceEntry{choices: choices, at: time.Now(), failed: failed}
}

// choicesLoaded reports a finished lookup back into Update.
type choicesLoaded struct {
	key     choiceKey
	choices []registry.Choice
	failed  bool
}

// loadChoices runs one option's discovery off the UI path.
func loadChoices(k choiceKey, fn func(context.Context) []registry.Choice) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), choiceTimeout)
		defer cancel()

		found := fn(ctx)
		return choicesLoaded{key: k, choices: found, failed: len(found) == 0}
	}
}

// dynamicFor returns the discovery function for a field, if it has one.
func (m *Model) dynamicFor(f field) (choiceKey, func(context.Context) []registry.Choice, bool) {
	if f.kind != fieldOption || !m.inspector.valid() {
		return choiceKey{}, nil, false
	}
	o, ok := m.inspector.def.OptionDef(f.id)
	if !ok || o.DynamicChoices == nil {
		return choiceKey{}, nil, false
	}
	return choiceKey{nodeType: m.inspector.def.Type, optionID: f.id}, o.DynamicChoices, true
}

// ensureChoices starts a lookup for the focused field when its list is missing
// or stale. Called when the inspector opens and whenever the focus moves, so a
// dropdown is populated by the time it is reached rather than on first use.
func (m *Model) ensureChoices() tea.Cmd {
	if !m.inspector.valid() || m.inspector.idx >= len(m.inspector.fields) {
		return nil
	}
	f := m.inspector.fields[m.inspector.idx]
	k, fn, ok := m.dynamicFor(f)
	if !ok || !m.choices.needsLoad(k) {
		return nil
	}
	return loadChoices(k, fn)
}

// choicesFor returns the entries a field offers, and whether a lookup is still
// running. Static choices are returned as they are.
func (m *Model) choicesFor(f field) (list []registry.Choice, loading bool) {
	k, _, dynamic := m.dynamicFor(f)
	if !dynamic {
		return f.choices, false
	}
	e, ok := m.choices.get(k)
	if !ok {
		return nil, true
	}
	return e.choices, e.loading
}

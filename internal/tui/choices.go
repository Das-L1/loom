package tui

import (
	"context"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Das-L1/loom/internal/registry"
)

const choiceTTL = 60 * time.Second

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

	cp := *e
	return &cp, true
}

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

type choicesLoaded struct {
	key     choiceKey
	choices []registry.Choice
	failed  bool
}

func loadChoices(k choiceKey, fn func(context.Context) []registry.Choice) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), choiceTimeout)
		defer cancel()

		found := fn(ctx)
		return choicesLoaded{key: k, choices: found, failed: len(found) == 0}
	}
}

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

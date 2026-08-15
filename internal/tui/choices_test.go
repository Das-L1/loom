package tui

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/registry"
)

var calls atomic.Int32

func init() {
	registry.Register(&registry.NodeDef{
		Type:     "test.combo",
		Name:     "Combo",
		Category: "Core",
		Options: []registry.Option{{
			ID: "pick", Name: "Pick", Kind: registry.OptCombo, Default: "",
			DynamicChoices: func(ctx context.Context) []registry.Choice {
				calls.Add(1)
				return []registry.Choice{
					{Value: "alpha", Label: "Alpha"},
					{Value: "beta", Label: "Beta"},
					{Value: "gamma", Label: "Gamma"},
				}
			},
		}},
		Outputs: []registry.Port{{ID: "out", Name: "Out", Types: []registry.PortType{registry.TypeAny}}},
		Run:     func(rc registry.RunCtx) error { return nil },
	})

	registry.Register(&registry.NodeDef{
		Type:     "test.emptycombo",
		Name:     "Empty Combo",
		Category: "Core",
		Options: []registry.Option{{
			ID: "pick", Name: "Pick", Kind: registry.OptCombo, Default: "",
			DynamicChoices: func(ctx context.Context) []registry.Choice { return nil },
		}},
		Outputs: []registry.Port{{ID: "out", Name: "Out", Types: []registry.PortType{registry.TypeAny}}},
		Run:     func(rc registry.RunCtx) error { return nil },
	})
}

func openCombo(t *testing.T, typ string) Model {
	t.Helper()

	m := newTestModel(t, 140, 40)
	def, ok := registry.Get(typ)
	if !ok {
		t.Fatalf("%s is not registered", typ)
	}
	m.addNode(def)

	n := m.ws().Node(m.cursor)
	m.inspector = newInspector(n, def)
	m.mode = ModeInspect

	m.inspector.idx = 1
	if got := m.inspector.fields[1].id; got != "pick" {
		t.Fatalf("expected the dropdown at index 1, found %q", got)
	}
	return m
}

func resolve(t *testing.T, m Model) Model {
	t.Helper()
	cmd := m.ensureChoices()
	if cmd == nil {
		return m
	}
	msg := cmd()
	next, _ := m.Update(msg)
	return next.(Model)
}

func TestDynamicChoicesAreActuallyConsulted(t *testing.T) {
	calls.Store(0)
	m := openCombo(t, "test.combo")

	m = resolve(t, m)
	if calls.Load() == 0 {
		t.Fatal("the discovery function was never called")
	}

	list, loading := m.choicesFor(m.inspector.fields[1])
	if loading {
		t.Fatal("still loading after the lookup resolved")
	}
	if len(list) != 3 {
		t.Fatalf("dropdown offers %d entries, want 3", len(list))
	}
}

func TestCyclingMovesThroughDiscoveredEntries(t *testing.T) {
	m := openCombo(t, "test.combo")
	m = resolve(t, m)

	n := m.ws().Node(m.cursor)
	m, _ = send(t, m, press("right"))
	if got := n.Options["pick"]; got != "alpha" {
		t.Fatalf("first step selected %v, want alpha", got)
	}
	m, _ = send(t, m, press("right"))
	if got := n.Options["pick"]; got != "beta" {
		t.Fatalf("second step selected %v, want beta", got)
	}
	m, _ = send(t, m, press("left"))
	if got := n.Options["pick"]; got != "alpha" {
		t.Fatalf("stepping back selected %v, want alpha", got)
	}

	m, _ = send(t, m, press("left"))
	if got := n.Options["pick"]; got != "gamma" {
		t.Fatalf("wrapping back selected %v, want gamma", got)
	}
}

func TestUnknownStoredValueIsNotDiscarded(t *testing.T) {
	m := openCombo(t, "test.combo")
	m = resolve(t, m)

	n := m.ws().Node(m.cursor)
	n.Options["pick"] = "a-model-that-was-removed"

	list, _ := m.choicesFor(m.inspector.fields[1])
	if len(list) == 0 {
		t.Fatal("no choices to test against")
	}

	if got := m.inspector.rawValue(m.inspector.fields[1]); got != "a-model-that-was-removed" {
		t.Fatalf("stored value became %q", got)
	}
	if !strings.Contains(m.View(), "a-model-that-was-removed") {
		t.Error("the inspector does not show a value the host no longer offers")
	}
}

func TestEnterOnAComboOpensTheTextEditor(t *testing.T) {
	m := openCombo(t, "test.combo")
	m = resolve(t, m)

	m, _ = send(t, m, press("enter"))
	if !m.inspector.editing {
		t.Fatal("enter on a combo did not open it for typing")
	}

	for _, r := range "custom" {
		m, _ = send(t, m, press(string(r)))
	}
	m, _ = send(t, m, press("enter"))

	if got := m.ws().Node(m.cursor).Options["pick"]; got != "custom" {
		t.Fatalf("typed value came out as %v", got)
	}
}

func TestChoicesAreCached(t *testing.T) {
	calls.Store(0)
	m := openCombo(t, "test.combo")
	m = resolve(t, m)

	first := calls.Load()
	for i := 0; i < 5; i++ {
		m = resolve(t, m)
	}
	if got := calls.Load(); got != first {
		t.Fatalf("discovery ran %d times, want %d — the cache is not holding", got, first)
	}
}

func TestEmptyResultIsReportedRatherThanSilent(t *testing.T) {
	m := openCombo(t, "test.emptycombo")
	m = resolve(t, m)

	if !strings.Contains(m.status, "nothing found") {
		t.Errorf("status is %q, expected it to mention nothing being found", m.status)
	}
	if !strings.Contains(m.View(), "none found") {
		t.Error("the inspector does not say the list came back empty")
	}

	m, _ = send(t, m, press("enter"))
	if !m.inspector.editing {
		t.Error("an empty dropdown cannot be typed into")
	}
}

func TestLookupDoesNotBlockTheUI(t *testing.T) {
	slow := &registry.NodeDef{
		Type:     "test.slowcombo",
		Name:     "Slow Combo",
		Category: "Core",
		Options: []registry.Option{{
			ID: "pick", Name: "Pick", Kind: registry.OptCombo,
			DynamicChoices: func(ctx context.Context) []registry.Choice {
				select {
				case <-time.After(2 * time.Second):
				case <-ctx.Done():
				}
				return nil
			},
		}},
		Run: func(rc registry.RunCtx) error { return nil },
	}
	registry.Register(slow)

	m := openCombo(t, "test.slowcombo")

	start := time.Now()
	cmd := m.ensureChoices()
	if cmd == nil {
		t.Fatal("no lookup was started")
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("ensureChoices blocked for %s", elapsed)
	}

	m, _ = send(t, m, press("esc"))
	if m.mode != ModeNormal {
		t.Error("the editor did not respond while a lookup was pending")
	}
}

func TestChoicesLoadedForAnotherFieldIsHarmless(t *testing.T) {
	m := openCombo(t, "test.combo")
	next, _ := m.Update(choicesLoaded{
		key:     choiceKey{nodeType: "nothing.at.all", optionID: "pick"},
		choices: []registry.Choice{{Value: "x", Label: "X"}},
	})
	m = next.(Model)

	if list, _ := m.choicesFor(m.inspector.fields[1]); len(list) != 0 {
		t.Fatalf("an unrelated result leaked into this field: %v", list)
	}
}

var _ = graph.NodeID("")
var _ tea.Cmd

func TestDumpCombo(t *testing.T) {
	if os.Getenv("LOOM_DUMP") == "" {
		t.Skip("set LOOM_DUMP=1 to print a frame")
	}
	m := openCombo(t, "test.combo")
	m = resolve(t, m)
	m, _ = send(t, m, press("right"))
	m.showPalette = false
	m.layout()
	t.Log("\n" + m.View())
}

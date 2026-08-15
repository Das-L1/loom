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

// calls counts how often the discovery function runs, which is the whole point
// of the cache.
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

// openCombo drops a combo node, opens its inspector and focuses the dropdown.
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

	// Field 0 is Title; the option is next.
	m.inspector.idx = 1
	if got := m.inspector.fields[1].id; got != "pick" {
		t.Fatalf("expected the dropdown at index 1, found %q", got)
	}
	return m
}

// resolve runs the pending lookup and folds the answer back in, the way the
// Bubble Tea loop would.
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

// The regression this whole thing exists for: DynamicChoices was declared and
// never called, so the model dropdown could not be cycled at all.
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

	// Wrapping backwards from the first entry reaches the last.
	m, _ = send(t, m, press("left"))
	if got := n.Options["pick"]; got != "gamma" {
		t.Fatalf("wrapping back selected %v, want gamma", got)
	}
}

// A value the host no longer offers must survive being looked at.
func TestUnknownStoredValueIsNotDiscarded(t *testing.T) {
	m := openCombo(t, "test.combo")
	m = resolve(t, m)

	n := m.ws().Node(m.cursor)
	n.Options["pick"] = "a-model-that-was-removed"

	list, _ := m.choicesFor(m.inspector.fields[1])
	if len(list) == 0 {
		t.Fatal("no choices to test against")
	}
	// Rendering must show the stored value rather than blanking it.
	if got := m.inspector.rawValue(m.inspector.fields[1]); got != "a-model-that-was-removed" {
		t.Fatalf("stored value became %q", got)
	}
	if !strings.Contains(m.View(), "a-model-that-was-removed") {
		t.Error("the inspector does not show a value the host no longer offers")
	}
}

// A combo is typeable, which is what separates it from a select: enter must
// open the editor rather than cycle.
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

// Repeated visits must not re-query the host on every keystroke.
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

// A host with nothing to offer must say so, not present an empty dropdown as if
// it were an answer.
func TestEmptyResultIsReportedRatherThanSilent(t *testing.T) {
	m := openCombo(t, "test.emptycombo")
	m = resolve(t, m)

	if !strings.Contains(m.status, "nothing found") {
		t.Errorf("status is %q, expected it to mention nothing being found", m.status)
	}
	if !strings.Contains(m.View(), "none found") {
		t.Error("the inspector does not say the list came back empty")
	}
	// And it must still be typeable.
	m, _ = send(t, m, press("enter"))
	if !m.inspector.editing {
		t.Error("an empty dropdown cannot be typed into")
	}
}

// The lookup must not block the UI: ensureChoices returns a command, and the
// model stays usable until the answer arrives.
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

	// The editor keeps working while the lookup is outstanding.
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

// TestDumpCombo prints the inspector with a resolved dropdown, so the panel can
// be eyeballed without a terminal session.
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

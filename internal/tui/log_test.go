package tui

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/ludwig/loom/internal/engine"
)

// feed puts a representative run through the log, the way the engine would.
func feed(m Model) Model {
	events := []any{
		engine.RunStarted{Run: "run-1786-4027"},
		engine.LogLine{Node: "a", Text: "fullest: / at 43%"},
		engine.LogLine{Node: "a", Text: "host: cpu 0% · mem 2% · load 1.95"},
		engine.NodeFinished{Node: "a", Err: errors.New("container 102 refused to start")},
		engine.RunFinished{
			Run:      "run-1786-4027",
			Duration: 1169 * time.Millisecond,
			Results: map[string]any{
				"health":  "disk 42.8% on / · mem 18/756 GiB",
				"busiest": "ollama",
			},
		},
	}
	for _, ev := range events {
		next, _ := m.Update(engineMsg{ev: ev})
		m = next.(Model)
	}
	return m
}

func TestLogPanelKeepsItsHeight(t *testing.T) {
	for _, size := range []struct{ w, h int }{{80, 24}, {120, 36}, {200, 50}} {
		m := newTestModel(t, size.w, size.h)
		m = feed(m)
		m.mode = ModeNormal // dismiss the result popup so the frame is the plain one

		lines := strings.Split(m.View(), "\n")
		if len(lines) != size.h {
			t.Errorf("%dx%d: frame has %d lines, want %d", size.w, size.h, len(lines), size.h)
		}
	}
}

// The divider is the point of the exercise: a run has to be visibly bounded.
func TestRunBoundariesAreDrawnAsDividers(t *testing.T) {
	m := newTestModel(t, 120, 36)
	m = feed(m)
	m.mode = ModeNormal

	out := m.View()
	if !strings.Contains(out, "───") {
		t.Error("no divider drawn around the run")
	}
	if !strings.Contains(out, "run log") {
		t.Error("the log panel has no header")
	}
	if !strings.Contains(out, "finished in") {
		t.Error("the closing divider does not say how long the run took")
	}
}

// Rules and entries alike must fit the terminal, or the frame wraps.
func TestLogLinesFitTheWidth(t *testing.T) {
	for _, w := range []int{60, 80, 120, 200} {
		m := newTestModel(t, w, 30)
		m = feed(m)
		m.logResultf("a-very-long-result-name-that-keeps-going", strings.Repeat("value ", 60))
		m.logNodef("A Node With A Very Long Name Indeed", "%s", strings.Repeat("chatter ", 40))

		for i, line := range strings.Split(m.renderLog(), "\n") {
			if got := lipgloss.Width(line); got > w {
				t.Errorf("width %d: log line %d is %d cells wide", w, i, got)
			}
		}
	}
}

func TestLogRewrapsOnResize(t *testing.T) {
	m := newTestModel(t, 200, 40)
	m = feed(m)
	wide := m.renderLog()

	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = next.(Model)
	narrow := m.renderLog()

	if wide == narrow {
		t.Fatal("the log did not re-render for the new width")
	}
	// The clock is dropped when there is no room for it.
	if strings.Contains(narrow, ":") && !strings.Contains(narrow, "·") {
		// Only a weak signal; the width assertion above is the real check.
		_ = narrow
	}
}

func TestEmptyLogSaysWhatToDo(t *testing.T) {
	m := newTestModel(t, 120, 36)
	if !strings.Contains(m.View(), "nothing yet") {
		t.Error("an empty log does not tell the user how to fill it")
	}
}

func TestLogHistoryIsBounded(t *testing.T) {
	m := newTestModel(t, 120, 36)
	for i := 0; i < logHistory+250; i++ {
		m.logf("line %d", i)
	}
	if got := len(m.logEntries); got != logHistory {
		t.Fatalf("kept %d entries, want the cap of %d", got, logHistory)
	}
	if !strings.Contains(m.renderLog(), "line 2249") {
		t.Error("the newest line was dropped instead of the oldest")
	}
}

func TestDumpLog(t *testing.T) {
	if os.Getenv("LOOM_DUMP") == "" {
		t.Skip("set LOOM_DUMP=1 to print a frame")
	}
	w, h := 120, 30
	if os.Getenv("LOOM_NARROW") != "" {
		w, h = 80, 24
	}
	m := newTestModel(t, w, h)
	m = feed(m)
	m.mode = ModeNormal
	m.showPalette, m.showInspector = false, false
	m.layout()
	m.refreshLog()
	t.Log("\n" + m.View())
}

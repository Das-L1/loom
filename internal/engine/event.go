// Package engine executes a node graph.
//
// Control flows forward along action wires, pushed by each node calling Next.
// Data flows backward along data wires, pulled on demand when a node calls In.
// That split is inherited from the reference editor and it is what lets a graph
// express "do this, then that" and "this value comes from there" in one picture
// without the two readings fighting each other.
package engine

import (
	"time"

	"github.com/ludwig/loom/internal/graph"
)

// RunID identifies one execution of a graph.
type RunID string

// NodeState is a node's position in the current run.
type NodeState uint8

const (
	StateIdle NodeState = iota
	StateRunning
	StateOK
	StateFail
	StateSkipped
)

// Level classifies a log line for colouring in the TUI.
type Level uint8

const (
	LevelInfo Level = iota
	LevelWarn
	LevelError
)

// Events are delivered to the UI over a channel. They are plain structs so the
// TUI can switch on them directly as Bubble Tea messages.

// RunStarted announces a new run.
type RunStarted struct {
	Run   RunID
	Start graph.NodeID
	At    time.Time
}

// NodeStarted announces that a node began executing.
type NodeStarted struct {
	Run  RunID
	Node graph.NodeID
}

// NodeFinished announces that a node finished, successfully or not.
type NodeFinished struct {
	Run  RunID
	Node graph.NodeID
	Err  error
}

// LogLine carries node output to the log panel.
type LogLine struct {
	Run   RunID
	Node  graph.NodeID
	Level Level
	Text  string
	At    time.Time
}

// RunFinished announces that a run ended, along with whatever the graph
// declared as its results.
type RunFinished struct {
	Run      RunID
	Err      error
	Duration time.Duration
	Results  map[string]any
}

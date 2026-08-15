package engine

import (
	"time"

	"github.com/Das-L1/loom/internal/graph"
)

type RunID string

type NodeState uint8

const (
	StateIdle NodeState = iota
	StateRunning
	StateOK
	StateFail
	StateSkipped
)

type Level uint8

const (
	LevelInfo Level = iota
	LevelWarn
	LevelError
)

type RunStarted struct {
	Run   RunID
	Start graph.NodeID
	At    time.Time
}

type NodeStarted struct {
	Run  RunID
	Node graph.NodeID
}

type NodeFinished struct {
	Run  RunID
	Node graph.NodeID
	Err  error
}

type LogLine struct {
	Run   RunID
	Node  graph.NodeID
	Level Level
	Text  string
	At    time.Time
}

type RunFinished struct {
	Run      RunID
	Err      error
	Duration time.Duration
	Results  map[string]any
}

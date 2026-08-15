package tui

import (
	"bytes"

	"github.com/Das-L1/loom/internal/graph"
)

const historyLimit = 50

type history struct {
	undo    [][]byte
	redo    [][]byte
	pending []byte
}

func (h *history) begin(ws *graph.Workspace) {
	if h.pending != nil || ws == nil {
		return
	}
	h.pending = ws.Snapshot()
}

func (h *history) finish(ws *graph.Workspace) {
	if h.pending == nil || ws == nil {
		return
	}
	before := h.pending
	h.pending = nil

	if bytes.Equal(before, ws.Snapshot()) {
		return
	}

	h.undo = append(h.undo, before)
	if len(h.undo) > historyLimit {
		h.undo = h.undo[len(h.undo)-historyLimit:]
	}

	h.redo = nil
}

func (h *history) abandon() { h.pending = nil }

func (h *history) canUndo() bool { return len(h.undo) > 0 }

func (h *history) canRedo() bool { return len(h.redo) > 0 }

func (h *history) undoInto(ws *graph.Workspace) bool {
	if len(h.undo) == 0 || ws == nil {
		return false
	}
	current := ws.Snapshot()
	last := h.undo[len(h.undo)-1]
	h.undo = h.undo[:len(h.undo)-1]

	if err := ws.Restore(last); err != nil {
		return false
	}
	h.redo = append(h.redo, current)
	return true
}

func (h *history) redoInto(ws *graph.Workspace) bool {
	if len(h.redo) == 0 || ws == nil {
		return false
	}
	current := ws.Snapshot()
	next := h.redo[len(h.redo)-1]
	h.redo = h.redo[:len(h.redo)-1]

	if err := ws.Restore(next); err != nil {
		return false
	}
	h.undo = append(h.undo, current)
	return true
}

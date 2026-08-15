package tui

import (
	"bytes"

	"github.com/Das-L1/loom/internal/graph"
)

// historyLimit bounds how far back undo reaches. Fifty edits is more than a
// session's worth of mistakes and, at a few kilobytes per snapshot, costs less
// than a single node's worth of terminal output.
const historyLimit = 50

// history is a snapshot-based undo stack.
//
// An edit is bracketed by begin and finish. begin records the workspace as it
// was; finish compares and keeps the record only if something actually changed,
// so keys that turn out to be no-ops do not fill the stack with entries that
// appear to do nothing when undone.
type history struct {
	undo    [][]byte
	redo    [][]byte
	pending []byte
}

// begin records the current state, if an edit is not already open. Nested
// begins collapse into one entry, which is what makes a drag a single undo
// rather than one per reported mouse motion.
func (h *history) begin(ws *graph.Workspace) {
	if h.pending != nil || ws == nil {
		return
	}
	h.pending = ws.Snapshot()
}

// finish closes an open edit, keeping it only if the workspace changed.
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
	// A fresh edit makes any redo branch unreachable.
	h.redo = nil
}

// abandon drops an open edit without recording it.
func (h *history) abandon() { h.pending = nil }

// canUndo reports whether there is anything to go back to.
func (h *history) canUndo() bool { return len(h.undo) > 0 }

// canRedo reports whether an undo can be taken back.
func (h *history) canRedo() bool { return len(h.redo) > 0 }

// undoInto steps the workspace back one edit.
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

// redoInto steps the workspace forward again.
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

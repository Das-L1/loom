package engine

import (
	"fmt"
	"sort"
	"strings"

	"github.com/ludwig/loom/internal/graph"
	"github.com/ludwig/loom/internal/registry"
)

// Severity separates what stops a run from what merely deserves saying.
type Severity int

const (
	// Warning is worth showing but does not prevent a run.
	Warning Severity = iota
	// Error means the run would fail, so it is reported instead of started.
	Error
)

func (s Severity) String() string {
	if s == Error {
		return "error"
	}
	return "warning"
}

// Problem is one thing wrong with a graph.
type Problem struct {
	Severity Severity
	Node     graph.NodeID
	Label    string // the node's display name, so the report reads without ids
	Message  string
}

func (p Problem) String() string {
	if p.Label == "" {
		return fmt.Sprintf("%s: %s", p.Severity, p.Message)
	}
	return fmt.Sprintf("%s: %s — %s", p.Severity, p.Label, p.Message)
}

// Validate reports what is wrong with a graph before it is run.
//
// The point is to answer the question a failed run raises anyway, but earlier
// and all at once. A graph with an unwired required input used to start, get
// several nodes in, and stop with one error; now every such gap is listed
// before anything has been touched.
func Validate(ws *graph.Workspace, caps map[registry.Capability]bool) []Problem {
	var problems []Problem

	add := func(sev Severity, n *graph.Node, format string, args ...any) {
		p := Problem{Severity: sev, Message: fmt.Sprintf(format, args...)}
		if n != nil {
			p.Node = n.ID
			p.Label = label(n)
		}
		problems = append(problems, p)
	}

	if len(ws.Nodes) == 0 {
		return nil // an empty canvas is not a problem, it is a starting point
	}

	triggers := 0
	for _, n := range ws.Nodes {
		def, ok := registry.Get(n.Type)
		if !ok {
			add(Error, n, "unknown node type %q — it may come from a newer version of loom", n.Type)
			continue
		}
		if def.IsTrigger() {
			triggers++
		}

		for _, c := range def.Requires {
			if !caps[c] {
				add(Error, n, "needs %s, which this host does not provide", c)
			}
		}

		for _, p := range n.Inputs(def) {
			if p.IsAction() || !p.Required {
				continue
			}
			if _, wired := ws.SourceOf(graph.Endpoint{Node: n.ID, Port: p.ID}); wired {
				continue
			}
			if v, ok := n.Consts[p.ID]; ok && v != nil && v != "" {
				continue
			}
			add(Error, n, "input %q is required but has neither a wire nor a value", p.Name)
		}

		// A secret written into the file rather than referenced travels with
		// the graph, and graphs get copied around.
		for _, o := range def.Options {
			if o.Kind != registry.OptSecret {
				continue
			}
			raw, _ := n.Options[o.ID].(string)
			if raw == "" || isSecretRef(raw) {
				continue
			}
			add(Warning, n, "%s is stored in the graph file; use env:NAME or file:/path instead", o.Name)
		}
	}

	// Wires pointing at ports that no longer exist, which a reshaped script
	// node or a hand-edited file can both produce.
	for _, w := range ws.Wires {
		checkEnd(ws, w.From, false, add)
		checkEnd(ws, w.To, true, add)
	}

	// A data wire out of a node that nothing ever runs.
	//
	// This is the quietest way to get a wrong answer: the graph runs, every
	// node reports success, and the value is simply empty because its source
	// was never executed. Nothing else catches it -- the engine is behaving
	// correctly, and the node it feeds has no way to tell the difference
	// between "empty" and "not run".
	warned := map[graph.NodeID]bool{}
	for _, w := range ws.Wires {
		src := ws.Node(w.From.Node)
		if src == nil || warned[src.ID] {
			continue
		}
		def, ok := registry.Get(src.Type)
		if !ok {
			continue
		}
		// Only data wires: an action wire out of an unreached node is just an
		// unreached branch, which is ordinary.
		if p, ok := src.Output(def, w.From.Port); !ok || p.IsAction() {
			continue
		}
		if !needsRunning(src, def) || isRun(ws, src) {
			continue
		}
		warned[src.ID] = true
		add(Warning, src, "supplies data to another node but nothing runs it, so its outputs will be empty — wire something into its Action input")
	}

	if triggers == 0 {
		add(Warning, nil, "no trigger node, so there is no obvious place to start; select a node and press r")
	}

	// Errors first, then by node, so the list reads as a work queue.
	sort.SliceStable(problems, func(i, j int) bool {
		if problems[i].Severity != problems[j].Severity {
			return problems[i].Severity > problems[j].Severity
		}
		return problems[i].Label < problems[j].Label
	})
	return problems
}

// needsRunning reports whether a node has to be reached by control flow before
// its outputs mean anything. A node with no action input is evaluated on demand
// and always has an answer.
func needsRunning(n *graph.Node, def *registry.NodeDef) bool {
	for _, p := range n.Inputs(def) {
		if p.IsAction() {
			return true
		}
	}
	return false
}

// isRun reports whether anything is wired into the node's action inputs.
func isRun(ws *graph.Workspace, n *graph.Node) bool {
	def, ok := registry.Get(n.Type)
	if !ok {
		return true
	}
	for _, p := range n.Inputs(def) {
		if !p.IsAction() {
			continue
		}
		if _, wired := ws.SourceOf(graph.Endpoint{Node: n.ID, Port: p.ID}); wired {
			return true
		}
	}
	return false
}

func checkEnd(ws *graph.Workspace, ep graph.Endpoint, input bool, add func(Severity, *graph.Node, string, ...any)) {
	n := ws.Node(ep.Node)
	if n == nil {
		return // the missing-node case is reported once, by the node loop
	}
	def, ok := registry.Get(n.Type)
	if !ok {
		return
	}
	if input {
		if _, ok := n.Input(def, ep.Port); !ok {
			add(Error, n, "a wire arrives at input %q, which this node no longer has", ep.Port)
		}
		return
	}
	if _, ok := n.Output(def, ep.Port); !ok {
		add(Error, n, "a wire leaves output %q, which this node no longer has", ep.Port)
	}
}

// HasErrors reports whether any problem would stop a run.
func HasErrors(ps []Problem) bool {
	for _, p := range ps {
		if p.Severity == Error {
			return true
		}
	}
	return false
}

func label(n *graph.Node) string {
	if n.Title != "" {
		return n.Title
	}
	if def, ok := registry.Get(n.Type); ok {
		return def.Name
	}
	return n.Type
}

// isSecretRef reports whether a secret option points somewhere rather than
// holding the secret itself.
func isSecretRef(s string) bool {
	return strings.HasPrefix(s, "env:") || strings.HasPrefix(s, "file:")
}

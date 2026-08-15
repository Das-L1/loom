package engine

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/registry"
)

type Severity int

const (
	Warning Severity = iota

	Error
)

func (s Severity) String() string {
	if s == Error {
		return "error"
	}
	return "warning"
}

type Problem struct {
	Severity Severity
	Node     graph.NodeID
	Label    string
	Message  string
}

func (p Problem) String() string {
	if p.Label == "" {
		return fmt.Sprintf("%s: %s", p.Severity, p.Message)
	}
	return fmt.Sprintf("%s: %s — %s", p.Severity, p.Label, p.Message)
}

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
		return nil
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

	for _, w := range ws.Wires {
		checkEnd(ws, w.From, false, add)
		checkEnd(ws, w.To, true, add)
	}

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

	sort.SliceStable(problems, func(i, j int) bool {
		if problems[i].Severity != problems[j].Severity {
			return problems[i].Severity > problems[j].Severity
		}
		return problems[i].Label < problems[j].Label
	})
	return problems
}

func needsRunning(n *graph.Node, def *registry.NodeDef) bool {
	for _, p := range n.Inputs(def) {
		if p.IsAction() {
			return true
		}
	}
	return false
}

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
		return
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

func isSecretRef(s string) bool {
	return strings.HasPrefix(s, "env:") || strings.HasPrefix(s, "file:")
}

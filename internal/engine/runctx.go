package engine

import (
	"context"
	"fmt"
	"time"

	"github.com/ludwig/loom/internal/graph"
	"github.com/ludwig/loom/internal/registry"
)

// nodeCtx is the registry.RunCtx implementation handed to one node body.
type nodeCtx struct {
	run  *run
	node *graph.Node
	def  *registry.NodeDef
}

var _ registry.RunCtx = (*nodeCtx)(nil)

func (c *nodeCtx) Ctx() context.Context { return c.run.ctx }

func (c *nodeCtx) NodeID() string { return string(c.node.ID) }

// In pulls an input.
//
// Resolution order is wire, then inspector literal, then the port's absence.
// The literal fallback is what keeps simple graphs simple: typing 60 into a
// delay's field should not require wiring a constant node into it.
func (c *nodeCtx) In(portID string) (registry.Value, error) {
	port, known := c.node.Input(c.def, portID)
	if !known {
		return registry.V(nil), fmt.Errorf("%s has no input %q", c.def.Name, portID)
	}

	target := graph.Endpoint{Node: c.node.ID, Port: portID}
	if src, ok := c.run.ws.SourceOf(target); ok {
		return c.run.valueOf(src)
	}

	if lit, ok := c.node.Consts[portID]; ok && lit != nil && lit != "" {
		return registry.V(lit), nil
	}

	if port.Required {
		return registry.V(nil), fmt.Errorf("%s: input %q is required but nothing supplies it", c.def.Name, port.Name)
	}
	return registry.V(nil), nil
}

// Opt reads an inspector option, falling back to the definition's default.
//
// Secrets are resolved here rather than stored: an option marked secret holds a
// reference like env:HASS_TOKEN, and this is the one place that turns it into
// the actual value. Doing it centrally means no node has to remember, and a
// graph file stays something you can hand to someone else.
func (c *nodeCtx) Opt(optionID string) registry.Value {
	def, hasDef := c.def.OptionDef(optionID)

	var raw any
	if v, ok := c.node.Options[optionID]; ok && v != nil {
		raw = v
	} else if hasDef {
		raw = def.Default
	}

	if hasDef && def.Kind == registry.OptSecret {
		if s, ok := raw.(string); ok {
			return registry.V(ResolveSecret(s))
		}
	}
	return registry.V(raw)
}

// Set publishes a data output.
//
// Publishing also discards anything downstream that was computed from the old
// value. Without that, a node inside a For Each loop keeps the result it
// memoised on the first iteration and every later pass silently reports the
// first item again -- the loop appears to run, and produces the wrong answer.
func (c *nodeCtx) Set(portID string, v any) {
	ep := graph.Endpoint{Node: c.node.ID, Port: portID}
	c.run.outputs[ep] = registry.V(v)
	c.run.invalidateDownstream(ep, map[graph.NodeID]bool{})
}

// Next hands control to whatever is wired to an action output.
//
// Several wires may leave one output; they run in the order they were created.
// An error from any branch aborts the rest, so a failure surfaces immediately
// rather than after the graph has carried on regardless.
func (c *nodeCtx) Next(portID string) error {
	if _, ok := c.node.Output(c.def, portID); !ok {
		return fmt.Errorf("%s has no output %q", c.def.Name, portID)
	}
	for _, target := range c.run.ws.TargetsOf(graph.Endpoint{Node: c.node.ID, Port: portID}) {
		if err := c.run.exec(target.Node); err != nil {
			return err
		}
	}
	return nil
}

// Var reads a run-scoped variable, or an empty value if it was never set.
func (c *nodeCtx) Var(name string) registry.Value {
	c.run.varsMu.Lock()
	defer c.run.varsMu.Unlock()
	return c.run.vars[name]
}

// SetVar writes a run-scoped variable. Variables live for exactly one run, so a
// graph never starts with residue from the previous execution.
func (c *nodeCtx) SetVar(name string, v any) {
	c.run.varsMu.Lock()
	defer c.run.varsMu.Unlock()
	c.run.vars[name] = registry.V(v)
}

// Output records a named result of the run.
func (c *nodeCtx) Output(name string, v any) {
	c.run.resultsMu.Lock()
	defer c.run.resultsMu.Unlock()
	c.run.results[name] = v
}

func (c *nodeCtx) Log(format string, args ...any) {
	c.run.runner.emit(c.run.ctx, LogLine{
		Run:   c.run.id,
		Node:  c.node.ID,
		Level: LevelInfo,
		Text:  fmt.Sprintf(format, args...),
		At:    time.Now(),
	})
}

func (c *nodeCtx) Audit(action string, detail map[string]any) {
	c.run.runner.audit.Write(AuditRecord{
		Run:    c.run.id,
		Node:   string(c.node.ID),
		Type:   c.def.Type,
		Action: action,
		Detail: detail,
	})
}

func (c *nodeCtx) Has(cap registry.Capability) bool {
	return c.run.runner.caps[cap]
}

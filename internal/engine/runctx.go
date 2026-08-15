package engine

import (
	"context"
	"fmt"
	"time"

	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/registry"
)

type nodeCtx struct {
	run  *run
	node *graph.Node
	def  *registry.NodeDef
}

var _ registry.RunCtx = (*nodeCtx)(nil)

func (c *nodeCtx) Ctx() context.Context { return c.run.ctx }

func (c *nodeCtx) NodeID() string { return string(c.node.ID) }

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

func (c *nodeCtx) Set(portID string, v any) {
	ep := graph.Endpoint{Node: c.node.ID, Port: portID}
	c.run.outputs[ep] = registry.V(v)
	c.run.invalidateDownstream(ep, map[graph.NodeID]bool{})
}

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

func (c *nodeCtx) Var(name string) registry.Value {
	c.run.varsMu.Lock()
	defer c.run.varsMu.Unlock()
	return c.run.vars[name]
}

func (c *nodeCtx) SetVar(name string, v any) {
	c.run.varsMu.Lock()
	defer c.run.varsMu.Unlock()
	c.run.vars[name] = registry.V(v)
}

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

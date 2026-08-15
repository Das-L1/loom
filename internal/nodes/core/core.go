// Package core registers the node types that need no infrastructure: triggers,
// control flow, literals and small value operations.
//
// These are always available, so a graph is useful on any host even before a
// single hypervisor or broker is detected.
package core

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/ludwig/loom/internal/registry"
)

// action is the conventional control-flow port. Naming it consistently across
// packs is what lets a user wire any node into any other without checking.
func action(id, name, desc string) registry.Port {
	return registry.Port{ID: id, Name: name, Desc: desc, Types: []registry.PortType{registry.TypeAction}}
}

func in(id, name string, t registry.PortType, required bool) registry.Port {
	return registry.Port{ID: id, Name: name, Types: []registry.PortType{t}, Required: required}
}

func out(id, name string, t registry.PortType) registry.Port {
	return registry.Port{ID: id, Name: name, Types: []registry.PortType{t}}
}

func init() {
	registry.Register(&registry.NodeDef{
		Type:     "core.trigger.manual",
		Name:     "Manual Trigger",
		Category: "Triggers",
		Desc:     "Starts the graph when you press run.",
		Outputs:  []registry.Port{action("action", "Action", "Runs the following nodes.")},
		Run: func(rc registry.RunCtx) error {
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.log",
		Name:     "Log",
		Category: "Core",
		Desc:     "Writes a line to the run log.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "text", Name: "Text", Types: []registry.PortType{registry.TypeAny}},
		},
		Outputs: []registry.Port{action("action", "Action", "Continues.")},
		Run: func(rc registry.RunCtx) error {
			v, err := rc.In("text")
			if err != nil {
				return err
			}
			rc.Log("%s", v.String())
			return rc.Next("action")
		},
	})

	// The bridge between a graph and whatever calls it: values recorded here
	// are shown when the run finishes and printed by `loom run --json`, so a
	// graph can be a step in someone else's automation rather than only an
	// interactive toy.
	registry.Register(&registry.NodeDef{
		Type:     "core.output",
		Name:     "Output",
		Category: "Core",
		Desc:     "Records a named result of the run.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "value", Name: "Value", Types: []registry.PortType{registry.TypeAny}},
		},
		Options: []registry.Option{{ID: "name", Name: "Name", Kind: registry.OptText, Default: "result"}},
		Outputs: []registry.Port{action("action", "Action", "Continues.")},
		Run: func(rc registry.RunCtx) error {
			v, err := rc.In("value")
			if err != nil {
				return err
			}
			name := rc.Opt("name").String()
			if name == "" {
				name = "result"
			}
			rc.Output(name, v.Raw())
			rc.Log("%s = %s", name, v.String())
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.branch",
		Name:     "If",
		Category: "Core",
		Desc:     "Takes one of two paths depending on a condition.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			in("cond", "Condition", registry.TypeBool, true),
		},
		Outputs: []registry.Port{
			action("true", "If True", "Runs when the condition holds."),
			action("false", "If False", "Runs otherwise."),
		},
		Run: func(rc registry.RunCtx) error {
			v, err := rc.In("cond")
			if err != nil {
				return err
			}
			if v.Bool() {
				return rc.Next("true")
			}
			return rc.Next("false")
		},
	})

	// A direct port of the reference editor's Check Comparison block, kept
	// because it is the single most reusable piece of logic in that library.
	registry.Register(&registry.NodeDef{
		Type:     "core.compare",
		Name:     "Compare",
		Category: "Core",
		Desc:     "Compares two values and branches on the result.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "a", Name: "Value 1", Types: []registry.PortType{registry.TypeAny}, Required: true},
			{ID: "b", Name: "Value 2", Types: []registry.PortType{registry.TypeAny}, Required: true},
		},
		Options: []registry.Option{{
			ID:      "op",
			Name:    "Comparison",
			Kind:    registry.OptSelect,
			Default: "eq",
			Choices: []registry.Choice{
				{Value: "eq", Label: "Equal To"},
				{Value: "ne", Label: "Not Equal"},
				{Value: "gt", Label: "Greater Than"},
				{Value: "lt", Label: "Less Than"},
				{Value: "gte", Label: "Greater Than or Equal"},
				{Value: "lte", Label: "Less Than or Equal"},
				{Value: "contains", Label: "Includes"},
				{Value: "prefix", Label: "Starts With"},
				{Value: "suffix", Label: "Ends With"},
			},
		}},
		Outputs: []registry.Port{
			action("true", "If True", "Runs when the comparison holds."),
			action("false", "If False", "Runs otherwise."),
			out("result", "Result", registry.TypeBool),
		},
		Run: func(rc registry.RunCtx) error {
			a, err := rc.In("a")
			if err != nil {
				return err
			}
			b, err := rc.In("b")
			if err != nil {
				return err
			}

			var res bool
			switch rc.Opt("op").String() {
			case "eq":
				res = a.String() == b.String()
			case "ne":
				res = a.String() != b.String()
			case "gt":
				res = a.Float() > b.Float()
			case "lt":
				res = a.Float() < b.Float()
			case "gte":
				res = a.Float() >= b.Float()
			case "lte":
				res = a.Float() <= b.Float()
			case "contains":
				res = strings.Contains(a.String(), b.String())
			case "prefix":
				res = strings.HasPrefix(a.String(), b.String())
			case "suffix":
				res = strings.HasSuffix(a.String(), b.String())
			default:
				return fmt.Errorf("unknown comparison %q", rc.Opt("op").String())
			}

			rc.Set("result", res)
			if res {
				return rc.Next("true")
			}
			return rc.Next("false")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.delay",
		Name:     "Wait",
		Category: "Core",
		Desc:     "Pauses before continuing.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			in("seconds", "Seconds", registry.TypeNumber, false),
		},
		Options: []registry.Option{{ID: "seconds", Name: "Seconds", Kind: registry.OptInt, Default: 1}},
		Outputs: []registry.Port{action("action", "Action", "Continues.")},
		Run: func(rc registry.RunCtx) error {
			secs := rc.Opt("seconds").Float()
			if v, err := rc.In("seconds"); err == nil && !v.IsNil() {
				secs = v.Float()
			}
			if secs > 0 {
				// Waiting must stay interruptible, or cancelling a run would
				// hang until the longest delay in the graph elapsed.
				select {
				case <-time.After(time.Duration(secs * float64(time.Second))):
				case <-rc.Ctx().Done():
					return rc.Ctx().Err()
				}
			}
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.foreach",
		Name:     "For Each",
		Category: "Core",
		Desc:     "Runs the loop branch once per item, then continues.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			in("list", "List", registry.TypeList, true),
		},
		Outputs: []registry.Port{
			action("loop", "Each Item", "Runs once per item."),
			action("done", "Done", "Runs after the last item."),
			out("item", "Item", registry.TypeAny),
			out("index", "Index", registry.TypeNumber),
		},
		Run: func(rc registry.RunCtx) error {
			list, err := rc.In("list")
			if err != nil {
				return err
			}
			for i, item := range list.List() {
				if err := rc.Ctx().Err(); err != nil {
					return err
				}
				rc.Set("item", item.Raw())
				rc.Set("index", i)
				if err := rc.Next("loop"); err != nil {
					return err
				}
			}
			return rc.Next("done")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.var.set",
		Name:     "Set Variable",
		Category: "Core",
		Desc:     "Stores a value under a name for the rest of the run.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "value", Name: "Value", Types: []registry.PortType{registry.TypeAny}},
		},
		Options: []registry.Option{{ID: "name", Name: "Name", Kind: registry.OptText, Default: "value"}},
		Outputs: []registry.Port{action("action", "Action", "Continues.")},
		Run: func(rc registry.RunCtx) error {
			v, err := rc.In("value")
			if err != nil {
				return err
			}
			rc.SetVar(rc.Opt("name").String(), v.Raw())
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.var.get",
		Name:     "Get Variable",
		Category: "Core",
		Desc:     "Reads a value stored earlier in the run.",
		Options:  []registry.Option{{ID: "name", Name: "Name", Kind: registry.OptText, Default: "value"}},
		Outputs:  []registry.Port{{ID: "value", Name: "Value", Types: []registry.PortType{registry.TypeAny}}},
		Run: func(rc registry.RunCtx) error {
			rc.Set("value", rc.Var(rc.Opt("name").String()).Raw())
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.text",
		Name:     "Text",
		Category: "Values",
		Desc:     "A fixed piece of text.",
		Options:  []registry.Option{{ID: "value", Name: "Value", Kind: registry.OptText, Default: ""}},
		Outputs:  []registry.Port{out("value", "Value", registry.TypeText)},
		Run: func(rc registry.RunCtx) error {
			rc.Set("value", rc.Opt("value").String())
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.number",
		Name:     "Number",
		Category: "Values",
		Desc:     "A fixed number.",
		Options:  []registry.Option{{ID: "value", Name: "Value", Kind: registry.OptInt, Default: 0}},
		Outputs:  []registry.Port{out("value", "Value", registry.TypeNumber)},
		Run: func(rc registry.RunCtx) error {
			rc.Set("value", rc.Opt("value").Float())
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.bool",
		Name:     "Boolean",
		Category: "Values",
		Desc:     "A fixed true or false.",
		Options:  []registry.Option{{ID: "value", Name: "Value", Kind: registry.OptBool, Default: false}},
		Outputs:  []registry.Port{out("value", "Value", registry.TypeBool)},
		Run: func(rc registry.RunCtx) error {
			rc.Set("value", rc.Opt("value").Bool())
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.join",
		Name:     "Join Text",
		Category: "Values",
		Desc:     "Concatenates two values with an optional separator.",
		Inputs: []registry.Port{
			{ID: "a", Name: "First", Types: []registry.PortType{registry.TypeAny}},
			{ID: "b", Name: "Second", Types: []registry.PortType{registry.TypeAny}},
		},
		Options: []registry.Option{{ID: "sep", Name: "Separator", Kind: registry.OptText, Default: ""}},
		Outputs: []registry.Port{out("value", "Value", registry.TypeText)},
		Run: func(rc registry.RunCtx) error {
			a, err := rc.In("a")
			if err != nil {
				return err
			}
			b, err := rc.In("b")
			if err != nil {
				return err
			}
			rc.Set("value", a.String()+rc.Opt("sep").String()+b.String())
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.math",
		Name:     "Arithmetic",
		Category: "Values",
		Desc:     "Applies an arithmetic operation to two numbers.",
		Inputs: []registry.Port{
			in("a", "A", registry.TypeNumber, true),
			in("b", "B", registry.TypeNumber, true),
		},
		Options: []registry.Option{{
			ID: "op", Name: "Operation", Kind: registry.OptSelect, Default: "add",
			Choices: []registry.Choice{
				{Value: "add", Label: "Add"},
				{Value: "sub", Label: "Subtract"},
				{Value: "mul", Label: "Multiply"},
				{Value: "div", Label: "Divide"},
				{Value: "mod", Label: "Remainder"},
			},
		}},
		Outputs: []registry.Port{out("value", "Value", registry.TypeNumber)},
		Run: func(rc registry.RunCtx) error {
			a, err := rc.In("a")
			if err != nil {
				return err
			}
			b, err := rc.In("b")
			if err != nil {
				return err
			}
			x, y := a.Float(), b.Float()
			switch rc.Opt("op").String() {
			case "add":
				rc.Set("value", x+y)
			case "sub":
				rc.Set("value", x-y)
			case "mul":
				rc.Set("value", x*y)
			case "div":
				if y == 0 {
					return fmt.Errorf("division by zero")
				}
				rc.Set("value", x/y)
			case "mod":
				if int64(y) == 0 {
					return fmt.Errorf("remainder by zero")
				}
				rc.Set("value", float64(int64(x)%int64(y)))
			default:
				return fmt.Errorf("unknown operation %q", rc.Opt("op").String())
			}
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.field",
		Name:     "Field",
		Category: "Values",
		Desc:     "Reads a named field out of an object.",
		Inputs: []registry.Port{
			in("object", "Object", registry.TypeObject, true),
		},
		Options: []registry.Option{{ID: "field", Name: "Field", Kind: registry.OptText, Default: ""}},
		Outputs: []registry.Port{{ID: "value", Name: "Value", Types: []registry.PortType{registry.TypeAny}}},
		Run: func(rc registry.RunCtx) error {
			obj, err := rc.In("object")
			if err != nil {
				return err
			}
			m := obj.Map()
			if m == nil {
				return fmt.Errorf("input is not an object")
			}
			rc.Set("value", m[rc.Opt("field").String()].Raw())
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.filter",
		Name:     "Filter List",
		Category: "Values",
		Desc:     "Keeps items whose named field matches a value.",
		Inputs: []registry.Port{
			in("list", "List", registry.TypeList, true),
		},
		Options: []registry.Option{
			{ID: "field", Name: "Field", Kind: registry.OptText, Default: "status"},
			{ID: "equals", Name: "Equals", Kind: registry.OptText, Default: ""},
		},
		Outputs: []registry.Port{
			out("list", "List", registry.TypeList),
			out("count", "Count", registry.TypeNumber),
		},
		Run: func(rc registry.RunCtx) error {
			src, err := rc.In("list")
			if err != nil {
				return err
			}
			field, want := rc.Opt("field").String(), rc.Opt("equals").String()

			var kept []any
			for _, item := range src.List() {
				m := item.Map()
				if m == nil {
					// A list of scalars is matched against the item itself,
					// which is what a user filtering a list of names expects.
					if item.String() == want {
						kept = append(kept, item.Raw())
					}
					continue
				}
				if m[field].String() == want {
					kept = append(kept, item.Raw())
				}
			}
			rc.Set("list", kept)
			rc.Set("count", len(kept))
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.template",
		Name:     "Template",
		Category: "Values",
		Desc:     "Fills {placeholders} in a text with wired values. Each placeholder becomes an input.",
		Options: []registry.Option{{ID: "template", Name: "Template", Kind: registry.OptText,
			Default: "{a} and {b}"}},
		Outputs: []registry.Port{out("value", "Value", registry.TypeText)},
		Reshape: func(opt func(string) registry.Value) ([]registry.Port, []registry.Port) {
			var ins []registry.Port
			for _, name := range templateFields(opt("template").String()) {
				ins = append(ins, registry.Port{
					ID: name, Name: name,
					Desc:  "Replaces {" + name + "} in the template.",
					Types: []registry.PortType{registry.TypeAny},
				})
			}
			return ins, nil
		},
		Run: func(rc registry.RunCtx) error {
			tmpl := rc.Opt("template").String()
			names := templateFields(tmpl)

			vals := make(map[string]registry.Value, len(names))
			for _, n := range names {
				v, err := rc.In(n)
				if err != nil {
					return err
				}
				vals[n] = v
			}
			rc.Set("value", fillTemplate(tmpl, vals))
			return nil
		},
	})
}

// reTemplateField matches a {placeholder} in template text.
var reTemplateField = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// templateFields lists the placeholder names a template references, deduped
// and in first-appearance order so the ports read top to bottom like the text.
func templateFields(tmpl string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range reTemplateField.FindAllStringSubmatch(tmpl, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

// fillTemplate substitutes wired values into the text. Lists and objects are
// rendered as JSON, because the alternative is Go's default formatting -- a
// guest list would arrive in the prompt as "[map[name:ollama ...]]".
func fillTemplate(tmpl string, vals map[string]registry.Value) string {
	return reTemplateField.ReplaceAllStringFunc(tmpl, func(m string) string {
		name := m[1 : len(m)-1]
		v, ok := vals[name]
		if !ok {
			return m
		}
		switch v.Raw().(type) {
		case []any, map[string]any:
			b, err := json.Marshal(v.Raw())
			if err != nil {
				return v.String()
			}
			return string(b)
		default:
			return v.String()
		}
	})
}

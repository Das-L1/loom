// Package script registers nodes that run user-written code.
//
// The ports of these nodes are not declared anywhere: they are read out of the
// code itself, so wiring a script into a graph needs no separate description of
// its interface, and editing the code reshapes the node immediately.
package script

import (
	"strings"
	"time"

	sc "github.com/Das-L1/loom/internal/drivers/script"
	"github.com/Das-L1/loom/internal/registry"
)

func action(id, name, desc string) registry.Port {
	return registry.Port{ID: id, Name: name, Desc: desc, Types: []registry.PortType{registry.TypeAction}}
}

const pythonExample = `# Values you read from inp become inputs.
# Values you write to out become outputs.
# Both appear as ports as soon as you save.

name = inp["name"]
out["greeting"] = f"hello {name}"
out["length"] = len(name)
`

const jsExample = `// Values you read from inp become inputs.
// Values you write to out become outputs.
// Both appear as ports as soon as you save.

const name = inp["name"];
out["greeting"] = ` + "`hello ${name}`" + `;
out["length"] = name.length;
`

// reshape derives ports from the code.
//
// Detected names are added to the fixed action ports, so a script node always
// has somewhere for control flow to arrive and leave even when its code reads
// and writes nothing yet.
func reshape(opt func(string) registry.Value) (inputs, outputs []registry.Port) {
	in, out := sc.Detect(opt("code").String())

	for _, name := range in {
		inputs = append(inputs, registry.Port{
			ID:    name,
			Name:  name,
			Desc:  "Read by the script as inp[\"" + name + "\"].",
			Types: []registry.PortType{registry.TypeAny},
		})
	}
	for _, name := range out {
		outputs = append(outputs, registry.Port{
			ID:    name,
			Name:  name,
			Desc:  "Written by the script as out[\"" + name + "\"].",
			Types: []registry.PortType{registry.TypeAny},
		})
	}
	return inputs, outputs
}

// define builds the node for one language; the two differ only in which
// interpreter runs the code and what the starting example says.
func define(typ, name string, lang sc.Lang, cap registry.Capability, example string) *registry.NodeDef {
	return &registry.NodeDef{
		Type:     typ,
		Name:     name,
		Category: "Script",
		Desc:     "Runs " + name + ". Ports follow the code: inp[\"x\"] becomes an input, out[\"y\"] an output.",
		Requires: []registry.Capability{cap},
		Inputs:   []registry.Port{action("action", "Action", "Executes this node.")},
		Options: []registry.Option{
			{ID: "code", Name: "Code", Kind: registry.OptCode, Default: example},
			{ID: "timeout", Name: "Timeout (s)", Kind: registry.OptInt, Default: 60},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "stdout", Name: "Printed", Types: []registry.PortType{registry.TypeText}},
		},
		Reshape: reshape,
		Run: func(rc registry.RunCtx) error {
			code := rc.Opt("code").String()

			// Only the ports this script actually reads are collected, so a
			// graph is not charged for evaluating upstream nodes whose values
			// the code ignores.
			names, _ := sc.Detect(code)
			inputs := make(map[string]any, len(names))
			for _, n := range names {
				v, err := rc.In(n)
				if err != nil {
					return err
				}
				inputs[n] = v.Raw()
			}

			timeout := time.Duration(rc.Opt("timeout").Int()) * time.Second
			res, err := sc.Run(rc.Ctx(), lang, code, inputs, timeout)

			// Anything the script printed is worth showing even when it then
			// failed; that output is usually where the explanation is.
			if s := strings.TrimSpace(res.Stdout); s != "" {
				for _, line := range strings.Split(s, "\n") {
					rc.Log("%s", line)
				}
				rc.Set("stdout", res.Stdout)
			}
			if err != nil {
				return err
			}

			for k, v := range res.Outputs {
				rc.Set(k, v)
			}
			return rc.Next("action")
		},
	}
}

func init() {
	registry.Register(define("script.python", "Python", sc.Python, registry.CapPython, pythonExample))
	registry.Register(define("script.javascript", "JavaScript", sc.JS, registry.CapNode, jsExample))
}

package gui

import (
	"strconv"
	"strings"

	"github.com/Das-L1/loom/internal/gui"
	"github.com/Das-L1/loom/internal/registry"
)

const Category = "GUI"

func action(id, name, desc string) registry.Port {
	return registry.Port{ID: id, Name: name, Desc: desc, Types: []registry.PortType{registry.TypeAction}}
}

func out(id, name string, t registry.PortType) registry.Port {
	return registry.Port{ID: id, Name: name, Types: []registry.PortType{t}}
}

func labelOption(def string) registry.Option {
	return registry.Option{ID: "label", Name: "Label", Kind: registry.OptText, Default: def}
}

func busyOption() registry.Option {
	return registry.Option{ID: "busy", Name: "While Waiting", Kind: registry.OptText,
		Default: "working", Desc: "Shown, with a spinner, until the value arrives."}
}

func init() {
	registry.Register(&registry.NodeDef{
		Type:     "gui.input.number",
		Name:     "Number Input",
		Category: Category,
		Desc:     "A number the user types. Place it on the GUI tab to give it a box.",
		Options: []registry.Option{
			labelOption("Number"),
			{ID: "default", Name: "Starting Value", Kind: registry.OptInt, Default: 0},
			{ID: "min", Name: "Minimum", Kind: registry.OptInt, Default: 0},
			{ID: "max", Name: "Maximum", Kind: registry.OptInt, Default: 100},
			{ID: "unit", Name: "Unit", Kind: registry.OptText, Default: ""},
		},
		Outputs: []registry.Port{out("value", "Value", registry.TypeNumber)},
		Run: func(rc registry.RunCtx) error {
			v := gui.Current().Get(rc.NodeID())
			if v == nil {
				v = rc.Opt("default").Float()
			}
			rc.Set("value", registry.V(v).Float())
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "gui.input.slider",
		Name:     "Slider",
		Category: Category,
		Desc:     "A number the user drags, between a minimum and a maximum.",
		Options: []registry.Option{
			labelOption("Slider"),
			{ID: "default", Name: "Starting Value", Kind: registry.OptInt, Default: 50},
			{ID: "min", Name: "Minimum", Kind: registry.OptInt, Default: 0},
			{ID: "max", Name: "Maximum", Kind: registry.OptInt, Default: 100},
			{ID: "step", Name: "Step", Kind: registry.OptInt, Default: 1},
			{ID: "unit", Name: "Unit", Kind: registry.OptText, Default: ""},
		},
		Outputs: []registry.Port{
			out("value", "Value", registry.TypeNumber),
			out("percent", "Percent", registry.TypeNumber),
		},
		Run: func(rc registry.RunCtx) error {
			v := gui.Current().Get(rc.NodeID())
			if v == nil {
				v = rc.Opt("default").Float()
			}
			val := registry.V(v).Float()
			rc.Set("value", val)

			lo, hi := rc.Opt("min").Float(), rc.Opt("max").Float()
			if hi > lo {
				rc.Set("percent", (val-lo)/(hi-lo)*100)
			}
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "gui.input.text",
		Name:     "Text Input",
		Category: Category,
		Desc:     "A line of text the user types.",
		Options: []registry.Option{
			labelOption("Text"),
			{ID: "default", Name: "Starting Value", Kind: registry.OptText, Default: ""},
			{ID: "placeholder", Name: "Placeholder", Kind: registry.OptText, Default: ""},
		},
		Outputs: []registry.Port{
			out("value", "Value", registry.TypeText),
			out("empty", "Is Empty", registry.TypeBool),
		},
		Run: func(rc registry.RunCtx) error {
			v := gui.Current().Get(rc.NodeID())
			if v == nil {
				v = rc.Opt("default").String()
			}
			s := registry.V(v).String()
			rc.Set("value", s)
			rc.Set("empty", strings.TrimSpace(s) == "")
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "gui.input.toggle",
		Name:     "Toggle",
		Category: Category,
		Desc:     "An on/off switch.",
		Options: []registry.Option{
			labelOption("Enabled"),
			{ID: "default", Name: "Starts On", Kind: registry.OptBool, Default: false},
		},
		Outputs: []registry.Port{out("value", "On", registry.TypeBool)},
		Run: func(rc registry.RunCtx) error {
			v := gui.Current().Get(rc.NodeID())
			if v == nil {
				v = rc.Opt("default").Bool()
			}
			rc.Set("value", registry.V(v).Bool())
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "gui.input.choice",
		Name:     "Choice",
		Category: Category,
		Desc:     "One option picked from a list.",
		Options: []registry.Option{
			labelOption("Choice"),
			{ID: "choices", Name: "Choices", Kind: registry.OptText, Default: "one, two, three",
				Desc: "Comma separated."},
			{ID: "default", Name: "Starting Choice", Kind: registry.OptText, Default: ""},
		},
		Outputs: []registry.Port{
			out("value", "Value", registry.TypeText),
			out("index", "Index", registry.TypeNumber),
		},
		Run: func(rc registry.RunCtx) error {
			choices := Choices(rc.Opt("choices").String())

			v := gui.Current().Get(rc.NodeID())
			s := registry.V(v).String()
			if v == nil || s == "" {
				s = rc.Opt("default").String()
			}
			if s == "" && len(choices) > 0 {
				s = choices[0]
			}

			rc.Set("value", s)
			for i, c := range choices {
				if c == s {
					rc.Set("index", i)
					break
				}
			}
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "gui.button",
		Name:     "Button",
		Category: Category,
		Desc:     "Runs the graph when pressed. This is how a GUI starts anything.",
		Options: []registry.Option{
			labelOption("Run"),
			{ID: "style", Name: "Style", Kind: registry.OptSelect, Default: "accent",
				Choices: []registry.Choice{
					{Value: "accent", Label: "Blue"},
					{Value: "good", Label: "Green"},
					{Value: "warn", Label: "Amber"},
					{Value: "bad", Label: "Red"},
				}},
			{ID: "confirm", Name: "Ask First", Kind: registry.OptBool, Default: false,
				Desc: "Require a confirmation before running. Worth it for anything destructive."},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Runs the graph."),
			out("pressedAt", "Pressed At", registry.TypeText),
		},
		Run: func(rc registry.RunCtx) error {
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "gui.display.text",
		Name:     "Text Display",
		Category: Category,
		Desc:     "Shows a value on the GUI.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "value", Name: "Value", Types: []registry.PortType{registry.TypeAny}},
		},
		Options: []registry.Option{labelOption(""), busyOption()},
		Outputs: []registry.Port{action("action", "Action", "Continues.")},
		Run: func(rc registry.RunCtx) error {
			v, err := rc.In("value")
			if err != nil {
				return err
			}
			gui.Current().Set(rc.NodeID(), v.String())
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "gui.display.number",
		Name:     "Number Display",
		Category: Category,
		Desc:     "Shows a number, with a unit and a number of decimals.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "value", Name: "Value", Types: []registry.PortType{registry.TypeNumber}},
		},
		Options: []registry.Option{
			labelOption(""),
			{ID: "unit", Name: "Unit", Kind: registry.OptText, Default: ""},
			{ID: "decimals", Name: "Decimals", Kind: registry.OptInt, Default: 1},
			busyOption(),
		},
		Outputs: []registry.Port{action("action", "Action", "Continues.")},
		Run: func(rc registry.RunCtx) error {
			v, err := rc.In("value")
			if err != nil {
				return err
			}
			text := strconv.FormatFloat(v.Float(), 'f', int(rc.Opt("decimals").Int()), 64)
			if u := rc.Opt("unit").String(); u != "" {
				text += " " + u
			}
			gui.Current().Set(rc.NodeID(), text)
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "gui.display.gauge",
		Name:     "Gauge",
		Category: Category,
		Desc:     "Shows a number as a bar between a minimum and a maximum.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "value", Name: "Value", Types: []registry.PortType{registry.TypeNumber}},
		},
		Options: []registry.Option{
			labelOption(""),
			{ID: "min", Name: "Minimum", Kind: registry.OptInt, Default: 0},
			{ID: "max", Name: "Maximum", Kind: registry.OptInt, Default: 100},
			{ID: "warnAt", Name: "Amber Above %", Kind: registry.OptInt, Default: 75},
			{ID: "badAt", Name: "Red Above %", Kind: registry.OptInt, Default: 90},
			{ID: "unit", Name: "Unit", Kind: registry.OptText, Default: "%"},
			busyOption(),
		},
		Outputs: []registry.Port{action("action", "Action", "Continues.")},
		Run: func(rc registry.RunCtx) error {
			v, err := rc.In("value")
			if err != nil {
				return err
			}
			lo, hi := rc.Opt("min").Float(), rc.Opt("max").Float()
			pct := 0.0
			if hi > lo {
				pct = (v.Float() - lo) / (hi - lo) * 100
			}

			gui.Current().Set(rc.NodeID(), map[string]any{
				"value":   v.Float(),
				"percent": clampPercent(pct),
				"unit":    rc.Opt("unit").String(),
				"level":   level(clampPercent(pct), rc.Opt("warnAt").Float(), rc.Opt("badAt").Float()),
			})
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "gui.display.status",
		Name:     "Status Lamp",
		Category: Category,
		Desc:     "Shows a green, amber or red lamp with a caption.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "ok", Name: "OK", Types: []registry.PortType{registry.TypeBool}},
			{ID: "text", Name: "Text", Types: []registry.PortType{registry.TypeAny}},
		},
		Options: []registry.Option{
			labelOption(""),
			{ID: "okText", Name: "Text When OK", Kind: registry.OptText, Default: "OK"},
			{ID: "badText", Name: "Text When Not", Kind: registry.OptText, Default: "Problem"},
			busyOption(),
		},
		Outputs: []registry.Port{action("action", "Action", "Continues.")},
		Run: func(rc registry.RunCtx) error {
			ok, err := rc.In("ok")
			if err != nil {
				return err
			}

			text := rc.Opt("badText").String()
			if ok.Bool() {
				text = rc.Opt("okText").String()
			}
			if v, err := rc.In("text"); err == nil && v.String() != "" {
				text = v.String()
			}

			lvl := "bad"
			if ok.Bool() {
				lvl = "good"
			}
			gui.Current().Set(rc.NodeID(), map[string]any{"text": text, "level": lvl})
			return rc.Next("action")
		},
	})
}

func Choices(s string) []string {
	var out []string
	for _, c := range strings.Split(s, ",") {
		if c = strings.TrimSpace(c); c != "" {
			out = append(out, c)
		}
	}
	return out
}

func clampPercent(p float64) float64 {
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}

func level(pct, warn, bad float64) string {
	switch {
	case pct >= bad:
		return "bad"
	case pct >= warn:
		return "warn"
	default:
		return "good"
	}
}

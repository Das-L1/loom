package core

import (
	"strings"
	"time"

	"github.com/ludwig/loom/internal/registry"
)

func init() {
	// A four-way branch. core.branch covers yes/no and core.compare covers a
	// comparison, but routing a status or a category through nested branches
	// produces a staircase of nodes that says less than one switch does.
	registry.Register(&registry.NodeDef{
		Type:     "core.switch",
		Name:     "Switch",
		Category: "Core",
		Desc:     "Routes to a branch depending on which case the value matches.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "value", Name: "Value", Types: []registry.PortType{registry.TypeAny}, Required: true},
		},
		Options: []registry.Option{
			{ID: "case1", Name: "Case 1", Kind: registry.OptText, Default: ""},
			{ID: "case2", Name: "Case 2", Kind: registry.OptText, Default: ""},
			{ID: "case3", Name: "Case 3", Kind: registry.OptText, Default: ""},
			{ID: "case4", Name: "Case 4", Kind: registry.OptText, Default: ""},
			{ID: "mode", Name: "Match", Kind: registry.OptSelect, Default: "equals",
				Choices: []registry.Choice{
					{Value: "equals", Label: "Equals"},
					{Value: "contains", Label: "Contains"},
					{Value: "prefix", Label: "Starts with"},
				}},
			{ID: "ignoreCase", Name: "Ignore Case", Kind: registry.OptBool, Default: true},
		},
		Outputs: []registry.Port{
			action("case1", "Case 1", "Runs when the first case matches."),
			action("case2", "Case 2", "Runs when the second matches."),
			action("case3", "Case 3", "Runs when the third matches."),
			action("case4", "Case 4", "Runs when the fourth matches."),
			action("default", "Otherwise", "Runs when nothing matched."),
			out("matched", "Matched Case", registry.TypeText),
		},
		Run: func(rc registry.RunCtx) error {
			v, err := rc.In("value")
			if err != nil {
				return err
			}
			subject := v.String()
			mode := rc.Opt("mode").String()
			fold := rc.Opt("ignoreCase").Bool()
			if fold {
				subject = strings.ToLower(subject)
			}

			for i, id := range []string{"case1", "case2", "case3", "case4"} {
				want := rc.Opt(id).String()
				if strings.TrimSpace(want) == "" {
					continue // an empty case is one the user has not filled in
				}
				if fold {
					want = strings.ToLower(want)
				}

				hit := false
				switch mode {
				case "contains":
					hit = strings.Contains(subject, want)
				case "prefix":
					hit = strings.HasPrefix(subject, want)
				default:
					hit = subject == want
				}
				if hit {
					rc.Set("matched", rc.Opt(id).String())
					rc.Log("matched case %d", i+1)
					return rc.Next(id)
				}
			}

			rc.Set("matched", "")
			return rc.Next("default")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.now",
		Name:     "Now",
		Category: "Values",
		Desc:     "The current date and time, in several forms.",
		Options: []registry.Option{
			{ID: "layout", Name: "Custom Format", Kind: registry.OptText, Default: "",
				Desc: "A Go time layout, for example 2006-01-02_15-04-05. Empty uses the outputs below."},
			{ID: "offsetHours", Name: "Offset (hours)", Kind: registry.OptInt, Default: 0,
				Desc: "Shift the time, for naming yesterday's file or scheduling ahead."},
		},
		Outputs: []registry.Port{
			out("iso", "ISO 8601", registry.TypeText),
			out("date", "Date", registry.TypeText),
			out("time", "Time", registry.TypeText),
			out("stamp", "For Filenames", registry.TypeText),
			out("unix", "Unix Seconds", registry.TypeNumber),
			out("custom", "Custom", registry.TypeText),
		},
		Run: func(rc registry.RunCtx) error {
			now := time.Now().Add(time.Duration(rc.Opt("offsetHours").Int()) * time.Hour)

			rc.Set("iso", now.Format(time.RFC3339))
			rc.Set("date", now.Format("2006-01-02"))
			rc.Set("time", now.Format("15:04:05"))
			// Safe in a filename on any filesystem, which is the usual reason
			// a graph asks what time it is.
			rc.Set("stamp", now.Format("2006-01-02_15-04-05"))
			rc.Set("unix", now.Unix())

			if layout := rc.Opt("layout").String(); layout != "" {
				rc.Set("custom", now.Format(layout))
			}
			return nil
		},
	})
}

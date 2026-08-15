package core

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/ludwig/loom/internal/registry"
)

// These follow the shape core.math already established: one node with an
// operation select, rather than a separate node per operation. Six near
// identical entries would crowd the palette without telling the reader
// anything the dropdown does not.

func init() {
	registry.Register(&registry.NodeDef{
		Type:     "core.json.parse",
		Name:     "Parse JSON",
		Category: "Values",
		Desc:     "Turns JSON text into an object or list.",
		Inputs: []registry.Port{
			{ID: "text", Name: "Text", Types: []registry.PortType{registry.TypeText}, Required: true},
		},
		Outputs: []registry.Port{
			{ID: "value", Name: "Value", Types: []registry.PortType{registry.TypeAny}},
			{ID: "ok", Name: "Parsed", Types: []registry.PortType{registry.TypeBool}},
		},
		Run: func(rc registry.RunCtx) error {
			v, err := rc.In("text")
			if err != nil {
				return err
			}
			var out any
			if err := json.Unmarshal([]byte(v.String()), &out); err != nil {
				// Reported rather than fatal, so a graph can branch on whether
				// the response it got was JSON at all.
				rc.Set("ok", false)
				return nil
			}
			rc.Set("value", out)
			rc.Set("ok", true)
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.json.build",
		Name:     "To JSON",
		Category: "Values",
		Desc:     "Renders any value as JSON text.",
		Inputs: []registry.Port{
			{ID: "value", Name: "Value", Types: []registry.PortType{registry.TypeAny}, Required: true},
		},
		Options: []registry.Option{
			{ID: "indent", Name: "Indented", Kind: registry.OptBool, Default: false},
		},
		Outputs: []registry.Port{out("text", "Text", registry.TypeText)},
		Run: func(rc registry.RunCtx) error {
			v, err := rc.In("value")
			if err != nil {
				return err
			}
			var b []byte
			if rc.Opt("indent").Bool() {
				b, err = json.MarshalIndent(v.Raw(), "", "  ")
			} else {
				b, err = json.Marshal(v.Raw())
			}
			if err != nil {
				return err
			}
			rc.Set("text", string(b))
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.text.op",
		Name:     "Text Operation",
		Category: "Values",
		Desc:     "Transforms text: case, trimming, splitting, replacing or a regular expression.",
		Inputs: []registry.Port{
			{ID: "text", Name: "Text", Types: []registry.PortType{registry.TypeAny}, Required: true},
		},
		Options: []registry.Option{
			{ID: "op", Name: "Operation", Kind: registry.OptSelect, Default: "trim",
				Choices: []registry.Choice{
					{Value: "trim", Label: "Trim whitespace"},
					{Value: "upper", Label: "Upper case"},
					{Value: "lower", Label: "Lower case"},
					{Value: "split", Label: "Split into a list"},
					{Value: "replace", Label: "Replace"},
					{Value: "regex", Label: "Regex extract"},
				}},
			{ID: "arg", Name: "Separator / Pattern", Kind: registry.OptText, Default: ","},
			{ID: "with", Name: "Replace With", Kind: registry.OptText, Default: ""},
		},
		Outputs: []registry.Port{
			out("value", "Value", registry.TypeText),
			{ID: "list", Name: "List", Types: []registry.PortType{registry.TypeList}},
		},
		Run: func(rc registry.RunCtx) error {
			v, err := rc.In("text")
			if err != nil {
				return err
			}
			s := v.String()
			arg := rc.Opt("arg").String()

			switch rc.Opt("op").String() {
			case "trim":
				rc.Set("value", strings.TrimSpace(s))
			case "upper":
				rc.Set("value", strings.ToUpper(s))
			case "lower":
				rc.Set("value", strings.ToLower(s))
			case "split":
				if arg == "" {
					arg = ","
				}
				var parts []any
				for _, p := range strings.Split(s, arg) {
					parts = append(parts, strings.TrimSpace(p))
				}
				rc.Set("list", parts)
				rc.Set("value", s)
			case "replace":
				rc.Set("value", strings.ReplaceAll(s, arg, rc.Opt("with").String()))
			case "regex":
				re, err := regexp.Compile(arg)
				if err != nil {
					return fmt.Errorf("bad pattern %q: %w", arg, err)
				}
				m := re.FindStringSubmatch(s)
				switch {
				case m == nil:
					rc.Set("value", "")
				case len(m) > 1:
					// With a capture group, the group is what was wanted.
					rc.Set("value", m[1])
				default:
					rc.Set("value", m[0])
				}
				var all []any
				for _, hit := range re.FindAllString(s, -1) {
					all = append(all, hit)
				}
				rc.Set("list", all)
			default:
				return fmt.Errorf("unknown operation %q", rc.Opt("op").String())
			}
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "core.list.op",
		Name:     "List Operation",
		Category: "Values",
		Desc:     "Counts, sorts, slices or joins a list.",
		Inputs: []registry.Port{
			{ID: "list", Name: "List", Types: []registry.PortType{registry.TypeList}, Required: true},
		},
		Options: []registry.Option{
			{ID: "op", Name: "Operation", Kind: registry.OptSelect, Default: "length",
				Choices: []registry.Choice{
					{Value: "length", Label: "Length"},
					{Value: "sort", Label: "Sort"},
					{Value: "unique", Label: "Unique"},
					{Value: "reverse", Label: "Reverse"},
					{Value: "slice", Label: "Slice"},
					{Value: "join", Label: "Join to text"},
					{Value: "index", Label: "Item at index"},
				}},
			{ID: "from", Name: "From / Index", Kind: registry.OptInt, Default: 0},
			{ID: "count", Name: "Count", Kind: registry.OptInt, Default: 10},
			{ID: "sep", Name: "Join With", Kind: registry.OptText, Default: ", "},
		},
		Outputs: []registry.Port{
			{ID: "list", Name: "List", Types: []registry.PortType{registry.TypeList}},
			{ID: "value", Name: "Value", Types: []registry.PortType{registry.TypeAny}},
			{ID: "count", Name: "Count", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			v, err := rc.In("list")
			if err != nil {
				return err
			}
			items := v.List()

			raw := make([]any, len(items))
			for i, it := range items {
				raw[i] = it.Raw()
			}

			switch rc.Opt("op").String() {
			case "length":
				rc.Set("value", len(items))

			case "sort":
				sorted := append([]any(nil), raw...)
				sort.SliceStable(sorted, func(i, j int) bool {
					return fmt.Sprint(sorted[i]) < fmt.Sprint(sorted[j])
				})
				rc.Set("list", sorted)

			case "unique":
				seen := map[string]bool{}
				var out []any
				for _, item := range raw {
					k := fmt.Sprint(item)
					if !seen[k] {
						seen[k] = true
						out = append(out, item)
					}
				}
				rc.Set("list", out)

			case "reverse":
				out := make([]any, len(raw))
				for i, item := range raw {
					out[len(raw)-1-i] = item
				}
				rc.Set("list", out)

			case "slice":
				from := clampIndex(int(rc.Opt("from").Int()), len(raw))
				to := clampIndex(from+int(rc.Opt("count").Int()), len(raw))
				rc.Set("list", append([]any(nil), raw[from:to]...))

			case "join":
				parts := make([]string, len(items))
				for i, it := range items {
					parts[i] = it.String()
				}
				rc.Set("value", strings.Join(parts, rc.Opt("sep").String()))

			case "index":
				i := int(rc.Opt("from").Int())
				if i < 0 || i >= len(raw) {
					// Out of range yields nothing rather than failing: a graph
					// asking for the first item of an empty list is ordinary.
					rc.Set("value", nil)
				} else {
					rc.Set("value", raw[i])
				}

			default:
				return fmt.Errorf("unknown operation %q", rc.Opt("op").String())
			}

			rc.Set("count", len(items))
			return nil
		},
	})
}

func clampIndex(v, n int) int {
	if v < 0 {
		return 0
	}
	if v > n {
		return n
	}
	return v
}

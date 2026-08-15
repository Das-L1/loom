package stdio

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/Das-L1/loom/internal/registry"
)

const Category = "Program I/O"

var interactive struct {
	sync.Mutex
	on bool
}

func SetInteractive(on bool) {
	interactive.Lock()
	defer interactive.Unlock()
	interactive.on = on
}

func isInteractive() bool {
	interactive.Lock()
	defer interactive.Unlock()
	return interactive.on
}

var stdin struct {
	sync.Once
	text string
	err  error
}

func readStdin() (string, error) {
	stdin.Do(func() {
		info, err := os.Stdin.Stat()
		if err != nil {
			stdin.err = err
			return
		}

		if info.Mode()&os.ModeCharDevice != 0 {
			return
		}
		b, err := io.ReadAll(bufio.NewReader(os.Stdin))
		stdin.text, stdin.err = string(b), err
	})
	return stdin.text, stdin.err
}

func resetStdinForTest(text string, err error) {
	stdin.Once = sync.Once{}
	stdin.Do(func() { stdin.text, stdin.err = text, err })
}

func action(id, name, desc string) registry.Port {
	return registry.Port{ID: id, Name: name, Desc: desc,
		Types: []registry.PortType{registry.TypeAction}}
}

func init() {
	registry.Register(&registry.NodeDef{
		Type:     "io.stdin",
		Name:     "Standard In",
		Category: Category,
		Desc:     "Whatever was piped into this program. Empty when nothing was.",

		Outputs: []registry.Port{
			{ID: "text", Name: "Text", Types: []registry.PortType{registry.TypeText},
				Desc: "The whole input."},
			{ID: "lines", Name: "Lines", Types: []registry.PortType{registry.TypeList},
				Desc: "The input split on newlines, with the trailing blank dropped."},
			{ID: "json", Name: "JSON", Types: []registry.PortType{registry.TypeAny},
				Desc: "The input parsed as JSON, or nothing when it is not JSON."},
			{ID: "empty", Name: "Is Empty", Types: []registry.PortType{registry.TypeBool},
				Desc: "True when nothing was piped in, so a graph can fall back to a widget."},
		},
		Options: []registry.Option{
			{ID: "trim", Name: "Trim Whitespace", Kind: registry.OptBool, Default: true,
				Desc: "Drops the trailing newline a shell adds to everything."},
		},
		Run: func(rc registry.RunCtx) error {
			text, err := readStdin()
			if err != nil {
				return fmt.Errorf("reading standard input: %w", err)
			}
			if rc.Opt("trim").Bool() {
				text = strings.TrimSpace(text)
			}

			rc.Set("text", text)
			rc.Set("empty", text == "")

			var lines []any
			for _, l := range strings.Split(text, "\n") {
				lines = append(lines, l)
			}

			if text == "" {
				lines = nil
			}
			rc.Set("lines", lines)

			var parsed any
			if json.Unmarshal([]byte(text), &parsed) == nil {
				rc.Set("json", parsed)
			} else {
				rc.Set("json", nil)
			}
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "io.stdout",
		Name:     "Standard Out",
		Category: Category,
		Desc:     "Writes a value to this program's output, for whatever is reading it.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "value", Name: "Value", Types: []registry.PortType{registry.TypeAny}},
		},
		Options: []registry.Option{
			{ID: "format", Name: "Format", Kind: registry.OptSelect, Default: "text",
				Choices: []registry.Choice{
					{Value: "text", Label: "Text"},
					{Value: "json", Label: "JSON"},
				},
				Desc: "JSON is what another program will want to parse."},
			{ID: "newline", Name: "End With A Newline", Kind: registry.OptBool, Default: true,
				Desc: "Off for building a line out of several writes."},
		},
		Outputs: []registry.Port{action("action", "Action", "Continues.")},
		Run: func(rc registry.RunCtx) error {
			v, err := rc.In("value")
			if err != nil {
				return err
			}

			out := v.String()
			if rc.Opt("format").String() == "json" {
				b, err := json.Marshal(v.Raw())
				if err != nil {
					return fmt.Errorf("encoding as JSON: %w", err)
				}
				out = string(b)
			}
			if rc.Opt("newline").Bool() {
				out += "\n"
			}

			if isInteractive() {
				rc.Log("%s", strings.TrimRight(out, "\n"))
				return rc.Next("action")
			}

			if _, err := io.WriteString(os.Stdout, out); err != nil {
				return fmt.Errorf("writing to standard output: %w", err)
			}
			return rc.Next("action")
		},
	})
}

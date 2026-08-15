package main

import (
	"flag"
	"testing"
)

// Flags have to be honoured wherever they appear. Written after the filename
// they were silently ignored, and the command reported success while doing
// something other than what was asked.
func TestParseFlagsAnywhere(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
		file string
	}{
		{"before", []string{"-o", "panel", "graph.json"}, "panel", "graph.json"},
		{"after", []string{"graph.json", "-o", "panel"}, "panel", "graph.json"},
		{"joined after", []string{"graph.json", "-o=panel"}, "panel", "graph.json"},
		{"absent", []string{"graph.json"}, "", "graph.json"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fs := flag.NewFlagSet("build", flag.ContinueOnError)
			out := fs.String("o", "", "")
			rest, err := parseFlags(fs, c.args)
			if err != nil {
				t.Fatal(err)
			}
			if *out != c.want {
				t.Errorf("-o is %q, want %q", *out, c.want)
			}
			if len(rest) != 1 || rest[0] != c.file {
				t.Errorf("operands are %v, want [%s]", rest, c.file)
			}
		})
	}
}

func TestDefaultAppName(t *testing.T) {
	for in, want := range map[string]string{
		"disk-panel.loom.json": "disk-panel",
		"/root/thing.json":     "thing",
		"panel.loom":           "panel",
		"bare":                 "bare",
	} {
		if got := defaultAppName(in); got != want {
			t.Errorf("%s → %s, want %s", in, got, want)
		}
	}
}

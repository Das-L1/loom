package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/registry"
)

func init() {
	registry.Register(&registry.NodeDef{
		Type:   "test.needsinput",
		Name:   "Needs Input",
		Inputs: []registry.Port{actionPort("action"), {ID: "must", Name: "Must", Types: []registry.PortType{registry.TypeText}, Required: true}},
		Run:    func(rc registry.RunCtx) error { return nil },
	})

	registry.Register(&registry.NodeDef{
		Type:    "test.secretive",
		Name:    "Secretive",
		Inputs:  []registry.Port{actionPort("action")},
		Options: []registry.Option{{ID: "token", Name: "Token", Kind: registry.OptSecret}},
		Run:     func(rc registry.RunCtx) error { return nil },
	})
}

func allCaps() map[registry.Capability]bool {
	return map[registry.Capability]bool{registry.CapDocker: true}
}

func TestValidateFlagsUnsuppliedRequiredInput(t *testing.T) {
	ws := newWS()
	add(ws, "t", "test.trigger", nil)
	add(ws, "n", "test.needsinput", nil)
	ws.Connect(graph.Endpoint{Node: "t", Port: "action"}, graph.Endpoint{Node: "n", Port: "action"})

	problems := Validate(ws, allCaps())
	if !HasErrors(problems) {
		t.Fatalf("expected an error, got %v", problems)
	}
	if !strings.Contains(problems[0].Message, "required") {
		t.Errorf("message %q does not explain the problem", problems[0].Message)
	}
}

// A literal in the inspector satisfies a required input, exactly as it does at
// run time; validation that disagreed with the engine would be worse than none.
func TestValidateAcceptsAConstantForARequiredInput(t *testing.T) {
	ws := newWS()
	add(ws, "t", "test.trigger", nil)
	n := add(ws, "n", "test.needsinput", nil)
	n.Consts["must"] = "provided"
	ws.Connect(graph.Endpoint{Node: "t", Port: "action"}, graph.Endpoint{Node: "n", Port: "action"})

	if problems := Validate(ws, allCaps()); HasErrors(problems) {
		t.Fatalf("a supplied constant was still reported: %v", problems)
	}
}

func TestValidateFlagsMissingCapability(t *testing.T) {
	ws := newWS()
	add(ws, "t", "test.trigger", nil)
	add(ws, "d", "test.needsdocker", nil)
	ws.Connect(graph.Endpoint{Node: "t", Port: "action"}, graph.Endpoint{Node: "d", Port: "action"})

	// No capabilities at all.
	problems := Validate(ws, map[registry.Capability]bool{})
	if !HasErrors(problems) {
		t.Fatal("a node needing an absent capability was not reported")
	}
}

func TestValidateFlagsWireToAVanishedPort(t *testing.T) {
	ws := newWS()
	add(ws, "t", "test.trigger", nil)
	add(ws, "s", "test.step", nil)
	ws.Wires = append(ws.Wires, graph.Wire{
		From: graph.Endpoint{Node: "t", Port: "action"},
		To:   graph.Endpoint{Node: "s", Port: "nosuchport"},
	})

	problems := Validate(ws, allCaps())
	if !HasErrors(problems) {
		t.Fatal("a wire to a port that does not exist was not reported")
	}
}

func TestValidateWarnsAboutAGraphWithNoTrigger(t *testing.T) {
	ws := newWS()
	add(ws, "s", "test.step", nil)

	problems := Validate(ws, allCaps())
	if HasErrors(problems) {
		t.Fatalf("a missing trigger should warn, not block: %v", problems)
	}
	if len(problems) == 0 {
		t.Fatal("a graph with no trigger produced no warning")
	}
}

func TestValidateWarnsAboutSecretsStoredInTheFile(t *testing.T) {
	ws := newWS()
	add(ws, "t", "test.trigger", nil)
	n := add(ws, "s", "test.secretive", map[string]any{"token": "hunter2"})
	ws.Connect(graph.Endpoint{Node: "t", Port: "action"}, graph.Endpoint{Node: n.ID, Port: "action"})

	problems := Validate(ws, allCaps())
	if HasErrors(problems) {
		t.Fatalf("a stored secret should warn, not block: %v", problems)
	}
	found := false
	for _, p := range problems {
		if strings.Contains(p.Message, "env:NAME") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no guidance about referencing the secret: %v", problems)
	}

	// A reference is the fixed state and must be silent.
	n.Options["token"] = "env:SOME_TOKEN"
	for _, p := range Validate(ws, allCaps()) {
		if strings.Contains(p.Message, "stored in the graph file") {
			t.Error("a referenced secret was still reported")
		}
	}
}

func TestValidateIsQuietOnAnEmptyGraph(t *testing.T) {
	if problems := Validate(newWS(), allCaps()); len(problems) != 0 {
		t.Fatalf("an empty canvas reported %v", problems)
	}
}

func TestResolveSecret(t *testing.T) {
	t.Setenv("LOOM_TEST_TOKEN", "from-env")

	dir := t.TempDir()
	path := filepath.Join(dir, "secret")
	if err := os.WriteFile(path, []byte("  from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct{ in, want string }{
		{"env:LOOM_TEST_TOKEN", "from-env"},
		{"env:LOOM_TEST_MISSING", ""},
		{"file:" + path, "from-file"},
		{"file:" + filepath.Join(dir, "nope"), ""},
		{"literal-value", "literal-value"},
		{"", ""},
	}
	for _, c := range cases {
		if got := ResolveSecret(c.in); got != c.want {
			t.Errorf("ResolveSecret(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// A secret option must arrive at the node already resolved, since that is the
// whole point of storing a reference.
func TestSecretIsResolvedBeforeTheNodeSeesIt(t *testing.T) {
	t.Setenv("LOOM_TEST_TOKEN", "resolved-at-runtime")

	var seen string
	registry.Register(&registry.NodeDef{
		Type:    "test.readsecret",
		Name:    "Read Secret",
		Inputs:  []registry.Port{actionPort("action")},
		Options: []registry.Option{{ID: "token", Name: "Token", Kind: registry.OptSecret}},
		Run: func(rc registry.RunCtx) error {
			seen = rc.Opt("token").String()
			return nil
		},
	})

	ws := newWS()
	add(ws, "t", "test.trigger", nil)
	add(ws, "s", "test.readsecret", map[string]any{"token": "env:LOOM_TEST_TOKEN"})
	ws.Connect(graph.Endpoint{Node: "t", Port: "action"}, graph.Endpoint{Node: "s", Port: "action"})

	if err := runGraph(t, ws, "t"); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if seen != "resolved-at-runtime" {
		t.Fatalf("node saw %q, want the resolved secret", seen)
	}
}

func TestLoadEnvFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "env")
	body := "# a comment\n\nLOOM_TEST_A=one\nLOOM_TEST_B=\"two\"\nLOOM_TEST_EXISTING=fromfile\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("LOOM_TEST_EXISTING", "already-set")
	if err := LoadEnvFile(path); err != nil {
		t.Fatal(err)
	}

	if got := os.Getenv("LOOM_TEST_A"); got != "one" {
		t.Errorf("LOOM_TEST_A = %q", got)
	}
	if got := os.Getenv("LOOM_TEST_B"); got != "two" {
		t.Errorf("quotes were not stripped: %q", got)
	}
	// The environment wins, so a command-line override is not undone by a file.
	if got := os.Getenv("LOOM_TEST_EXISTING"); got != "already-set" {
		t.Errorf("the file overrode an existing variable: %q", got)
	}

	if err := LoadEnvFile(filepath.Join(dir, "absent")); err != nil {
		t.Errorf("a missing env file should be fine, got %v", err)
	}
}

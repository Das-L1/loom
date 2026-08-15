package stdio

import (
	"testing"

	"github.com/Das-L1/loom/internal/engine"
	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/registry"

	_ "github.com/Das-L1/loom/internal/nodes/core"
)

func pull(t *testing.T, node *graph.Node, port string) registry.Value {
	t.Helper()
	ws := graph.NewWorkspace("io")
	src := ws.AddNode(node)
	tr := ws.AddNode(&graph.Node{Type: "core.trigger.manual"})
	out := ws.AddNode(&graph.Node{Type: "core.output", Options: map[string]any{"name": "got"}})

	ws.Connect(graph.Endpoint{Node: tr.ID, Port: "action"},
		graph.Endpoint{Node: out.ID, Port: "action"})
	ws.Connect(graph.Endpoint{Node: src.ID, Port: port},
		graph.Endpoint{Node: out.ID, Port: "value"})

	r := engine.New(ws, map[registry.Capability]bool{}, nil)
	done := make(chan engine.RunFinished, 1)
	go func() {
		for ev := range r.Events() {
			if fin, ok := ev.(engine.RunFinished); ok {
				done <- fin
				return
			}
		}
	}()
	if _, err := r.Start(t.Context(), tr.ID); err != nil {
		t.Fatal(err)
	}
	fin := <-done
	if fin.Err != nil {
		t.Fatalf("run failed: %v", fin.Err)
	}
	return registry.V(fin.Results["got"])
}

func TestStdinText(t *testing.T) {
	resetStdinForTest("why is the sky blue?\n", nil)
	got := pull(t, &graph.Node{Type: "io.stdin"}, "text")
	if got.String() != "why is the sky blue?" {
		t.Fatalf("got %q, want the line without the shell's newline", got.String())
	}
}

func TestStdinKeepsWhitespaceWhenAsked(t *testing.T) {
	resetStdinForTest("  padded  \n", nil)
	got := pull(t, &graph.Node{Type: "io.stdin",
		Options: map[string]any{"trim": false}}, "text")
	if got.String() != "  padded  \n" {
		t.Fatalf("got %q, want it untouched", got.String())
	}
}

func TestStdinLines(t *testing.T) {
	resetStdinForTest("one\ntwo\nthree\n", nil)
	got := pull(t, &graph.Node{Type: "io.stdin"}, "lines")
	list := got.List()
	if len(list) != 3 {
		t.Fatalf("got %d lines, want 3: %v", len(list), got.Raw())
	}
	if list[2].String() != "three" {
		t.Errorf("last line is %q, want %q", list[2].String(), "three")
	}
}

func TestEmptyStdinHasNoLines(t *testing.T) {
	resetStdinForTest("", nil)
	if n := len(pull(t, &graph.Node{Type: "io.stdin"}, "lines").List()); n != 0 {
		t.Fatalf("got %d lines from an empty pipe, want none", n)
	}
	if !pull(t, &graph.Node{Type: "io.stdin"}, "empty").Bool() {
		t.Error("empty pipe did not report itself empty")
	}
}

func TestStdinJSON(t *testing.T) {
	resetStdinForTest(`{"host":"pve","cpu":42}`, nil)
	got := pull(t, &graph.Node{Type: "io.stdin"}, "json")
	m := got.Map()
	if m["host"].String() != "pve" {
		t.Fatalf("parsed %v, want host=pve", got.Raw())
	}
}

func TestNonJSONStdinIsNotAnError(t *testing.T) {
	resetStdinForTest("just some prose", nil)
	if got := pull(t, &graph.Node{Type: "io.stdin"}, "json"); !got.IsNil() {
		t.Fatalf("got %v, want nothing", got.Raw())
	}
	if got := pull(t, &graph.Node{Type: "io.stdin"}, "text"); got.String() != "just some prose" {
		t.Errorf("text port broke too: %q", got.String())
	}
}

func TestStdinIsAPureSource(t *testing.T) {
	def, ok := registry.Get("io.stdin")
	if !ok {
		t.Fatal("io.stdin is not registered")
	}
	for _, p := range append(def.Inputs, def.Outputs...) {
		if p.IsAction() {
			t.Fatalf("io.stdin has an action port %q", p.ID)
		}
	}
	if def.IsTrigger() {
		t.Error("io.stdin is being treated as a trigger")
	}
}

func TestStdoutIsRegisteredWithBothFormats(t *testing.T) {
	def, ok := registry.Get("io.stdout")
	if !ok {
		t.Fatal("io.stdout is not registered")
	}
	o, ok := def.OptionDef("format")
	if !ok {
		t.Fatal("io.stdout has no format option")
	}
	want := map[string]bool{"text": true, "json": true}
	for _, c := range o.Choices {
		delete(want, c.Value)
	}
	if len(want) != 0 {
		t.Errorf("missing formats: %v", want)
	}
}

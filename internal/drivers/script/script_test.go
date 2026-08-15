package script

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestDetectFindsPortsInBothNotations(t *testing.T) {
	src := `
name = inp["name"]
count = inp['count']
extra = inp.get("optional")
out["greeting"] = "hi"
out['total'] = count + 1
`
	in, out := Detect(src)

	wantIn := []string{"count", "name", "optional"} // sorted
	wantOut := []string{"greeting", "total"}

	if !equal(in, wantIn) {
		t.Errorf("inputs %v, want %v", in, wantIn)
	}
	if !equal(out, wantOut) {
		t.Errorf("outputs %v, want %v", out, wantOut)
	}
}

func TestDetectHandlesJavaScriptDotForm(t *testing.T) {
	src := `
const n = inp.count;
out.doubled = n * 2;
out["squared"] = n * n;
`
	in, out := Detect(src)

	if !equal(in, []string{"count"}) {
		t.Errorf("inputs %v, want [count]", in)
	}
	if !equal(out, []string{"doubled", "squared"}) {
		t.Errorf("outputs %v, want [doubled squared]", out)
	}
}

// A comparison against out.x must not be mistaken for an assignment to it,
// which would grow a port the script never writes.
func TestDetectIgnoresComparisonOnOutputs(t *testing.T) {
	_, out := Detect(`if (out.ready == true) { out.done = 1; }`)
	if !equal(out, []string{"done"}) {
		t.Errorf("outputs %v, want [done]", out)
	}
}

// Port order must not depend on where a name happens to appear, or wires would
// visibly jump around as the user edits unrelated lines.
func TestDetectOrderIsStable(t *testing.T) {
	a, _ := Detect(`x = inp["zebra"]; y = inp["apple"]`)
	b, _ := Detect(`y = inp["apple"]; x = inp["zebra"]`)
	if !equal(a, b) {
		t.Fatalf("order differs between equivalent scripts: %v vs %v", a, b)
	}
}

func TestDetectOnEmptySourceFindsNothing(t *testing.T) {
	in, out := Detect("")
	if len(in) != 0 || len(out) != 0 {
		t.Fatalf("empty source produced %v / %v", in, out)
	}
}

func requireLang(t *testing.T, l Lang) {
	t.Helper()
	if !l.Available() {
		t.Skipf("%s is not installed", l.Interpreter())
	}
}

func TestPythonRoundTrip(t *testing.T) {
	requireLang(t, Python)

	res, err := Run(context.Background(), Python,
		`out["greeting"] = "hello " + inp["name"]
out["n"] = inp["count"] * 2
print("from the script")`,
		map[string]any{"name": "loom", "count": 21}, 30*time.Second)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}

	if got := res.Outputs["greeting"]; got != "hello loom" {
		t.Errorf("greeting is %v, want %q", got, "hello loom")
	}
	if got := res.Outputs["n"]; got != float64(42) {
		t.Errorf("n is %v (%T), want 42", got, got)
	}
	if !strings.Contains(res.Stdout, "from the script") {
		t.Errorf("stdout %q does not contain what the script printed", res.Stdout)
	}
}

func TestJavaScriptRoundTrip(t *testing.T) {
	requireLang(t, JS)

	res, err := Run(context.Background(), JS,
		`out.greeting = "hello " + inp.name;
out.n = inp.count * 2;
console.log("from the script");`,
		map[string]any{"name": "loom", "count": 21}, 30*time.Second)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}

	if got := res.Outputs["greeting"]; got != "hello loom" {
		t.Errorf("greeting is %v, want %q", got, "hello loom")
	}
	if got := res.Outputs["n"]; got != float64(42) {
		t.Errorf("n is %v, want 42", got)
	}
	if !strings.Contains(res.Stdout, "from the script") {
		t.Errorf("stdout %q is missing the script's output", res.Stdout)
	}
}

// Structured values must survive the JSON crossing, since infrastructure nodes
// hand lists of objects to scripts.
func TestStructuredValuesSurviveTheRoundTrip(t *testing.T) {
	requireLang(t, Python)

	res, err := Run(context.Background(), Python,
		`items = inp["items"]
out["names"] = [i["name"] for i in items]
out["count"] = len(items)`,
		map[string]any{"items": []any{
			map[string]any{"name": "alpha"},
			map[string]any{"name": "beta"},
		}}, 30*time.Second)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}

	names, ok := res.Outputs["names"].([]any)
	if !ok || len(names) != 2 || names[0] != "alpha" || names[1] != "beta" {
		t.Fatalf("names came back as %#v", res.Outputs["names"])
	}
}

// A failing script must report the line the user wrote, not the line in the
// wrapper they never see.
func TestErrorLineNumbersPointAtUserCode(t *testing.T) {
	requireLang(t, Python)

	// The fault is on the user's line 2.
	_, err := Run(context.Background(), Python,
		"x = 1\nraise ValueError('boom')\n", nil, 30*time.Second)
	if err == nil {
		t.Fatal("expected the script to fail")
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Fatalf("error %q does not carry the script's message", err)
	}
	if strings.Contains(err.Error(), "line 5") {
		t.Fatalf("error %q reports the wrapper's line numbering", err)
	}
}

func TestScriptTimeoutIsEnforced(t *testing.T) {
	requireLang(t, Python)

	start := time.Now()
	_, err := Run(context.Background(), Python,
		"import time\ntime.sleep(30)\n", nil, 2*time.Second)
	if err == nil {
		t.Fatal("a script that outran its timeout reported success")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("timeout took %s to fire", elapsed)
	}
}

// Cancelling a run must not leave a script running behind it.
func TestScriptStopsWhenTheRunIsCancelled(t *testing.T) {
	requireLang(t, Python)

	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(500 * time.Millisecond); cancel() }()

	start := time.Now()
	if _, err := Run(ctx, Python, "import time\ntime.sleep(30)\n", nil, time.Minute); err == nil {
		t.Fatal("cancelled script reported success")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("cancellation took %s", elapsed)
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

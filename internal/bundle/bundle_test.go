package bundle

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Das-L1/loom/internal/graph"
)

func fakeExe(t *testing.T, dir string, size int) string {
	t.Helper()
	body := make([]byte, size)
	for i := range body {
		body[i] = byte(i % 251)
	}
	path := filepath.Join(dir, "exe")
	if err := os.WriteFile(path, body, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	exe := fakeExe(t, dir, 4096)
	out := filepath.Join(dir, "panel")
	payload := []byte(`{"version":1,"workspaces":[]}`)

	if err := Write(exe, out, payload); err != nil {
		t.Fatal(err)
	}

	got, err := Read(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("read back %q, want %q", got, payload)
	}

	orig, _ := os.ReadFile(exe)
	built, _ := os.ReadFile(out)
	if !bytes.Equal(built[:len(orig)], orig) {
		t.Error("the executable image was altered")
	}
	if st, err := os.Stat(out); err != nil {
		t.Fatal(err)
	} else if st.Mode().Perm()&0o111 == 0 {
		t.Errorf("mode is %v, want it executable", st.Mode().Perm())
	}
}

func TestPlainExecutableHasNoPayload(t *testing.T) {
	dir := t.TempDir()
	exe := fakeExe(t, dir, 4096)

	if _, err := Read(exe); !errors.Is(err, ErrNoPayload) {
		t.Fatalf("got %v, want ErrNoPayload", err)
	}

	tiny := filepath.Join(dir, "tiny")
	os.WriteFile(tiny, []byte("hi"), 0o755)
	if _, err := Read(tiny); !errors.Is(err, ErrNoPayload) {
		t.Fatalf("got %v, want ErrNoPayload", err)
	}
}

func TestRebuildingReplacesThePayload(t *testing.T) {
	dir := t.TempDir()
	exe := fakeExe(t, dir, 4096)
	first := filepath.Join(dir, "first")
	second := filepath.Join(dir, "second")

	if err := Write(exe, first, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := Write(first, second, []byte("two")); err != nil {
		t.Fatal(err)
	}

	got, err := Read(second)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "two" {
		t.Fatalf("read %q, want %q", got, "two")
	}

	a, _ := os.Stat(first)
	b, _ := os.Stat(second)
	if a.Size() != b.Size() {
		t.Errorf("rebuild changed the size from %d to %d; the old payload is still in there",
			a.Size(), b.Size())
	}
}

func TestFailedWriteLeavesNothingBehind(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "panel")

	if err := Write(filepath.Join(dir, "absent"), out, []byte("x")); err == nil {
		t.Fatal("writing from a missing executable succeeded")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Error("a partial binary was left at the target path")
	}
	if _, err := os.Stat(out + ".tmp"); !os.IsNotExist(err) {
		t.Error("the temporary file was left behind")
	}
}

func TestEmptyPayloadRoundTrips(t *testing.T) {
	dir := t.TempDir()
	exe := fakeExe(t, dir, 512)
	out := filepath.Join(dir, "panel")

	if err := Write(exe, out, nil); err != nil {
		t.Fatal(err)
	}
	got, err := Read(out)
	if err != nil {
		t.Fatalf("an empty payload should still be a payload: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("read %q, want nothing", got)
	}
}

func TestDefaultName(t *testing.T) {
	for in, want := range map[string]string{
		"disk-panel.loom.json": "disk-panel",
		"panel.loom":           "panel",
		"bare":                 "bare-panel",
		"":                     "panel",
	} {
		if got := DefaultName(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}

	if got := DefaultName(filepath.Join("graphs", "chat.loom.json")); got != filepath.Join("graphs", "chat") {
		t.Errorf("got %q, want it beside the graph", got)
	}
}

func TestExportRefusesToOverwriteTheGraph(t *testing.T) {
	dir := t.TempDir()

	graphPath := filepath.Join(dir, "test")
	body := `{"version":1,"active":0,"workspaces":[{"id":"a","title":"A",
		"nodes":[{"id":"n","type":"gui.button"}],
		"gui":{"w":10,"h":10,"elements":[
			{"id":"e","kind":"gui.button","node":"n","x":0,"y":0,"w":4,"h":3}]}}]}`
	if err := os.WriteFile(graphPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := DefaultName(graphPath); got == graphPath {
		t.Fatalf("default name %q is the graph itself", got)
	}

	doc, err := graph.Load(graphPath)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := Build(doc, graphPath); err == nil {
		t.Fatal("Build agreed to overwrite the graph")
	}
	after, err := os.ReadFile(graphPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != body {
		t.Fatal("the graph was modified despite the refusal")
	}

	out, err := Build(doc, "")
	if err != nil {
		t.Fatal(err)
	}
	if out == graphPath {
		t.Fatal("the default export landed on the graph")
	}
	if _, err := Read(out); err != nil {
		t.Fatalf("the exported panel carries no graph: %v", err)
	}
}

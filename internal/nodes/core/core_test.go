package core

import (
	"testing"

	"github.com/Das-L1/loom/internal/registry"
)

func TestTemplateFields(t *testing.T) {
	cases := []struct {
		tmpl string
		want []string
	}{
		{"", nil},
		{"no placeholders here", nil},
		{"cpu {cpu}% mem {mem}%", []string{"cpu", "mem"}},
		{"{a} and {a} and {b}", []string{"a", "b"}}, // deduped, first order
		{"{with_underscore} {with123} {jsonish:{} }", []string{"with_underscore", "with123"}},
	}
	for _, c := range cases {
		got := templateFields(c.tmpl)
		if len(got) != len(c.want) {
			t.Errorf("templateFields(%q) = %v, want %v", c.tmpl, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("templateFields(%q) = %v, want %v", c.tmpl, got, c.want)
				break
			}
		}
	}
}

func TestFillTemplate(t *testing.T) {
	vals := map[string]registry.Value{
		"cpu":    registry.V(12.5),
		"status": registry.V("running"),
		"guests": registry.V([]any{map[string]any{"name": "ollama", "vmid": 100}}),
	}
	got := fillTemplate("cpu {cpu}% · {status} · {guests}", vals)
	want := `cpu 12.5% · running · [{"name":"ollama","vmid":100}]`
	if got != want {
		t.Fatalf("fillTemplate = %q, want %q", got, want)
	}

	// A placeholder with no wired value stays visible rather than vanishing
	// silently, so the template text itself points at the missing wire.
	if got := fillTemplate("{missing}", vals); got != "{missing}" {
		t.Fatalf("unfilled placeholder became %q, want it left in place", got)
	}
}

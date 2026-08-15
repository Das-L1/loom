package gui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func TestWrapText(t *testing.T) {
	cases := []struct {
		name string
		text string
		w, h int
		want []string
	}{
		{"plain", "the quick brown fox jumps", 11, 4,
			[]string{"the quick", "brown fox", "jumps"}},
		{"paragraph break", "one\n\ntwo", 10, 4,
			[]string{"one", "", "two"}},
		{"word wider than the box is broken", "aaaaaaaaaaaa b", 5, 4,
			[]string{"aaaaa", "aaaaa", "aa b"}},
		{"height is a hard limit", "a b c d e f g h", 1, 3,
			[]string{"a", "b", "c"}},
		{"degenerate width", "hello", 0, 4, nil},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := wrapText(c.text, c.w, c.h)
			if strings.Join(got, "|") != strings.Join(c.want, "|") {
				t.Fatalf("got %q, want %q", got, c.want)
			}
			for _, l := range got {
				if lipgloss.Width(l) > c.w {
					t.Errorf("line %q is wider than %d", l, c.w)
				}
			}
		})
	}
}

// Multi-byte text must be measured by what it looks like, not by its bytes:
// counting bytes wraps an em dash as though it were three characters.
func TestWrapMeasuresDisplayWidth(t *testing.T) {
	got := wrapText("a — b — c", 9, 3)
	if len(got) != 1 || got[0] != "a — b — c" {
		t.Fatalf("got %q, want one line holding the lot", got)
	}
}

func TestEllipsise(t *testing.T) {
	if got := ellipsise("abc", 8); got != "abc…" {
		t.Errorf("got %q", got)
	}
	if got := ellipsise("abcdefgh", 8); lipgloss.Width(got) > 8 || !strings.HasSuffix(got, "…") {
		t.Errorf("got %q, want it trimmed to fit with a marker", got)
	}
}

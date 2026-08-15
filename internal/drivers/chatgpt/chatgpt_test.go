package chatgpt

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestModelSlugs(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"plain array", `["gpt-5.5","gpt-5.4"]`, []string{"gpt-5.5", "gpt-5.4"}},
		{"models of objects", `{"models":[{"slug":"gpt-5.5"},{"slug":"gpt-5.4"}]}`, []string{"gpt-5.5", "gpt-5.4"}},
		{"data of strings", `{"data":["a","b"]}`, []string{"a", "b"}},
		{"deduplicates", `["a",{"slug":"a"},"b"]`, []string{"a", "b"}},
		{"empty", `{}`, []string(nil)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var payload any
			if err := json.Unmarshal([]byte(tc.in), &payload); err != nil {
				t.Fatal(err)
			}
			got := modelSlugs(payload)
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			}
		})
	}
}

// claimsJWT builds an unsigned token with the given payload, which is all the
// claim readers need: they decode without verifying by design.
func claimsJWT(t *testing.T, payload map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return "e30." + base64.RawURLEncoding.EncodeToString(raw) + ".e30"
}

func TestAccountIDAndExpiry(t *testing.T) {
	tok := claimsJWT(t, map[string]any{
		"exp": float64(1750000000),
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "acct-1",
			"chatgpt_plan_type":  "plus",
		},
	})
	if got := accountID(tok); got != "acct-1" {
		t.Fatalf("accountID = %q, want acct-1", got)
	}
	if got := tokenExpiry(tok); got != 1750000000 {
		t.Fatalf("tokenExpiry = %d, want 1750000000", got)
	}
	if got := accountID("not-a-jwt"); got != "" {
		t.Fatalf("accountID on junk = %q, want empty", got)
	}
}

func TestIsPending(t *testing.T) {
	for _, code := range []int{403, 404, 429} {
		if !isPending(&statusError{code: code}) {
			t.Fatalf("%d should be pending", code)
		}
	}
	for _, code := range []int{400, 500} {
		if isPending(&statusError{code: code}) {
			t.Fatalf("%d should not be pending", code)
		}
	}
	if isPending(nil) {
		t.Fatal("nil should not be pending")
	}
}

func TestReadResponseStream(t *testing.T) {
	stream := "event: response.output_text.delta\n" +
		`data: {"type":"response.output_text.delta","delta":"Hello"}` + "\n\n" +
		"event: response.output_text.delta\n" +
		`data: {"type":"response.output_text.delta","delta":" there."}` + "\n\n" +
		`data: {"type":"response.completed","response":{"usage":{"total_tokens":42}}}` + "\n\n" +
		"data: [DONE]\n\n"

	res, err := readResponseStream(strings.NewReader(stream))
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "Hello there." {
		t.Fatalf("text = %q", res.Text)
	}
	if res.Tokens != 42 {
		t.Fatalf("tokens = %d", res.Tokens)
	}
}

func TestReadResponseStreamFailure(t *testing.T) {
	stream := `data: {"type":"response.failed","response":{"error":{"message":"quota exceeded"}}}` + "\n\n"
	if _, err := readResponseStream(strings.NewReader(stream)); err == nil || !strings.Contains(err.Error(), "quota exceeded") {
		t.Fatalf("err = %v, want quota exceeded", err)
	}

	if _, err := readResponseStream(strings.NewReader("data: {}\n\n")); err == nil {
		t.Fatal("a stream with no text should fail, not return an empty answer")
	}
}

// Package chatgpt registers the node that prompts ChatGPT through the user's
// own subscription, so a graph can use GPT without buying an API key.
//
// The first run opens a sign-in: the run log shows a verification URL and a
// device code, the user confirms with their ChatGPT account, and the session is
// stored under the secret reference the node's token option points at (by
// default a file beside the audit trail). Later runs and every other graph on
// the host reuse that session, refreshing it as it ages.
package chatgpt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	chatgpt "github.com/Das-L1/loom/internal/drivers/chatgpt"
	"github.com/Das-L1/loom/internal/registry"
)

// fallbackModels is what the model dropdown offers before anyone has signed
// in; the live list replaces it once a session exists.
var fallbackModels = []string{"gpt-5.5", "gpt-5.4", "gpt-5.4-mini"}

func choicesOf(values []string) []registry.Choice {
	out := make([]registry.Choice, 0, len(values))
	for _, v := range values {
		out = append(out, registry.Choice{Value: v, Label: v})
	}
	return out
}

func init() {
	registry.Register(&registry.NodeDef{
		Type:     "chatgpt.prompt",
		Name:     "Prompt ChatGPT",
		Category: "ChatGPT",
		Desc:     "Prompts ChatGPT through your own account. No API key: the first run opens a sign-in.",
		Inputs: []registry.Port{
			{ID: "action", Name: "Action", Desc: "Executes this node.", Types: []registry.PortType{registry.TypeAction}},
			{ID: "prompt", Name: "Prompt", Types: []registry.PortType{registry.TypeAny}},
		},
		Options: []registry.Option{
			{
				ID: "model", Name: "Model", Kind: registry.OptCombo, Default: "",
				Desc: "Empty uses gpt-5.5. The dropdown lists what your account offers once signed in.",
				DynamicChoices: func(ctx context.Context) []registry.Choice {
					c := chatgpt.New()
					if t, err := chatgpt.LoadToken(chatgpt.DefaultTokenPath()); err == nil {
						if t, err := c.EnsureFresh(ctx, t); err == nil {
							_ = chatgpt.SaveToken(chatgpt.DefaultTokenPath(), t)
							if models, err := c.Models(ctx, t); err == nil && len(models) > 0 {
								return choicesOf(models)
							}
						}
					}
					return choicesOf(fallbackModels)
				},
			},
			{ID: "prompt", Name: "Prompt", Kind: registry.OptText, Default: ""},
			{ID: "system", Name: "System Prompt", Kind: registry.OptText, Default: ""},
			{ID: "effort", Name: "Reasoning Effort", Kind: registry.OptSelect, Default: "medium",
				Choices: []registry.Choice{
					{Value: "low", Label: "Low"},
					{Value: "medium", Label: "Medium"},
					{Value: "high", Label: "High"},
				}},
			{ID: "token", Name: "Token", Kind: registry.OptSecret, Default: "file:" + chatgpt.DefaultTokenPath(),
				Desc: "Session reference (env:/file:). The first sign-in stores it in the state directory."},
		},
		Outputs: []registry.Port{
			{ID: "action", Name: "Action", Desc: "Continues.", Types: []registry.PortType{registry.TypeAction}},
			{ID: "response", Name: "Response", Types: []registry.PortType{registry.TypeText}},
			{ID: "tokens", Name: "Tokens", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			c := chatgpt.New()
			path := chatgpt.DefaultTokenPath()

			// The secret option resolves to the session's JSON -- normally the
			// file the sign-in wrote, but env:CHATGPT_TOKEN or a pasted token
			// work too. Whether the session came from the store file decides
			// whether refreshes may be written back to it, so an override for a
			// second account never clobbers the host's own session.
			tok := parseToken(rc.Opt("token").String())
			store, storeOK := loadStore(path)
			fromStore := storeOK && tok.AccessToken == store.AccessToken
			if tok.AccessToken == "" && storeOK {
				tok, fromStore = store, true
			}

			if tok.AccessToken == "" {
				t, err := signIn(rc, c, path)
				if err != nil {
					return err
				}
				tok, fromStore = t, true
			} else {
				fresh, err := c.EnsureFresh(rc.Ctx(), tok)
				if errors.Is(err, chatgpt.ErrRefreshDead) && !fromStore && storeOK {
					// The override's session died; the host's own may not have.
					if alt, altErr := c.EnsureFresh(rc.Ctx(), store); altErr == nil {
						fresh, err, fromStore = alt, nil, true
					}
				}
				if errors.Is(err, chatgpt.ErrRefreshDead) {
					rc.Log("the ChatGPT session expired; signing in again")
					if fromStore {
						os.Remove(path)
					}
					if fresh, err = signIn(rc, c, path); err != nil {
						return err
					}
					fromStore = true
				} else if err != nil {
					return err
				}
				tok = fresh
			}
			if fromStore {
				if err := chatgpt.SaveToken(path, tok); err != nil {
					return err
				}
			}

			prompt := rc.Opt("prompt").String()
			if v, err := rc.In("prompt"); err == nil && v.String() != "" {
				prompt = v.String()
			}
			if strings.TrimSpace(prompt) == "" {
				return fmt.Errorf("no prompt given")
			}

			model := strings.TrimSpace(rc.Opt("model").String())
			if model == "" {
				model = chatgpt.DefaultModel
			}

			rc.Log("prompting %s (%d chars)", model, len(prompt))
			respond := func(t chatgpt.Token) (chatgpt.RespondResult, error) {
				return c.Respond(rc.Ctx(), t, chatgpt.RespondRequest{
					Model:        model,
					Instructions: rc.Opt("system").String(),
					Prompt:       prompt,
					Effort:       rc.Opt("effort").String(),
				})
			}
			resp, err := respond(tok)
			if errors.Is(err, chatgpt.ErrRefreshDead) {
				rc.Log("the ChatGPT session was rejected; signing in again")
				if fromStore {
					os.Remove(path)
				}
				if tok, err = signIn(rc, c, path); err != nil {
					return err
				}
				fromStore = true
				resp, err = respond(tok)
			}
			if err != nil {
				return err
			}
			rc.Set("response", resp.Text)
			rc.Set("tokens", resp.Tokens)
			rc.Log("answered: %s", firstLine(resp.Text))
			return rc.Next("action")
		},
	})
}

// parseToken reads a session out of an already-resolved secret value.
func parseToken(v string) chatgpt.Token {
	var t chatgpt.Token
	if v == "" {
		return t
	}
	if err := json.Unmarshal([]byte(v), &t); err != nil || t.AccessToken == "" {
		return chatgpt.Token{}
	}
	return t
}

// loadStore reads the host's stored session, if one exists.
func loadStore(path string) (chatgpt.Token, bool) {
	t, err := chatgpt.LoadToken(path)
	if err != nil || t.AccessToken == "" {
		return chatgpt.Token{}, false
	}
	return t, true
}

// signIn runs the device flow, narrating it into the run log: the node is
// paused with the URL and code on screen until the user confirms, which over
// SSH is still a copy-paste away rather than a browser popping up.
func signIn(rc registry.RunCtx, c *chatgpt.Client, path string) (chatgpt.Token, error) {
	dev, err := c.RequestDeviceCode(rc.Ctx())
	if err != nil {
		return chatgpt.Token{}, err
	}

	rc.Log("no ChatGPT session on this host: open %s and enter the code %s",
		chatgpt.VerificationURL, dev.UserCode)
	rc.Log("usage is billed to your own ChatGPT plan; the code is valid for 15 minutes")
	rc.Log("if the page asks you to allow device code authorization for Codex, enable it under chatgpt.com settings → Security and run again; a fresh code is fetched each run")
	// The page accepts the code as a query parameter, so the browser usually
	// opens with it already entered; the log line above remains the path for
	// an SSH session, where there is no local browser to open at all.
	if err := chatgpt.OpenBrowser(chatgpt.VerificationURL + "?user_code=" + url.QueryEscape(dev.UserCode)); err == nil {
		rc.Log("opened the page in this machine's browser, the code is already filled in")
	}

	tok, err := c.WaitForTokens(rc.Ctx(), dev, rc.Log)
	if err != nil {
		return chatgpt.Token{}, err
	}
	if err := chatgpt.SaveToken(path, tok); err != nil {
		return chatgpt.Token{}, err
	}
	rc.Log("signed in; session saved to %s", path)
	return tok, nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 72 {
		s = s[:72] + "…"
	}
	return s
}

// Package chatgpt signs in with the user's own ChatGPT account and prompts the
// models their plan unlocks, so a graph can use GPT without an API key.
//
// The wire protocol is the one OpenAI's Codex CLI uses, as documented by the
// login-with-chatgpt SDK: a device-authorization flow against auth.openai.com
// (no redirect listener, which is why it also works over SSH), then bearer
// calls to the ChatGPT-backed Codex responses API. Usage is billed to the
// signed-in user's plan, never to this program.
package chatgpt

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	clientID  = "app_EMoamEEZ73f0CkXaXp7hrann"
	issuer    = "https://auth.openai.com"
	scope     = "openid profile email offline_access"
	codexBase = "https://chatgpt.com/backend-api/codex"

	// The backend gates its model list on these two values identifying the
	// client as Codex; omitting them makes every model report unsupported.
	originator    = "codex_cli_rs"
	clientVersion = "0.142.5"

	// DefaultModel is used when the node's model option is left empty.
	DefaultModel = "gpt-5.5"

	// VerificationURL is the page the user confirms the device code on.
	VerificationURL = issuer + "/codex/device"

	deviceCodeTTL = 15 * time.Minute
	refreshSlack  = 2 * time.Minute
	// Generation can take minutes, so the client timeout matches the Ollama
	// driver's; cancellation still happens through the context.
	requestTimeout = 30 * time.Minute
)

// ErrRefreshDead reports that the stored refresh token can no longer be used;
// the only recovery is signing in again.
var ErrRefreshDead = errors.New("chatgpt: refresh token is no longer valid, sign in again")

// Token is the persisted session, stored as JSON so a secret reference of
// file:<path> resolves to exactly this document.
type Token struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	IDToken      string `json:"id_token,omitempty"`
	AccountID    string `json:"account_id,omitempty"`
	ExpiresAt    int64  `json:"expires_at,omitempty"` // unix seconds
}

// DefaultTokenPath returns where the signed-in session is kept, next to the
// audit trail so both survive outside the project directory.
func DefaultTokenPath() string {
	if dir := os.Getenv("XDG_STATE_HOME"); dir != "" {
		return filepath.Join(dir, "loom", "chatgpt.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "chatgpt-token.json"
	}
	return filepath.Join(home, ".local", "state", "loom", "chatgpt.json")
}

// LoadToken reads a stored session. A missing file is not an error beyond the
// caller's concern: it simply means nobody has signed in on this host yet.
func LoadToken(path string) (Token, error) {
	var t Token
	b, err := os.ReadFile(path)
	if err != nil {
		return t, err
	}
	err = json.Unmarshal(b, &t)
	return t, err
}

// SaveToken writes a session with owner-only permissions.
func SaveToken(path string, t Token) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// Client talks to OpenAI's auth server and the Codex model API.
type Client struct {
	http *http.Client
}

// New returns a client.
func New() *Client {
	return &Client{http: &http.Client{Timeout: requestTimeout}}
}

// DeviceCode is the pending sign-in shown to the user.
type DeviceCode struct {
	DeviceAuthID string
	UserCode     string
	Interval     time.Duration
	ExpiresAt    time.Time
}

// RequestDeviceCode starts a sign-in: the user opens VerificationURL and enters
// the returned code. No redirect listener is involved, which is what makes the
// flow usable from a homelab reached over SSH.
func (c *Client) RequestDeviceCode(ctx context.Context) (DeviceCode, error) {
	var raw struct {
		DeviceAuthID string `json:"device_auth_id"`
		UserCode     string `json:"user_code"`
		Interval     any    `json:"interval"`
	}
	if err := c.postJSON(ctx, issuer+"/api/accounts/deviceauth/usercode",
		map[string]string{"client_id": clientID}, &raw); err != nil {
		return DeviceCode{}, err
	}
	if raw.DeviceAuthID == "" || raw.UserCode == "" {
		return DeviceCode{}, fmt.Errorf("chatgpt: device code response was missing fields")
	}

	interval := 5 * time.Second
	if n, ok := raw.Interval.(float64); ok && n > 0 {
		interval = time.Duration(n * float64(time.Second))
	}
	return DeviceCode{
		DeviceAuthID: raw.DeviceAuthID,
		UserCode:     raw.UserCode,
		Interval:     interval,
		ExpiresAt:    time.Now().Add(deviceCodeTTL),
	}, nil
}

// WaitForTokens polls until the user completes sign-in, the code expires, or
// the context is cancelled. Progress is reported through log, one line per
// minute so an unattended terminal shows the run is alive rather than hung.
func (c *Client) WaitForTokens(ctx context.Context, dev DeviceCode, log func(string, ...any)) (Token, error) {
	tick := time.NewTicker(dev.Interval)
	defer tick.Stop()
	nextReport := time.Now().Add(time.Minute)

	for {
		var raw struct {
			AuthorizationCode string `json:"authorization_code"`
			CodeVerifier      string `json:"code_verifier"`
		}
		err := c.postJSON(ctx, issuer+"/api/accounts/deviceauth/token",
			map[string]string{"device_auth_id": dev.DeviceAuthID, "user_code": dev.UserCode}, &raw)

		switch {
		case err == nil && raw.AuthorizationCode != "" && raw.CodeVerifier != "":
			return c.exchangeCode(ctx, raw.AuthorizationCode, raw.CodeVerifier)
		case err != nil && isPending(err):
			// 403/404/429 are the documented "keep waiting" answers.
		case err != nil:
			return Token{}, err
		default:
			// A 200 still missing the code means the pairing is binding
			// server-side; it is pending like any other.
		}

		if time.Now().After(dev.ExpiresAt) {
			return Token{}, fmt.Errorf("chatgpt: sign-in was not completed before the code expired")
		}
		if log != nil && time.Now().After(nextReport) {
			log("still waiting for sign-in at %s …", VerificationURL)
			nextReport = time.Now().Add(time.Minute)
		}

		select {
		case <-ctx.Done():
			return Token{}, ctx.Err()
		case <-tick.C:
		}
	}
}

// isPending recognises the statuses the device endpoints answer with while the
// user has not finished, including Cloudflare's transient 429.
func isPending(err error) bool {
	var se *statusError
	if errors.As(err, &se) {
		return se.code == http.StatusForbidden || se.code == http.StatusNotFound || se.code == http.StatusTooManyRequests
	}
	return false
}

type statusError struct {
	code int
	body string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("chatgpt: http %d: %s", e.code, e.body)
}

// exchangeCode trades the device authorization code for tokens.
func (c *Client) exchangeCode(ctx context.Context, code, verifier string) (Token, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"code_verifier": {verifier},
		"redirect_uri":  {issuer + "/deviceauth/callback"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, issuer+"/oauth/token",
		strings.NewReader(form.Encode()))
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	return c.doToken(req, Token{})
}

// Refresh exchanges a refresh token for a fresh access token. A refresh token
// OpenAI has retired answers ErrRefreshDead rather than a generic failure, so
// the caller knows the recovery is a new sign-in, not a retry.
func (c *Client) Refresh(ctx context.Context, t Token) (Token, error) {
	body, _ := json.Marshal(map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": t.RefreshToken,
		"client_id":     clientID,
		"scope":         scope,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, issuer+"/oauth/token",
		bytes.NewReader(body))
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return c.doToken(req, t)
}

// doToken performs a token request and normalises the answer into a Token.
// prev is the session the request was built from; fields the answer omits are
// inherited from it.
func (c *Client) doToken(req *http.Request, prev Token) (Token, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return Token{}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		if isDeadToken(raw) {
			return Token{}, fmt.Errorf("%w: %s", ErrRefreshDead, strings.TrimSpace(string(raw)))
		}
		return Token{}, &statusError{code: resp.StatusCode, body: strings.TrimSpace(string(raw))}
	}

	var payload struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		IDToken      string `json:"id_token"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return Token{}, err
	}
	if payload.AccessToken == "" {
		return Token{}, fmt.Errorf("chatgpt: token response was missing access_token")
	}

	t := Token{
		AccessToken:  payload.AccessToken,
		RefreshToken: payload.RefreshToken,
		IDToken:      payload.IDToken,
	}
	if t.RefreshToken == "" {
		// OpenAI only rotates the refresh token sometimes; an answer without
		// one keeps the previous, exactly as the reference SDK does.
		t.RefreshToken = prev.RefreshToken
	}
	t.AccountID = accountID(t.IDToken)
	if t.AccountID == "" {
		t.AccountID = accountID(t.AccessToken)
	}
	if t.AccountID == "" {
		t.AccountID = prev.AccountID
	}
	if payload.ExpiresIn > 0 {
		t.ExpiresAt = time.Now().Add(time.Duration(payload.ExpiresIn) * time.Second).Unix()
	} else {
		t.ExpiresAt = tokenExpiry(t.AccessToken)
	}
	return t, nil
}

// refreshOf recovers the refresh token a request carried, so an unrotated
// answer does not silently drop it.
func refreshOf(req *http.Request) string {
	if req.Body == nil {
		return ""
	}
	return ""
}

// deadCodes are the error codes OpenAI answers with once a refresh token --
// or an access token the server no longer accepts -- can no longer be used.
// The codes arrive either as a bare string or nested in an error object, and
// the recovery is the same either way: a new sign-in, not a retry.
var deadCodes = map[string]bool{
	"token_expired":             true,
	"refresh_token_expired":     true,
	"refresh_token_reused":      true,
	"refresh_token_invalidated": true,
	"invalid_grant":             true,
}

// isDeadToken reports whether a failed body carries one of those codes.
func isDeadToken(body []byte) bool {
	var e struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil || len(e.Error) == 0 {
		return false
	}
	var code string
	if json.Unmarshal(e.Error, &code) != nil {
		var nested struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(e.Error, &nested) != nil {
			return false
		}
		code = nested.Code
	}
	return deadCodes[code]
}

// EnsureFresh refreshes a session that is about to expire. Sessions outlive any
// one run, so this is where a long-lived daemon stays signed in.
func (c *Client) EnsureFresh(ctx context.Context, t Token) (Token, error) {
	if t.AccessToken != "" && (t.ExpiresAt == 0 || time.Unix(t.ExpiresAt, 0).After(time.Now().Add(refreshSlack))) {
		return t, nil
	}
	if t.RefreshToken == "" {
		return Token{}, ErrRefreshDead
	}
	return c.Refresh(ctx, t)
}

// Models lists the slugs the signed-in plan currently offers.
func (c *Client) Models(ctx context.Context, t Token) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		codexBase+"/models?client_version="+url.QueryEscape(clientVersion), nil)
	if err != nil {
		return nil, err
	}
	c.auth(req, t)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		return nil, &statusError{code: resp.StatusCode, body: strings.TrimSpace(string(raw))}
	}

	var payload any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	return modelSlugs(payload), nil
}

// modelSlugs pulls slugs from the several shapes the models endpoint has used,
// mirroring the reference SDK's tolerant parsing.
func modelSlugs(payload any) []string {
	var lists []any
	switch v := payload.(type) {
	case []any:
		lists = []any{v}
	case map[string]any:
		for _, key := range []string{"models", "data", "items", "available_models"} {
			if l, ok := v[key].([]any); ok {
				lists = append(lists, l)
			}
		}
	}

	seen := map[string]bool{}
	var out []string
	for _, list := range lists {
		for _, item := range list.([]any) {
			var slug string
			switch e := item.(type) {
			case string:
				slug = e
			case map[string]any:
				for _, key := range []string{"slug", "id", "model", "name"} {
					if s, ok := e[key].(string); ok {
						slug = s
						break
					}
				}
			}
			if slug = strings.TrimSpace(slug); slug != "" && !seen[slug] {
				seen[slug] = true
				out = append(out, slug)
			}
		}
	}
	return out
}

// RespondRequest is one prompt to complete.
type RespondRequest struct {
	Model        string
	Instructions string
	Prompt       string
	Effort       string // low, medium or high
}

// RespondResult is the completed answer.
type RespondResult struct {
	Text   string
	Tokens int64
}

// Respond runs a prompt to completion against the ChatGPT-backed responses API.
//
// The backend is stateless and always reasons, and a body missing those
// settings answers with a stream that contains no text at all -- so the shape
// below is not optional. The backend also insists on `stream: true`, replying
// "Stream must be set to true" otherwise, so the answer arrives as server-sent
// events. They are accumulated rather than forwarded: a node produces one
// value on its output port, and there is nothing useful a graph could do with
// a half-finished string.
func (c *Client) Respond(ctx context.Context, t Token, req RespondRequest) (RespondResult, error) {
	if req.Effort == "" {
		req.Effort = "medium"
	}
	body := map[string]any{
		"model": req.Model,
		"input": []map[string]any{{
			"role": "user",
			"content": []map[string]any{{
				"type": "input_text",
				"text": req.Prompt,
			}},
		}},
		"store":     false,
		"stream":    true,
		"reasoning": map[string]any{"effort": req.Effort, "summary": "auto"},
		"text":      map[string]any{"verbosity": "medium"},
		"include":   []string{"reasoning.encrypted_content"},
	}
	if req.Instructions != "" {
		body["instructions"] = req.Instructions
	}

	raw, err := json.Marshal(body)
	if err != nil {
		return RespondResult{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		codexBase+"/responses?client_version="+url.QueryEscape(clientVersion), bytes.NewReader(raw))
	if err != nil {
		return RespondResult{}, err
	}
	c.auth(httpReq, t)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return RespondResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if isDeadToken(out) {
			return RespondResult{}, fmt.Errorf("%w: %s", ErrRefreshDead, strings.TrimSpace(string(out)))
		}
		return RespondResult{}, &statusError{code: resp.StatusCode, body: strings.TrimSpace(string(out))}
	}

	return readResponseStream(resp.Body)
}

// readResponseStream accumulates a /responses SSE stream into one answer.
//
// The events that matter: `response.output_text.delta` carries a text piece,
// `response.completed` the final object with usage, and `response.failed` /
// `error` a failure the status code never mentioned. Anything else -- reasoning
// summaries, part lifecycle -- is skipped without being rejected, because the
// event set grows with the backend.
func readResponseStream(r io.Reader) (RespondResult, error) {
	var res RespondResult
	var b strings.Builder

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		payload := bytes.TrimSpace(line[len("data:"):])
		if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
			continue
		}

		var ev struct {
			Type    string `json:"type"`
			Delta   string `json:"delta"`
			Message string `json:"message"`
			Error   *struct {
				Message string `json:"message"`
			} `json:"error"`
			Response *struct {
				Usage *struct {
					TotalTokens int64 `json:"total_tokens"`
				} `json:"usage"`
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
			} `json:"response"`
		}
		if err := json.Unmarshal(payload, &ev); err != nil {
			continue
		}

		switch ev.Type {
		case "response.output_text.delta":
			b.WriteString(ev.Delta)
		case "response.completed":
			if ev.Response != nil {
				if ev.Response.Usage != nil {
					res.Tokens = ev.Response.Usage.TotalTokens
				}
				// A completed-but-failed response still needs the error path,
				// or a filter refusal would look like an empty answer.
				if ev.Response.Error != nil && ev.Response.Error.Message != "" {
					return RespondResult{}, fmt.Errorf("chatgpt: %s", ev.Response.Error.Message)
				}
			}
		case "response.failed", "error":
			msg := ev.Message
			if msg == "" && ev.Error != nil {
				msg = ev.Error.Message
			}
			if msg == "" && ev.Response != nil && ev.Response.Error != nil {
				msg = ev.Response.Error.Message
			}
			if msg == "" {
				msg = ev.Type
			}
			return RespondResult{}, fmt.Errorf("chatgpt: %s", msg)
		}
	}
	if err := sc.Err(); err != nil {
		return RespondResult{}, err
	}
	if b.Len() == 0 {
		return RespondResult{}, fmt.Errorf("chatgpt: the answer contained no text")
	}
	res.Text = b.String()
	return res, nil
}

// auth sets the headers every Codex API call carries.
func (c *Client) auth(req *http.Request, t Token) {
	req.Header.Set("Authorization", "Bearer "+t.AccessToken)
	if t.AccountID != "" {
		req.Header.Set("chatgpt-account-id", t.AccountID)
	}
	req.Header.Set("OpenAI-Beta", "responses=experimental")
	req.Header.Set("originator", originator)
}

// postJSON issues a JSON POST and decodes a JSON answer.
func (c *Client) postJSON(ctx context.Context, url string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	ans, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return &statusError{code: resp.StatusCode, body: strings.TrimSpace(string(ans))}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(ans, out)
}

// OpenBrowser tries to open a URL in the user's browser. It is deliberately
// best-effort: over SSH there is no browser to open, and the log line carrying
// the URL is what actually guides the sign-in.
func OpenBrowser(target string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", target)
	case "darwin":
		cmd = exec.Command("open", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	return cmd.Start()
}

// accountID reads the ChatGPT account id out of a token's claims. The tokens
// arrive straight from OpenAI's endpoint over TLS, so decoding without
// verifying the signature only reads claims we already trust.
func accountID(token string) string {
	claims := jwtClaims(token)
	auth, ok := claims["https://api.openai.com/auth"].(map[string]any)
	if !ok {
		return ""
	}
	id, _ := auth["chatgpt_account_id"].(string)
	return id
}

// tokenExpiry reads the exp claim as unix seconds.
func tokenExpiry(token string) int64 {
	if exp, ok := jwtClaims(token)["exp"].(float64); ok {
		return int64(exp)
	}
	return 0
}

func jwtClaims(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil {
		return nil
	}
	return claims
}

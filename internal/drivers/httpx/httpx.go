// Package httpx is the one HTTP client the drivers share.
//
// Before it, each driver grew its own: its own timeout, its own idea of how to
// turn a non-2xx response into an error, its own body-size limit. That is three
// places to get wrong and three different error messages for the same failure.
package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultTimeout bounds a request that does not ask for its own.
const DefaultTimeout = 30 * time.Second

// MaxBody caps how much of a response is read. A node that pulls a gigabyte
// into a graph value has already gone wrong; better to truncate than to exhaust
// memory on the host running the automation.
const MaxBody = 8 << 20

// Request describes one call.
type Request struct {
	Method  string
	URL     string
	Headers map[string]string
	Body    []byte
	Timeout time.Duration

	// Basic auth, applied when Username is set.
	Username string
	Password string

	// Token is sent as a bearer credential when set.
	Token string

	// FollowRedirects is off by default: a probe wants to see the redirect,
	// and an API that redirects is usually telling you something.
	FollowRedirects bool
}

// Response is what came back.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// OK reports a 2xx status.
func (r Response) OK() bool { return r.Status >= 200 && r.Status < 300 }

// Text returns the body as a string.
func (r Response) Text() string { return string(r.Body) }

// JSON decodes the body, returning nil when it is not JSON at all so a caller
// can still offer the raw text.
func (r Response) JSON() any {
	var v any
	if json.Unmarshal(r.Body, &v) != nil {
		return nil
	}
	return v
}

// Do performs a request.
func Do(ctx context.Context, r Request) (Response, error) {
	if r.Method == "" {
		r.Method = http.MethodGet
	}
	if r.Timeout <= 0 {
		r.Timeout = DefaultTimeout
	}

	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()

	var body io.Reader
	if len(r.Body) > 0 {
		body = bytes.NewReader(r.Body)
	}

	req, err := http.NewRequestWithContext(ctx, strings.ToUpper(r.Method), r.URL, body)
	if err != nil {
		return Response{}, err
	}
	for k, v := range r.Headers {
		req.Header.Set(k, v)
	}
	if r.Token != "" {
		req.Header.Set("Authorization", "Bearer "+r.Token)
	}
	if r.Username != "" {
		req.SetBasicAuth(r.Username, r.Password)
	}
	if len(r.Body) > 0 && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}

	client := &http.Client{}
	if !r.FollowRedirects {
		client.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return Response{}, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody))
	if err != nil {
		return Response{}, err
	}
	return Response{Status: resp.StatusCode, Header: resp.Header, Body: raw}, nil
}

// JSONCall sends an optional JSON body and decodes an optional JSON reply,
// turning a non-2xx response into an error that carries what the server said.
func JSONCall(ctx context.Context, r Request, in, out any) error {
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		r.Body = b
	}

	resp, err := Do(ctx, r)
	if err != nil {
		return err
	}
	if !resp.OK() {
		return &StatusError{Status: resp.Status, Body: strings.TrimSpace(resp.Text())}
	}
	if out == nil || len(resp.Body) == 0 {
		return nil
	}
	return json.Unmarshal(resp.Body, out)
}

// StatusError is a non-2xx response. It keeps the body, because that is where
// APIs put the reason.
type StatusError struct {
	Status int
	Body   string
}

func (e *StatusError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("http %d", e.Status)
	}
	body := e.Body
	if len(body) > 200 {
		body = body[:200] + "…"
	}
	return fmt.Sprintf("http %d: %s", e.Status, body)
}

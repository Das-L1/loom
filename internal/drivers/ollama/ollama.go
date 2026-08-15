// Package ollama talks to a local Ollama server.
package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Das-L1/loom/internal/probe"
)

// Generation can take minutes on a large model, so the client timeout is far
// longer than any other driver's. The run remains cancellable through the
// context, which is what actually lets the user get out.
const requestTimeout = 30 * time.Minute

// Client calls the Ollama HTTP API.
type Client struct {
	base string
	http *http.Client
}

// New returns a client, defaulting to whichever instance the probe found.
func New(base string) (*Client, error) {
	if base == "" {
		info := probe.Current()
		if !info.Ollama.Present {
			return nil, fmt.Errorf("no Ollama server detected on this host")
		}
		base = info.Ollama.BaseURL
	}
	return &Client{
		base: strings.TrimRight(base, "/"),
		http: &http.Client{Timeout: requestTimeout},
	}, nil
}

func (c *Client) post(ctx context.Context, path string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("ollama %s: %s", path, strings.TrimSpace(string(raw)))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// Models lists the models the server holds.
func (c *Client) Models(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/api/tags", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var payload struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	out := make([]string, len(payload.Models))
	for i, m := range payload.Models {
		out[i] = m.Name
	}
	return out, nil
}

// GenerateRequest is one completion call.
type GenerateRequest struct {
	Model  string   `json:"model"`
	Prompt string   `json:"prompt"`
	System string   `json:"system,omitempty"`
	Images []string `json:"images,omitempty"` // base64, for vision models
	Stream bool     `json:"stream"`
}

// GenerateResponse is the completed answer.
type GenerateResponse struct {
	Response   string `json:"response"`
	Model      string `json:"model"`
	Done       bool   `json:"done"`
	EvalCount  int    `json:"eval_count"`
	TotalNanos int64  `json:"total_duration"`
}

// Generate runs a prompt to completion.
//
// Streaming is disabled so the whole answer arrives as one JSON object. A node
// produces a single value on its output port; there is nothing useful the graph
// could do with a half-finished string.
func (c *Client) Generate(ctx context.Context, req GenerateRequest) (GenerateResponse, error) {
	req.Stream = false
	var resp GenerateResponse
	err := c.post(ctx, "/api/generate", req, &resp)
	return resp, err
}

// ChatMessage is one turn in a conversation.
type ChatMessage struct {
	Role    string   `json:"role"`
	Content string   `json:"content"`
	Images  []string `json:"images,omitempty"`
}

// Chat runs a multi-turn conversation to completion.
func (c *Client) Chat(ctx context.Context, model string, msgs []ChatMessage) (string, error) {
	var resp struct {
		Message ChatMessage `json:"message"`
	}
	body := map[string]any{"model": model, "messages": msgs, "stream": false}
	if err := c.post(ctx, "/api/chat", body, &resp); err != nil {
		return "", err
	}
	return resp.Message.Content, nil
}

// Embed returns an embedding vector for a piece of text.
func (c *Client) Embed(ctx context.Context, model, text string) ([]float64, error) {
	var resp struct {
		Embedding []float64 `json:"embedding"`
	}
	body := map[string]any{"model": model, "prompt": text}
	err := c.post(ctx, "/api/embeddings", body, &resp)
	return resp.Embedding, err
}

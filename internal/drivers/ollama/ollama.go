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

const requestTimeout = 30 * time.Minute

type Client struct {
	base string
	http *http.Client
}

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

type GenerateRequest struct {
	Model  string   `json:"model"`
	Prompt string   `json:"prompt"`
	System string   `json:"system,omitempty"`
	Images []string `json:"images,omitempty"`
	Stream bool     `json:"stream"`
}

type GenerateResponse struct {
	Response   string `json:"response"`
	Model      string `json:"model"`
	Done       bool   `json:"done"`
	EvalCount  int    `json:"eval_count"`
	TotalNanos int64  `json:"total_duration"`
}

func (c *Client) Generate(ctx context.Context, req GenerateRequest) (GenerateResponse, error) {
	req.Stream = false
	var resp GenerateResponse
	err := c.post(ctx, "/api/generate", req, &resp)
	return resp, err
}

type ChatMessage struct {
	Role    string   `json:"role"`
	Content string   `json:"content"`
	Images  []string `json:"images,omitempty"`
}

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

func (c *Client) Embed(ctx context.Context, model, text string) ([]float64, error) {
	var resp struct {
		Embedding []float64 `json:"embedding"`
	}
	body := map[string]any{"model": model, "prompt": text}
	err := c.post(ctx, "/api/embeddings", body, &resp)
	return resp.Embedding, err
}

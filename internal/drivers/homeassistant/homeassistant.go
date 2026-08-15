package homeassistant

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Das-L1/loom/internal/drivers/httpx"
	"github.com/Das-L1/loom/internal/probe"
)

type Client struct {
	base  string
	token string
	http  *http.Client
}

func New(base, token string) (*Client, error) {
	if base == "" {
		info := probe.Current()
		if !info.HA.Present {
			return nil, fmt.Errorf("no Home Assistant detected on this host")
		}
		base = info.HA.BaseURL
	}
	if token == "" {
		token = os.Getenv("HASS_TOKEN")
	}
	if token == "" {
		return nil, fmt.Errorf(
			"no API token — create one at %s/profile/security (Long-lived access tokens), "+
				"then put HASS_TOKEN=<token> in /etc/loom/env", strings.TrimRight(base, "/"))
	}
	return &Client{
		base:  strings.TrimRight(base, "/"),
		token: token,
		http:  &http.Client{Timeout: 30 * time.Second},
	}, nil
}

func (c *Client) do(ctx context.Context, method, path string, body any) ([]byte, error) {
	req := httpx.Request{
		Method:  method,
		URL:     c.base + path,
		Token:   c.token,
		Timeout: 30 * time.Second,
	}
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		req.Body = b
	}

	resp, err := httpx.Do(ctx, req)
	if err != nil {
		return nil, err
	}
	if resp.Status == http.StatusUnauthorized {
		return nil, fmt.Errorf("Home Assistant rejected the token; create a long-lived access token in your profile")
	}
	if !resp.OK() {
		return nil, fmt.Errorf("Home Assistant %s %s: %s", method, path, strings.TrimSpace(resp.Text()))
	}
	return resp.Body, nil
}

type State struct {
	EntityID   string         `json:"entity_id"`
	State      string         `json:"state"`
	Attributes map[string]any `json:"attributes"`
	LastseenAt string         `json:"last_changed"`
}

func (s State) Map() map[string]any {
	return map[string]any{
		"entity_id":  s.EntityID,
		"state":      s.State,
		"attributes": s.Attributes,
		"changed":    s.LastseenAt,
	}
}

func (c *Client) State(ctx context.Context, entityID string) (State, error) {
	var s State
	b, err := c.do(ctx, http.MethodGet, "/api/states/"+entityID, nil)
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(b, &s)
	return s, err
}

func (c *Client) States(ctx context.Context) ([]State, error) {
	b, err := c.do(ctx, http.MethodGet, "/api/states", nil)
	if err != nil {
		return nil, err
	}
	var ss []State
	err = json.Unmarshal(b, &ss)
	return ss, err
}

func (c *Client) CallService(ctx context.Context, domain, service string, data map[string]any) error {
	_, err := c.do(ctx, http.MethodPost, fmt.Sprintf("/api/services/%s/%s", domain, service), data)
	return err
}

func (c *Client) FireEvent(ctx context.Context, event string, data map[string]any) error {
	_, err := c.do(ctx, http.MethodPost, "/api/events/"+event, data)
	return err
}

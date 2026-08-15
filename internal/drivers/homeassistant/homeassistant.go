// Package homeassistant talks to a Home Assistant instance over its REST API.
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

// Client calls the Home Assistant API.
type Client struct {
	base  string
	token string
	http  *http.Client
}

// New returns a client. The base URL falls back to whatever the probe found,
// and the token falls back to HASS_TOKEN so a long-lived credential need not be
// written into the graph file, which is meant to be shareable.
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
		// Naming the exact page matters: a long-lived token is minted in one
		// place in the UI and nowhere else, and hunting for it is the whole
		// friction of setting this up.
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

// do issues one API call through the shared HTTP client.
//
// Only the 401 is special-cased here: it is by far the most common failure and
// the generic body says nothing about what to actually do. Everything else is
// left to httpx, which is the point of having it.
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

// State is one entity's current state.
type State struct {
	EntityID   string         `json:"entity_id"`
	State      string         `json:"state"`
	Attributes map[string]any `json:"attributes"`
	LastseenAt string         `json:"last_changed"`
}

// Map converts a state to the object shape data wires carry.
func (s State) Map() map[string]any {
	return map[string]any{
		"entity_id":  s.EntityID,
		"state":      s.State,
		"attributes": s.Attributes,
		"changed":    s.LastseenAt,
	}
}

// State reads one entity.
func (c *Client) State(ctx context.Context, entityID string) (State, error) {
	var s State
	b, err := c.do(ctx, http.MethodGet, "/api/states/"+entityID, nil)
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(b, &s)
	return s, err
}

// States lists every entity.
func (c *Client) States(ctx context.Context) ([]State, error) {
	b, err := c.do(ctx, http.MethodGet, "/api/states", nil)
	if err != nil {
		return nil, err
	}
	var ss []State
	err = json.Unmarshal(b, &ss)
	return ss, err
}

// CallService invokes a service, for example light.turn_on.
func (c *Client) CallService(ctx context.Context, domain, service string, data map[string]any) error {
	_, err := c.do(ctx, http.MethodPost, fmt.Sprintf("/api/services/%s/%s", domain, service), data)
	return err
}

// FireEvent posts a custom event onto the Home Assistant bus.
func (c *Client) FireEvent(ctx context.Context, event string, data map[string]any) error {
	_, err := c.do(ctx, http.MethodPost, "/api/events/"+event, data)
	return err
}

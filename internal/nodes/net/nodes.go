// Package net registers nodes that talk to things over HTTP.
package net

import (
	"fmt"
	"strings"
	"time"

	"github.com/ludwig/loom/internal/drivers/httpx"
	"github.com/ludwig/loom/internal/probe"
	"github.com/ludwig/loom/internal/registry"
)

func action(id, name, desc string) registry.Port {
	return registry.Port{ID: id, Name: name, Desc: desc, Types: []registry.PortType{registry.TypeAction}}
}

// pick reads a setting from the wired input when present, otherwise from the
// node's own option, matching the convention the other packs use.
func pick(rc registry.RunCtx, id string) string {
	if v, err := rc.In(id); err == nil && strings.TrimSpace(v.String()) != "" {
		return strings.TrimSpace(v.String())
	}
	return strings.TrimSpace(rc.Opt(id).String())
}

// parseHeaders reads the "Name: value" lines the header option accepts.
func parseHeaders(s string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(s, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok {
			if k = strings.TrimSpace(k); k != "" {
				out[k] = strings.TrimSpace(v)
			}
		}
	}
	return out
}

func init() {
	registry.Register(&registry.NodeDef{
		Type:     "net.http",
		Name:     "HTTP Request",
		Category: "Network",
		Desc:     "Calls an HTTP endpoint and returns the status, body and decoded JSON.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "url", Name: "URL", Types: []registry.PortType{registry.TypeText}},
			{ID: "body", Name: "Body", Types: []registry.PortType{registry.TypeAny}},
		},
		Options: []registry.Option{
			{ID: "method", Name: "Method", Kind: registry.OptSelect, Default: "GET",
				Choices: []registry.Choice{
					{Value: "GET", Label: "GET"}, {Value: "POST", Label: "POST"},
					{Value: "PUT", Label: "PUT"}, {Value: "PATCH", Label: "PATCH"},
					{Value: "DELETE", Label: "DELETE"}, {Value: "HEAD", Label: "HEAD"},
				}},
			{ID: "url", Name: "URL", Kind: registry.OptText, Default: ""},
			{ID: "headers", Name: "Headers", Kind: registry.OptCode, Default: "",
				Desc: "One per line, as Name: value."},
			{ID: "body", Name: "Body", Kind: registry.OptCode, Default: ""},
			{ID: "token", Name: "Bearer Token", Kind: registry.OptSecret, Default: ""},
			{ID: "username", Name: "Basic User", Kind: registry.OptText, Default: ""},
			{ID: "password", Name: "Basic Password", Kind: registry.OptSecret, Default: ""},
			{ID: "timeout", Name: "Timeout (s)", Kind: registry.OptInt, Default: 30},
			{ID: "failOnError", Name: "Fail on non-2xx", Kind: registry.OptBool, Default: false,
				Desc: "Off by default so the graph can branch on the status itself."},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "status", Name: "Status", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "ok", Name: "OK", Types: []registry.PortType{registry.TypeBool}},
			{ID: "body", Name: "Body", Types: []registry.PortType{registry.TypeText}},
			{ID: "json", Name: "JSON", Types: []registry.PortType{registry.TypeAny}},
		},
		Run: func(rc registry.RunCtx) error {
			url := pick(rc, "url")
			if url == "" {
				return fmt.Errorf("no URL given")
			}

			body := rc.Opt("body").String()
			if v, err := rc.In("body"); err == nil && !v.IsNil() {
				body = v.String()
			}

			resp, err := httpx.Do(rc.Ctx(), httpx.Request{
				Method:   rc.Opt("method").String(),
				URL:      url,
				Headers:  parseHeaders(rc.Opt("headers").String()),
				Body:     []byte(body),
				Token:    rc.Opt("token").String(),
				Username: rc.Opt("username").String(),
				Password: rc.Opt("password").String(),
				Timeout:  time.Duration(rc.Opt("timeout").Int()) * time.Second,
			})
			if err != nil {
				return err
			}

			rc.Set("status", resp.Status)
			rc.Set("ok", resp.OK())
			rc.Set("body", resp.Text())
			rc.Set("json", resp.JSON())
			rc.Log("%s %s → %d", strings.ToUpper(rc.Opt("method").String()), url, resp.Status)

			// A 404 is an answer, not necessarily a failure, so branching on it
			// is the default and stopping the run is opt-in.
			if !resp.OK() && rc.Opt("failOnError").Bool() {
				return fmt.Errorf("http %d: %s", resp.Status, firstLine(resp.Text()))
			}
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "net.gotify",
		Name:     "Send Notification",
		Category: "Network",
		Desc:     "Pushes a message through Gotify.",
		Requires: []registry.Capability{registry.CapGotify},
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "message", Name: "Message", Types: []registry.PortType{registry.TypeAny}},
			{ID: "title", Name: "Title", Types: []registry.PortType{registry.TypeText}},
		},
		Options: []registry.Option{
			{ID: "title", Name: "Title", Kind: registry.OptText, Default: "loom"},
			{ID: "message", Name: "Message", Kind: registry.OptText, Default: ""},
			{ID: "priority", Name: "Priority", Kind: registry.OptInt, Default: 5,
				Desc: "0 is silent, 8 and above notifies loudly."},
			{ID: "token", Name: "App Token", Kind: registry.OptSecret, Default: "env:GOTIFY_TOKEN"},
			{ID: "server", Name: "Server", Kind: registry.OptText, Default: "",
				Desc: "Empty uses the Gotify found on this host."},
		},
		Outputs: []registry.Port{action("action", "Action", "Continues.")},
		Run: func(rc registry.RunCtx) error {
			base := rc.Opt("server").String()
			if base == "" {
				info := probe.Current()
				if !info.Gotify.Present {
					return fmt.Errorf("no Gotify server detected on this host")
				}
				base = info.Gotify.BaseURL
			}
			token := rc.Opt("token").String()
			if token == "" {
				return fmt.Errorf("no app token: set the node's token, or GOTIFY_TOKEN in the environment")
			}

			message := pick(rc, "message")
			if message == "" {
				return fmt.Errorf("nothing to send")
			}
			title := pick(rc, "title")

			payload := map[string]any{
				"title":    title,
				"message":  message,
				"priority": rc.Opt("priority").Int(),
			}

			rc.Audit("notify", map[string]any{"server": base, "title": title})
			err := httpx.JSONCall(rc.Ctx(), httpx.Request{
				Method: "POST",
				// The token goes in the query string: Gotify's app tokens are
				// not bearer credentials and it rejects them in that header.
				URL: strings.TrimRight(base, "/") + "/message?token=" + token,
			}, payload, nil)
			if err != nil {
				return err
			}

			rc.Log("notified: %s", message)
			return rc.Next("action")
		},
	})
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	if len(s) > 120 {
		return s[:120]
	}
	return s
}

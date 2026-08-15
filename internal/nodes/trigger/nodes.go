// Package trigger registers the nodes a graph can start from.
//
// A trigger is recognised structurally rather than by a flag: no action input,
// at least one action output, which is what registry.NodeDef.IsTrigger already
// tests. That means these nodes need no special support from the engine.
//
// Each one runs manually too. Pressing r in the editor fires the trigger with
// whatever its options describe, so a scheduled graph can be tried before it is
// left to run on its own, and a webhook graph can be tested without curl.
package trigger

import (
	"fmt"
	"strings"
	"time"

	"github.com/ludwig/loom/internal/registry"
)

func action(id, name, desc string) registry.Port {
	return registry.Port{ID: id, Name: name, Desc: desc, Types: []registry.PortType{registry.TypeAction}}
}

// Option ids the daemon reads to decide when to fire. They are named here so
// the scheduler and the node agree on one spelling.
const (
	OptMode     = "mode"
	OptEvery    = "seconds"
	OptAt       = "at"
	OptTopic    = "topic"
	OptPath     = "path"
	OptBroker   = "broker"
	OptUsername = "username"
	OptPassword = "password"
)

func init() {
	registry.Register(&registry.NodeDef{
		Type:     "trigger.schedule",
		Name:     "Schedule",
		Category: "Triggers",
		Desc:     "Fires on an interval, or once a day at a given time. Runs under `loom serve`.",
		Options: []registry.Option{
			{ID: OptMode, Name: "Mode", Kind: registry.OptSelect, Default: "interval",
				Choices: []registry.Choice{
					{Value: "interval", Label: "Every N seconds"},
					{Value: "daily", Label: "Daily at a time"},
				}},
			{ID: OptEvery, Name: "Every (s)", Kind: registry.OptInt, Default: 300},
			{ID: OptAt, Name: "At (HH:MM)", Kind: registry.OptText, Default: "09:00"},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Runs the graph."),
			{ID: "firedAt", Name: "Fired At", Types: []registry.PortType{registry.TypeText}},
		},
		Run: func(rc registry.RunCtx) error {
			// Seeded by the daemon; set here too so a manual run has a value.
			if v, _ := rc.In("firedAt"); v.IsNil() {
				rc.Set("firedAt", time.Now().Format(time.RFC3339))
			}
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "trigger.mqtt",
		Name:     "On MQTT Message",
		Category: "Triggers",
		Desc:     "Fires for each message on a topic. Runs under `loom serve`.",
		Requires: []registry.Capability{registry.CapMQTT},
		Options: []registry.Option{
			{ID: OptTopic, Name: "Topic", Kind: registry.OptText, Default: "loom/#"},
			{ID: OptBroker, Name: "Broker", Kind: registry.OptText, Default: "",
				Desc: "Empty uses the broker found on this host."},
			{ID: OptUsername, Name: "Username", Kind: registry.OptText, Default: ""},
			{ID: OptPassword, Name: "Password", Kind: registry.OptSecret, Default: ""},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Runs the graph."),
			{ID: "topic", Name: "Topic", Types: []registry.PortType{registry.TypeText}},
			{ID: "payload", Name: "Payload", Types: []registry.PortType{registry.TypeText}},
			{ID: "json", Name: "JSON", Types: []registry.PortType{registry.TypeAny}},
		},
		Run: func(rc registry.RunCtx) error {
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "trigger.webhook",
		Name:     "On Webhook",
		Category: "Triggers",
		Desc:     "Fires when something POSTs to its path. Runs under `loom serve`.",
		Options: []registry.Option{
			{ID: OptPath, Name: "Path", Kind: registry.OptText, Default: "/hooks/example",
				Desc: "Must start with a slash and be unique across the served graphs."},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Runs the graph."),
			{ID: "body", Name: "Body", Types: []registry.PortType{registry.TypeText}},
			{ID: "json", Name: "JSON", Types: []registry.PortType{registry.TypeAny}},
			{ID: "query", Name: "Query", Types: []registry.PortType{registry.TypeObject}},
			{ID: "method", Name: "Method", Types: []registry.PortType{registry.TypeText}},
		},
		Run: func(rc registry.RunCtx) error {
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "trigger.file",
		Name:     "On File Change",
		Category: "Triggers",
		Desc:     "Fires when a file's modification time changes. Runs under `loom serve`.",
		Options: []registry.Option{
			{ID: OptPath, Name: "Path", Kind: registry.OptText, Default: ""},
			{ID: OptEvery, Name: "Check Every (s)", Kind: registry.OptInt, Default: 30},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Runs the graph."),
			{ID: "path", Name: "Path", Types: []registry.PortType{registry.TypeText}},
			{ID: "content", Name: "Content", Types: []registry.PortType{registry.TypeText}},
		},
		Run: func(rc registry.RunCtx) error {
			if v, _ := rc.In("path"); v.IsNil() {
				rc.Set("path", rc.Opt(OptPath).String())
			}
			return rc.Next("action")
		},
	})
}

// NextFire returns when an interval or daily schedule should next run.
//
// Split out from the daemon so the arithmetic can be tested without waiting for
// real time to pass, which is the only way to have any confidence in a daily
// schedule at all.
func NextFire(mode string, every int, at string, now time.Time) (time.Time, error) {
	switch mode {
	case "daily":
		hh, mm, err := parseHHMM(at)
		if err != nil {
			return time.Time{}, err
		}
		next := time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, now.Location())
		if !next.After(now) {
			next = next.AddDate(0, 0, 1)
		}
		return next, nil

	default:
		if every <= 0 {
			return time.Time{}, fmt.Errorf("interval must be at least one second")
		}
		return now.Add(time.Duration(every) * time.Second), nil
	}
}

func parseHHMM(s string) (int, int, error) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok {
		return 0, 0, fmt.Errorf("time %q must be written as HH:MM", s)
	}
	var hh, mm int
	if _, err := fmt.Sscanf(h, "%d", &hh); err != nil {
		return 0, 0, fmt.Errorf("time %q must be written as HH:MM", s)
	}
	if _, err := fmt.Sscanf(m, "%d", &mm); err != nil {
		return 0, 0, fmt.Errorf("time %q must be written as HH:MM", s)
	}
	if hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, 0, fmt.Errorf("time %q is not a real time of day", s)
	}
	return hh, mm, nil
}

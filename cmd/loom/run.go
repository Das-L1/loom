package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/ludwig/loom/internal/engine"
	"github.com/ludwig/loom/internal/graph"
	"github.com/ludwig/loom/internal/probe"
	"github.com/ludwig/loom/internal/registry"
)

// runGraph executes a graph without opening the editor.
//
// This is what makes a saved graph useful from cron or a systemd timer, and it
// is also the only way to exercise a graph end to end in a test: driving the
// TUI to press "r" proves nothing that this does not.
func runGraph(ctx context.Context, path, startArg string, asJSON bool) error {
	doc, err := graph.Load(path)
	if err != nil {
		return err
	}
	ws := doc.Current()

	info := probe.Scan(ctx)
	probe.SetCurrent(info)

	audit, err := engine.OpenAudit(engine.DefaultAuditPath())
	if err != nil {
		fmt.Fprintln(os.Stderr, "loom: audit trail unavailable:", err)
	}
	defer audit.Close()

	start, err := resolveStart(ws, startArg)
	if err != nil {
		return err
	}

	runner := engine.New(ws, info.Caps, audit)
	if _, err := runner.Start(ctx, start); err != nil {
		return err
	}

	// With -json, stdout carries the machine-readable result and nothing else;
	// progress goes to stderr so a caller can pipe one without the other.
	progress := os.Stdout
	if asJSON {
		progress = os.Stderr
	}

	for {
		select {
		case ev := <-runner.Events():
			switch e := ev.(type) {
			case engine.NodeStarted:
				fmt.Fprintf(progress, "  → %s\n", label(ws, e.Node))
			case engine.LogLine:
				fmt.Fprintf(progress, "    %s: %s\n", label(ws, e.Node), e.Text)
			case engine.NodeFinished:
				if e.Err != nil {
					fmt.Fprintf(progress, "  ✗ %s: %v\n", label(ws, e.Node), e.Err)
				}
			case engine.RunFinished:
				if asJSON {
					if err := emitJSON(e); err != nil {
						return err
					}
				} else {
					for k, v := range e.Results {
						fmt.Printf("  %s = %v\n", k, v)
					}
				}
				if e.Err != nil {
					return fmt.Errorf("run failed after %s: %w", e.Duration.Round(time.Millisecond), e.Err)
				}
				fmt.Fprintf(progress, "run finished in %s\n", e.Duration.Round(time.Millisecond))
				return nil
			}
		case <-ctx.Done():
			runner.Cancel()
			return ctx.Err()
		}
	}
}

// emitJSON writes the run's outcome as a single object, so a caller can test
// `.ok` and read `.results` without parsing the progress text.
func emitJSON(e engine.RunFinished) error {
	payload := map[string]any{
		"ok":         e.Err == nil,
		"durationMs": e.Duration.Milliseconds(),
		"results":    e.Results,
	}
	if payload["results"] == nil {
		payload["results"] = map[string]any{}
	}
	if e.Err != nil {
		payload["error"] = e.Err.Error()
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(payload)
}

// resolveStart picks the node to begin from: an explicit id, the sole trigger,
// or an error naming the candidates rather than guessing between them.
func resolveStart(ws *graph.Workspace, arg string) (graph.NodeID, error) {
	if arg != "" {
		if ws.Node(graph.NodeID(arg)) == nil {
			return "", fmt.Errorf("no node with id %q in this graph", arg)
		}
		return graph.NodeID(arg), nil
	}

	triggers := engine.Triggers(ws)
	switch len(triggers) {
	case 0:
		return "", fmt.Errorf("graph has no trigger node; pass -node with a node id")
	case 1:
		return triggers[0].ID, nil
	}

	var names []string
	for _, t := range triggers {
		names = append(names, fmt.Sprintf("%s (%s)", t.ID, label(ws, t.ID)))
	}
	return "", fmt.Errorf("graph has several triggers, pass -node with one of: %s", strings.Join(names, ", "))
}

func label(ws *graph.Workspace, id graph.NodeID) string {
	n := ws.Node(id)
	if n == nil {
		return string(id)
	}
	if n.Title != "" {
		return n.Title
	}
	if def, ok := registry.Get(n.Type); ok {
		return def.Name
	}
	return n.Type
}

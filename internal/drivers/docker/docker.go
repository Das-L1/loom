// Package docker drives a Docker daemon through its CLI.
//
// The daemon is not necessarily local: on a Proxmox node it typically lives
// inside a container, so commands are prefixed with `pct exec` when that is
// where the probe found it. Wrapping the CLI rather than the HTTP API keeps
// that indirection to a single line and avoids reimplementing the client.
package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ludwig/loom/internal/drivers/hostexec"
	"github.com/ludwig/loom/internal/probe"
)

// Container is one container as reported by `docker ps`.
type Container struct {
	ID     string `json:"ID"`
	Names  string `json:"Names"`
	Image  string `json:"Image"`
	State  string `json:"State"`
	Status string `json:"Status"`
	Ports  string `json:"Ports"`
}

// Map converts a container to the object shape data wires carry.
func (c Container) Map() map[string]any {
	return map[string]any{
		"id": c.ID, "name": c.Names, "image": c.Image,
		"state": c.State, "status": c.Status, "ports": c.Ports,
	}
}

// Client issues docker commands over whichever transport the probe found.
type Client struct {
	target probe.DockerTarget
}

// New returns a client for the first reachable daemon, or an error explaining
// that none was found.
func New() (*Client, error) {
	info := probe.Current()
	if !info.Docker.Present || len(info.Docker.Targets) == 0 {
		return nil, fmt.Errorf("no Docker daemon detected on this host")
	}
	return &Client{target: info.Docker.Targets[0]}, nil
}

// Target reports which daemon this client talks to, for log messages.
func (c *Client) Target() string {
	if c.target.Kind == "pct" {
		return fmt.Sprintf("container %d", c.target.CTID)
	}
	return c.target.Kind + " " + c.target.Addr
}

// argv builds the command line for the chosen transport.
func (c *Client) argv(args ...string) (string, []string) {
	if c.target.Kind == "pct" {
		return "pct", append([]string{"exec", strconv.Itoa(c.target.CTID), "--", "docker"}, args...)
	}
	return "docker", args
}

func (c *Client) run(ctx context.Context, args ...string) (string, error) {
	name, full := c.argv(args...)
	return hostexec.Run(ctx, name, full...)
}

// List returns containers, optionally including stopped ones.
func (c *Client) List(ctx context.Context, all bool) ([]Container, error) {
	args := []string{"ps", "--format", "{{json .}}"}
	if all {
		args = append(args, "-a")
	}
	out, err := c.run(ctx, args...)
	if err != nil {
		return nil, err
	}

	// `docker ps --format {{json .}}` emits one JSON object per line rather
	// than a JSON array, so it is decoded line by line.
	var cts []Container
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ct Container
		if err := json.Unmarshal([]byte(line), &ct); err != nil {
			continue
		}
		cts = append(cts, ct)
	}
	return cts, nil
}

// Start starts an existing container.
func (c *Client) Start(ctx context.Context, name string) error {
	_, err := c.run(ctx, "start", name)
	return err
}

// Stop stops a running container.
func (c *Client) Stop(ctx context.Context, name string) error {
	_, err := c.run(ctx, "stop", name)
	return err
}

// Restart restarts a container.
func (c *Client) Restart(ctx context.Context, name string) error {
	_, err := c.run(ctx, "restart", name)
	return err
}

// Remove deletes a container, optionally forcing it while running.
func (c *Client) Remove(ctx context.Context, name string, force bool) error {
	args := []string{"rm"}
	if force {
		args = append(args, "-f")
	}
	_, err := c.run(ctx, append(args, name)...)
	return err
}

// Logs returns the last n lines of a container's logs.
func (c *Client) Logs(ctx context.Context, name string, tail int) (string, error) {
	// Docker writes logs to stderr as well as stdout, and hostexec folds
	// stderr into the error on failure, so a successful call is required for
	// the output to be meaningful here.
	return c.run(ctx, "logs", "--tail", strconv.Itoa(tail), name)
}

// Pull fetches an image.
//
// Image pulls routinely outlast the default command timeout -- the Home
// Assistant image alone is well over a gigabyte -- so this one call gets a
// much longer budget.
func (c *Client) Pull(ctx context.Context, image string) error {
	name, args := c.argv("pull", image)
	_, err := hostexec.RunTimeout(ctx, 20*time.Minute, name, args...)
	return err
}

// Run creates and starts a container.
func (c *Client) Run(ctx context.Context, name, image string, volumes, ports, env []string, restart string) (string, error) {
	args := []string{"run", "-d"}
	if name != "" {
		args = append(args, "--name", name)
	}
	if restart != "" && restart != "no" {
		args = append(args, "--restart", restart)
	}
	for _, v := range volumes {
		if v = strings.TrimSpace(v); v != "" {
			args = append(args, "-v", v)
		}
	}
	for _, p := range ports {
		if p = strings.TrimSpace(p); p != "" {
			args = append(args, "-p", p)
		}
	}
	for _, e := range env {
		if e = strings.TrimSpace(e); e != "" {
			args = append(args, "-e", e)
		}
	}
	args = append(args, image)
	return c.run(ctx, args...)
}

// Exec runs a command inside a container.
func (c *Client) Exec(ctx context.Context, name string, args ...string) (string, error) {
	full := append([]string{"exec", name}, args...)
	return c.run(ctx, full...)
}

// Stats returns one container's current resource use as a JSON line.
//
// --no-stream is what makes this answerable: without it docker streams updates
// forever and the node would never finish.
func (c *Client) Stats(ctx context.Context, name string) (string, error) {
	return c.run(ctx, "stats", "--no-stream", "--format", "{{json .}}", name)
}

// Inspect returns the raw inspect object for a container.
func (c *Client) Inspect(ctx context.Context, name string) (map[string]any, error) {
	out, err := c.run(ctx, "inspect", name)
	if err != nil {
		return nil, err
	}
	var objs []map[string]any
	if err := json.Unmarshal([]byte(out), &objs); err != nil {
		return nil, err
	}
	if len(objs) == 0 {
		return nil, fmt.Errorf("no such container %q", name)
	}
	return objs[0], nil
}

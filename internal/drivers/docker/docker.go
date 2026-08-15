package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Das-L1/loom/internal/drivers/hostexec"
	"github.com/Das-L1/loom/internal/probe"
)

type Container struct {
	ID     string `json:"ID"`
	Names  string `json:"Names"`
	Image  string `json:"Image"`
	State  string `json:"State"`
	Status string `json:"Status"`
	Ports  string `json:"Ports"`
}

func (c Container) Map() map[string]any {
	return map[string]any{
		"id": c.ID, "name": c.Names, "image": c.Image,
		"state": c.State, "status": c.Status, "ports": c.Ports,
	}
}

type Client struct {
	target probe.DockerTarget
}

func New() (*Client, error) {
	info := probe.Current()
	if !info.Docker.Present || len(info.Docker.Targets) == 0 {
		return nil, fmt.Errorf("no Docker daemon detected on this host")
	}
	return &Client{target: info.Docker.Targets[0]}, nil
}

func (c *Client) Target() string {
	if c.target.Kind == "pct" {
		return fmt.Sprintf("container %d", c.target.CTID)
	}
	return c.target.Kind + " " + c.target.Addr
}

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

func (c *Client) List(ctx context.Context, all bool) ([]Container, error) {
	args := []string{"ps", "--format", "{{json .}}"}
	if all {
		args = append(args, "-a")
	}
	out, err := c.run(ctx, args...)
	if err != nil {
		return nil, err
	}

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

func (c *Client) Start(ctx context.Context, name string) error {
	_, err := c.run(ctx, "start", name)
	return err
}

func (c *Client) Stop(ctx context.Context, name string) error {
	_, err := c.run(ctx, "stop", name)
	return err
}

func (c *Client) Restart(ctx context.Context, name string) error {
	_, err := c.run(ctx, "restart", name)
	return err
}

func (c *Client) Remove(ctx context.Context, name string, force bool) error {
	args := []string{"rm"}
	if force {
		args = append(args, "-f")
	}
	_, err := c.run(ctx, append(args, name)...)
	return err
}

func (c *Client) Logs(ctx context.Context, name string, tail int) (string, error) {
	return c.run(ctx, "logs", "--tail", strconv.Itoa(tail), name)
}

func (c *Client) Pull(ctx context.Context, image string) error {
	name, args := c.argv("pull", image)
	_, err := hostexec.RunTimeout(ctx, 20*time.Minute, name, args...)
	return err
}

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

func (c *Client) Exec(ctx context.Context, name string, args ...string) (string, error) {
	full := append([]string{"exec", name}, args...)
	return c.run(ctx, full...)
}

func (c *Client) Stats(ctx context.Context, name string) (string, error) {
	return c.run(ctx, "stats", "--no-stream", "--format", "{{json .}}", name)
}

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

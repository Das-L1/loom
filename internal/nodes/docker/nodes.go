// Package docker registers nodes for container lifecycle, volume mapping and
// log routing.
package docker

import (
	"context"
	"fmt"
	"sort"
	"strings"

	dk "github.com/ludwig/loom/internal/drivers/docker"
	"github.com/ludwig/loom/internal/registry"
)

func action(id, name, desc string) registry.Port {
	return registry.Port{ID: id, Name: name, Desc: desc, Types: []registry.PortType{registry.TypeAction}}
}

// containerName resolves the target from a wired value or the node's option.
func containerName(rc registry.RunCtx) (string, error) {
	if v, err := rc.In("container"); err == nil && strings.TrimSpace(v.String()) != "" {
		return strings.TrimSpace(v.String()), nil
	}
	name := strings.TrimSpace(rc.Opt("container").String())
	if name == "" {
		return "", fmt.Errorf("no container specified")
	}
	return name, nil
}

func nameInputs() []registry.Port {
	return []registry.Port{
		action("action", "Action", "Executes this node."),
		{ID: "container", Name: "Container", Types: []registry.PortType{registry.TypeText}},
	}
}

func nameOptions() []registry.Option {
	return []registry.Option{{
		ID: "container", Name: "Container", Kind: registry.OptCombo, Default: "",
		DynamicChoices: containerChoices,
	}}
}

// containerChoices lists what the daemon is actually hosting, including stopped
// containers, since starting one is the commonest reason to reach for this.
func containerChoices(ctx context.Context) []registry.Choice {
	c, err := dk.New()
	if err != nil {
		return nil
	}
	cts, err := c.List(ctx, true)
	if err != nil {
		return nil
	}
	sort.Slice(cts, func(i, j int) bool { return cts[i].Names < cts[j].Names })

	out := make([]registry.Choice, 0, len(cts))
	for _, ct := range cts {
		out = append(out, registry.Choice{
			Value: ct.Names,
			Label: ct.Names + " (" + ct.State + ")",
		})
	}
	return out
}

// lifecycle builds the start/stop/restart nodes, which differ only in the
// method they call and the word they record.
func lifecycle(typ, name, desc, verb string, fn func(*dk.Client, registry.RunCtx, string) error) *registry.NodeDef {
	return &registry.NodeDef{
		Type:     typ,
		Name:     name,
		Category: "Docker",
		Desc:     desc,
		Requires: []registry.Capability{registry.CapDocker},
		Inputs:   nameInputs(),
		Options:  nameOptions(),
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "container", Name: "Container", Types: []registry.PortType{registry.TypeText}},
		},
		Run: func(rc registry.RunCtx) error {
			c, err := dk.New()
			if err != nil {
				return err
			}
			target, err := containerName(rc)
			if err != nil {
				return err
			}
			rc.Audit(verb, map[string]any{"container": target, "daemon": c.Target()})
			if err := fn(c, rc, target); err != nil {
				return err
			}
			rc.Log("%s %s on %s", verb, target, c.Target())
			rc.Set("container", target)
			return rc.Next("action")
		},
	}
}

func init() {
	registry.Register(lifecycle("docker.start", "Start Container", "Starts an existing container.", "start",
		func(c *dk.Client, rc registry.RunCtx, n string) error { return c.Start(rc.Ctx(), n) }))

	registry.Register(lifecycle("docker.stop", "Stop Container", "Stops a running container.", "stop",
		func(c *dk.Client, rc registry.RunCtx, n string) error { return c.Stop(rc.Ctx(), n) }))

	registry.Register(lifecycle("docker.restart", "Restart Container", "Restarts a container.", "restart",
		func(c *dk.Client, rc registry.RunCtx, n string) error { return c.Restart(rc.Ctx(), n) }))

	registry.Register(&registry.NodeDef{
		Type:     "docker.list",
		Name:     "List Containers",
		Category: "Docker",
		Desc:     "Lists containers as objects.",
		Requires: []registry.Capability{registry.CapDocker},
		Options: []registry.Option{
			{ID: "all", Name: "Include Stopped", Kind: registry.OptBool, Default: true},
		},
		Outputs: []registry.Port{
			{ID: "containers", Name: "Containers", Types: []registry.PortType{registry.TypeList}},
			{ID: "count", Name: "Count", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			c, err := dk.New()
			if err != nil {
				return err
			}
			cts, err := c.List(rc.Ctx(), rc.Opt("all").Bool())
			if err != nil {
				return err
			}
			out := make([]any, len(cts))
			for i, ct := range cts {
				out[i] = ct.Map()
			}
			rc.Set("containers", out)
			rc.Set("count", len(out))
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "docker.logs",
		Name:     "Container Logs",
		Category: "Docker",
		Desc:     "Reads the tail of a container's logs.",
		Requires: []registry.Capability{registry.CapDocker},
		Inputs:   nameInputs(),
		Options: append(nameOptions(),
			registry.Option{ID: "tail", Name: "Lines", Kind: registry.OptInt, Default: 50}),
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "logs", Name: "Logs", Types: []registry.PortType{registry.TypeText}},
			{ID: "lines", Name: "Lines", Types: []registry.PortType{registry.TypeList}},
		},
		Run: func(rc registry.RunCtx) error {
			c, err := dk.New()
			if err != nil {
				return err
			}
			target, err := containerName(rc)
			if err != nil {
				return err
			}
			logs, err := c.Logs(rc.Ctx(), target, int(rc.Opt("tail").Int()))
			if err != nil {
				return err
			}
			rc.Set("logs", logs)

			// Also offered as a list so log routing can loop over lines and
			// filter them without a text-splitting node in between.
			var lines []any
			for _, l := range strings.Split(logs, "\n") {
				if strings.TrimSpace(l) != "" {
					lines = append(lines, l)
				}
			}
			rc.Set("lines", lines)
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "docker.run",
		Name:     "Run Container",
		Category: "Docker",
		Desc:     "Creates and starts a container with volume and port mappings.",
		Requires: []registry.Capability{registry.CapDocker},
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "image", Name: "Image", Types: []registry.PortType{registry.TypeText}},
		},
		Options: []registry.Option{
			{ID: "name", Name: "Name", Kind: registry.OptText, Default: ""},
			{ID: "image", Name: "Image", Kind: registry.OptText, Default: "alpine:latest"},
			{ID: "volumes", Name: "Volumes", Kind: registry.OptText, Default: "",
				Desc: "Comma separated host:container pairs."},
			{ID: "ports", Name: "Ports", Kind: registry.OptText, Default: "",
				Desc: "Comma separated host:container pairs."},
			{ID: "env", Name: "Environment", Kind: registry.OptText, Default: "",
				Desc: "Comma separated KEY=value pairs."},
			{ID: "restart", Name: "Restart Policy", Kind: registry.OptSelect, Default: "unless-stopped",
				Choices: []registry.Choice{
					{Value: "no", Label: "No"},
					{Value: "unless-stopped", Label: "Unless Stopped"},
					{Value: "always", Label: "Always"},
					{Value: "on-failure", Label: "On Failure"},
				}},
			{ID: "pull", Name: "Pull First", Kind: registry.OptBool, Default: false},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "id", Name: "Container ID", Types: []registry.PortType{registry.TypeText}},
		},
		Run: func(rc registry.RunCtx) error {
			c, err := dk.New()
			if err != nil {
				return err
			}
			image := rc.Opt("image").String()
			if v, err := rc.In("image"); err == nil && v.String() != "" {
				image = v.String()
			}
			if strings.TrimSpace(image) == "" {
				return fmt.Errorf("no image specified")
			}

			if rc.Opt("pull").Bool() {
				rc.Log("pulling %s", image)
				rc.Audit("pull", map[string]any{"image": image})
				if err := c.Pull(rc.Ctx(), image); err != nil {
					return err
				}
			}

			name := rc.Opt("name").String()
			rc.Audit("run", map[string]any{
				"name": name, "image": image,
				"volumes": rc.Opt("volumes").String(),
				"ports":   rc.Opt("ports").String(),
			})

			id, err := c.Run(rc.Ctx(), name, image,
				splitList(rc.Opt("volumes").String()),
				splitList(rc.Opt("ports").String()),
				splitList(rc.Opt("env").String()),
				rc.Opt("restart").String())
			if err != nil {
				return err
			}
			rc.Log("started %s from %s", shortID(id), image)
			rc.Set("id", id)
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "docker.remove",
		Name:     "Remove Container",
		Category: "Docker",
		Desc:     "Deletes a container.",
		Requires: []registry.Capability{registry.CapDocker},
		Inputs:   nameInputs(),
		Options: append(nameOptions(),
			registry.Option{ID: "force", Name: "Force", Kind: registry.OptBool, Default: false}),
		Outputs: []registry.Port{action("action", "Action", "Continues.")},
		Run: func(rc registry.RunCtx) error {
			c, err := dk.New()
			if err != nil {
				return err
			}
			target, err := containerName(rc)
			if err != nil {
				return err
			}
			force := rc.Opt("force").Bool()
			rc.Audit("remove", map[string]any{"container": target, "force": force})
			if err := c.Remove(rc.Ctx(), target, force); err != nil {
				return err
			}
			rc.Log("removed %s", target)
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "docker.inspect",
		Name:     "Inspect Container",
		Category: "Docker",
		Desc:     "Reads a container's full configuration as an object.",
		Requires: []registry.Capability{registry.CapDocker},
		Inputs: []registry.Port{
			{ID: "container", Name: "Container", Types: []registry.PortType{registry.TypeText}},
		},
		Options: nameOptions(),
		Outputs: []registry.Port{
			{ID: "info", Name: "Info", Types: []registry.PortType{registry.TypeObject}},
		},
		Run: func(rc registry.RunCtx) error {
			c, err := dk.New()
			if err != nil {
				return err
			}
			target, err := containerName(rc)
			if err != nil {
				return err
			}
			obj, err := c.Inspect(rc.Ctx(), target)
			if err != nil {
				return err
			}
			rc.Set("info", obj)
			return nil
		},
	})
}

func splitList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := parts[:0]
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func shortID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

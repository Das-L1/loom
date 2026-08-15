package docker

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	dk "github.com/ludwig/loom/internal/drivers/docker"
	"github.com/ludwig/loom/internal/registry"
)

func init() {
	registry.Register(&registry.NodeDef{
		Type:     "docker.exec",
		Name:     "Run In Container",
		Category: "Docker",
		Desc:     "Runs a command inside a running container and captures its output.",
		Requires: []registry.Capability{registry.CapDocker},
		Inputs: append(nameInputs(),
			registry.Port{ID: "command", Name: "Command", Types: []registry.PortType{registry.TypeText}}),
		Options: append(nameOptions(),
			registry.Option{ID: "command", Name: "Command", Kind: registry.OptCode, Default: ""},
			registry.Option{ID: "failOnError", Name: "Fail on non-zero exit", Kind: registry.OptBool, Default: true}),
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "output", Name: "Output", Types: []registry.PortType{registry.TypeText}},
			{ID: "lines", Name: "Lines", Types: []registry.PortType{registry.TypeList}},
			{ID: "ok", Name: "OK", Types: []registry.PortType{registry.TypeBool}},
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

			cmd := rc.Opt("command").String()
			if v, err := rc.In("command"); err == nil && strings.TrimSpace(v.String()) != "" {
				cmd = v.String()
			}
			if strings.TrimSpace(cmd) == "" {
				return fmt.Errorf("no command given")
			}

			rc.Audit("exec", map[string]any{"container": target, "command": cmd})

			// Through a shell, so pipes and redirection work as written. The
			// container needs one; most images have /bin/sh even when they
			// have nothing else.
			out, execErr := c.Exec(rc.Ctx(), target, "sh", "-c", cmd)

			rc.Set("output", out)
			rc.Set("ok", execErr == nil)
			var lines []any
			for _, l := range strings.Split(out, "\n") {
				if strings.TrimSpace(l) != "" {
					lines = append(lines, l)
				}
			}
			rc.Set("lines", lines)

			if execErr != nil {
				if rc.Opt("failOnError").Bool() {
					return execErr
				}
				rc.Log("command failed: %v", execErr)
			}
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "docker.stats",
		Name:     "Container Stats",
		Category: "Docker",
		Desc:     "Reads a container's current CPU and memory use.",
		Requires: []registry.Capability{registry.CapDocker},
		Inputs:   nameInputs(),
		Options:  nameOptions(),
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "cpuPercent", Name: "CPU %", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "memPercent", Name: "Memory %", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "memUsage", Name: "Memory", Types: []registry.PortType{registry.TypeText}},
			{ID: "stats", Name: "Stats", Types: []registry.PortType{registry.TypeObject}},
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

			raw, err := c.Stats(rc.Ctx(), target)
			if err != nil {
				return err
			}

			var s struct {
				CPUPerc  string `json:"CPUPerc"`
				MemPerc  string `json:"MemPerc"`
				MemUsage string `json:"MemUsage"`
				Name     string `json:"Name"`
			}
			if err := json.Unmarshal([]byte(raw), &s); err != nil {
				return fmt.Errorf("unexpected stats output: %w", err)
			}

			rc.Set("cpuPercent", percent(s.CPUPerc))
			rc.Set("memPercent", percent(s.MemPerc))
			rc.Set("memUsage", s.MemUsage)
			rc.Set("stats", map[string]any{
				"name": s.Name, "cpu": s.CPUPerc, "memory": s.MemUsage, "memoryPercent": s.MemPerc,
			})
			rc.Log("%s: cpu %s, memory %s", target, s.CPUPerc, s.MemUsage)
			return rc.Next("action")
		},
	})
}

// percent turns docker's "1.23%" into a number.
func percent(s string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(s), "%"), 64)
	if err != nil {
		return 0
	}
	return v
}

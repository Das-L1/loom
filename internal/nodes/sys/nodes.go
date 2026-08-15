// Package sys registers nodes that inspect and control the host itself.
package sys

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/ludwig/loom/internal/drivers/hostexec"
	"github.com/ludwig/loom/internal/registry"
)

func action(id, name, desc string) registry.Port {
	return registry.Port{ID: id, Name: name, Desc: desc, Types: []registry.PortType{registry.TypeAction}}
}

func init() {
	registry.Register(&registry.NodeDef{
		Type:     "sys.disk",
		Name:     "Disk Usage",
		Category: "System",
		Desc:     "Reports mounted filesystems and how full they are.",
		Inputs:   []registry.Port{action("action", "Action", "Executes this node.")},
		Options: []registry.Option{
			{ID: "path", Name: "Path", Kind: registry.OptText, Default: "",
				Desc: "Empty reports every local filesystem."},
			{ID: "warnAt", Name: "Warn Above %", Kind: registry.OptInt, Default: 90},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "filesystems", Name: "Filesystems", Types: []registry.PortType{registry.TypeList}},
			{ID: "worstPercent", Name: "Fullest %", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "worstPath", Name: "Fullest Path", Types: []registry.PortType{registry.TypeText}},
			{ID: "overThreshold", Name: "Over Threshold", Types: []registry.PortType{registry.TypeBool}},
		},
		Run: func(rc registry.RunCtx) error {
			args := []string{"-P", "-k", "--local"}
			if p := strings.TrimSpace(rc.Opt("path").String()); p != "" {
				args = []string{"-P", "-k", p}
			}
			out, err := hostexec.Run(rc.Ctx(), "df", args...)
			if err != nil {
				return err
			}

			var list []any
			worst, worstPath := 0.0, ""
			for i, line := range strings.Split(out, "\n") {
				if i == 0 {
					continue // header
				}
				f := strings.Fields(line)
				if len(f) < 6 {
					continue
				}
				// Skip pseudo-filesystems, which are always either empty or
				// full and say nothing about the host's health.
				if strings.HasPrefix(f[0], "tmpfs") || strings.HasPrefix(f[0], "devtmpfs") {
					continue
				}
				total, _ := strconv.ParseFloat(f[1], 64)
				used, _ := strconv.ParseFloat(f[2], 64)
				avail, _ := strconv.ParseFloat(f[3], 64)
				pct := 0.0
				if total > 0 {
					// Rounded at the source: a percentage carried at full
					// float precision reads as 42.77664735184894 wherever it
					// lands, and no part of "how full is the disk" needs that.
					pct = math.Round(used/total*1000) / 10
				}
				if pct > worst {
					worst, worstPath = pct, f[5]
				}
				list = append(list, map[string]any{
					"filesystem": f[0],
					"mount":      f[5],
					"totalKB":    total,
					"usedKB":     used,
					"availKB":    avail,
					"percent":    pct,
				})
			}

			rc.Set("filesystems", list)
			rc.Set("worstPercent", worst)
			rc.Set("worstPath", worstPath)
			rc.Set("overThreshold", worst > float64(rc.Opt("warnAt").Int()))
			rc.Log("fullest: %s at %.0f%%", worstPath, worst)
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "sys.service",
		Name:     "Systemd Service",
		Category: "System",
		Desc:     "Reads or changes a systemd unit's state.",
		Requires: []registry.Capability{registry.CapSystemd},
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "unit", Name: "Unit", Types: []registry.PortType{registry.TypeText}},
		},
		Options: []registry.Option{
			{ID: "unit", Name: "Unit", Kind: registry.OptText, Default: ""},
			{ID: "op", Name: "Operation", Kind: registry.OptSelect, Default: "status",
				Choices: []registry.Choice{
					{Value: "status", Label: "Read status"},
					{Value: "start", Label: "Start"},
					{Value: "stop", Label: "Stop"},
					{Value: "restart", Label: "Restart"},
					{Value: "reload", Label: "Reload"},
				}},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "active", Name: "Is Active", Types: []registry.PortType{registry.TypeBool}},
			{ID: "state", Name: "State", Types: []registry.PortType{registry.TypeText}},
		},
		Run: func(rc registry.RunCtx) error {
			unit := strings.TrimSpace(rc.Opt("unit").String())
			if v, err := rc.In("unit"); err == nil && strings.TrimSpace(v.String()) != "" {
				unit = strings.TrimSpace(v.String())
			}
			if unit == "" {
				return fmt.Errorf("no unit given")
			}

			op := rc.Opt("op").String()
			if op != "status" {
				rc.Audit("systemctl-"+op, map[string]any{"unit": unit})
				if _, err := hostexec.Run(rc.Ctx(), "systemctl", op, unit); err != nil {
					return err
				}
				rc.Log("%s %s", op, unit)
			}

			// is-active exits non-zero for an inactive unit, which is an answer
			// rather than a failure, so the error is folded into the state.
			state, err := hostexec.Run(rc.Ctx(), "systemctl", "is-active", unit)
			if err != nil && state == "" {
				state = "unknown"
			}
			rc.Set("state", state)
			rc.Set("active", state == "active")
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "sys.command",
		Name:     "Run Command",
		Category: "System",
		Desc:     "Runs a shell command on this host and captures its output.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "command", Name: "Command", Types: []registry.PortType{registry.TypeText}},
		},
		Options: []registry.Option{
			{ID: "command", Name: "Command", Kind: registry.OptCode, Default: ""},
			{ID: "failOnError", Name: "Fail on non-zero exit", Kind: registry.OptBool, Default: true},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "output", Name: "Output", Types: []registry.PortType{registry.TypeText}},
			{ID: "lines", Name: "Lines", Types: []registry.PortType{registry.TypeList}},
			{ID: "ok", Name: "OK", Types: []registry.PortType{registry.TypeBool}},
		},
		Run: func(rc registry.RunCtx) error {
			cmd := rc.Opt("command").String()
			if v, err := rc.In("command"); err == nil && strings.TrimSpace(v.String()) != "" {
				cmd = v.String()
			}
			if strings.TrimSpace(cmd) == "" {
				return fmt.Errorf("no command given")
			}

			rc.Audit("shell", map[string]any{"command": cmd})
			out, err := hostexec.Run(rc.Ctx(), "sh", "-c", cmd)

			rc.Set("output", out)
			rc.Set("ok", err == nil)
			var lines []any
			for _, l := range strings.Split(out, "\n") {
				if strings.TrimSpace(l) != "" {
					lines = append(lines, l)
				}
			}
			rc.Set("lines", lines)

			if err != nil {
				if rc.Opt("failOnError").Bool() {
					return err
				}
				rc.Log("command failed: %v", err)
			}
			return rc.Next("action")
		},
	})
}

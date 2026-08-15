package proxmox

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ludwig/loom/internal/drivers/hostexec"
	px "github.com/ludwig/loom/internal/drivers/proxmox"
	"github.com/ludwig/loom/internal/registry"
)

func init() {
	registry.Register(&registry.NodeDef{
		Type:     "proxmox.backup",
		Name:     "Backup Guest",
		Category: "Proxmox",
		Desc:     "Runs vzdump over a container or VM.",
		Requires: []registry.Capability{registry.CapProxmox},
		Inputs:   vmidPorts(),
		Options: []registry.Option{
			guestOption("Guest"),
			{ID: "storage", Name: "Storage", Kind: registry.OptCombo, Default: "local",
				DynamicChoices: storageChoices},
			{ID: "mode", Name: "Mode", Kind: registry.OptSelect, Default: "snapshot",
				Choices: []registry.Choice{
					{Value: "snapshot", Label: "Snapshot (no downtime)"},
					{Value: "suspend", Label: "Suspend"},
					{Value: "stop", Label: "Stop"},
				}},
			{ID: "compress", Name: "Compression", Kind: registry.OptSelect, Default: "zstd",
				Choices: []registry.Choice{
					{Value: "zstd", Label: "zstd"},
					{Value: "gzip", Label: "gzip"},
					{Value: "lzo", Label: "lzo"},
					{Value: "0", Label: "none"},
				}},
			{ID: "timeout", Name: "Timeout (min)", Kind: registry.OptInt, Default: 60},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "archive", Name: "Archive", Types: []registry.PortType{registry.TypeText}},
		},
		Run: func(rc registry.RunCtx) error {
			id, err := guestID(rc)
			if err != nil {
				return err
			}
			storage := rc.Opt("storage").String()

			rc.Audit("backup", map[string]any{
				"vmid": id, "storage": storage, "mode": rc.Opt("mode").String(),
			})
			rc.Log("backing up %d to %s — this can take a while", id, storage)

			// vzdump easily outruns the default command budget on a guest of
			// any size, so it gets its own, expressed in minutes because that
			// is the unit the operation actually lives in.
			timeout := time.Duration(rc.Opt("timeout").Int()) * time.Minute
			if timeout <= 0 {
				timeout = time.Hour
			}

			out, err := hostexec.RunTimeout(rc.Ctx(), timeout, "vzdump", strconv.Itoa(id),
				"--storage", storage,
				"--mode", rc.Opt("mode").String(),
				"--compress", rc.Opt("compress").String())
			if err != nil {
				return err
			}

			// vzdump reports the file it wrote in its final lines; surfacing it
			// lets a graph go on to copy or prune the archive.
			archive := ""
			for _, line := range strings.Split(out, "\n") {
				if i := strings.Index(line, "creating vzdump archive '"); i >= 0 {
					archive = strings.Trim(line[i+len("creating vzdump archive '"):], "'")
				}
			}
			rc.Set("archive", archive)
			if archive != "" {
				rc.Log("wrote %s", archive)
			}
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "proxmox.clone",
		Name:     "Clone Guest",
		Category: "Proxmox",
		Desc:     "Copies a container or VM to a new guest id.",
		Requires: []registry.Capability{registry.CapProxmox},
		Inputs:   vmidPorts(),
		Options: []registry.Option{
			kindOption(),
			guestOption("Source Guest"),
			{ID: "hostname", Name: "New Name", Kind: registry.OptText, Default: ""},
			{ID: "full", Name: "Full Clone", Kind: registry.OptBool, Default: false},
			{ID: "timeout", Name: "Timeout (min)", Kind: registry.OptInt, Default: 30},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "vmid", Name: "New Guest ID", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			src, err := guestID(rc)
			if err != nil {
				return err
			}
			c := px.New()
			newID, err := c.NextID(rc.Ctx())
			if err != nil {
				return err
			}

			tool := "pct"
			if k := rc.Opt("kind").String(); k == "qemu" || k == "vm" {
				tool = "qm"
			}

			args := []string{"clone", strconv.Itoa(src), strconv.Itoa(newID)}
			if name := rc.Opt("hostname").String(); name != "" {
				if tool == "pct" {
					args = append(args, "--hostname", name)
				} else {
					args = append(args, "--name", name)
				}
			}
			if rc.Opt("full").Bool() {
				args = append(args, "--full")
			}

			rc.Audit("clone", map[string]any{"from": src, "to": newID, "full": rc.Opt("full").Bool()})

			timeout := time.Duration(rc.Opt("timeout").Int()) * time.Minute
			if timeout <= 0 {
				timeout = 30 * time.Minute
			}
			if _, err := hostexec.RunTimeout(rc.Ctx(), timeout, tool, args...); err != nil {
				return err
			}

			rc.Log("cloned %d to %d", src, newID)
			rc.Set("vmid", newID)
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "proxmox.task.status",
		Name:     "Task Status",
		Category: "Proxmox",
		Desc:     "Reads a Proxmox task by its id, optionally waiting for it to finish.",
		Requires: []registry.Capability{registry.CapProxmox},
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "upid", Name: "Task ID", Types: []registry.PortType{registry.TypeText}},
		},
		Options: []registry.Option{
			{ID: "upid", Name: "Task ID", Kind: registry.OptText, Default: ""},
			{ID: "wait", Name: "Wait For It", Kind: registry.OptBool, Default: false},
			{ID: "timeout", Name: "Wait Timeout (s)", Kind: registry.OptInt, Default: 300},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "status", Name: "Status", Types: []registry.PortType{registry.TypeText}},
			{ID: "running", Name: "Still Running", Types: []registry.PortType{registry.TypeBool}},
			{ID: "ok", Name: "Succeeded", Types: []registry.PortType{registry.TypeBool}},
		},
		Run: func(rc registry.RunCtx) error {
			upid := strings.TrimSpace(rc.Opt("upid").String())
			if v, err := rc.In("upid"); err == nil && strings.TrimSpace(v.String()) != "" {
				upid = strings.TrimSpace(v.String())
			}
			if upid == "" {
				return fmt.Errorf("no task id given")
			}

			c := px.New()
			deadline := time.Now().Add(time.Duration(rc.Opt("timeout").Int()) * time.Second)

			for {
				st, err := c.TaskStatus(rc.Ctx(), upid)
				if err != nil {
					return err
				}
				running := st.Status == "running"

				if !running || !rc.Opt("wait").Bool() {
					rc.Set("status", st.Status)
					rc.Set("running", running)
					rc.Set("ok", !running && (st.ExitStatus == "OK" || st.ExitStatus == ""))
					return rc.Next("action")
				}

				if time.Now().After(deadline) {
					return fmt.Errorf("task %s was still running after the wait timeout", upid)
				}
				select {
				case <-time.After(2 * time.Second):
				case <-rc.Ctx().Done():
					return rc.Ctx().Err()
				}
			}
		},
	})
}

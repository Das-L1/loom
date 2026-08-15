// Package proxmox registers nodes for VM and container lifecycle, snapshots,
// provisioning and cluster resource queries.
//
// Every mutating node writes to the audit trail before reporting success, so
// the record of what a graph did survives the run that did it.
package proxmox

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	px "github.com/Das-L1/loom/internal/drivers/proxmox"
	"github.com/Das-L1/loom/internal/registry"
)

func action(id, name, desc string) registry.Port {
	return registry.Port{ID: id, Name: name, Desc: desc, Types: []registry.PortType{registry.TypeAction}}
}

// guestChoices lists the guests this node actually has, so a graph is built by
// picking from what is running rather than by remembering vmids.
func guestChoices(ctx context.Context) []registry.Choice {
	guests, err := px.New().ClusterResources(ctx)
	if err != nil {
		return nil
	}
	sort.Slice(guests, func(i, j int) bool { return guests[i].VMID < guests[j].VMID })

	out := make([]registry.Choice, 0, len(guests))
	for _, g := range guests {
		// The name is stored, not the id: it survives a guest being recreated
		// and reads far better in the inspector. guestID resolves either.
		out = append(out, registry.Choice{
			Value: g.Name,
			Label: fmt.Sprintf("%d %s (%s)", g.VMID, g.Name, g.Status),
		})
	}
	return out
}

// guestOption is the picker every guest-addressing node shares.
func guestOption(name string) registry.Option {
	return registry.Option{
		ID: "vmid", Name: name, Kind: registry.OptCombo, Default: "",
		DynamicChoices: guestChoices,
	}
}

func storageChoices(ctx context.Context) []registry.Choice {
	ss, err := px.New().Storage(ctx)
	if err != nil {
		return nil
	}
	out := make([]registry.Choice, 0, len(ss))
	for _, st := range ss {
		free := ""
		if st.Total > 0 {
			free = fmt.Sprintf(" · %d%% used", st.Used*100/st.Total)
		}
		out = append(out, registry.Choice{
			Value: st.Storage,
			Label: st.Storage + " (" + st.Type + ")" + free,
		})
	}
	return out
}

// kindOption is shared by every guest node. Proxmox keeps containers and VMs on
// separate command paths, so the node has to know which it is addressing.
func kindOption() registry.Option {
	return registry.Option{
		ID: "kind", Name: "Guest Kind", Kind: registry.OptSelect, Default: "lxc",
		Choices: []registry.Choice{
			{Value: "lxc", Label: "Container (LXC)"},
			{Value: "qemu", Label: "Virtual Machine"},
		},
	}
}

// guestID resolves the target guest from either a wired value or the option,
// accepting a numeric id or a name so a graph reads as "restart gotify" rather
// than "restart 101".
func guestID(rc registry.RunCtx) (int, error) {
	v, err := rc.In("vmid")
	if err != nil {
		return 0, err
	}
	raw := strings.TrimSpace(v.String())
	if raw == "" {
		raw = strings.TrimSpace(rc.Opt("vmid").String())
	}
	if raw == "" {
		return 0, fmt.Errorf("no guest specified")
	}
	if id, err := strconv.Atoi(raw); err == nil {
		return id, nil
	}

	client := px.New()
	guests, err := client.ClusterResources(rc.Ctx())
	if err != nil {
		return 0, err
	}
	for _, g := range guests {
		if strings.EqualFold(g.Name, raw) {
			return g.VMID, nil
		}
	}
	return 0, fmt.Errorf("no guest named %q", raw)
}

func vmidPorts() []registry.Port {
	return []registry.Port{
		action("action", "Action", "Executes this node."),
		{ID: "vmid", Name: "Guest", Types: []registry.PortType{registry.TypeAny},
			Desc: "Guest id or name. Falls back to the node's own setting."},
	}
}

// lifecycle builds the three near-identical start/stop/shutdown nodes.
func lifecycle(typ, name, desc, verb string, fn func(c *px.Client, rc registry.RunCtx, kind string, id int) error) *registry.NodeDef {
	return &registry.NodeDef{
		Type:     typ,
		Name:     name,
		Category: "Proxmox",
		Desc:     desc,
		Requires: []registry.Capability{registry.CapProxmox},
		Inputs:   vmidPorts(),
		Options: []registry.Option{
			kindOption(),
			guestOption("Guest"),
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "vmid", Name: "Guest ID", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			id, err := guestID(rc)
			if err != nil {
				return err
			}
			kind := rc.Opt("kind").String()
			c := px.New()

			rc.Audit(verb, map[string]any{"kind": kind, "vmid": id})
			if err := fn(c, rc, kind, id); err != nil {
				return err
			}
			rc.Log("%s %s %d", verb, kind, id)
			rc.Set("vmid", id)
			return rc.Next("action")
		},
	}
}

func init() {
	registry.Register(lifecycle(
		"proxmox.guest.start", "Start Guest", "Boots a container or VM.", "start",
		func(c *px.Client, rc registry.RunCtx, kind string, id int) error {
			return c.Start(rc.Ctx(), kind, id)
		}))

	registry.Register(lifecycle(
		"proxmox.guest.stop", "Stop Guest", "Halts a container or VM immediately.", "stop",
		func(c *px.Client, rc registry.RunCtx, kind string, id int) error {
			return c.Stop(rc.Ctx(), kind, id)
		}))

	registry.Register(lifecycle(
		"proxmox.guest.shutdown", "Shutdown Guest", "Asks a container or VM to shut down cleanly.", "shutdown",
		func(c *px.Client, rc registry.RunCtx, kind string, id int) error {
			return c.Shutdown(rc.Ctx(), kind, id)
		}))

	registry.Register(&registry.NodeDef{
		Type:     "proxmox.guest.list",
		Name:     "List Guests",
		Category: "Proxmox",
		Desc:     "Lists containers, VMs, or both, as objects.",
		Requires: []registry.Capability{registry.CapProxmox},
		Options: []registry.Option{{
			ID: "kind", Name: "Include", Kind: registry.OptSelect, Default: "all",
			Choices: []registry.Choice{
				{Value: "all", Label: "Containers and VMs"},
				{Value: "lxc", Label: "Containers only"},
				{Value: "qemu", Label: "VMs only"},
			},
		}},
		Outputs: []registry.Port{
			{ID: "guests", Name: "Guests", Types: []registry.PortType{registry.TypeList}},
			{ID: "count", Name: "Count", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			c := px.New()
			var guests []px.Guest

			switch rc.Opt("kind").String() {
			case "lxc":
				gs, err := c.Containers(rc.Ctx())
				if err != nil {
					return err
				}
				guests = gs
			case "qemu":
				gs, err := c.VMs(rc.Ctx())
				if err != nil {
					return err
				}
				guests = gs
			default:
				cts, err := c.Containers(rc.Ctx())
				if err != nil {
					return err
				}
				vms, err := c.VMs(rc.Ctx())
				if err != nil {
					return err
				}
				guests = append(cts, vms...)
			}

			out := make([]any, len(guests))
			for i, g := range guests {
				out[i] = g.Map()
			}
			rc.Set("guests", out)
			rc.Set("count", len(out))
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "proxmox.guest.status",
		Name:     "Guest Status",
		Category: "Proxmox",
		Desc:     "Reads a guest's current status.",
		Requires: []registry.Capability{registry.CapProxmox},
		Inputs: []registry.Port{
			{ID: "vmid", Name: "Guest", Types: []registry.PortType{registry.TypeAny}},
		},
		Options: []registry.Option{
			kindOption(),
			guestOption("Guest"),
		},
		Outputs: []registry.Port{
			{ID: "status", Name: "Status", Types: []registry.PortType{registry.TypeText}},
			{ID: "running", Name: "Is Running", Types: []registry.PortType{registry.TypeBool}},
		},
		Run: func(rc registry.RunCtx) error {
			id, err := guestID(rc)
			if err != nil {
				return err
			}
			st, err := px.New().Status(rc.Ctx(), rc.Opt("kind").String(), id)
			if err != nil {
				return err
			}
			rc.Set("status", st)
			rc.Set("running", st == "running")
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "proxmox.snapshot.create",
		Name:     "Take Snapshot",
		Category: "Proxmox",
		Desc:     "Snapshots a container or VM.",
		Requires: []registry.Capability{registry.CapProxmox},
		Inputs: append(vmidPorts(),
			registry.Port{ID: "name", Name: "Snapshot Name", Types: []registry.PortType{registry.TypeText}}),
		Options: []registry.Option{
			kindOption(),
			guestOption("Guest"),
			{ID: "name", Name: "Snapshot Name", Kind: registry.OptText, Default: "loom"},
			{ID: "description", Name: "Description", Kind: registry.OptText, Default: "taken by loom"},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "name", Name: "Snapshot Name", Types: []registry.PortType{registry.TypeText}},
		},
		Run: func(rc registry.RunCtx) error {
			id, err := guestID(rc)
			if err != nil {
				return err
			}
			name := rc.Opt("name").String()
			if v, err := rc.In("name"); err == nil && v.String() != "" {
				name = v.String()
			}
			// Proxmox snapshot names are restricted; a name derived from a
			// timestamp or a container name often carries characters it will
			// reject, and the rejection message is not obviously about naming.
			name = sanitiseSnapName(name)

			kind := rc.Opt("kind").String()
			rc.Audit("snapshot", map[string]any{"kind": kind, "vmid": id, "name": name})
			if err := px.New().Snapshot(rc.Ctx(), kind, id, name, rc.Opt("description").String()); err != nil {
				return err
			}
			rc.Log("snapshot %s %d as %s", kind, id, name)
			rc.Set("name", name)
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "proxmox.snapshot.list",
		Name:     "List Snapshots",
		Category: "Proxmox",
		Desc:     "Lists a guest's snapshots.",
		Requires: []registry.Capability{registry.CapProxmox},
		Inputs: []registry.Port{
			{ID: "vmid", Name: "Guest", Types: []registry.PortType{registry.TypeAny}},
		},
		Options: []registry.Option{
			kindOption(),
			guestOption("Guest"),
		},
		Outputs: []registry.Port{
			{ID: "snapshots", Name: "Snapshots", Types: []registry.PortType{registry.TypeList}},
			{ID: "count", Name: "Count", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			id, err := guestID(rc)
			if err != nil {
				return err
			}
			snaps, err := px.New().Snapshots(rc.Ctx(), rc.Opt("kind").String(), id)
			if err != nil {
				return err
			}
			out := make([]any, len(snaps))
			for i, s := range snaps {
				out[i] = map[string]any{"name": s.Name, "description": s.Description, "snaptime": s.SnapTime}
			}
			rc.Set("snapshots", out)
			rc.Set("count", len(out))
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "proxmox.snapshot.delete",
		Name:     "Delete Snapshot",
		Category: "Proxmox",
		Desc:     "Removes a snapshot from a guest.",
		Requires: []registry.Capability{registry.CapProxmox},
		Inputs: append(vmidPorts(),
			registry.Port{ID: "name", Name: "Snapshot Name", Types: []registry.PortType{registry.TypeText}}),
		Options: []registry.Option{
			kindOption(),
			guestOption("Guest"),
			{ID: "name", Name: "Snapshot Name", Kind: registry.OptText, Default: ""},
		},
		Outputs: []registry.Port{action("action", "Action", "Continues.")},
		Run: func(rc registry.RunCtx) error {
			id, err := guestID(rc)
			if err != nil {
				return err
			}
			name := rc.Opt("name").String()
			if v, err := rc.In("name"); err == nil && v.String() != "" {
				name = v.String()
			}
			if name == "" {
				return fmt.Errorf("no snapshot name given")
			}
			kind := rc.Opt("kind").String()
			rc.Audit("delsnapshot", map[string]any{"kind": kind, "vmid": id, "name": name})
			if err := px.New().DeleteSnapshot(rc.Ctx(), kind, id, name); err != nil {
				return err
			}
			rc.Log("deleted snapshot %s from %s %d", name, kind, id)
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "proxmox.guest.exec",
		Name:     "Run In Container",
		Category: "Proxmox",
		Desc:     "Runs a command inside a container and captures its output.",
		Requires: []registry.Capability{registry.CapProxmox},
		Inputs: append(vmidPorts(),
			registry.Port{ID: "command", Name: "Command", Types: []registry.PortType{registry.TypeText}}),
		Options: []registry.Option{
			guestOption("Container"),
			{ID: "command", Name: "Command", Kind: registry.OptText, Default: ""},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "output", Name: "Output", Types: []registry.PortType{registry.TypeText}},
		},
		Run: func(rc registry.RunCtx) error {
			id, err := guestID(rc)
			if err != nil {
				return err
			}
			cmd := rc.Opt("command").String()
			if v, err := rc.In("command"); err == nil && v.String() != "" {
				cmd = v.String()
			}
			if strings.TrimSpace(cmd) == "" {
				return fmt.Errorf("no command given")
			}

			rc.Audit("exec", map[string]any{"vmid": id, "command": cmd})
			// The command is handed to a shell inside the container so that
			// pipes and redirection work the way the user typed them.
			out, err := px.New().Exec(rc.Ctx(), id, "sh", "-c", cmd)
			if err != nil {
				return err
			}
			rc.Set("output", out)
			rc.Log("ct%d: %s", id, firstLine(out))
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "proxmox.container.create",
		Name:     "Create Container",
		Category: "Proxmox",
		Desc:     "Provisions a new LXC from a template.",
		Requires: []registry.Capability{registry.CapProxmox},
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "hostname", Name: "Hostname", Types: []registry.PortType{registry.TypeText}},
		},
		Options: []registry.Option{
			{ID: "template", Name: "Template", Kind: registry.OptText,
				Default: "local:vztmpl/debian-12-standard_12.12-1_amd64.tar.zst"},
			{ID: "hostname", Name: "Hostname", Kind: registry.OptText, Default: "new-container"},
			{ID: "cores", Name: "Cores", Kind: registry.OptInt, Default: 2},
			{ID: "memory", Name: "Memory (MB)", Kind: registry.OptInt, Default: 2048},
			{ID: "disk", Name: "Disk (GB)", Kind: registry.OptInt, Default: 8},
			{ID: "storage", Name: "Storage", Kind: registry.OptText, Default: "local-lvm"},
			{ID: "net", Name: "Network", Kind: registry.OptText, Default: "name=eth0,bridge=vmbr0,ip=dhcp"},
			{ID: "start", Name: "Start After Create", Kind: registry.OptBool, Default: true},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "vmid", Name: "New Guest ID", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			c := px.New()
			id, err := c.NextID(rc.Ctx())
			if err != nil {
				return err
			}

			hostname := rc.Opt("hostname").String()
			if v, err := rc.In("hostname"); err == nil && v.String() != "" {
				hostname = v.String()
			}

			rc.Audit("create-container", map[string]any{
				"vmid": id, "hostname": hostname,
				"template": rc.Opt("template").String(),
				"storage":  rc.Opt("storage").String(),
			})

			err = c.CreateContainer(rc.Ctx(), id,
				rc.Opt("template").String(), hostname,
				int(rc.Opt("cores").Int()), int(rc.Opt("memory").Int()), int(rc.Opt("disk").Int()),
				rc.Opt("storage").String(), rc.Opt("net").String())
			if err != nil {
				return err
			}
			rc.Log("created container %d (%s)", id, hostname)

			if rc.Opt("start").Bool() {
				if err := c.Start(rc.Ctx(), "lxc", id); err != nil {
					return err
				}
				rc.Log("started container %d", id)
			}

			rc.Set("vmid", id)
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "proxmox.host.status",
		Name:     "Host Status",
		Category: "Proxmox",
		Desc:     "Reads the Proxmox host's own CPU, memory, swap and uptime.",
		Requires: []registry.Capability{registry.CapProxmox},
		Outputs: []registry.Port{
			{ID: "cpuPercent", Name: "CPU %", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "memUsed", Name: "Memory Used", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "memTotal", Name: "Memory Total", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "memPercent", Name: "Memory %", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "swapPercent", Name: "Swap %", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "uptime", Name: "Uptime (s)", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "load", Name: "Load", Types: []registry.PortType{registry.TypeText}},
			{ID: "summary", Name: "Summary", Types: []registry.PortType{registry.TypeText}},
		},
		Run: func(rc registry.RunCtx) error {
			st, err := px.New().NodeStatus(rc.Ctx())
			if err != nil {
				return err
			}

			memPct := percentOf(st.Memory.Used, st.Memory.Total)
			swapPct := percentOf(st.Swap.Used, st.Swap.Total)

			load := ""
			if len(st.LoadAvg) > 0 {
				load = st.LoadAvg[0]
			}

			rc.Set("cpuPercent", round1(st.CPU*100))
			rc.Set("memUsed", round1(gib(st.Memory.Used)))
			rc.Set("memTotal", round1(gib(st.Memory.Total)))
			rc.Set("memPercent", memPct)
			rc.Set("swapPercent", swapPct)
			rc.Set("uptime", st.Uptime)
			rc.Set("load", load)
			// The summary is the dashboard line: everything above, already
			// in the units a person reads.
			rc.Set("summary", fmt.Sprintf("mem %.0f/%.0f GiB (%.0f%%) · cpu %.0f%% · up %s",
				round1(gib(st.Memory.Used)), round1(gib(st.Memory.Total)), memPct,
				round1(st.CPU*100), humanDuration(st.Uptime)))
			rc.Log("host: %s", fmt.Sprintf("cpu %.0f%% · mem %.0f%% · load %s",
				round1(st.CPU*100), memPct, load))
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "proxmox.guest.info",
		Name:     "Guest Info",
		Category: "Proxmox",
		Desc:     "Reads a container's or VM's live state: memory, CPU, uptime, network.",
		Requires: []registry.Capability{registry.CapProxmox},
		Inputs: []registry.Port{
			{ID: "vmid", Name: "Guest", Types: []registry.PortType{registry.TypeAny},
				Desc: "Guest id or name. Falls back to the node's own setting."},
		},
		Options: []registry.Option{
			kindOption(),
			guestOption("Guest"),
		},
		Outputs: []registry.Port{
			{ID: "name", Name: "Name", Types: []registry.PortType{registry.TypeText}},
			{ID: "status", Name: "Status", Types: []registry.PortType{registry.TypeText}},
			{ID: "running", Name: "Is Running", Types: []registry.PortType{registry.TypeBool}},
			{ID: "cpuPercent", Name: "CPU %", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "memPercent", Name: "Memory %", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "memSummary", Name: "Memory", Types: []registry.PortType{registry.TypeText}},
			{ID: "uptime", Name: "Uptime (s)", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "netInMB", Name: "Net In (MB)", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "netOutMB", Name: "Net Out (MB)", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "info", Name: "Info", Types: []registry.PortType{registry.TypeObject}},
			{ID: "summary", Name: "Summary", Types: []registry.PortType{registry.TypeText}},
		},
		Run: func(rc registry.RunCtx) error {
			id, err := guestID(rc)
			if err != nil {
				return err
			}
			st, err := px.New().GuestStatus(rc.Ctx(), rc.Opt("kind").String(), id)
			if err != nil {
				return err
			}

			memPct := percentOf(st.Mem, st.MaxMem)

			rc.Set("name", st.Name)
			rc.Set("status", st.Status)
			rc.Set("running", st.Status == "running")
			rc.Set("cpuPercent", round1(st.CPU*100))
			rc.Set("memPercent", memPct)
			rc.Set("memSummary", fmt.Sprintf("%.1f/%.1f GiB", gib(st.Mem), gib(st.MaxMem)))
			rc.Set("uptime", st.Uptime)
			rc.Set("netInMB", round1(float64(st.NetIn)/1048576))
			rc.Set("netOutMB", round1(float64(st.NetOut)/1048576))
			rc.Set("info", map[string]any{
				"vmid": id, "name": st.Name, "status": st.Status,
				"cpu": st.CPU, "mem": st.Mem, "maxmem": st.MaxMem,
				"disk": st.Disk, "maxdisk": st.MaxDisk,
				"uptime": st.Uptime, "netin": st.NetIn, "netout": st.NetOut,
			})
			if st.Status == "running" {
				rc.Set("summary", fmt.Sprintf("%s: %s · cpu %.0f%% · mem %s (%.0f%%) · up %s",
					st.Name, st.Status, round1(st.CPU*100),
					fmt.Sprintf("%.1f/%.1f GiB", gib(st.Mem), gib(st.MaxMem)), memPct,
					humanDuration(st.Uptime)))
			} else {
				rc.Set("summary", fmt.Sprintf("%s: %s", st.Name, st.Status))
			}
			rc.Log("guest %d: %s", id, firstLine(st.Status))
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "proxmox.snapshot.rollback",
		Name:     "Rollback Snapshot",
		Category: "Proxmox",
		Desc:     "Restores a container or VM to a snapshot.",
		Requires: []registry.Capability{registry.CapProxmox},
		Inputs: append(vmidPorts(),
			registry.Port{ID: "name", Name: "Snapshot Name", Types: []registry.PortType{registry.TypeText}}),
		Options: []registry.Option{
			kindOption(),
			guestOption("Guest"),
			{ID: "name", Name: "Snapshot Name", Kind: registry.OptText, Default: ""},
		},
		Outputs: []registry.Port{action("action", "Action", "Continues.")},
		Run: func(rc registry.RunCtx) error {
			id, err := guestID(rc)
			if err != nil {
				return err
			}
			name := rc.Opt("name").String()
			if v, err := rc.In("name"); err == nil && v.String() != "" {
				name = v.String()
			}
			if name == "" {
				return fmt.Errorf("no snapshot name given")
			}
			kind := rc.Opt("kind").String()

			// Rollback is the most destructive read-adjacent call in the pack:
			// everything since the snapshot is discarded. The audit entry is
			// what makes a graph that rolls back traceable afterwards.
			rc.Audit("rollback", map[string]any{"kind": kind, "vmid": id, "name": name})
			if err := px.New().Rollback(rc.Ctx(), kind, id, name); err != nil {
				return err
			}
			rc.Log("rolled %s %d back to %s", kind, id, name)
			return rc.Next("action")
		},
	})
}

// --- formatting helpers, shared by the status nodes ---

func gib(bytes int64) float64 { return float64(bytes) / (1 << 30) }

func percentOf(used, total int64) float64 {
	if total <= 0 {
		return 0
	}
	return round1(float64(used) / float64(total) * 100)
}

func round1(v float64) float64 { return float64(int(v*10+0.5)) / 10 }

// humanDuration renders seconds the way an ops person says it: "12d 4h",
// "3h 5m", "45s".
func humanDuration(secs int64) string {
	d := secs / 86400
	h := secs % 86400 / 3600
	m := secs % 3600 / 60
	switch {
	case d > 0:
		return fmt.Sprintf("%dd %dh", d, h)
	case h > 0:
		return fmt.Sprintf("%dh %dm", h, m)
	default:
		return fmt.Sprintf("%dm", m)
	}
}

// sanitiseSnapName coerces a name into the character set Proxmox accepts:
// it must start with a letter and contain only letters, digits, hyphens and
// underscores.
func sanitiseSnapName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "loom"
	}
	if c := out[0]; !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') {
		out = "s" + out
	}
	if len(out) > 40 {
		out = out[:40]
	}
	return out
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

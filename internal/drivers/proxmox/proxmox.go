package proxmox

import (
	"context"
	"fmt"
	"os"
	"strconv"

	"github.com/Das-L1/loom/internal/drivers/hostexec"
)

type Guest struct {
	VMID    int     `json:"vmid"`
	Name    string  `json:"name"`
	Status  string  `json:"status"`
	Type    string  `json:"type"`
	Node    string  `json:"node"`
	CPU     float64 `json:"cpu"`
	CPUs    int     `json:"maxcpu"`
	Mem     int64   `json:"mem"`
	MaxMem  int64   `json:"maxmem"`
	Disk    int64   `json:"disk"`
	MaxDisk int64   `json:"maxdisk"`
	Uptime  int64   `json:"uptime"`
}

func (g Guest) Map() map[string]any {
	return map[string]any{
		"vmid":    g.VMID,
		"name":    g.Name,
		"status":  g.Status,
		"type":    g.Type,
		"node":    g.Node,
		"cpu":     g.CPU,
		"cpus":    g.CPUs,
		"mem":     g.Mem,
		"maxmem":  g.MaxMem,
		"disk":    g.Disk,
		"maxdisk": g.MaxDisk,
		"uptime":  g.Uptime,
	}
}

type Snapshot struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	SnapTime    int64  `json:"snaptime"`
}

type Client struct {
	node string
}

func New() *Client {
	node, _ := os.Hostname()
	return &Client{node: node}
}

func (c *Client) Node() string { return c.node }

func (c *Client) Containers(ctx context.Context) ([]Guest, error) {
	var gs []Guest
	err := hostexec.RunJSON(ctx, &gs, "pvesh", "get",
		fmt.Sprintf("/nodes/%s/lxc", c.node), "--output-format", "json")
	for i := range gs {
		gs[i].Type, gs[i].Node = "lxc", c.node
	}
	return gs, err
}

func (c *Client) VMs(ctx context.Context) ([]Guest, error) {
	var gs []Guest
	err := hostexec.RunJSON(ctx, &gs, "pvesh", "get",
		fmt.Sprintf("/nodes/%s/qemu", c.node), "--output-format", "json")
	for i := range gs {
		gs[i].Type, gs[i].Node = "qemu", c.node
	}
	return gs, err
}

func (c *Client) ClusterResources(ctx context.Context) ([]Guest, error) {
	var gs []Guest
	err := hostexec.RunJSON(ctx, &gs, "pvesh", "get", "/cluster/resources",
		"--type", "vm", "--output-format", "json")
	return gs, err
}

func tool(kind string) (string, error) {
	switch kind {
	case "lxc", "ct", "container":
		return "pct", nil
	case "qemu", "vm":
		return "qm", nil
	}
	return "", fmt.Errorf("unknown guest kind %q", kind)
}

func (c *Client) Start(ctx context.Context, kind string, vmid int) error {
	t, err := tool(kind)
	if err != nil {
		return err
	}
	_, err = hostexec.Run(ctx, t, "start", strconv.Itoa(vmid))
	return err
}

func (c *Client) Stop(ctx context.Context, kind string, vmid int) error {
	t, err := tool(kind)
	if err != nil {
		return err
	}
	_, err = hostexec.Run(ctx, t, "stop", strconv.Itoa(vmid))
	return err
}

func (c *Client) Shutdown(ctx context.Context, kind string, vmid int) error {
	t, err := tool(kind)
	if err != nil {
		return err
	}
	_, err = hostexec.Run(ctx, t, "shutdown", strconv.Itoa(vmid))
	return err
}

func (c *Client) Status(ctx context.Context, kind string, vmid int) (string, error) {
	t, err := tool(kind)
	if err != nil {
		return "", err
	}
	var st struct {
		Status string `json:"status"`
	}
	out, err := hostexec.Run(ctx, t, "status", strconv.Itoa(vmid))
	if err != nil {
		return "", err
	}

	if n, _ := fmt.Sscanf(out, "status: %s", &st.Status); n == 1 {
		return st.Status, nil
	}
	return out, nil
}

func (c *Client) Snapshot(ctx context.Context, kind string, vmid int, name, desc string) error {
	t, err := tool(kind)
	if err != nil {
		return err
	}
	args := []string{"snapshot", strconv.Itoa(vmid), name}
	if desc != "" {
		args = append(args, "--description", desc)
	}
	_, err = hostexec.Run(ctx, t, args...)
	return err
}

func (c *Client) Snapshots(ctx context.Context, kind string, vmid int) ([]Snapshot, error) {
	path := "lxc"
	if kind == "qemu" || kind == "vm" {
		path = "qemu"
	}
	var snaps []Snapshot
	err := hostexec.RunJSON(ctx, &snaps, "pvesh", "get",
		fmt.Sprintf("/nodes/%s/%s/%d/snapshot", c.node, path, vmid), "--output-format", "json")

	kept := snaps[:0]
	for _, s := range snaps {
		if s.Name != "current" {
			kept = append(kept, s)
		}
	}
	return kept, err
}

func (c *Client) DeleteSnapshot(ctx context.Context, kind string, vmid int, name string) error {
	t, err := tool(kind)
	if err != nil {
		return err
	}
	_, err = hostexec.Run(ctx, t, "delsnapshot", strconv.Itoa(vmid), name)
	return err
}

func (c *Client) Rollback(ctx context.Context, kind string, vmid int, name string) error {
	t, err := tool(kind)
	if err != nil {
		return err
	}
	_, err = hostexec.Run(ctx, t, "rollback", strconv.Itoa(vmid), name)
	return err
}

func (c *Client) Exec(ctx context.Context, vmid int, args ...string) (string, error) {
	full := append([]string{"exec", strconv.Itoa(vmid), "--"}, args...)
	return hostexec.Run(ctx, "pct", full...)
}

func (c *Client) CreateContainer(ctx context.Context, vmid int, template, hostname string, cores, memory, disk int, storage, net string) error {
	args := []string{
		"create", strconv.Itoa(vmid), template,
		"--hostname", hostname,
		"--cores", strconv.Itoa(cores),
		"--memory", strconv.Itoa(memory),
		"--rootfs", fmt.Sprintf("%s:%d", storage, disk),
		"--unprivileged", "1",
	}
	if net != "" {
		args = append(args, "--net0", net)
	}
	_, err := hostexec.Run(ctx, "pct", args...)
	return err
}

func (c *Client) NextID(ctx context.Context) (int, error) {
	out, err := hostexec.Run(ctx, "pvesh", "get", "/cluster/nextid")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(out)
}

type StorageStatus struct {
	Storage string `json:"storage"`
	Type    string `json:"type"`
	Total   int64  `json:"total"`
	Used    int64  `json:"used"`
	Avail   int64  `json:"avail"`
	Active  int    `json:"active"`
}

type Task struct {
	UPID       string `json:"upid"`
	Status     string `json:"status"`
	ExitStatus string `json:"exitstatus"`
	Type       string `json:"type"`
	StartTime  int64  `json:"starttime"`
}

func (c *Client) TaskStatus(ctx context.Context, upid string) (Task, error) {
	var t Task
	err := hostexec.RunJSON(ctx, &t, "pvesh", "get",
		fmt.Sprintf("/nodes/%s/tasks/%s/status", c.node, upid), "--output-format", "json")
	return t, err
}

func (c *Client) Storage(ctx context.Context) ([]StorageStatus, error) {
	var ss []StorageStatus
	err := hostexec.RunJSON(ctx, &ss, "pvesh", "get",
		fmt.Sprintf("/nodes/%s/storage", c.node), "--output-format", "json")
	return ss, err
}

type MemStat struct {
	Total int64 `json:"total"`
	Used  int64 `json:"used"`
	Avail int64 `json:"avail"`
}

type NodeStatus struct {
	CPU     float64  `json:"cpu"`
	Memory  MemStat  `json:"memory"`
	Swap    MemStat  `json:"swap"`
	RootFS  MemStat  `json:"rootfs"`
	Uptime  int64    `json:"uptime"`
	LoadAvg []string `json:"loadavg"`
	Kernel  string   `json:"kversion"`
}

func (c *Client) NodeStatus(ctx context.Context) (*NodeStatus, error) {
	var st NodeStatus
	err := hostexec.RunJSON(ctx, &st, "pvesh", "get",
		fmt.Sprintf("/nodes/%s/status", c.node), "--output-format", "json")
	return &st, err
}

type GuestStatus struct {
	Name    string  `json:"name"`
	Status  string  `json:"status"`
	CPU     float64 `json:"cpu"`
	Mem     int64   `json:"mem"`
	MaxMem  int64   `json:"maxmem"`
	Disk    int64   `json:"disk"`
	MaxDisk int64   `json:"maxdisk"`
	Uptime  int64   `json:"uptime"`
	NetIn   int64   `json:"netin"`
	NetOut  int64   `json:"netout"`
}

func (c *Client) GuestStatus(ctx context.Context, kind string, vmid int) (*GuestStatus, error) {
	path, err := tool(kind)
	if err != nil {
		return nil, err
	}
	if path == "qm" {
		path = "qemu"
	} else {
		path = "lxc"
	}
	var st GuestStatus
	err = hostexec.RunJSON(ctx, &st, "pvesh", "get",
		fmt.Sprintf("/nodes/%s/%s/%d/status/current", c.node, path, vmid),
		"--output-format", "json")
	return &st, err
}

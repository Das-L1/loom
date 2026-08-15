// Package proxmox drives a local Proxmox VE node through pvesh, pct and qm.
package proxmox

import (
	"context"
	"fmt"
	"os"
	"strconv"

	"github.com/ludwig/loom/internal/drivers/hostexec"
)

// Guest is a VM or container as reported by the cluster resource API.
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

// Map converts a guest to the object shape data wires carry, so downstream
// Field and Filter nodes can address it without a bespoke node per attribute.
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

// Snapshot is one saved state of a guest.
type Snapshot struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	SnapTime    int64  `json:"snaptime"`
}

// Client talks to the local node.
type Client struct {
	node string
}

// New returns a client bound to this host's node name.
func New() *Client {
	node, _ := os.Hostname()
	return &Client{node: node}
}

// Node reports the node name used in API paths.
func (c *Client) Node() string { return c.node }

// Containers lists LXC guests on this node.
func (c *Client) Containers(ctx context.Context) ([]Guest, error) {
	var gs []Guest
	err := hostexec.RunJSON(ctx, &gs, "pvesh", "get",
		fmt.Sprintf("/nodes/%s/lxc", c.node), "--output-format", "json")
	for i := range gs {
		gs[i].Type, gs[i].Node = "lxc", c.node
	}
	return gs, err
}

// VMs lists QEMU guests on this node.
func (c *Client) VMs(ctx context.Context) ([]Guest, error) {
	var gs []Guest
	err := hostexec.RunJSON(ctx, &gs, "pvesh", "get",
		fmt.Sprintf("/nodes/%s/qemu", c.node), "--output-format", "json")
	for i := range gs {
		gs[i].Type, gs[i].Node = "qemu", c.node
	}
	return gs, err
}

// ClusterResources lists everything the cluster knows about, across nodes.
func (c *Client) ClusterResources(ctx context.Context) ([]Guest, error) {
	var gs []Guest
	err := hostexec.RunJSON(ctx, &gs, "pvesh", "get", "/cluster/resources",
		"--type", "vm", "--output-format", "json")
	return gs, err
}

// tool picks the CLI matching a guest kind. Containers and VMs have parallel
// but separate commands in Proxmox, and picking the wrong one fails in a way
// that reads like the guest does not exist.
func tool(kind string) (string, error) {
	switch kind {
	case "lxc", "ct", "container":
		return "pct", nil
	case "qemu", "vm":
		return "qm", nil
	}
	return "", fmt.Errorf("unknown guest kind %q", kind)
}

// Start boots a guest.
func (c *Client) Start(ctx context.Context, kind string, vmid int) error {
	t, err := tool(kind)
	if err != nil {
		return err
	}
	_, err = hostexec.Run(ctx, t, "start", strconv.Itoa(vmid))
	return err
}

// Stop halts a guest immediately.
func (c *Client) Stop(ctx context.Context, kind string, vmid int) error {
	t, err := tool(kind)
	if err != nil {
		return err
	}
	_, err = hostexec.Run(ctx, t, "stop", strconv.Itoa(vmid))
	return err
}

// Shutdown asks a guest to shut down cleanly.
func (c *Client) Shutdown(ctx context.Context, kind string, vmid int) error {
	t, err := tool(kind)
	if err != nil {
		return err
	}
	_, err = hostexec.Run(ctx, t, "shutdown", strconv.Itoa(vmid))
	return err
}

// Status reports a guest's current status string.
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
	// `pct status` prints "status: running" rather than JSON.
	if n, _ := fmt.Sscanf(out, "status: %s", &st.Status); n == 1 {
		return st.Status, nil
	}
	return out, nil
}

// Snapshot takes a snapshot of a guest.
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

// Snapshots lists a guest's snapshots.
func (c *Client) Snapshots(ctx context.Context, kind string, vmid int) ([]Snapshot, error) {
	path := "lxc"
	if kind == "qemu" || kind == "vm" {
		path = "qemu"
	}
	var snaps []Snapshot
	err := hostexec.RunJSON(ctx, &snaps, "pvesh", "get",
		fmt.Sprintf("/nodes/%s/%s/%d/snapshot", c.node, path, vmid), "--output-format", "json")

	// Proxmox always reports a pseudo-snapshot named "current" for the live
	// state; listing it as if it were a restore point would be misleading.
	kept := snaps[:0]
	for _, s := range snaps {
		if s.Name != "current" {
			kept = append(kept, s)
		}
	}
	return kept, err
}

// DeleteSnapshot removes a snapshot.
func (c *Client) DeleteSnapshot(ctx context.Context, kind string, vmid int, name string) error {
	t, err := tool(kind)
	if err != nil {
		return err
	}
	_, err = hostexec.Run(ctx, t, "delsnapshot", strconv.Itoa(vmid), name)
	return err
}

// Rollback restores a guest to a snapshot.
func (c *Client) Rollback(ctx context.Context, kind string, vmid int, name string) error {
	t, err := tool(kind)
	if err != nil {
		return err
	}
	_, err = hostexec.Run(ctx, t, "rollback", strconv.Itoa(vmid), name)
	return err
}

// Exec runs a command inside a container.
func (c *Client) Exec(ctx context.Context, vmid int, args ...string) (string, error) {
	full := append([]string{"exec", strconv.Itoa(vmid), "--"}, args...)
	return hostexec.Run(ctx, "pct", full...)
}

// CreateContainer provisions a new LXC from a template.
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

// NextID asks the cluster for the next free guest id.
func (c *Client) NextID(ctx context.Context) (int, error) {
	out, err := hostexec.Run(ctx, "pvesh", "get", "/cluster/nextid")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(out)
}

// StorageStatus is one storage backend's usage.
type StorageStatus struct {
	Storage string `json:"storage"`
	Type    string `json:"type"`
	Total   int64  `json:"total"`
	Used    int64  `json:"used"`
	Avail   int64  `json:"avail"`
	Active  int    `json:"active"`
}

// Task is a Proxmox background job, identified by its UPID.
type Task struct {
	UPID       string `json:"upid"`
	Status     string `json:"status"`
	ExitStatus string `json:"exitstatus"`
	Type       string `json:"type"`
	StartTime  int64  `json:"starttime"`
}

// TaskStatus reads a task by its UPID.
//
// Long Proxmox operations return a UPID immediately and continue in the
// background, so following one up is the only way a graph can know whether a
// backup or a migration actually finished.
func (c *Client) TaskStatus(ctx context.Context, upid string) (Task, error) {
	var t Task
	err := hostexec.RunJSON(ctx, &t, "pvesh", "get",
		fmt.Sprintf("/nodes/%s/tasks/%s/status", c.node, upid), "--output-format", "json")
	return t, err
}

// Storage lists storage backends and their usage.
func (c *Client) Storage(ctx context.Context) ([]StorageStatus, error) {
	var ss []StorageStatus
	err := hostexec.RunJSON(ctx, &ss, "pvesh", "get",
		fmt.Sprintf("/nodes/%s/storage", c.node), "--output-format", "json")
	return ss, err
}

// MemStat is a used/total pair as the node status API reports them.
type MemStat struct {
	Total int64 `json:"total"`
	Used  int64 `json:"used"`
	Avail int64 `json:"avail"`
}

// NodeStatus is the physical host's own state: the numbers a dashboard would
// show, which is what a monitoring graph starts from.
type NodeStatus struct {
	CPU     float64  `json:"cpu"` // fraction of total capacity, 0..1
	Memory  MemStat  `json:"memory"`
	Swap    MemStat  `json:"swap"`
	RootFS  MemStat  `json:"rootfs"`
	Uptime  int64    `json:"uptime"`
	LoadAvg []string `json:"loadavg"`
	Kernel  string   `json:"kversion"`
}

// NodeStatus reads the host's resource usage.
func (c *Client) NodeStatus(ctx context.Context) (*NodeStatus, error) {
	var st NodeStatus
	err := hostexec.RunJSON(ctx, &st, "pvesh", "get",
		fmt.Sprintf("/nodes/%s/status", c.node), "--output-format", "json")
	return &st, err
}

// GuestStatus is one guest's live state, fresher and fuller than the cluster
// listing: it carries network counters and the actual memory ceiling the guest
// is currently allowed ( ballooning can move it for VMs ).
type GuestStatus struct {
	Name    string  `json:"name"`
	Status  string  `json:"status"`
	CPU     float64 `json:"cpu"` // fraction of the guest's assigned cores
	Mem     int64   `json:"mem"`
	MaxMem  int64   `json:"maxmem"`
	Disk    int64   `json:"disk"`
	MaxDisk int64   `json:"maxdisk"`
	Uptime  int64   `json:"uptime"`
	NetIn   int64   `json:"netin"`
	NetOut  int64   `json:"netout"`
}

// GuestStatus reads a guest's current resource usage. Kind selects the API
// path; both containers and VMs report the same shape here.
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

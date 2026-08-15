package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Das-L1/loom/internal/registry"
)

const probeTimeout = 5 * time.Second

type Container struct {
	ID     int
	Name   string
	Status string
	IP     string
}

type VM struct {
	ID     int
	Name   string
	Status string
}

type ProxmoxInfo struct {
	Present    bool
	Version    string
	Node       string
	Cluster    string
	Containers []Container
	VMs        []VM
}

type DockerTarget struct {
	Kind    string
	Addr    string
	CTID    int
	Version string
}

type DockerInfo struct {
	Present bool
	Targets []DockerTarget
}

type MQTTInfo struct {
	Present bool
	Addr    string
}

type HAInfo struct {
	Present bool
	BaseURL string
}

type OllamaInfo struct {
	Present bool
	BaseURL string
	Models  []string
}

type GPUInfo struct {
	Present bool
	Name    string
	Memory  string
}

type Info struct {
	Hostname string
	Caps     map[registry.Capability]bool
	Proxmox  ProxmoxInfo
	Docker   DockerInfo
	MQTT     MQTTInfo
	HA       HAInfo
	Ollama   OllamaInfo
	GPU      GPUInfo
	Gotify   GotifyInfo
	Python   string
	Node     string
	Whisper  string
	ScanTime time.Duration
}

type GotifyInfo struct {
	Present bool
	BaseURL string
	Version string
}

func onPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func firstOnPath(names ...string) string {
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

func interpreterVersion(ctx context.Context, name string, args ...string) string {
	if _, err := exec.LookPath(name); err != nil {
		return ""
	}
	out, err := run(ctx, name, args...)
	if err != nil {
		return name
	}
	return strings.TrimSpace(strings.TrimPrefix(out, "Python "))
}

var current atomic.Pointer[Info]

func SetCurrent(i *Info) { current.Store(i) }

func Current() *Info {
	if i := current.Load(); i != nil {
		return i
	}
	return &Info{Caps: map[registry.Capability]bool{}}
}

func (i *Info) Has(c registry.Capability) bool {
	if i == nil || i.Caps == nil {
		return false
	}
	return i.Caps[c]
}

func Scan(ctx context.Context) *Info {
	began := time.Now()
	info := &Info{Caps: map[registry.Capability]bool{}}
	info.Hostname, _ = os.Hostname()

	info.Proxmox = scanProxmox(ctx)

	addrs := candidateHosts(info.Proxmox)

	var wg sync.WaitGroup
	wg.Add(5)
	go func() { defer wg.Done(); info.Docker = scanDocker(ctx, info.Proxmox) }()
	go func() { defer wg.Done(); info.MQTT = scanMQTT(ctx, addrs) }()
	go func() { defer wg.Done(); info.HA = scanHA(ctx, addrs) }()
	go func() { defer wg.Done(); info.Ollama = scanOllama(ctx, addrs) }()
	go func() { defer wg.Done(); info.Gotify = scanGotify(ctx, addrs) }()
	info.GPU = scanGPU(ctx)
	wg.Wait()

	info.Caps[registry.CapProxmox] = info.Proxmox.Present
	info.Caps[registry.CapDocker] = info.Docker.Present
	info.Caps[registry.CapMQTT] = info.MQTT.Present
	info.Caps[registry.CapHomeAssistant] = info.HA.Present
	info.Caps[registry.CapOllama] = info.Ollama.Present
	info.Caps[registry.CapGPU] = info.GPU.Present

	info.Caps[registry.CapModbus] = true

	info.Python = interpreterVersion(ctx, "python3", "--version")
	info.Node = interpreterVersion(ctx, "node", "--version")
	info.Caps[registry.CapPython] = info.Python != ""
	info.Caps[registry.CapNode] = info.Node != ""

	info.Caps[registry.CapSystemd] = onPath("systemctl")

	info.Whisper = firstOnPath("whisper-cli", "whisper", "whisper.cpp", "main")
	info.Caps[registry.CapWhisper] = info.Whisper != ""

	info.Caps[registry.CapGotify] = info.Gotify.Present

	info.ScanTime = time.Since(began)
	return info
}

func candidateHosts(px ProxmoxInfo) []string {
	hosts := []string{"127.0.0.1"}
	for _, c := range px.Containers {
		if c.IP != "" && c.Status == "running" {
			hosts = append(hosts, c.IP)
		}
	}
	return hosts
}

func run(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return strings.TrimSpace(string(out)), err
}

func scanProxmox(ctx context.Context) ProxmoxInfo {
	var px ProxmoxInfo
	if _, err := os.Stat("/etc/pve"); err != nil {
		return px
	}
	if _, err := exec.LookPath("pvesh"); err != nil {
		return px
	}
	px.Present = true

	if v, err := run(ctx, "pveversion"); err == nil {
		px.Version = v
	}
	px.Node, _ = os.Hostname()
	if b, err := os.ReadFile("/etc/pve/corosync.conf"); err == nil {
		if m := regexp.MustCompile(`cluster_name:\s*(\S+)`).FindSubmatch(b); m != nil {
			px.Cluster = string(m[1])
		}
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); px.Containers = scanContainers(ctx) }()
	go func() { defer wg.Done(); px.VMs = scanVMs(ctx) }()
	wg.Wait()

	return px
}

func scanContainers(ctx context.Context) []Container {
	out, err := run(ctx, "pct", "list")
	if err != nil {
		return nil
	}
	var cts []Container
	for i, line := range strings.Split(out, "\n") {
		if i == 0 {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		id, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		ct := Container{ID: id, Status: f[1]}
		if len(f) >= 3 {
			ct.Name = f[len(f)-1]
		}
		cts = append(cts, ct)
	}

	var wg sync.WaitGroup
	for i := range cts {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cts[i].IP = containerIP(ctx, cts[i].ID)
		}(i)
	}
	wg.Wait()

	return cts
}

var ipRe = regexp.MustCompile(`ip=([0-9.]+)/`)

func containerIP(ctx context.Context, id int) string {
	out, err := run(ctx, "pct", "config", strconv.Itoa(id))
	if err != nil {
		return ""
	}
	if m := ipRe.FindStringSubmatch(out); m != nil {
		return m[1]
	}
	return ""
}

func scanVMs(ctx context.Context) []VM {
	out, err := run(ctx, "qm", "list")
	if err != nil {
		return nil
	}
	var vms []VM
	for i, line := range strings.Split(out, "\n") {
		if i == 0 {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		id, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		vms = append(vms, VM{ID: id, Name: f[1], Status: f[2]})
	}
	return vms
}

func scanDocker(ctx context.Context, px ProxmoxInfo) DockerInfo {
	var d DockerInfo

	const sock = "/var/run/docker.sock"
	if fi, err := os.Stat(sock); err == nil && fi.Mode()&os.ModeSocket != 0 {
		t := DockerTarget{Kind: "socket", Addr: sock}
		if v, err := run(ctx, "docker", "version", "--format", "{{.Server.Version}}"); err == nil {
			t.Version = v
		}
		d.Present, d.Targets = true, append(d.Targets, t)
	}

	if host := os.Getenv("DOCKER_HOST"); host != "" && !d.Present {
		if addr := strings.TrimPrefix(host, "tcp://"); addr != host {
			if dialable(ctx, addr) {
				d.Present = true
				d.Targets = append(d.Targets, DockerTarget{Kind: "tcp", Addr: addr})
			}
		}
	}

	type found struct {
		idx    int
		target DockerTarget
	}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		hits []found
	)
	for i, ct := range px.Containers {
		if ct.Status != "running" {
			continue
		}
		wg.Add(1)
		go func(i int, ct Container) {
			defer wg.Done()
			v, err := run(ctx, "pct", "exec", strconv.Itoa(ct.ID), "--",
				"docker", "version", "--format", "{{.Server.Version}}")
			if err != nil || v == "" {
				return
			}
			mu.Lock()
			hits = append(hits, found{idx: i, target: DockerTarget{Kind: "pct", CTID: ct.ID, Version: v}})
			mu.Unlock()
		}(i, ct)
	}
	wg.Wait()

	sort.Slice(hits, func(a, b int) bool { return hits[a].idx < hits[b].idx })
	for _, h := range hits {
		d.Present = true
		d.Targets = append(d.Targets, h.target)
	}

	return d
}

func dialable(ctx context.Context, addr string) bool {
	var dr net.Dialer
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := dr.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func scanMQTT(ctx context.Context, hosts []string) MQTTInfo {
	for _, h := range hosts {
		addr := net.JoinHostPort(h, "1883")
		if dialable(ctx, addr) {
			return MQTTInfo{Present: true, Addr: addr}
		}
	}
	return MQTTInfo{}
}

func httpProbe(ctx context.Context, url string) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, nil, err
	}

	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	buf := make([]byte, 64<<10)
	n, _ := resp.Body.Read(buf)
	return resp.StatusCode, buf[:n], nil
}

func scanHA(ctx context.Context, hosts []string) HAInfo {
	for _, h := range hosts {
		base := fmt.Sprintf("http://%s:8123", h)
		code, _, err := httpProbe(ctx, base+"/")
		if err == nil && (code == 200 || code == 302 || code == 401) {
			return HAInfo{Present: true, BaseURL: base}
		}
	}
	return HAInfo{}
}

func scanOllama(ctx context.Context, hosts []string) OllamaInfo {
	var fallback OllamaInfo
	for _, h := range hosts {
		base := fmt.Sprintf("http://%s:11434", h)
		code, body, err := httpProbe(ctx, base+"/api/tags")
		if err != nil || code != 200 {
			continue
		}
		var payload struct {
			Models []struct {
				Name string `json:"name"`
			} `json:"models"`
		}
		if json.Unmarshal(body, &payload) != nil {
			continue
		}
		info := OllamaInfo{Present: true, BaseURL: base}
		for _, m := range payload.Models {
			info.Models = append(info.Models, m.Name)
		}
		if len(info.Models) > 0 {
			return info
		}
		if !fallback.Present {
			fallback = info
		}
	}
	return fallback
}

func scanGotify(ctx context.Context, hosts []string) GotifyInfo {
	for _, h := range hosts {
		for _, port := range []string{"80", "8080"} {
			base := fmt.Sprintf("http://%s:%s", h, port)
			code, body, err := httpProbe(ctx, base+"/version")
			if err != nil || code != 200 {
				continue
			}
			var v struct {
				Version string `json:"version"`
				Commit  string `json:"commit"`
			}
			if json.Unmarshal(body, &v) != nil || v.Version == "" || v.Commit == "" {
				continue
			}
			return GotifyInfo{Present: true, BaseURL: base, Version: v.Version}
		}
	}
	return GotifyInfo{}
}

func scanGPU(ctx context.Context) GPUInfo {
	out, err := run(ctx, "nvidia-smi", "--query-gpu=name,memory.total", "--format=csv,noheader")
	if err != nil || out == "" {
		return GPUInfo{}
	}
	parts := strings.SplitN(strings.Split(out, "\n")[0], ",", 2)
	g := GPUInfo{Present: true, Name: strings.TrimSpace(parts[0])}
	if len(parts) > 1 {
		g.Memory = strings.TrimSpace(parts[1])
	}
	return g
}

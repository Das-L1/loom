package net

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Das-L1/loom/internal/drivers/hostexec"
	"github.com/Das-L1/loom/internal/registry"
)

// Reachability checks. A homelab watchdog spends most of its time asking "is
// this thing still there", and doing that through sys.command means parsing
// ping output inside a graph.

var pingStats = regexp.MustCompile(`(\d+)% packet loss`)
var pingRTT = regexp.MustCompile(`= [\d.]+/([\d.]+)/`)

func init() {
	registry.Register(&registry.NodeDef{
		Type:     "net.ping",
		Name:     "Ping",
		Category: "Network",
		Desc:     "Checks whether a host answers ICMP, and how quickly.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "host", Name: "Host", Types: []registry.PortType{registry.TypeText}},
		},
		Options: []registry.Option{
			{ID: "host", Name: "Host", Kind: registry.OptText, Default: ""},
			{ID: "count", Name: "Packets", Kind: registry.OptInt, Default: 3},
			{ID: "timeout", Name: "Timeout (s)", Kind: registry.OptInt, Default: 5},
		},
		Outputs: []registry.Port{
			action("up", "Up", "Runs when the host answered."),
			action("down", "Down", "Runs when it did not."),
			{ID: "ok", Name: "Reachable", Types: []registry.PortType{registry.TypeBool}},
			{ID: "avgMs", Name: "Average ms", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "loss", Name: "Loss %", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			host := pick(rc, "host")
			if host == "" {
				return fmt.Errorf("no host given")
			}
			count := rc.Opt("count").Int()
			if count <= 0 {
				count = 3
			}
			timeout := time.Duration(rc.Opt("timeout").Int()) * time.Second
			if timeout <= 0 {
				timeout = 5 * time.Second
			}

			// A host being down is an answer, not a failure: ping exits
			// non-zero for unreachable, and branching on that is the point.
			out, _ := hostexec.RunTimeout(rc.Ctx(), timeout+2*time.Second, "ping",
				"-c", strconv.FormatInt(count, 10),
				"-w", strconv.Itoa(int(timeout.Seconds())),
				host)

			loss := 100.0
			if m := pingStats.FindStringSubmatch(out); m != nil {
				if v, err := strconv.ParseFloat(m[1], 64); err == nil {
					loss = v
				}
			}
			avg := 0.0
			if m := pingRTT.FindStringSubmatch(out); m != nil {
				if v, err := strconv.ParseFloat(m[1], 64); err == nil {
					avg = float64(int(v*100)) / 100
				}
			}

			up := loss < 100
			rc.Set("ok", up)
			rc.Set("loss", loss)
			rc.Set("avgMs", avg)

			if up {
				rc.Log("%s answered in %.2fms", host, avg)
				return rc.Next("up")
			}
			rc.Log("%s did not answer", host)
			return rc.Next("down")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "net.tcp",
		Name:     "Port Check",
		Category: "Network",
		Desc:     "Checks whether a TCP port is accepting connections.",
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "address", Name: "Address", Types: []registry.PortType{registry.TypeText}},
		},
		Options: []registry.Option{
			{ID: "address", Name: "Address", Kind: registry.OptText, Default: "",
				Desc: "host:port, for example broker.local:1883"},
			{ID: "timeout", Name: "Timeout (s)", Kind: registry.OptInt, Default: 5},
		},
		Outputs: []registry.Port{
			action("open", "Open", "Runs when the port accepted a connection."),
			action("closed", "Closed", "Runs when it did not."),
			{ID: "ok", Name: "Open", Types: []registry.PortType{registry.TypeBool}},
			{ID: "ms", Name: "Connect ms", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			addr := pick(rc, "address")
			if addr == "" {
				return fmt.Errorf("no address given")
			}
			if !strings.Contains(addr, ":") {
				return fmt.Errorf("address %q needs a port, as host:port", addr)
			}

			timeout := time.Duration(rc.Opt("timeout").Int()) * time.Second
			if timeout <= 0 {
				timeout = 5 * time.Second
			}

			var d net.Dialer
			ctx, cancel := contextWithTimeout(rc, timeout)
			defer cancel()

			start := time.Now()
			conn, err := d.DialContext(ctx, "tcp", addr)
			elapsed := float64(time.Since(start).Microseconds()) / 1000

			if err != nil {
				rc.Set("ok", false)
				rc.Log("%s refused: %v", addr, err)
				return rc.Next("closed")
			}
			conn.Close()

			rc.Set("ok", true)
			rc.Set("ms", float64(int(elapsed*100))/100)
			rc.Log("%s open in %.2fms", addr, elapsed)
			return rc.Next("open")
		},
	})
}

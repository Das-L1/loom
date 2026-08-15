package probe

import (
	"fmt"
	"strings"

	"github.com/Das-L1/loom/internal/registry"
)

// Report renders a scan as plain text.
//
// This is the `loom probe` output, and it doubles as the way to check the
// editor's view of a host against reality without starting the TUI -- useful
// over a slow SSH link, and the first thing to look at when a node pack is
// unexpectedly greyed out.
func Report(i *Info) string {
	var b strings.Builder

	fmt.Fprintf(&b, "host %s   (scanned in %s)\n\n", i.Hostname, i.ScanTime.Round(1e6))

	b.WriteString("capabilities\n")
	for _, c := range []registry.Capability{
		registry.CapProxmox, registry.CapDocker, registry.CapMQTT,
		registry.CapHomeAssistant, registry.CapOllama, registry.CapGPU, registry.CapModbus,
		registry.CapPython, registry.CapNode, registry.CapGotify, registry.CapSystemd,
		registry.CapWhisper,
	} {
		mark := "no"
		if i.Caps[c] {
			mark = "yes"
		}
		fmt.Fprintf(&b, "  %-14s %s\n", c, mark)
	}

	if i.Proxmox.Present {
		fmt.Fprintf(&b, "\nproxmox\n  version  %s\n", i.Proxmox.Version)
		if i.Proxmox.Cluster != "" {
			fmt.Fprintf(&b, "  cluster  %s (node %s)\n", i.Proxmox.Cluster, i.Proxmox.Node)
		}
		if len(i.Proxmox.VMs) > 0 {
			b.WriteString("  vms\n")
			for _, v := range i.Proxmox.VMs {
				fmt.Fprintf(&b, "    %-5d %-14s %s\n", v.ID, v.Name, v.Status)
			}
		}
		if len(i.Proxmox.Containers) > 0 {
			b.WriteString("  containers\n")
			for _, c := range i.Proxmox.Containers {
				fmt.Fprintf(&b, "    %-5d %-14s %-9s %s\n", c.ID, c.Name, c.Status, c.IP)
			}
		}
	}

	if i.Docker.Present {
		b.WriteString("\ndocker\n")
		for _, t := range i.Docker.Targets {
			switch t.Kind {
			case "pct":
				fmt.Fprintf(&b, "  via container %d   server %s\n", t.CTID, t.Version)
			default:
				fmt.Fprintf(&b, "  via %s %s   server %s\n", t.Kind, t.Addr, t.Version)
			}
		}
	}

	if i.MQTT.Present {
		fmt.Fprintf(&b, "\nmqtt\n  broker   %s\n", i.MQTT.Addr)
	}
	if i.HA.Present {
		fmt.Fprintf(&b, "\nhome assistant\n  url      %s\n", i.HA.BaseURL)
	}
	if i.Ollama.Present {
		fmt.Fprintf(&b, "\nollama\n  url      %s\n", i.Ollama.BaseURL)
		if len(i.Ollama.Models) == 0 {
			b.WriteString("  models   none pulled\n")
		}
		for _, m := range i.Ollama.Models {
			fmt.Fprintf(&b, "  model    %s\n", m)
		}
	}
	if i.GPU.Present {
		fmt.Fprintf(&b, "\ngpu\n  %s  %s\n", i.GPU.Name, i.GPU.Memory)
	}

	if i.Gotify.Present {
		fmt.Fprintf(&b, "\ngotify\n  url      %s\n  version  %s\n", i.Gotify.BaseURL, i.Gotify.Version)
	}

	if i.Python != "" || i.Node != "" || i.Whisper != "" {
		b.WriteString("\nscript\n")
		if i.Python != "" {
			fmt.Fprintf(&b, "  python   %s\n", i.Python)
		}
		if i.Node != "" {
			fmt.Fprintf(&b, "  node     %s\n", i.Node)
		}
		if i.Whisper != "" {
			fmt.Fprintf(&b, "  whisper  %s\n", i.Whisper)
		}
	}

	return b.String()
}

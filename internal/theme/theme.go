// Package theme holds every colour and style the editor uses.
//
// Colours are declared as adaptive pairs so the editor stays legible on both
// light and dark terminals, and Lip Gloss degrades them automatically when the
// terminal reports fewer colours -- which is the common case over SSH, where
// TERM is often a plain "xterm" with no truecolor support.
package theme

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/Das-L1/loom/internal/registry"
)

var (
	Text    = lipgloss.AdaptiveColor{Light: "#1f2430", Dark: "#d5d8e0"}
	Muted   = lipgloss.AdaptiveColor{Light: "#6b7280", Dark: "#767c8a"}
	Faint   = lipgloss.AdaptiveColor{Light: "#9aa1ad", Dark: "#4a4f5a"}
	BgPanel = lipgloss.AdaptiveColor{Light: "#f2f3f6", Dark: "#1b1e26"}
	Accent  = lipgloss.AdaptiveColor{Light: "#0a6fbf", Dark: "#63b3ed"}
	Good    = lipgloss.AdaptiveColor{Light: "#137a3c", Dark: "#68d391"}
	Warn    = lipgloss.AdaptiveColor{Light: "#9a6400", Dark: "#f6c177"}
	Bad     = lipgloss.AdaptiveColor{Light: "#b3261e", Dark: "#f47272"}
)

// PortColor maps a port type to its wire and marker colour. Wires are coloured
// by what flows through them, so the shape of a graph's control flow is visible
// at a glance without reading a single label.
func PortColor(t registry.PortType) lipgloss.TerminalColor {
	switch t {
	case registry.TypeAction:
		return lipgloss.AdaptiveColor{Light: "#b45309", Dark: "#f6ad55"}
	case registry.TypeText:
		return lipgloss.AdaptiveColor{Light: "#137a3c", Dark: "#68d391"}
	case registry.TypeNumber:
		return lipgloss.AdaptiveColor{Light: "#0f7490", Dark: "#4fd1c5"}
	case registry.TypeBool:
		return lipgloss.AdaptiveColor{Light: "#86198f", Dark: "#d6a2e8"}
	case registry.TypeList:
		return lipgloss.AdaptiveColor{Light: "#1d4ed8", Dark: "#7f9cf5"}
	case registry.TypeObject:
		return lipgloss.AdaptiveColor{Light: "#6d28d9", Dark: "#b794f4"}
	default:
		return Muted
	}
}

// PrimaryType picks the type that colours a port with several accepted types.
// Action always wins, because control flow is the thing the eye should find
// first when reading a graph.
func PrimaryType(ts []registry.PortType) registry.PortType {
	if len(ts) == 0 {
		return registry.TypeAny
	}
	for _, t := range ts {
		if t == registry.TypeAction {
			return t
		}
	}
	return ts[0]
}

// Named styles used across the UI.
var (
	Title      = lipgloss.NewStyle().Foreground(Text).Bold(true)
	Dim        = lipgloss.NewStyle().Foreground(Muted)
	Ghost      = lipgloss.NewStyle().Foreground(Faint)
	Selected   = lipgloss.NewStyle().Foreground(Accent).Bold(true)
	Running    = lipgloss.NewStyle().Foreground(Warn).Bold(true)
	Succeeded  = lipgloss.NewStyle().Foreground(Good)
	Failed     = lipgloss.NewStyle().Foreground(Bad).Bold(true)
	Unavailble = lipgloss.NewStyle().Foreground(Faint).Strikethrough(true)

	// Accented names a source in the log: which node said this.
	Accented = lipgloss.NewStyle().Foreground(Accent)

	StatusBar = lipgloss.NewStyle().Foreground(Text).Background(BgPanel)
	PanelHead = lipgloss.NewStyle().Foreground(Accent).Bold(true)
	Border    = lipgloss.NewStyle().Foreground(Faint)
)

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

var (
	Title      = lipgloss.NewStyle().Foreground(Text).Bold(true)
	Dim        = lipgloss.NewStyle().Foreground(Muted)
	Ghost      = lipgloss.NewStyle().Foreground(Faint)
	Selected   = lipgloss.NewStyle().Foreground(Accent).Bold(true)
	Running    = lipgloss.NewStyle().Foreground(Warn).Bold(true)
	Succeeded  = lipgloss.NewStyle().Foreground(Good)
	Failed     = lipgloss.NewStyle().Foreground(Bad).Bold(true)
	Unavailble = lipgloss.NewStyle().Foreground(Faint).Strikethrough(true)

	Accented = lipgloss.NewStyle().Foreground(Accent)

	StatusBar = lipgloss.NewStyle().Foreground(Text).Background(BgPanel)
	PanelHead = lipgloss.NewStyle().Foreground(Accent).Bold(true)
	Border    = lipgloss.NewStyle().Foreground(Faint)
)

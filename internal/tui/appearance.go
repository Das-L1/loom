package tui

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func ConfigureAppearance() {
	SetRailMode(os.Getenv("LOOM_RAIL"))

	switch strings.ToLower(os.Getenv("LOOM_THEME")) {
	case "dark":
		lipgloss.SetHasDarkBackground(true)
	case "light":
		lipgloss.SetHasDarkBackground(false)
	default:

		if fgbg := os.Getenv("COLORFGBG"); fgbg != "" {
			parts := strings.Split(fgbg, ";")
			if n, err := strconv.Atoi(parts[len(parts)-1]); err == nil {
				lipgloss.SetHasDarkBackground(n <= 6 || n == 8)
			}
		}
	}

	if os.Getenv("NO_COLOR") != "" {
		lipgloss.SetColorProfile(termenv.Ascii)
		return
	}

	if ms := os.Getenv("LOOM_FRAME_MS"); ms != "" {
		if n, err := strconv.Atoi(ms); err == nil && n >= 5 && n <= 500 {
			frameInterval = time.Duration(n) * time.Millisecond
		}
	}

	switch strings.ToLower(os.Getenv("LOOM_COLOR")) {
	case "none", "ascii", "0":
		lipgloss.SetColorProfile(termenv.Ascii)
	case "16", "ansi":
		lipgloss.SetColorProfile(termenv.ANSI)
	case "256":
		lipgloss.SetColorProfile(termenv.ANSI256)
	case "truecolor", "24bit":
		lipgloss.SetColorProfile(termenv.TrueColor)
	}
}

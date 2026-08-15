package tui

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// ConfigureAppearance decides colour handling before anything renders.
//
// Left alone, Lip Gloss resolves adaptive colours by asking the terminal for
// its background colour (an OSC 11 query) the first time one is used. Terminals
// that implement it answer immediately; ones that do not leave the query
// unanswered, and anything driving the editor through a bare pty -- a wrapper
// script, a serial console, a test harness -- hangs at the first frame with a
// blank screen and no clue why.
//
// Setting the values up front removes the query entirely, so these environment
// variables are also the escape hatch when the automatic answer is wrong:
//
//	LOOM_THEME=dark|light   pick the palette directly
//	LOOM_COLOR=none|16|256|truecolor
//	NO_COLOR=1              honoured as the usual convention
//	LOOM_FRAME_MS=33        repaint budget while dragging
//
// The frame budget is worth exposing rather than fixing at one value: 33ms is a
// compromise struck for a remote terminal, and neither end of the range it was
// chosen for is well served by it. Locally there is headroom for 16ms, and on a
// link bad enough to make dragging stutter, 100ms sends a third of the bytes.
//
// With none of them set, detection behaves as before.
func ConfigureAppearance() {
	// LOOM_RAIL picks what the palette's category rail draws: emoji, glyph or
	// letters. Emoji are the most recognisable and the least portable, so a
	// terminal that renders them at the wrong width has a way out.
	SetRailMode(os.Getenv("LOOM_RAIL"))

	switch strings.ToLower(os.Getenv("LOOM_THEME")) {
	case "dark":
		lipgloss.SetHasDarkBackground(true)
	case "light":
		lipgloss.SetHasDarkBackground(false)
	default:
		// COLORFGBG is set by several terminals and costs nothing to read.
		// Its second field is the background colour index; 0-6 and 8 are the
		// dark ones by long-standing convention.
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

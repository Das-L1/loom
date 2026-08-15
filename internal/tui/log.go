package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/Das-L1/loom/internal/theme"
)

// logKind decides how an entry is drawn.
type logKind int

const (
	logInfo   logKind = iota // editor chatter
	logNode                  // something a node said while running
	logError                 // a failure, from a node or the editor
	logResult                // a value the graph declared as an output
	logRule                  // a run boundary, drawn as a divider
)

// logEntry is one line, kept structured rather than pre-formatted.
//
// The log used to store finished strings, which meant it could never be
// aligned, coloured or re-wrapped: by the time the view saw a line it was just
// text. Keeping the parts separate lets the panel lay them out in columns and
// re-render when the terminal is resized.
type logEntry struct {
	at    time.Time
	kind  logKind
	label string
	text  string
}

// logHistory bounds what is kept. Deep enough to scroll back through a long
// run, shallow enough that an editor left open overnight does not grow without
// limit.
const logHistory = 2000

// Column widths for the log panel.
const (
	logTimeW  = 8  // 15:04:05
	logLabelW = 15 // node names, truncated
	logGutter = 2
)

// pushLog adds an entry and renders just that line.
//
// Rendering only the new line matters: styling every entry on every append made
// the log quadratic, so a run that produced a few hundred lines spent longer
// drawing its own output than doing the work. The entries are kept alongside so
// a resize can re-lay the whole panel, which is the only time that is needed.
func (m *Model) pushLog(e logEntry) {
	e.at = time.Now()

	w, labelW, showTime := m.logLayout()
	m.logEntries = append(m.logEntries, e)
	m.logRendered = append(m.logRendered, m.renderLogEntry(e, w, labelW, showTime))

	if len(m.logEntries) > logHistory {
		m.logEntries = m.logEntries[len(m.logEntries)-logHistory:]
		m.logRendered = m.logRendered[len(m.logRendered)-logHistory:]
	}

	m.logvp.SetContent(strings.Join(m.logRendered, "\n"))
	m.logvp.GotoBottom()
}

// refreshLog re-lays every entry at the current width, for a resize.
func (m *Model) refreshLog() {
	w, labelW, showTime := m.logLayout()

	m.logRendered = m.logRendered[:0]
	for _, e := range m.logEntries {
		m.logRendered = append(m.logRendered, m.renderLogEntry(e, w, labelW, showTime))
	}
	m.logvp.SetContent(strings.Join(m.logRendered, "\n"))
	m.logvp.GotoBottom()
}

// logLayout decides the column widths for the current terminal.
//
// On a narrow terminal the clock is the first thing to go: the message is what
// the user is reading, and 80 columns has no room for both.
func (m *Model) logLayout() (w, labelW int, showTime bool) {
	w = m.w
	labelW = logLabelW
	if w < 100 {
		labelW = 10
	}
	return w, labelW, w >= 72
}

// Convenience constructors, so the call sites read as what happened rather than
// as formatting.

func (m *Model) logf(format string, args ...any) {
	m.pushLog(logEntry{kind: logInfo, text: fmt.Sprintf(format, args...)})
}

func (m *Model) logNodef(label, format string, args ...any) {
	m.pushLog(logEntry{kind: logNode, label: label, text: fmt.Sprintf(format, args...)})
}

func (m *Model) logErrorf(label, format string, args ...any) {
	m.pushLog(logEntry{kind: logError, label: label, text: fmt.Sprintf(format, args...)})
}

func (m *Model) logResultf(name string, value any) {
	m.pushLog(logEntry{kind: logResult, label: name, text: fmt.Sprint(value)})
}

func (m *Model) logRule(format string, args ...any) {
	m.pushLog(logEntry{kind: logRule, text: fmt.Sprintf(format, args...)})
}

// renderLog returns the panel's full contents.
func (m *Model) renderLog() string {
	if m.w <= 0 {
		return ""
	}
	return strings.Join(m.logRendered, "\n")
}

func (m *Model) renderLogEntry(e logEntry, w, labelW int, showTime bool) string {
	if e.kind == logRule {
		return centredRule(e.text, w)
	}

	var line strings.Builder
	used := 0

	if showTime {
		line.WriteString(theme.Ghost.Render(e.at.Format("15:04:05")))
		line.WriteString(strings.Repeat(" ", logGutter))
		used += logTimeW + logGutter
	} else {
		line.WriteString(" ")
		used++
	}

	// The label column is fixed width so messages line up down the panel, which
	// is most of what makes a log readable at a glance.
	label := e.label
	style := theme.Dim
	switch e.kind {
	case logError:
		style = theme.Failed
		if label == "" {
			label = "error"
		}
	case logResult:
		style = theme.Succeeded
	case logNode:
		style = theme.Accented
	}

	if label != "" {
		label = truncate(label, labelW)
	}
	line.WriteString(style.Render(label))
	line.WriteString(strings.Repeat(" ", maxInt(1, labelW-lipgloss.Width(label)+1)))
	used += labelW + 1

	text := e.text
	switch e.kind {
	case logResult:
		text = "= " + text
	case logError:
		// A marker as well as the colour: a failure has to be findable when
		// scrolling back, and on a terminal with no colour to spare.
		text = "✗ " + text
	}

	msgStyle := theme.Dim
	switch e.kind {
	case logError:
		msgStyle = theme.Failed
	case logNode, logResult:
		msgStyle = theme.Title
	}
	line.WriteString(msgStyle.Render(truncate(text, maxInt(1, w-used-1))))
	return line.String()
}

// centredRule draws a run boundary: a horizontal line with the text set into
// it. This is what separates one run from the next in a panel that would
// otherwise be an undifferentiated stream.
func centredRule(text string, w int) string {
	label := " " + strings.TrimSpace(text) + " "
	lw := lipgloss.Width(label)
	if lw+4 > w {
		return theme.Ghost.Render(truncate(label, w))
	}

	left := (w - lw) / 2
	right := w - lw - left
	return theme.Ghost.Render(strings.Repeat("─", left)) +
		theme.Dim.Render(label) +
		theme.Ghost.Render(strings.Repeat("─", right))
}

// headerRule draws the panel's own divider: a rule with a title at the left and
// an optional note at the right, so the log is visibly a separate surface from
// the canvas above it rather than text that happens to be lower down.
func headerRule(title, right string, w int) string {
	if w <= 0 {
		return ""
	}
	left := theme.Border.Render("── ") + theme.PanelHead.Render(title) + theme.Border.Render(" ")
	used := lipgloss.Width(left)

	tail := ""
	if right != "" && used+lipgloss.Width(right)+6 <= w {
		tail = theme.Border.Render(" ") + theme.Ghost.Render(right) + theme.Border.Render(" ──")
	}
	fill := w - used - lipgloss.Width(tail)
	if fill < 0 {
		return truncate(left, w)
	}
	return left + theme.Border.Render(strings.Repeat("─", fill)) + tail
}

package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/Das-L1/loom/internal/theme"
)

type logKind int

const (
	logInfo logKind = iota
	logNode
	logError
	logResult
	logRule
)

type logEntry struct {
	at    time.Time
	kind  logKind
	label string
	text  string
}

const logHistory = 2000

const (
	logTimeW  = 8
	logLabelW = 15
	logGutter = 2
)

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

func (m *Model) refreshLog() {
	w, labelW, showTime := m.logLayout()

	m.logRendered = m.logRendered[:0]
	for _, e := range m.logEntries {
		m.logRendered = append(m.logRendered, m.renderLogEntry(e, w, labelW, showTime))
	}
	m.logvp.SetContent(strings.Join(m.logRendered, "\n"))
	m.logvp.GotoBottom()
}

func (m *Model) logLayout() (w, labelW int, showTime bool) {
	w = m.w
	labelW = logLabelW
	if w < 100 {
		labelW = 10
	}
	return w, labelW, w >= 72
}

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

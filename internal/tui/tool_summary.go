package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type chatLine struct {
	prefix, text, suffix string
	style                lipgloss.Style
	width                int
	scroll               bool
}

func (line chatLine) preview() string {
	if line.width == 0 {
		return line.prefix + line.text + line.suffix
	}
	return line.prefix + line.style.Render(TruncateANSI(line.text, line.width, "…")) + line.suffix
}

type chatOverflowRow struct {
	chatLine
	offset      int
	id          string // Empty when the line only wraps in static scrollback.
	styled      string
	rightBorder string
}

type chatOverflowItem interface {
	overflowRows() []chatOverflowRow
}

func (line chatLine) overflowAt(offset int, id string) chatOverflowRow {
	return chatOverflowRow{
		chatLine: line,
		offset:   offset,
		id:       "chat-row-" + id,
		styled:   line.style.Render(line.text),
	}
}

func (m *Model) rollChatRow(row chatOverflowRow) string {
	return row.prefix + m.rollLine(row.id, row.styled, row.width, false) + row.suffix + row.rightBorder
}

func wrapChatRows(rendered string, rows []chatOverflowRow) string {
	if len(rows) == 0 {
		return rendered
	}
	lines := strings.Split(rendered, "\n")
	for _, row := range rows {
		segments := strings.Split(ansi.Hardwrap(row.text, row.width, true), "\n")
		for i, segment := range segments {
			prefix := row.prefix
			if i > 0 {
				prefix = strings.Repeat(" ", ansi.StringWidth(prefix))
			}
			segments[i] = prefix + row.style.Render(segment)
			if row.rightBorder != "" {
				segments[i] += strings.Repeat(" ", max(0, row.width-ansi.StringWidth(segment))) + row.rightBorder
			}
		}
		lines[row.offset] = strings.Join(segments, "\n") + row.suffix
	}
	return strings.Join(lines, "\n")
}

// Keep code previews and other already formatted blocks intact.
func appendStaticToolLines(lines []chatLine, block string) []chatLine {
	if block != "" {
		for _, text := range strings.Split(block, "\n") {
			lines = append(lines, chatLine{text: text})
		}
	}
	return lines
}

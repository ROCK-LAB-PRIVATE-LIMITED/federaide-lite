package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type ideDiffLine struct {
	text   string
	kind   byte
	number int
}

type ideExternalChange struct {
	before, after  ideDiskFile
	lines          []ideDiffLine
	added, removed int
	tooManyLines   bool
}

type ideExternalResult struct {
	screen   *ideScreen
	change   *ideExternalChange
	buffer   *ideBuffer
	table    *ideTable
	tableErr error
	err      error
	fromSave bool
}

type ideExternalMsg struct {
	tool    *ToolCallItem
	results []ideExternalResult
}

type ideTableRestoreMsg struct {
	screen *ideScreen
	draft  *ideDiskFile
	table  *ideTable
	err    error
}

func ideDiffLines(text string) []string {
	if text == "" {
		return nil
	}
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func diffIDEFiles(before, after ideDiskFile) *ideExternalChange {
	change := &ideExternalChange{before: before, after: after}
	if iphoneMode.Load() && (strings.Count(before.text, "\n") > ideIPhoneMaxLines || strings.Count(after.text, "\n") > ideIPhoneMaxLines) {
		change.tooManyLines = true
		return change
	}
	old, new := ideDiffLines(before.normalized()), ideDiffLines(after.normalized())
	prefix := 0
	for prefix < len(old) && prefix < len(new) && old[prefix] == new[prefix] {
		prefix++
	}
	old, new = old[prefix:], new[prefix:]
	for len(old) > 0 && len(new) > 0 && old[len(old)-1] == new[len(new)-1] {
		old, new = old[:len(old)-1], new[:len(new)-1]
	}
	removed := func(start, end int) {
		for i := start; i < end; i++ {
			change.lines = append(change.lines, ideDiffLine{strings.TrimSuffix(old[i], "\n"), '-', prefix + i + 1})
			change.removed++
		}
	}
	added := func(start, end int) {
		for j := start; j < end; j++ {
			change.lines = append(change.lines, ideDiffLine{strings.TrimSuffix(new[j], "\n"), '+', prefix + j + 1})
			change.added++
		}
	}
	i, j := 0, 0
	for _, match := range ideMatchingLines(old, new) {
		removed(i, match.row)
		added(j, match.col)
		i, j = match.row+1, match.col+1
	}
	// If the comparison reaches its work budget, represent the remaining
	// section as a replacement. The removed and added text is still exact.
	removed(i, len(old))
	added(j, len(new))
	return change
}

// Myers' frontier finds a shortest edit script with a small working set for
// typical edits. The bounded trace avoids quadratic time on large rewrites.
func ideMatchingLines(old, new []string) []idePoint {
	m, n := len(old), len(new)
	if m == 0 || n == 0 {
		return nil
	}
	budget := 128
	if iphoneMode.Load() {
		budget = 64
	}
	offset := budget + 1
	frontier := make([]int, 2*offset+1)
	trace := make([][]int, 0, budget)
	work := 0
	for d := 0; d <= budget; d++ {
		for k := -d; k <= d; k += 2 {
			at := offset + k
			x := frontier[at-1] + 1
			if k == -d || k != d && frontier[at-1] < frontier[at+1] {
				x = frontier[at+1]
			}
			y := x - k
			for x < m && y < n && old[x] == new[y] {
				x++
				y++
				work++
				if work >= 100000 {
					return nil
				}
				if iphoneMode.Load() && work%256 == 0 {
					runtime.Gosched()
				}
			}
			frontier[at] = x
			if x >= m && y >= n {
				return ideBacktrackMatches(trace, m, n)
			}
		}
		trace = append(trace, slices.Clone(frontier[offset-d:offset+d+1]))
	}
	return nil
}

func ideBacktrackMatches(trace [][]int, x, y int) []idePoint {
	var matches []idePoint
	for d := len(trace); d > 0; d-- {
		previous := trace[d-1]
		k, center := x-y, d-1
		prevK := k - 1
		if k == -d || k != d && previous[center+k-1] < previous[center+k+1] {
			prevK = k + 1
		}
		prevX := previous[center+prevK]
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			x--
			y--
			matches = append(matches, idePoint{x, y})
		}
		x, y = prevX, prevY
	}
	for x > 0 && y > 0 {
		x--
		y--
		matches = append(matches, idePoint{x, y})
	}
	slices.Reverse(matches)
	return matches
}

func ideReadExternal(screen *ideScreen, before ideDiskFile, table, fromSave bool) ideExternalResult {
	result := ideExternalResult{screen: screen, fromSave: fromSave}
	if screen.ctx.Err() != nil {
		return result
	}
	after, err := readIDEDiskFile(before.path, ideFileLimit())
	if err != nil {
		if fromSave || !sameIDEFileMetadata(before) {
			result.err = err
		}
		return result
	}
	if after.path != before.path {
		result.err = fmt.Errorf("file now resolves to another location")
		return result
	}
	if sameIDEDiskContent(before, after) {
		return result
	}
	return buildIDEExternal(result, before, after, table)
}

func buildIDEExternal(result ideExternalResult, before, after ideDiskFile, table bool) ideExternalResult {
	result.change = diffIDEFiles(before, after)
	if table {
		result.table, result.tableErr = parseIDETable(result.screen.ctx, after.text)
	} else {
		result.buffer, result.err = after.openBuffer(ideFileLimit())
	}
	return result
}

func (m *Model) checkIDEChanges(tool *ToolCallItem) tea.Cmd {
	type target struct {
		screen *ideScreen
		disk   ideDiskFile
		table  bool
	}
	var targets []target
	for _, screen := range m.ideScreens {
		if screen.disk.path != "" && !screen.pending {
			targets = append(targets, target{screen, screen.disk, screen.table != nil})
		} else if tool != nil && screen.disk.path != "" {
			screen.refreshAfterSave = true
		}
	}
	if len(targets) == 0 {
		return nil
	}
	if tool != nil {
		tool.checkingIDE = true
	}
	return func() tea.Msg {
		msg := ideExternalMsg{tool: tool}
		for _, target := range targets {
			if result := ideReadExternal(target.screen, target.disk, target.table, false); result.change != nil || result.err != nil {
				msg.results = append(msg.results, result)
			}
		}
		return msg
	}
}

func (m *Model) finishIDEChanges(msg ideExternalMsg) tea.Cmd {
	if msg.tool != nil {
		msg.tool.checkingIDE = false
		msg.tool.cachedFinalOut = ""
	}
	var retry bool
	for _, result := range msg.results {
		s, change := result.screen, result.change
		if !slices.Contains(m.ideScreens, s) {
			continue
		}
		if result.fromSave {
			s.pending = false
			retry = retry || s.refreshAfterSave
			s.refreshAfterSave = false
		} else if s.pending {
			s.refreshAfterSave = true
			continue
		}
		if change != nil && !sameIDEDiskContent(s.disk, change.before) {
			retry = retry || !sameIDEDiskContent(s.disk, change.after)
			continue
		}
		if result.err != nil || result.tableErr != nil {
			s.diskConflict = true
			err := result.err
			if err == nil {
				err = result.tableErr
			}
			s.message = "External change: " + err.Error()
			if change == nil {
				continue
			}
		}
		s.disk, s.change, s.diffOffset = change.after, change, 0
		s.confirmOverwrite = false
		if s.buffer != nil && (!s.buffer.dirty || s.buffer.newFile && s.buffer.revision == s.buffer.saved) && result.buffer != nil {
			b, updated := s.buffer, result.buffer
			oldLast, newLast := len(b.lines)-1, len(updated.lines)-1
			updated.hardWrap = b.hardWrap
			updated.row = min(b.row, newLast)
			updated.col = min(b.col, len(updated.lines[updated.row].text))
			updated.undo, updated.redo, updated.historyBytes = b.undo, b.redo, b.historyBytes
			updated.revision, updated.nextRevision = b.revision, b.nextRevision
			updated.record(ideEdit{
				oldEnd: idePoint{oldLast, len(b.lines[oldLast].text)},
				newEnd: idePoint{newLast, len(updated.lines[newLast].text)},
				before: b.cursorState(), after: updated.cursorState(),
				old: change.before.normalized(), new: change.after.normalized(),
				oldNewline: b.newline, newNewline: updated.newline,
			})
			updated.saved, updated.dirty, updated.newFile = updated.revision, false, false
			s.buffer, s.diskConflict, s.search, s.jump = updated, false, nil, nil
		} else if s.table != nil && s.tableDraft == nil && result.table != nil {
			result.table.cursor = s.table.cursor
			result.table.move(result.table.cursor, false)
			s.table = result.table
			s.diskConflict = false
		} else {
			s.diskConflict = true
		}
		if s.diskConflict {
			s.message = "Disk changed · local edits kept · Ctrl+D Diff"
		} else {
			s.message = "Disk changed · Ctrl+D Diff · Ctrl+Z Undo"
		}
		if msg.tool != nil {
			m.addOpenFileSummary(msg.tool, change)
		}
	}
	if retry {
		return m.checkIDEChanges(nil)
	}
	return nil
}

// Preserve the Git summary for other files and prefer the editor's counts
// when the same open file was also reported by Git.
func (m *Model) addOpenFileSummary(tool *ToolCallItem, change *ideExternalChange) {
	name, err := filepath.Rel(m.orch.Paths.WorkspaceDir(), change.after.path)
	if err != nil || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
		name = change.after.path
	}
	name = filepath.ToSlash(name)
	action := "Modified"
	if !change.before.exists {
		action = "Added"
	} else if !change.after.exists {
		action = "Deleted"
	}
	line := action + " " + strconv.QuoteToGraphic(name)
	if !change.tooManyLines {
		line += fmt.Sprintf(" (+%d / −%d)", change.added, change.removed)
	}
	lines := strings.Split(tool.fileChanges, "\n")
	for i, existing := range lines {
		_, rest, _ := strings.Cut(existing, " ")
		if quoted := strconv.QuoteToGraphic(name); rest == quoted || strings.HasPrefix(rest, quoted+" (") {
			lines[i] = line
			tool.fileChanges = strings.Join(lines, "\n")
			return
		}
	}
	if tool.fileChanges == "" {
		tool.fileChanges = line
	} else {
		tool.fileChanges += "\n" + line
	}
}

func (s *ideScreen) renderDiff(sty Styles, width, rows int) []string {
	diff := s.change
	s.diffOffset = min(s.diffOffset, max(0, len(diff.lines)-max(1, rows)))
	out := make([]string, 0, min(rows, len(diff.lines)))
	added := lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.DiffInsertFg))
	removed := lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.DiffDeleteFg))
	for _, line := range diff.lines[s.diffOffset:min(s.diffOffset+rows, len(diff.lines))] {
		raw := line.text
		if len(raw) > width*8 {
			raw = raw[:width*8]
		}
		text := fmt.Sprintf("%4d %c %s", line.number, line.kind, ideDisplayText([]rune(raw)))
		text = TruncateANSI(text, width, "…")
		switch line.kind {
		case '+':
			text = added.Render(text)
		case '-':
			text = removed.Render(text)
		}
		out = append(out, text)
	}
	if len(out) == 0 {
		message := "File metadata or line endings changed"
		if diff.tooManyLines {
			message = "File exceeds the iPhone diff's line limit"
		}
		out = append(out, sty.DialogHint.Render(message))
	}
	return out
}

func (m *Model) restoreIDETable(redo bool) tea.Cmd {
	s := m.ide
	if s.change == nil || s.diskConflict || redo && s.tableDraft == nil || !redo && s.tableDraft != nil {
		return nil
	}
	target, draft := s.disk, (*ideDiskFile)(nil)
	if !redo {
		target = s.change.before
		draft = &target
	}
	s.pending = true
	return func() tea.Msg {
		table, err := parseIDETable(s.ctx, target.text)
		return ideTableRestoreMsg{screen: s, table: table, draft: draft, err: err}
	}
}

func sameIDEFileMetadata(disk ideDiskFile) bool {
	if disk.path == "" {
		return true
	}
	info, err := os.Stat(disk.path)
	return err == nil && disk.exists && info.Size() == int64(len(disk.text)) && info.ModTime() == disk.mod
}

func sameIDEDiskContent(a, b ideDiskFile) bool {
	return a.path == b.path && a.exists == b.exists && a.perm == b.perm && a.text == b.text
}

func (s *ideScreen) diffKey(key string, page int) bool {
	switch key {
	case "up":
		s.diffOffset--
	case "down":
		s.diffOffset++
	case "pgup":
		s.diffOffset -= page
	case "pgdown":
		s.diffOffset += page
	case "home":
		s.diffOffset = 0
	case "end":
		s.diffOffset = len(s.change.lines)
	default:
		return false
	}
	s.diffOffset = max(0, s.diffOffset)
	return true
}

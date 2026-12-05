package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/atotto/clipboard"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

type ideScreen struct {
	ctx           context.Context
	cancel        context.CancelFunc
	path          textinput.Model
	browser       *ideBrowser
	returnBrowser *ideBrowser
	buffer        *ideBuffer
	search        *ideSearch
	jump          *textinput.Model
	terminal      *ideTerminal
	outputOffset  int
	pending       bool
	dragging      bool
	confirmExit   bool
	message       string
}

type ideOpenedMsg struct {
	screen *ideScreen
	buffer *ideBuffer
	dir    *ideDirectory
	prefs  *idePreferences
	err    error
}

type ideSavedMsg struct {
	screen   *ideScreen
	saved    bool
	terminal *ideTerminal
	err      error
}

type ideClipboardMsg struct {
	screen     *ideScreen
	text       string
	paste, cut bool
	err        error
}

type ideTickMsg struct{ terminal *ideTerminal }

func (m *Model) openIDE(path string) tea.Cmd {
	screen := &ideScreen{path: textinput.New()}
	screen.ctx, screen.cancel = context.WithCancel(context.Background())
	screen.path.Placeholder = "Path relative to the workspace"
	screen.path.Prompt = "Path  "
	screen.path.Width = max(1, m.width-8)
	screen.path.CharLimit = 4096
	m.ide = screen
	m.overlay = overlayIDE
	focus := screen.path.Focus()
	if path == "" {
		path = m.orch.Paths.WorkspaceDir()
	}
	screen.path.SetValue(path)
	return tea.Batch(focus, m.loadIDEFile(path))
}

func (m *Model) loadIDEFile(path string) tea.Cmd {
	screen := m.ide
	path = strings.TrimSpace(path)
	if path == "" {
		screen.message = "Enter a file path"
		return nil
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(m.orch.Paths.WorkspaceDir(), path)
	}
	screen.pending, screen.message = true, "Opening file…"
	limit := 4 << 20
	if iphoneMode.Load() {
		limit = 512 << 10
	}
	loadPreferences := m.idePreferences == nil
	return func() tea.Msg {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			dir, err := readIDEDirectory(screen.ctx, path, iphoneMode.Load())
			return ideOpenedMsg{screen: screen, dir: dir, err: err}
		}
		buffer, err := openIDEBuffer(path, limit)
		msg := ideOpenedMsg{screen: screen, buffer: buffer, err: err}
		if err == nil && loadPreferences {
			prefs := loadIDEPreferences()
			msg.prefs = &prefs
		}
		return msg
	}
}

func (m *Model) closeIDE() {
	if m.ide != nil {
		m.ide.cancel()
		m.ide = nil
		m.overlay = overlayNone
	}
}

func (m *Model) shutdownIDE() {
	if m.ide != nil && m.ide.terminal != nil {
		t := m.ide.terminal
		if finished, _ := t.status(); !finished {
			t.process.Stop()
		}
	}
	m.closeIDE()
}

func (m *Model) saveIDE(run bool) tea.Cmd {
	screen := m.ide
	buffer := screen.buffer
	width, height := max(1, m.width), max(1, m.height-2)
	team := m.orch.Paths.TeamDir()
	screen.pending, screen.message = true, "Saving file…"
	if run {
		screen.message = "Starting execution…"
	}
	return func() tea.Msg {
		if err := buffer.save(); err != nil {
			return ideSavedMsg{screen: screen, err: err}
		}
		msg := ideSavedMsg{screen: screen, saved: true}
		if run && screen.ctx.Err() == nil {
			msg.terminal, msg.err = startIDETerminal(screen.ctx, buffer.path, team, width, height)
		}
		return msg
	}
}

func ideTerminalTick(terminal *ideTerminal) tea.Cmd {
	return tea.Tick(60*time.Millisecond, func(time.Time) tea.Msg {
		return ideTickMsg{terminal}
	})
}

func resizeIDETerminal(terminal *ideTerminal, width, height int) tea.Cmd {
	return func() tea.Msg {
		_ = terminal.process.Resize(max(1, width), max(1, height-2))
		return nil
	}
}

func (m *Model) handleIDEKey(key tea.KeyMsg) tea.Cmd {
	s := m.ide
	if s == nil {
		return nil
	}
	s.dragging = false
	if s.pending {
		if s.browser != nil && key.Type == tea.KeyEsc {
			m.closeIDE()
		}
		return nil
	}
	if t := s.terminal; t != nil {
		finished, _ := t.status()
		switch key.String() {
		case "ctrl+c":
			return nil
		case "ctrl+a":
			key.Type = tea.KeyCtrlC // Send the foreground program's interrupt byte.
		case "ctrl+e":
			if !finished {
				s.message = "Stopping…"
				return func() tea.Msg { t.process.Stop(); return nil }
			}
			return nil
		case "esc":
			if finished {
				s.terminal = nil
				s.message = ""
				return nil
			}
		case "ctrl+r":
			if finished {
				s.terminal = nil
				return m.saveIDE(true)
			}
		}
		if finished {
			switch key.String() {
			case "up":
				s.outputOffset++
			case "down":
				s.outputOffset = max(0, s.outputOffset-1)
			case "pgup":
				s.outputOffset += max(1, m.height-2)
			case "pgdown":
				s.outputOffset = max(0, s.outputOffset-max(1, m.height-2))
			}
		}
		if !finished {
			if input := t.keyBytes(key); len(input) > 0 {
				if len(input) > 64<<10 {
					s.message = "Paste is too large for terminal input"
					return nil
				}
				select {
				case t.input <- input:
					s.message = ""
				default:
					s.message = "Terminal input is busy"
				}
			}
		}
		return nil
	}

	if s.search != nil {
		return m.handleIDESearchKey(key)
	}
	if s.jump != nil {
		return m.handleIDEJumpKey(key)
	}

	if key.String() == "esc" {
		if s.buffer != nil && s.buffer.dirty && !s.confirmExit {
			s.confirmExit = true
			s.message = "Unsaved changes. Ctrl+S saves. Esc again closes."
		} else if s.returnBrowser != nil && s.buffer != nil {
			s.browser, s.returnBrowser = s.returnBrowser, nil
			s.buffer, s.search = nil, nil
			s.confirmExit, s.message = false, ""
		} else {
			m.closeIDE()
		}
		return nil
	}
	s.confirmExit = false
	s.message = ""
	if s.browser != nil {
		return m.handleIDEBrowserKey(key)
	}
	if s.buffer == nil {
		if key.Type == tea.KeyEnter {
			return m.loadIDEFile(s.path.Value())
		}
		var cmd tea.Cmd
		s.path, cmd = s.path.Update(key)
		return cmd
	}

	b := s.buffer
	width := max(1, m.width-b.gutterWidth())
	if b.moveForKey(key, width, max(1, m.height-2)) {
		b.manualScroll = false
		return nil
	}
	var insert string
	switch key.String() {
	case "ctrl+f":
		return m.openIDESearch()
	case "ctrl+l":
		return m.openIDEJump()
	case "ctrl+s":
		return m.saveIDE(false)
	case "ctrl+r":
		return m.saveIDE(true)
	case "ctrl+w":
		b.hardWrap = !b.hardWrap
		b.top.part, b.left = 0, 0
		m.idePreferences.HardWrap = b.hardWrap
		return m.saveIDEPreferences()
	case "ctrl+a":
		b.manualScroll = false
		b.anchor, b.marked = idePoint{}, true
		b.row = len(b.lines) - 1
		b.col = len(b.lines[b.row].text)
	case "backspace", "delete":
		b.manualScroll = false
		b.deleteAtCursor(key.Type == tea.KeyBackspace)
	case "ctrl+z", "ctrl+y":
		if !b.applyHistory(key.Type == tea.KeyCtrlY) {
			s.message = "No more edits"
		} else {
			b.manualScroll = false
		}
	case "enter":
		insert = "\n"
	case "tab", "shift+tab":
		if key.Type == tea.KeyShiftTab || b.selection() != nil {
			if !b.indent(key.Type == tea.KeyShiftTab) {
				s.message = "Edit exceeds the buffer limit"
			} else {
				b.manualScroll = false
			}
		} else {
			insert = "\t"
		}
	case "ctrl+c", "ctrl+x", "ctrl+v":
		return m.ideClipboard(key.Type)
	default:
		if key.Type == tea.KeyRunes || key.Type == tea.KeySpace {
			insert = string(key.Runes)
		}
	}
	if insert != "" {
		if b.insert(insert, width, !key.Paste) {
			b.manualScroll = false
		} else {
			s.message = "Edit exceeds the buffer limit"
		}
	}
	return nil
}

func (m *Model) openIDEJump() tea.Cmd {
	input := textinput.New()
	input.Prompt = fmt.Sprintf("Go to line (1-%d)  ", len(m.ide.buffer.lines))
	input.CharLimit = 10
	m.ide.jump = &input
	return m.ide.jump.Focus()
}

func (m *Model) handleIDEJumpKey(key tea.KeyMsg) tea.Cmd {
	s := m.ide
	s.message = ""
	switch key.Type {
	case tea.KeyEsc, tea.KeyCtrlL:
		s.jump = nil
	case tea.KeyEnter:
		line, err := strconv.Atoi(strings.TrimSpace(s.jump.Value()))
		if err != nil || line < 1 || line > len(s.buffer.lines) {
			s.message = "Enter a line number in range"
			return nil
		}
		b := s.buffer
		b.row, b.col = line-1, 0
		b.marked, b.manualScroll = false, false
		s.jump = nil
	default:
		var cmd tea.Cmd
		*s.jump, cmd = s.jump.Update(key)
		return cmd
	}
	return nil
}

func (m *Model) ideClipboard(key tea.KeyType) tea.Cmd {
	screen := m.ide
	if key == tea.KeyCtrlV {
		screen.pending = true
		return func() tea.Msg {
			text, err := clipboard.ReadAll()
			return ideClipboardMsg{screen: screen, text: text, paste: true, err: err}
		}
	}
	selection := screen.buffer.selection()
	if selection == nil {
		screen.message = "Select text to copy"
		return nil
	}
	text := screen.buffer.textRange(selection.start, selection.end)
	screen.pending = true
	return func() tea.Msg {
		return ideClipboardMsg{screen: screen, cut: key == tea.KeyCtrlX, err: copyTextToClipboard(screen.ctx, text)}
	}
}

func (m *Model) finishIDEClipboard(msg ideClipboardMsg) {
	screen := m.ide
	screen.pending = false
	if msg.err != nil {
		screen.message = msg.err.Error()
		return
	}
	switch {
	case msg.paste:
		if !screen.buffer.insert(msg.text, max(1, m.width-screen.buffer.gutterWidth()), false) {
			screen.message = "Edit exceeds the buffer limit"
		} else {
			screen.buffer.manualScroll = false
		}
	case msg.cut:
		screen.buffer.deleteAtCursor(false)
		screen.buffer.manualScroll = false
		screen.message = "Cut selection"
	default:
		screen.message = "Copied selection"
	}
}

func (m *Model) renderIDE(width, height int) string {
	s := m.ide
	title, footer := "IDE", "Enter Open   Esc Close"
	var body []string
	rows := max(0, height-2)
	switch {
	case s.terminal != nil:
		title = "Execution · " + filepath.Base(s.buffer.path)
		footer = "Ctrl+A Interrupt   Ctrl+E Stop   exit or Ctrl+D closes the shell"
		if finished, err := s.terminal.status(); finished {
			footer = "Exit 0   Ctrl+R Run again   Esc Editor"
			if err != nil {
				footer = fmt.Sprintf("%v   Ctrl+R Run again   Esc Editor", err)
			}
		}
		body, s.outputOffset = s.terminal.output(width, rows, s.outputOffset)
	case s.buffer != nil:
		b := s.buffer
		title = "IDE · " + filepath.Base(b.path)
		if b.dirty {
			title += " ●"
		}
		wrap := "Soft"
		if b.hardWrap {
			wrap = "Hard"
		}
		footer = wrap + " wrap [Ctrl+W]  Ctrl+L Line  Ctrl+F Find/Replace  Shift+Arrows Select  Ctrl+R Run  Ctrl+S Save"
		if s.search != nil {
			title += " · Find and Replace"
			matchCase := "off"
			if m.idePreferences.MatchCase {
				matchCase = "on"
			}
			footer = "Match Case " + matchCase + " [Ctrl+T]  Tab Field  Ctrl+F/N Next  Ctrl+P Previous  Ctrl+R Replace"
			perField := min(2, rows/2)
			if perField > 0 {
				body = b.render(m.sty, width, rows-2*perField, s.search.match)
				for len(body) < rows-2*perField {
					body = append(body, "")
				}
				for _, field := range []*textarea.Model{&s.search.input, &s.search.replacement} {
					field.SetHeight(perField)
					field.SetWidth(max(1, width-1))
					body = append(body, strings.Split(field.View(), "\n")...)
				}
			} else {
				body = []string{s.search.activeInput().View()}
			}
		} else {
			body = b.render(m.sty, width, rows, b.selection())
		}
	case s.browser != nil:
		title, footer, body = m.renderIDEBrowser(s.browser, width, height)
	default:
		body = []string{s.path.View()}
	}
	if s.jump != nil {
		s.jump.Width = max(1, min(s.jump.CharLimit, width-len(s.jump.Prompt)-1))
		footer = s.jump.View()
		if s.message != "" {
			footer += "  " + s.message
		}
	} else if s.message != "" {
		footer = s.message
	}
	lines := []string{m.sty.HeaderTitle.Render(TruncateANSI(title, width, "…"))}
	for i := 0; i < rows; i++ {
		if i < len(body) {
			lines = append(lines, TruncateANSI(body[i], width, "…"))
		} else {
			lines = append(lines, "")
		}
	}
	if height > 1 {
		lines = append(lines, m.sty.DialogHint.Render(TruncateANSI(footer, width, "…")))
	}
	return strings.Join(lines, "\n")
}

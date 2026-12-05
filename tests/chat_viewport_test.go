package tests

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/session"
	"github.com/rock-lab/fedlite/internal/tui"
)

func TestDesktopChatClickOpensVisibleMarkdownLink(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("uses a POSIX browser launcher fixture")
	}
	m, orch, _ := newChatTestModel(t)
	const label = "Open docs"
	const target = "https://example.com/docs;section=2"
	agent := orch.ActiveAgent()
	orch.Sessions.SetHistory(agent.Name, []session.HistoryMessage{
		{Role: "ai", Content: "前置 [" + label + "](" + target + ")"},
	})
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlK})
	m.ApplyResumeFlag(1)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.View()
	m.Update(tea.WindowSizeMsg{Width: 44, Height: 20})
	frame := m.View()
	x, y := -1, -1
	for row, line := range strings.Split(ansi.Strip(frame), "\n") {
		if index := strings.Index(line, label); index >= 0 {
			x, y = ansi.StringWidth(line[:index]), row
			break
		}
	}
	if y < 0 {
		t.Fatalf("link label was missing after resizing:\n%s", ansi.Strip(frame))
	}

	bin := t.TempDir()
	opened := filepath.Join(bin, "opened")
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	t.Setenv("PATH", bin)
	t.Setenv("FEDLITE_TEST_OPENED", opened)
	if err := os.WriteFile(filepath.Join(bin, opener),
		[]byte("#!/bin/sh\nprintf '%s' \"$1\" > \"$FEDLITE_TEST_OPENED\"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	click := tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
	_, cmd := m.Update(click)
	if cmd == nil {
		t.Fatal("click did not schedule a browser launch")
	}
	if msg := cmd(); msg != nil {
		t.Fatalf("launch returned UI feedback: %v", msg)
	}
	if !waitForIDECondition(t.Context(), func() bool {
		got, err := os.ReadFile(opened)
		return err == nil && string(got) == target
	}) {
		got, err := os.ReadFile(opened)
		t.Fatalf("launcher received %q, want %q (read error: %v)", got, target, err)
	}
}

func TestComposerUsesAgentAccentAndTerminalBackground(t *testing.T) {
	profile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(profile) })

	m, orch, _ := newChatTestModel(t)
	first := orch.ActiveAgent()
	first.Color = "#112233"
	second := config.DefaultAgentConfig("Second Agent")
	second.Color = "#445566"
	for _, agent := range []config.AgentConfig{first, second} {
		if err := orch.Agents.SaveAgent(agent); err != nil {
			t.Fatal(err)
		}
	}
	orch.SelectAgent(first.Name)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})

	checkComposer := func(agentFG string, palette tui.ThemePalette) {
		t.Helper()
		lines := strings.Split(m.View(), "\n")
		for i, line := range lines {
			if !strings.HasPrefix(ansi.Strip(line), "╔") {
				continue
			}
			if i+5 >= len(lines) {
				t.Fatal("composer or buffer lines were clipped")
			}
			text := lipgloss.NewStyle().Foreground(lipgloss.Color(palette.FgBase))
			firstRow, secondRow := ansi.Strip(lines[i+2]), ansi.Strip(lines[i+3])
			if !strings.Contains(line, agentFG) ||
				!strings.Contains(lines[i+2], agentFG+"m >> ") ||
				!strings.Contains(firstRow, " >> Draft") || !strings.Contains(secondRow, "::: Continuation") ||
				!strings.Contains(lines[i+3], text.Render("Continuation")) {
				t.Fatalf("composer style or prompts did not match:\n%q", lines[i:i+6])
			}
			if strings.Trim(ansi.Strip(lines[i+1]), "║ ") != "" ||
				strings.Trim(ansi.Strip(lines[i+4]), "║ ") != "" || !strings.HasPrefix(ansi.Strip(lines[i+5]), "╚") {
				t.Fatal("expected one blank row above and below the text inside the composer")
			}
			if strings.Contains(strings.Join(lines[i:i+6], "\n"), "48;2;") {
				t.Fatal("the composer overrides the terminal background")
			}
			return
		}
		t.Fatal("no double-line composer border")
	}

	typeDraft := func() {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("Draft")})
		m.Update(tea.KeyMsg{Type: tea.KeyCtrlJ})
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("Continuation")})
	}
	typeDraft()
	initial := tui.LoadTheme(orch.Paths.LoadTeamSettings().Theme).Palette
	checkComposer("38;2;17;34;51", initial)
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlT})
	checkComposer("38;2;17;34;51", initial)
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
	checkComposer("38;2;68;85;102", initial)

	m.Update(tea.KeyMsg{Type: tea.KeyCtrlK})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/theme kitt")})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	typeDraft()
	checkComposer("38;2;68;85;102", tui.LoadTheme("kitt").Palette)
}

func TestThemeDialogAndCompletionsHaveContinuousFill(t *testing.T) {
	profile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(profile) })
	m, _, _ := newChatTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 44, Height: 24})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	checkPanelBackground(t, m.View(), "╭│╰")
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/theme")})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	checkPanelBackground(t, m.View(), "╭│╰")

	tui.SetIPhoneMode(true)
	t.Cleanup(func() { tui.SetIPhoneMode(false) })
	compact := tui.RenderCompletionsPopup(tui.LoadTheme("kitt"), []tui.CompletionCandidate{
		{Label: "/help", Desc: "Show all commands"}, {Label: "/theme", Desc: "Switch theme"},
	}, 0, 44)
	checkPanelBackground(t, compact, "")
}

// Check the actual terminal background at each cell between the panel's
// borders, including the spaces after a wrapped or differently styled label.
func checkPanelBackground(t *testing.T, frame, borders string) {
	t.Helper()
	rows := 0
	for _, line := range strings.Split(frame, "\n") {
		plain := ansi.Strip(line)
		start, end := 0, ansi.StringWidth(plain)
		if borders != "" {
			start = strings.IndexAny(plain, borders)
			if start < 0 || plain[:start] != strings.Repeat(" ", start) {
				continue
			}
			end = ansi.StringWidth(strings.TrimRight(plain, " "))
		}
		rows++
		filled, column, state := false, 0, ansi.NormalState
		for rest := line; rest != ""; {
			seq, width, size, next := ansi.DecodeSequence(rest, state, nil)
			rest, state = rest[size:], next
			if strings.HasPrefix(seq, "\x1b[") && strings.HasSuffix(seq, "m") {
				params := strings.Split(seq[2:len(seq)-1], ";")
				for i := 0; i < len(params); i++ {
					switch params[i] {
					case "", "0", "49":
						filled = false
					case "38", "48":
						filled = filled || params[i] == "48"
						i += 4 // TrueColor mode and the three RGB components.
					}
				}
			}
			if width > 0 && column >= start && column < end && !filled {
				t.Fatalf("terminal background at cell %d in %q", column, line)
			}
			column += width
		}
	}
	if rows == 0 {
		t.Fatal("no panel rows found")
	}
}

func TestDesktopArrowEscapeSequences(t *testing.T) {
	m, _, hooks := newChatTestModel(t)
	input, keys := io.Pipe()
	capture := &terminalCapture{changed: make(chan struct{}, 1)}
	p := tea.NewProgram(&m, tea.WithInput(input), tea.WithOutput(capture), tea.WithoutSignalHandler())
	hooks.SetProgram(p)
	done := make(chan error, 1)
	go func() {
		_, err := p.Run()
		done <- err
	}()
	t.Cleanup(func() {
		p.Quit()
		_ = keys.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})

	p.Send(tea.WindowSizeMsg{Width: 80, Height: 25})
	p.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/help terminal-arrow-history")})
	p.Send(tea.KeyMsg{Type: tea.KeyEnter})
	offset := len(capture.waitFor(t, "Purge checkpoints and exit"))
	for _, pair := range [][2]string{{"\x1b[A", "\x1b[B"}, {"\x1bOA", "\x1bOB"}, {"\x1b[1;1A", "\x1b[1;1:1B"}, {"\x1b[57352u", "\x1b[57353u"}} {
		if _, err := io.WriteString(keys, pair[0]); err != nil {
			t.Fatal(err)
		}
		offset = len(capture.waitForAfter(t, "terminal-arrow-history", offset))
		if _, err := io.WriteString(keys, pair[1]); err != nil {
			t.Fatal(err)
		}
		offset = len(capture.waitForAfter(t, "Message, &file", offset))
	}
}

func TestDesktopChatViewportResizesAndScrolls(t *testing.T) {
	m, _, _ := newChatTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 88, Height: 21})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/help")})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	checkFrame := func(width, height int) string {
		t.Helper()
		raw := m.View()
		lines := strings.Split(raw, "\n")
		if len(lines) != height {
			t.Fatalf("frame height %d, want %d", len(lines), height)
		}
		for _, line := range lines {
			if n := ansi.StringWidth(line); n > width {
				t.Fatalf("line width %d exceeds terminal width %d", n, width)
			}
		}
		if !strings.Contains(ansi.Strip(lines[0]), "FED-LITE") {
			t.Fatal("header is not pinned above the transcript")
		}
		return ansi.Strip(raw)
	}

	tail := checkFrame(88, 21)
	m.Update(tea.KeyMsg{Type: tea.KeyPgUp})
	scrolled := checkFrame(88, 21)
	if !strings.Contains(scrolled, "Jump to latest") || scrolled == tail {
		t.Fatal("Page Up did not scroll away from the chat tail")
	}

	// Simulate Termux changing its font size, then typing a completion.
	m.Update(tea.WindowSizeMsg{Width: 38, Height: 15})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/agen")})
	resized := checkFrame(38, 15)
	if !strings.Contains(resized, "Jump to latest (Esc)") || !strings.Contains(resized, "/agen") {
		t.Fatalf("resize lost the scrolling state or the draft:\n%s", resized)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if got := checkFrame(38, 15); strings.Contains(got, "Jump to latest") || !strings.Contains(got, "/agen") {
		t.Fatalf("Esc did not go back to the tail with the draft intact:\n%s", got)
	}
	for range len("/agen") {
		m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	}
	m.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelUp})
	if got := checkFrame(38, 15); !strings.Contains(got, "Jump to latest") {
		t.Fatal("mouse wheel did not scroll the viewport")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlK})
	m.Update(tea.WindowSizeMsg{Width: 88, Height: 23})
	if got := checkFrame(88, 23); strings.Contains(got, "Jump to latest") {
		t.Fatal("fresh chat inherited the viewport's scroll position")
	}
}

func TestDesktopCyclesWrappedPromptHistory(t *testing.T) {
	m, _, _ := newChatTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 46, Height: 28})
	for _, command := range []string{"/help", "/help " + strings.Repeat("word ", 22) + "previous-prompt"} {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(command)})
		m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	}
	checkComposer := func(want string) {
		t.Helper()
		frame := ansi.Strip(m.View())
		start, end := strings.LastIndex(frame, "╔"), strings.LastIndex(frame, "╚")
		if start < 0 || end < start || !strings.Contains(frame[start:end], want) {
			t.Fatalf("composer does not contain %q:\n%s", want, frame)
		}
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	checkComposer("previous-prompt")
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	checkComposer("/help")
	// A non-key update while a slash command is recalled must not reopen completions.
	m.Update(struct{}{})
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	checkComposer("previous-prompt")
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	checkComposer("Message, &file")
}

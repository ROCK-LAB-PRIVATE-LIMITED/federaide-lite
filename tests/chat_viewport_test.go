package tests

import (
	"io"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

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
	offset := len(capture.waitFor(t, "/mouse"))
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
	if !strings.Contains(resized, "Jump to latest") || !strings.Contains(resized, "/agen") {
		t.Fatalf("resize lost the scrolling state or the draft:\n%s", resized)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	for range len("/agen") {
		m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnd})
	if got := checkFrame(38, 15); strings.Contains(got, "Jump to latest") {
		t.Fatal("End did not go back to the tail")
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
		start, end := strings.LastIndex(frame, "┏"), strings.LastIndex(frame, "┗")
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

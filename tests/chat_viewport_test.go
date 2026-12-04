package tests

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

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

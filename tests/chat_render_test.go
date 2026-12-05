package tests

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/rock-lab/fedlite/internal/tui"
)

type terminalCapture struct {
	mu      sync.Mutex
	data    bytes.Buffer
	changed chan struct{}
}

func (c *terminalCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, err := c.data.Write(p)
	select {
	case c.changed <- struct{}{}:
	default:
	}
	return n, err
}

func (c *terminalCapture) contents() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.data.String()
}

func (c *terminalCapture) waitFor(t *testing.T, marker string) string {
	t.Helper()
	return c.waitForAfter(t, marker, 0)
}

func (c *terminalCapture) waitForAfter(t *testing.T, marker string, offset int) string {
	t.Helper()
	timeout := time.NewTimer(3 * time.Second)
	defer timeout.Stop()
	for {
		if output := c.contents(); strings.Contains(ansi.Strip(output[offset:]), marker) {
			return output
		}
		select {
		case <-c.changed:
		case <-timeout.C:
			t.Fatalf("terminal output did not contain %q", marker)
		}
	}
}

func TestIPhoneTerminalResultsDoNotRedrawScrollback(t *testing.T) {
	tui.SetIPhoneMode(true)
	t.Cleanup(func() { tui.SetIPhoneMode(false) })

	m, orch, hooks := newChatTestModel(t)
	capture := &terminalCapture{changed: make(chan struct{}, 1)}
	p := tea.NewProgram(&m, tea.WithInput(nil),
		tea.WithOutput(capture), tea.WithoutSignalHandler(), tea.WithFPS(60))
	hooks.SetProgram(p)

	done := make(chan error, 1)
	go func() {
		_, err := p.Run()
		done <- err
	}()
	t.Cleanup(func() {
		p.Quit()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	p.Send(tea.WindowSizeMsg{Width: 60, Height: 26})

	agent := orch.ActiveAgent()
	hooks.OnToolCall(agent.Name, agent.Color, "read", map[string]any{"path": "page.pdf"})
	hooks.OnToolResult(agent.Name, agent.Color, "read", "PDF attachment finished")
	initial := capture.waitFor(t, "PDF attachment finished")

	hooks.OnToolCall(agent.Name, agent.Color, "run_terminal_command", map[string]any{"command": "echo done"})
	hooks.OnTerminalFileChanges(agent.Name, "run_terminal_command", `Modified "main.go" (+1 / −1)`)
	hooks.OnToolResult(agent.Name, agent.Color, "run_terminal_command", "Terminal command finished")
	capture.waitFor(t, "Terminal command finished")
	capture.waitFor(t, `Modified "main.go" (+1 / −1)`)
	hooks.OnToolCall(agent.Name, agent.Color, "resume_terminal_command", nil)
	hooks.OnToolError(agent.Name, agent.Color, "resume_terminal_command", "Error: Terminal command failed")
	output := capture.waitFor(t, "Terminal command failed")

	tail := output[len(initial):]
	if strings.Contains(tail, ansi.EraseEntireScreen) ||
		strings.Contains(ansi.Strip(tail), "PDF attachment finished") {
		t.Fatalf("terminal tool completion cleared or reprinted the chat (clears %d, repeated results %d)",
			strings.Count(tail, ansi.EraseEntireScreen), strings.Count(ansi.Strip(tail), "PDF attachment finished"))
	}
}

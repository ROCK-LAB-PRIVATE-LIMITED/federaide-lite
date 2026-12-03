package tests

import (
	"fmt"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/orchestrator"
	"github.com/rock-lab/fedlite/internal/tui"
)

// This is the representation Bubble Tea v1 supplies for an unhandled CSI key.
type csiKey string

func (k csiKey) String() string { return fmt.Sprintf("?CSI%+v?", []byte(k)) }

func newChatTestModel(t *testing.T) (tui.Model, *orchestrator.Orchestrator, *tui.Hooks) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if got := config.SysDir(); got != filepath.Join(home, ".fedlite") {
		t.Fatalf("unexpected runtime directory: %s", got)
	}
	gs := config.LoadGlobalSettings()
	gs.UseOSKeychain = false
	gs.EmbeddingProvider = "disabled"
	if err := config.SaveGlobalSettings(gs); err != nil {
		t.Fatal(err)
	}

	hooks := tui.NewHooks()
	t.Cleanup(hooks.Close)
	orch, err := orchestrator.New(t.TempDir(), hooks)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = orch.Close() })
	if err := orch.Keystore.Unlock("test passphrase"); err != nil {
		t.Fatal(err)
	}
	m := tui.NewModel(orch, hooks)
	return m, orch, hooks
}

func TestChatShortcutsAndTeamSwitch(t *testing.T) {
	m, orch, _ := newChatTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	first := orch.Sessions.CurrentSessionID()
	orch.Sessions.InitAgentSession(orch.ActiveAgent(), orch.Agents.AllAgents())
	orch.Sessions.BroadcastMessage("User", "Saved conversation", false, nil, nil, nil)

	m.Update(csiKey("107;6u"))
	nomem := orch.Sessions.CurrentSessionID()
	if nomem == first || !orch.Sessions.IsNoMemory() {
		t.Fatalf("Ctrl+Shift+K didn't start a fresh no-memory chat: %s", nomem)
	}

	m.Update(tea.KeyMsg{Type: tea.KeyCtrlL})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := orch.Sessions.CurrentSessionID(); got != first {
		t.Fatalf("Ctrl+L then Enter didn't load the saved chat: got %s, want %s", got, first)
	}

	m.Update(csiKey("107;5u"))
	normal := orch.Sessions.CurrentSessionID()
	if normal == first || orch.Sessions.IsNoMemory() {
		t.Fatalf("Ctrl+K didn't start a fresh normal chat: %s", normal)
	}

	orch.Sessions.InitAgentSession(orch.ActiveAgent(), orch.Agents.AllAgents())
	orch.Sessions.BroadcastMessage("User", "Prior team's chat", false, nil, nil, nil)
	destination := filepath.Join(config.HomeDir(), "another-team")
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/team switch " + destination)})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := orch.Paths.TeamDir(); got != destination {
		t.Fatalf("team did not switch: %s", got)
	}
	if got := orch.Sessions.CurrentSessionID(); got == normal || orch.Sessions.IsNoMemory() ||
		len(orch.Sessions.ActiveAgentNames()) != 0 {
		t.Fatalf("team switch retained the previous chat: %s", got)
	}
}

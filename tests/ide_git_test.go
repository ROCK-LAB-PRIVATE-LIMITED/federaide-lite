package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestIDEGitOpensSelectedFolderAndShowsCommitDiff(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git unavailable")
	}
	m, o, hooks := newChatTestModel(t)
	folder := filepath.Join(o.Paths.WorkspaceDir(), "selected-project")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = folder
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %s %v", args, out, err)
		}
	}
	git("init")
	for name, contents := range map[string]string{"alpha.txt": "visible alpha marker\n", "beta.txt": "visible beta marker\n"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".")
	git("-c", "user.name=IDE Test", "-c", "user.email=ide@example.test", "-c", "commit.gpgsign=false", "commit", "-m", "Fixture commit")
	git("-c", "tag.gpgSign=false", "tag", "test-v1")

	capture := &terminalCapture{changed: make(chan struct{}, 1)}
	p := tea.NewProgram(&m, tea.WithInput(nil), tea.WithOutput(capture), tea.WithoutSignalHandler())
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
	press := func(key tea.KeyType) { p.Send(tea.KeyMsg{Type: key}) }
	typeText := func(text string) { p.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text)}) }

	p.Send(tea.WindowSizeMsg{Width: 140, Height: 28})
	typeText("/ide")
	press(tea.KeyEnter)
	capture.waitFor(t, "selected-project")
	press(tea.KeyCtrlG)
	capture.waitFor(t, "No changes in this view.")
	typeText("2")
	capture.waitFor(t, "test-v1")
	press(tea.KeyEnter)
	capture.waitFor(t, "visible alpha marker")
	both := capture.waitFor(t, "visible beta marker")
	typeText("f")
	capture.waitForAfter(t, "alpha.txt", len(both))
	press(tea.KeyDown)
	press(tea.KeyEnter)
	one := capture.waitForAfter(t, "visible alpha marker", len(both))
	if strings.Contains(one[len(both):], "visible beta marker") {
		t.Fatal("file diff included another file")
	}
	press(tea.KeyEsc)
	typeText("4")
	capture.waitFor(t, "Fetch updates and tags")
	typeText("e")
	capture.waitFor(t, "Personal access token")
	const token = "secret-ide-fixture-pat"
	const remote = "https://example.test/test/repo.git"
	typeText(remote)
	press(tea.KeyTab)
	typeText("ide-user")
	press(tea.KeyTab)
	typeText(token)
	press(tea.KeyCtrlS)
	out := capture.waitFor(t, "Git operation completed.")
	if strings.Contains(out, token) {
		t.Fatal("PAT appeared in terminal output")
	}
	cfg, err := os.ReadFile(filepath.Join(folder, ".git", "config"))
	if err != nil || !strings.Contains(string(cfg), remote) || strings.Contains(string(cfg), token) {
		t.Fatal("remote URL and credentials were stored incorrectly")
	}
	press(tea.KeyCtrlG)
}

func TestInlineGitTokensStayOutOfChatHistory(t *testing.T) {
	m, _, _ := newChatTestModel(t)
	const token = "legacy-inline-pat-test"
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	for _, command := range []string{"git", "relay"} {
		line := "/team " + command + " https://example.test/repo user " + token
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(line)})
		m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		m.Update(tea.KeyMsg{Type: tea.KeyUp})
		if view := m.View(); strings.Contains(view, token) {
			t.Fatal("inline Git token was retained in chat or history")
		}
	}
}

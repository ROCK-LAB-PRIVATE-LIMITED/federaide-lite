package tests

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/rock-lab/fedlite/internal/llm"
	"github.com/rock-lab/fedlite/internal/tui"
)

func TestGuidedOnboardingKeepsEditsWhenMovingBetweenSteps(t *testing.T) {
	m, orch, _ := newChatTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 84, Height: 30})
	press := func(key tea.KeyType) { m.Update(tea.KeyMsg{Type: key}) }
	typeText := func(value string) { m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(value)}) }
	replaceInput := func(value string) {
		press(tea.KeyCtrlU)
		typeText(value)
	}
	check := func(title, value string) { checkOnboarding(t, &m, title, value) }

	typeText("/onboarding Nova")
	press(tea.KeyEnter)
	check("SETUP 1/6", "OpenRouter")
	replaceInput("gemini")
	press(tea.KeyRight)
	check("SETUP 2/6", "gemini-3.5-flash-lite")
	replaceInput("gemini-custom")
	press(tea.KeyLeft)
	check("SETUP 1/6", "Google Gemini")
	press(tea.KeyRight)
	check("SETUP 2/6", "gemini-custom")
	press(tea.KeyEnter)
	check("API Key", "")
	typeText("test-secret")
	check("SETUP 3/6", "***********")
	if strings.Contains(m.View(), "test-secret") {
		t.Fatal("API key appeared in the view")
	}
	press(tea.KeyRight)
	check("SETUP 4/6", "Nova")
	replaceInput("Luna")
	press(tea.KeyRight)
	check("SETUP 5/6", "You are Luna, a general purpose junior developer.")
	replaceInput("Help users debug issues.")
	press(tea.KeyCtrlJ)
	typeText("Keep it concise.")
	press(tea.KeyRight)
	checkColor := func(marker string) {
		t.Helper()
		frame := ansi.Strip(m.View())
		if !strings.Contains(frame, "Agent Color") || !strings.Contains(frame, marker) {
			t.Fatalf("expected color picker with %q:\n%s", marker, frame)
		}
	}
	checkColor("#00FFFF  Cyan")
	press(tea.KeyDown)
	checkColor("#FF00FF  Magenta")
	press(tea.KeyTab)
	checkColor("› R")
	press(tea.KeyLeft)
	m.Update(csiKey("57350;2u")) // Fine adjustment with Kitty Shift+Left.
	checkColor("#F600FF")
	press(tea.KeyBackspace)
	check("SETUP 5/6", "Keep it concise.")
	press(tea.KeyRight)
	checkColor("#F600FF")
	press(tea.KeyEnter)

	got, ok := orch.Agents.GetAgent("Luna")
	if !ok || orch.ActiveAgent().Name != "Luna" || got.Model != "gemini-custom" ||
		got.BaseURL != "https://generativelanguage.googleapis.com/v1beta" || got.Color != "#F600FF" ||
		got.Backstory != "Help users debug issues.\nKeep it concise." {
		t.Fatalf("unexpected saved agent: %+v", got)
	}
	if key := orch.Keystore.GetAgentAPIKey("Luna", false); key != "test-secret" {
		t.Fatal("the key was not saved for the final agent name")
	}
}

func TestGuidedOnboardingAuthenticatesOAuthBeforeProfile(t *testing.T) {
	m, orch, _ := newChatTestModel(t)
	if err := orch.OAuth.SaveToken(llm.ChatGPTToken{
		AccessToken: "test-oauth-token", ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 84, Height: 30})
	press := func(key tea.KeyType) { m.Update(tea.KeyMsg{Type: key}) }
	typeText := func(value string) { m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(value)}) }

	typeText("/onboarding Nova")
	press(tea.KeyEnter)
	press(tea.KeyCtrlU)
	typeText("oauth")
	press(tea.KeyEnter)
	checkOnboarding(t, &m, "SETUP 2/6", "gpt-6-luna")
	press(tea.KeyRight)
	checkOnboarding(t, &m, "ChatGPT OAuth", "")
	_, command := m.Update(tea.KeyMsg{Type: tea.KeyRight})
	if command == nil {
		t.Fatal("OAuth step did not schedule authentication")
	}
	m.Update(command())
	checkOnboarding(t, &m, "SETUP 4/6", "Nova")
	press(tea.KeyLeft)
	checkOnboarding(t, &m, "ChatGPT OAuth", "")
	press(tea.KeyRight)
	checkOnboarding(t, &m, "SETUP 4/6", "Nova")
	press(tea.KeyRight)
	press(tea.KeyRight)
	press(tea.KeyEnter)
	if key := orch.Keystore.GetAgentAPIKey("Nova", false); key != llm.ChatGPTOAuthMarkerKey {
		t.Fatal("OAuth configuration was not saved")
	}
}

func TestGuidedOnboardingDoesNotReuseKeysAcrossCustomEndpoints(t *testing.T) {
	m, orch, _ := newChatTestModel(t)
	agent := orch.ActiveAgent()
	agent.Model = "custom-model"
	agent.BaseURL = "https://old.example/v1"
	if err := orch.Agents.SaveAgent(agent); err != nil {
		t.Fatal(err)
	}
	orch.SelectAgent(agent.Name)
	if err := orch.Keystore.SetAgentAPIKey(agent.Name, false, "existing-secret"); err != nil {
		t.Fatal(err)
	}

	m.Update(tea.WindowSizeMsg{Width: 84, Height: 30})
	press := func(key tea.KeyType) { m.Update(tea.KeyMsg{Type: key}) }
	typeText := func(value string) { m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(value)}) }
	typeText("/onboarding")
	press(tea.KeyEnter)
	checkOnboarding(t, &m, "SETUP 1/6", "Custom / Local")
	press(tea.KeyRight)
	checkOnboarding(t, &m, "SETUP 2/6", "custom-model")
	press(tea.KeyRight)
	checkOnboarding(t, &m, "Custom API Endpoint", "https://old.example/v1")
	press(tea.KeyRight)
	checkOnboarding(t, &m, "API Key", "***************")
	press(tea.KeyLeft)
	press(tea.KeyCtrlU)
	typeText("https://new.example/v1")
	press(tea.KeyRight)
	checkOnboarding(t, &m, "API Key", "API key (hidden)")
	press(tea.KeyEsc)
	if key := orch.Keystore.GetAgentAPIKey(agent.Name, false); key != "existing-secret" {
		t.Fatal("canceling onboarding modified the saved credential")
	}
}

func TestGuidedOnboardingColorPickerPreservesExistingANSIColor(t *testing.T) {
	_, orch, hooks := newChatTestModel(t)
	agent := orch.ActiveAgent()
	agent.Color = "33"
	if err := orch.Agents.SaveAgent(agent); err != nil {
		t.Fatal(err)
	}
	orch.SelectAgent(agent.Name)
	tui.SetIPhoneMode(true)
	t.Cleanup(func() { tui.SetIPhoneMode(false) })
	m := tui.NewModel(orch, hooks)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 14})
	press := func(key tea.KeyType) { m.Update(tea.KeyMsg{Type: key}) }
	write := func(text string) { m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text)}) }
	press(tea.KeyRight)
	press(tea.KeyRight)
	write("skip")
	press(tea.KeyRight)
	press(tea.KeyRight)
	press(tea.KeyRight)
	press(tea.KeyTab)
	preview := ansi.Strip(m.View())
	if !strings.Contains(preview, "Agent Color") || !strings.Contains(preview, "› R") {
		t.Fatalf("RGB picker was not visible on a compact terminal:\n%s", preview)
	}
	press(tea.KeyEnter)
	saved, ok := orch.Agents.GetAgent(agent.Name)
	if !ok || saved.Color != "33" {
		t.Fatalf("untouched ANSI color changed to %q", saved.Color)
	}
}

func checkOnboarding(t *testing.T, m *tui.Model, title, value string) {
	t.Helper()
	frame := ansi.Strip(m.View())
	start, end := strings.LastIndex(frame, "╔"), strings.LastIndex(frame, "╚")
	if !strings.Contains(frame, title) || start < 0 || end <= start ||
		!strings.Contains(frame[start:end], value) {
		t.Fatalf("expected onboarding %q with %q in the composer:\n%s", title, value, frame)
	}
}

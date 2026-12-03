/*
 * FEDERaiDE-Lite is a TUI agent harness that runs (almost) everywhere.
 * Copyright (C) 2026-2027  ROCK LAB PRIVATE LIMITED
 *
 * This program is free software: you can redistribute it and/or modify
 * it under the terms of the GNU Affero General Public License as published
 * by the Free Software Foundation, either version 3 of the License, or
 * (at your option) any later version.
 *
 * This program is distributed in the hope that it will be useful,
 * but WITHOUT ANY WARRANTY; without even the implied warranty of
 * MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
 * GNU Affero General Public License for more details.
 *
 * You should have received a copy of the GNU Affero General Public License
 * along with this program.  If not, see <https://www.gnu.org/licenses/>.
 */

package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/rock-lab/fedlight/internal/config"
	"github.com/rock-lab/fedlight/internal/llm"
)

type onboardingStep int

const (
	onbStepName onboardingStep = iota
	onbStepBackstory
	onbStepGender
	onbStepColor
	onbStepCustomColor
	onbStepProvider
	onbStepBaseURL
	onbStepModel
	onbStepAPIKey
	onbStepStreaming
	onbStepTools
)

type colorPreset struct {
	label string
	hex   string
}

var onbColorOptions = []colorPreset{
	{label: "Cyan (#00FFFF)", hex: "#00FFFF"},
	{label: "Magenta (#FF00FF)", hex: "#FF00FF"},
	{label: "Pink (#FF69B4)", hex: "#FF69B4"},
	{label: "Purple (#BD93F9)", hex: "#BD93F9"},
	{label: "Blue (#87CEFA)", hex: "#87CEFA"},
	{label: "Green (#50FA7B)", hex: "#50FA7B"},
	{label: "Yellow (#F1FA8C)", hex: "#F1FA8C"},
	{label: "Gold (#FFD700)", hex: "#FFD700"},
	{label: "Orange (#FFB86C)", hex: "#FFB86C"},
	{label: "Red (#FF5555)", hex: "#FF5555"},
	{label: "White (#F8F8F2)", hex: "#F8F8F2"},
	{label: "Custom hex / ANSI...", hex: "custom"},
}

type onbToolItem struct {
	name     string
	desc     string
	highPriv bool
	enabled  bool
}

type onboardingState struct {
	step            onboardingStep
	cursor          int
	isNewAgent      bool
	origName        string
	agentName       string
	backstory       string
	pronouns        string
	color           string
	presetID        string
	baseURL         string
	model           string
	apiKey          string
	visionCapable   bool
	enableStreaming bool
	enableEmotions  bool
	enableNSFW      bool
	tools           []onbToolItem
}

func defaultBackstoryFor(name string) string {
	return "You are " + name + ", a general purpose junior developer."
}

func (m *Model) buildOnboardingTools(cfg config.AgentConfig) []onbToolItem {
	disabledSet := map[string]bool{}
	for _, d := range cfg.DisabledTools {
		disabledSet[d] = true
	}

	items := []onbToolItem{
		{name: "read", desc: "Read workspace text, folders, images, and PDFs", highPriv: false, enabled: !disabledSet["read"]},
		{name: "search_web", desc: "Web search (DuckDuckGo / SearXNG)", highPriv: false, enabled: !disabledSet["search_web"]},
		{name: "fetch_url", desc: "Fetch web pages as Markdown", highPriv: true, enabled: !disabledSet["fetch_url"]},
		{name: "save_file", desc: "Create or overwrite workspace files", highPriv: true, enabled: !disabledSet["save_file"]},
		{name: "edit_file", desc: "Edit workspace files", highPriv: true, enabled: !disabledSet["edit_file"]},
		{name: "renderpdf", desc: "Render Markdown & PNGs to PDF", highPriv: true, enabled: !disabledSet["renderpdf"]},
		{name: "run_terminal_command", desc: "Execute shell commands in PTY", highPriv: true, enabled: !disabledSet["run_terminal_command"]},
		{name: "send_team_dispatch", desc: "Send encrypted team mesh messages", highPriv: false, enabled: !disabledSet["send_team_dispatch"]},
	}
	seen := map[string]bool{}
	for _, it := range items {
		seen[it.name] = true
	}
	for _, mt := range m.orch.MCP.AllTools() {
		if seen[mt.Name] {
			continue
		}
		seen[mt.Name] = true
		items = append(items, onbToolItem{
			name:     mt.Name,
			desc:     mt.ServerName + " MCP",
			highPriv: true,
			enabled:  !disabledSet[mt.Name],
		})
	}
	return items
}

func (m *Model) startGuidedOnboarding(agentName string, isNew bool) tea.Cmd {
	cfg, exists := m.orch.Agents.GetAgent(agentName)
	if !exists {
		cfg = config.DefaultAgentConfig(agentName)
		isNew = true
	}

	presetID := providerPresets[0].id
	for _, p := range providerPresets {
		if strings.EqualFold(strings.TrimRight(cfg.BaseURL, "/"), strings.TrimRight(p.baseURL, "/")) {
			presetID = p.id
			break
		}
	}

	pron := strings.ToLower(strings.TrimSpace(cfg.Pronouns))
	if pron != "she/her" && pron != "he/him" && pron != "neither" {
		pron = "she/her"
	}

	streamDef := false
	if !isNew && cfg.EnableStreaming != nil {
		streamDef = *cfg.EnableStreaming
	}

	m.onb = &onboardingState{
		step:            onbStepName,
		isNewAgent:      isNew,
		origName:        cfg.Name,
		agentName:       cfg.Name,
		backstory:       cfg.Backstory,
		pronouns:        pron,
		color:           normalizeAgentColor(cfg.Color, "#00FFFF"),
		presetID:        presetID,
		baseURL:         cfg.BaseURL,
		model:           cfg.Model,
		apiKey:          m.orch.Keystore.GetAgentAPIKey(cfg.Name, false),
		visionCapable:   true,
		enableStreaming: streamDef,
		enableEmotions:  true,
		enableNSFW:      false,
		tools:           m.buildOnboardingTools(cfg),
	}
	m.mode = modeOnboarding
	m.compOpen = false
	m.resetActiveInput()
	m.refreshPromptAndSuggestions()
	m.syncLayout()
	return nil
}

func (o *onboardingState) optionCount() int {
	switch o.step {
	case onbStepGender:
		return 3
	case onbStepColor:
		return len(onbColorOptions)
	case onbStepProvider:
		return len(providerPresets)
	case onbStepStreaming:
		return 2
	case onbStepTools:
		return len(o.tools)
	default:
		return 0
	}
}

func (o *onboardingState) stepNumber() (cur, total int) {
	total = 9
	switch o.step {
	case onbStepName:
		return 1, total
	case onbStepBackstory:
		return 2, total
	case onbStepGender:
		return 3, total
	case onbStepColor, onbStepCustomColor:
		return 4, total
	case onbStepProvider, onbStepBaseURL:
		return 5, total
	case onbStepModel:
		return 6, total
	case onbStepAPIKey:
		return 7, total
	case onbStepStreaming:
		return 8, total
	default:
		return 9, total
	}
}

func (m *Model) handleOnboardingKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	o := m.onb
	if o == nil {
		return m, nil, false
	}
	k := msg.String()
	switch k {
	case "esc":
		m.onb = nil
		m.mode = modeChat
		m.pendingInitialPrompt = ""
		m.resetActiveInput()
		m.refreshPromptAndSuggestions()
		m.syncLayout()
		return m, m.showToast(toastInfo, "Skipped onboarding (run /onboarding anytime)"), true
	case "up":
		if nOpts := o.optionCount(); nOpts > 0 && m.activeInputValue() == "" {
			if o.cursor > 0 {
				o.cursor--
			} else {
				o.cursor = nOpts - 1
			}
			m.syncLayout()
			return m, nil, true
		}
	case "down":
		if nOpts := o.optionCount(); nOpts > 0 && m.activeInputValue() == "" {
			o.cursor = (o.cursor + 1) % nOpts
			m.syncLayout()
			return m, nil, true
		}
	case "k":
		if o.step == onbStepTools && m.activeInputValue() == "" && len(o.tools) > 0 {
			if o.cursor > 0 {
				o.cursor--
			} else {
				o.cursor = len(o.tools) - 1
			}
			m.syncLayout()
			return m, nil, true
		}
	case "j":
		if o.step == onbStepTools && m.activeInputValue() == "" && len(o.tools) > 0 {
			o.cursor = (o.cursor + 1) % len(o.tools)
			m.syncLayout()
			return m, nil, true
		}
	case "x", "X", " ":
		if o.step == onbStepTools && m.activeInputValue() == "" && o.cursor >= 0 && o.cursor < len(o.tools) {
			o.tools[o.cursor].enabled = !o.tools[o.cursor].enabled
			m.syncLayout()
			return m, nil, true
		}
	}
	return m, nil, false
}

func renderOnboardingCard(sty Styles, o *onboardingState, typed string, width int) string {
	if o == nil {
		return ""
	}
	w := minInt(maxInt(28, width-4), 88)
	innerW := maxInt(20, w-6)
	cur, total := o.stepNumber()
	hdr := TruncateANSI(
		sty.ToastInfo.Render(fmt.Sprintf("SETUP %d/%d", cur, total))+" "+
			sty.DialogTitle.Render("Onboarding"),
		innerW, "…",
	)

	var body []string
	body = append(body, hdr, "")
	renderMenu := func(title string, labels []string, swatches []string) {
		body = append(body, lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgBase)).Bold(true).Render(title))
		for i, lbl := range labels {
			mark := lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgMostSubtle)).Render("○")
			txtStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgSubtle))
			if typed == "" && i == o.cursor {
				mark = lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.Secondary)).Bold(true).Render("◉")
				txtStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgBase)).Bold(true)
			}
			sw := ""
			if i < len(swatches) && swatches[i] != "" {
				sw = lipgloss.NewStyle().Foreground(lipgloss.Color(swatches[i])).Render("■") + " "
			}
			body = append(body, TruncateANSI(fmt.Sprintf("  %s %d) %s%s", mark, i+1, sw, txtStyle.Render(lbl)), innerW, "…"))
		}
	}

	switch o.step {
	case onbStepName:
		body = append(body, lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgBase)).Bold(true).Render("Agent Name"))
		body = append(body, sty.DialogHint.Width(innerW).Render(
			fmt.Sprintf("Press Enter to keep '%s', or type a new name for this agent.", o.agentName),
		))

	case onbStepBackstory:
		body = append(body, lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgBase)).Bold(true).Render("Backstory & Persona"))
		body = append(body, sty.DialogHint.Width(innerW).Render(
			fmt.Sprintf("Current: %s\nPress Enter to keep it, or type a custom backstory.", o.backstory),
		))

	case onbStepGender:
		renderMenu("Gender / Pronouns", []string{
			"She/Her (female persona)",
			"He/Him (male persona)",
			"Neither (neutral)",
		}, nil)

	case onbStepColor:
		labels := make([]string, len(onbColorOptions))
		swatches := make([]string, len(onbColorOptions))
		for i, c := range onbColorOptions {
			labels[i] = c.label
			if c.hex != "custom" {
				swatches[i] = c.hex
			}
		}
		renderMenu("Accent Color", labels, swatches)

	case onbStepCustomColor:
		body = append(body, lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgBase)).Bold(true).Render("Custom Accent Color"))
		body = append(body, sty.DialogHint.Width(innerW).Render(
			fmt.Sprintf("Enter hex (#00FFFF), ANSI 0-255, or color name (Enter for '%s').", o.color),
		))

	case onbStepProvider:
		labels := make([]string, len(providerPresets))
		for i, p := range providerPresets {
			labels[i] = p.label
		}
		renderMenu("Choose LLM Provider & Endpoint", labels, nil)
		body = append(body, "", sty.DialogHint.Width(innerW).Render("OAuth uses Safari-friendly device code on iPhone"))

	case onbStepBaseURL:
		body = append(body, lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgBase)).Bold(true).Render("Custom API Base URL"))
		body = append(body, sty.DialogHint.Width(innerW).Render(
			fmt.Sprintf("Press Enter for '%s', or type an OpenAI-compatible URL.", o.baseURL),
		))

	case onbStepModel:
		body = append(body, lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgBase)).Bold(true).Render("Model Identifier"))
		body = append(body, sty.DialogHint.Width(innerW).Render(
			fmt.Sprintf("Press Enter for '%s', or type any model ID for %s.", o.model, o.baseURL),
		))

	case onbStepAPIKey:
		body = append(body, lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgBase)).Bold(true).Render("API Key for "+o.agentName))
		if o.apiKey != "" {
			body = append(body, sty.DialogHint.Width(innerW).Render("Key already stored in keystore. Press Enter to keep it, paste a new key, or type 'skip'."))
		} else if llm.IsLocalEndpoint(o.baseURL) {
			body = append(body, sty.DialogHint.Width(innerW).Render("Local endpoint detected. Press Enter to use 'ollama' placeholder, or enter a key."))
		} else {
			body = append(body, sty.DialogHint.Width(innerW).Render("Hidden input. Stored securely in your encrypted keystore (or type 'skip')."))
		}

	case onbStepStreaming:
		renderMenu("Stream Responses?", []string{
			"No (Streaming Off — default)",
			"Yes (Stream tokens live)",
		}, nil)
		body = append(body, "", sty.DialogHint.Width(innerW).Render("Defaults: Vision On • Emotions On • NSFW Off (editable anytime via /edit_agent)"))

	case onbStepTools:
		body = append(body, lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgBase)).Bold(true).Render("Tool Permissions"))
		for i, t := range o.tools {
			ptr := " "
			txtStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgSubtle))
			if i == o.cursor {
				ptr = lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.Secondary)).Bold(true).Render("›")
				txtStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgBase)).Bold(true)
			}
			box := lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgMostSubtle)).Render("[ ]")
			if t.enabled {
				box = lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.Success)).Bold(true).Render("[x]")
			}
			line := fmt.Sprintf(" %s %s %s  %s", ptr, box, txtStyle.Render(t.name), sty.DialogHint.Render(t.desc))
			body = append(body, TruncateANSI(line, innerW, "…"))
		}
	}

	switch {
	case o.step == onbStepTools:
		body = append(body, "", sty.DialogHint.Width(innerW).Render("↑/↓ move  •  x toggle  •  Enter save & finish  •  /skip (or Esc): skip"))
	case o.optionCount() > 0:
		body = append(body, "", sty.DialogHint.Width(innerW).Render(
			fmt.Sprintf("↑/↓ or 1-%d + Enter  •  /skip (or Esc): skip onboarding", o.optionCount()),
		))
	default:
		body = append(body, "", sty.DialogHint.Width(innerW).Render("Enter: continue (keep default)  •  /skip (or Esc): skip onboarding"))
	}

	return sty.DialogBox.
		BorderForeground(lipgloss.Color(sty.Palette.Primary)).
		Width(w).
		Render(strings.Join(body, "\n"))
}

func (m *Model) handleOnboardingSubmit(raw string) (tea.Cmd, bool) {
	o := m.onb
	if o == nil {
		m.mode = modeChat
		m.refreshPromptAndSuggestions()
		return nil, false
	}
	trimmed := strings.TrimSpace(raw)

	if strings.EqualFold(trimmed, "/skip") {
		if o.step <= onbStepAPIKey {
			m.onb = nil
			m.mode = modeChat
			m.pendingInitialPrompt = ""
			m.resetActiveInput()
			m.refreshPromptAndSuggestions()
			m.syncLayout()
			return m.showToast(toastInfo, "Skipped onboarding (run /onboarding anytime)"), false
		}
		return m.finishGuidedOnboarding(), false
	}

	switch o.step {
	case onbStepName:
		if trimmed != "" {
			oldDefault := defaultBackstoryFor(o.agentName)
			if !strings.EqualFold(trimmed, o.origName) {
				if existing, exists := m.orch.Agents.GetAgent(trimmed); exists && !o.isNewAgent {
					o.origName = existing.Name
					o.backstory = existing.Backstory
					o.pronouns = existing.Pronouns
					o.color = normalizeAgentColor(existing.Color, "#00FFFF")
					o.baseURL = existing.BaseURL
					o.model = existing.Model
					o.apiKey = m.orch.Keystore.GetAgentAPIKey(existing.Name, false)
					if existing.EnableStreaming != nil {
						o.enableStreaming = *existing.EnableStreaming
					}
					o.tools = m.buildOnboardingTools(existing)
				} else if exists {
					return m.showToast(toastWarn, fmt.Sprintf("Agent '%s' already exists; pick another name", existing.Name)), false
				}
			}
			o.agentName = trimmed
			if strings.TrimSpace(o.backstory) == "" || o.backstory == oldDefault {
				o.backstory = defaultBackstoryFor(o.agentName)
			}
		}
		o.step = onbStepBackstory

	case onbStepBackstory:
		if trimmed != "" {
			o.backstory = trimmed
		} else if strings.TrimSpace(o.backstory) == "" {
			o.backstory = defaultBackstoryFor(o.agentName)
		}
		o.step = onbStepGender
		switch strings.ToLower(strings.TrimSpace(o.pronouns)) {
		case "he/him":
			o.cursor = 1
		case "neither":
			o.cursor = 2
		default:
			o.cursor = 0
		}

	case onbStepGender:
		idx := o.cursor
		if trimmed != "" {
			switch strings.ToLower(trimmed) {
			case "1", "she", "she/her", "female":
				idx = 0
			case "2", "he", "he/him", "male":
				idx = 1
			case "3", "neither", "neutral":
				idx = 2
			default:
				return m.showToast(toastWarn, "Enter 1-3 or use ↑/↓"), false
			}
		}
		switch idx {
		case 1:
			o.pronouns = "he/him"
		case 2:
			o.pronouns = "neither"
			o.enableNSFW = false
		default:
			o.pronouns = "she/her"
		}
		o.step = onbStepColor
		o.cursor = 0
		for i, c := range onbColorOptions {
			if c.hex != "custom" && strings.EqualFold(c.hex, o.color) {
				o.cursor = i
				break
			}
		}

	case onbStepColor:
		idx := o.cursor
		if trimmed != "" {
			if n, err := strconv.Atoi(trimmed); err == nil && n >= 1 && n <= len(onbColorOptions) {
				idx = n - 1
			} else {
				matched := false
				low := strings.ToLower(trimmed)
				for i, c := range onbColorOptions {
					if strings.Contains(strings.ToLower(c.label), low) {
						idx = i
						matched = true
						break
					}
				}
				if !matched {
					o.color = normalizeAgentColor(trimmed, o.color)
					idx = -1
				}
			}
		}
		if idx >= 0 && idx < len(onbColorOptions) {
			chosen := onbColorOptions[idx]
			if chosen.hex == "custom" {
				o.step = onbStepCustomColor
				break
			}
			o.color = chosen.hex
		}
		o.step = onbStepProvider
		o.cursor = 0
		for i, p := range providerPresets {
			if p.id == o.presetID {
				o.cursor = i
				break
			}
		}

	case onbStepCustomColor:
		if trimmed != "" {
			o.color = normalizeAgentColor(trimmed, o.color)
		}
		o.step = onbStepProvider
		o.cursor = 0
		for i, p := range providerPresets {
			if p.id == o.presetID {
				o.cursor = i
				break
			}
		}

	case onbStepProvider:
		idx := o.cursor
		if trimmed != "" {
			if n, err := strconv.Atoi(trimmed); err == nil && n >= 1 && n <= len(providerPresets) {
				idx = n - 1
			} else {
				matched := false
				low := strings.ToLower(trimmed)
				for i, p := range providerPresets {
					if strings.EqualFold(p.id, low) || strings.Contains(strings.ToLower(p.label), low) {
						idx = i
						matched = true
						break
					}
				}
				if !matched {
					return m.showToast(toastWarn, fmt.Sprintf("Enter 1-%d or use ↑/↓", len(providerPresets))), false
				}
			}
		}
		if idx < 0 || idx >= len(providerPresets) {
			idx = 0
		}
		p := providerPresets[idx]
		changedPreset := o.presetID != p.id
		o.presetID = p.id
		if changedPreset || strings.TrimSpace(o.baseURL) == "" {
			o.baseURL = p.baseURL
		}
		if changedPreset || strings.TrimSpace(o.model) == "" {
			o.model = p.model
		}
		if p.id == "custom" {
			o.step = onbStepBaseURL
		} else {
			o.step = onbStepModel
		}

	case onbStepBaseURL:
		if trimmed != "" {
			o.baseURL = trimmed
		}
		o.step = onbStepModel

	case onbStepModel:
		if trimmed != "" {
			o.model = trimmed
		}
		if o.presetID == "oauth" || strings.Contains(strings.ToLower(o.baseURL), "chatgpt.com") {
			o.apiKey = llm.ChatGPTOAuthMarkerKey
			o.step = onbStepStreaming
			o.cursor = 0
			if o.enableStreaming {
				o.cursor = 1
			}
		} else {
			o.step = onbStepAPIKey
		}

	case onbStepAPIKey:
		if strings.EqualFold(trimmed, "skip") {
			o.apiKey = ""
		} else if trimmed != "" {
			o.apiKey = trimmed
		} else if o.apiKey == "" {
			if llm.IsLocalEndpoint(o.baseURL) {
				o.apiKey = "ollama"
			} else {
				return m.showToast(toastWarn, "API key required (type 'skip' or '/skip' to skip)"), false
			}
		}
		o.step = onbStepStreaming
		o.cursor = 0
		if o.enableStreaming {
			o.cursor = 1
		}

	case onbStepStreaming:
		idx := o.cursor
		if trimmed != "" {
			switch strings.ToLower(trimmed) {
			case "1", "n", "no", "false", "off":
				idx = 0
			case "2", "y", "yes", "true", "on":
				idx = 1
			default:
				return m.showToast(toastWarn, "Enter 1/no or 2/yes"), false
			}
		}
		o.enableStreaming = (idx == 1)
		o.step = onbStepTools
		o.cursor = 0

	case onbStepTools:
		if trimmed != "" {
			for _, tok := range strings.Split(trimmed, ",") {
				if n, err := strconv.Atoi(strings.TrimSpace(tok)); err == nil && n >= 1 && n <= len(o.tools) {
					o.tools[n-1].enabled = !o.tools[n-1].enabled
				}
			}
		}
		return m.finishGuidedOnboarding(), false
	}

	m.refreshPromptAndSuggestions()
	m.syncLayout()
	return nil, false
}

func (m *Model) finishGuidedOnboarding() tea.Cmd {
	o := m.onb
	m.onb = nil
	m.mode = modeChat
	m.resetActiveInput()
	if o == nil {
		m.refreshPromptAndSuggestions()
		return nil
	}

	draft := config.DefaultAgentConfig(o.agentName)
	if !o.isNewAgent {
		if existing, ok := m.orch.Agents.GetAgent(o.origName); ok {
			draft = existing
		}
	}
	draft.Name = strings.TrimSpace(o.agentName)
	if draft.Name == "" {
		draft.Name = "Rita"
	}
	draft.Backstory = strings.TrimSpace(o.backstory)
	if draft.Backstory == "" {
		draft.Backstory = defaultBackstoryFor(draft.Name)
	}
	draft.Pronouns = o.pronouns
	draft.Color = normalizeAgentColor(o.color, draft.Color)
	draft.BaseURL = strings.TrimSpace(o.baseURL)
	draft.Model = strings.TrimSpace(o.model)
	draft.IsCapableVision = o.visionCapable
	es := o.enableStreaming
	draft.EnableStreaming = &es
	draft.EnableEmotions = o.enableEmotions
	draft.EnableNSFWAffect = o.enableNSFW && o.enableEmotions && !strings.EqualFold(draft.Pronouns, "neither")

	managed := map[string]bool{}
	for _, t := range o.tools {
		managed[t.name] = true
	}
	var disabledTools, enabledTools []string
	for _, d := range draft.DisabledTools {
		if !managed[d] && !containsStr(disabledTools, d) {
			disabledTools = append(disabledTools, d)
		}
	}
	for _, e := range draft.EnabledTools {
		if !managed[e] && !containsStr(enabledTools, e) {
			enabledTools = append(enabledTools, e)
		}
	}
	for _, t := range o.tools {
		if t.enabled {
			if t.highPriv && !containsStr(enabledTools, t.name) {
				enabledTools = append(enabledTools, t.name)
			}
		} else if !containsStr(disabledTools, t.name) {
			disabledTools = append(disabledTools, t.name)
		}
	}
	draft.DisabledTools = disabledTools
	draft.EnabledTools = enabledTools

	isOAuth := llm.IsChatGPTOAuthAgent(draft) || o.presetID == "oauth"
	apiKey := strings.TrimSpace(o.apiKey)
	if isOAuth && apiKey == "" {
		apiKey = llm.ChatGPTOAuthMarkerKey
	}

	if err := m.orch.Agents.SaveAgent(draft); err != nil {
		m.appendLog("Setup", "Failed to save agent: "+err.Error())
		m.refreshPromptAndSuggestions()
		m.syncLayout()
		return m.showToast(toastError, "Failed to save agent")
	}
	if !o.isNewAgent && o.origName != "" && !strings.EqualFold(o.origName, draft.Name) {
		m.orch.Agents.DeleteAgent(o.origName)
		_ = m.orch.Keystore.SetAgentAPIKey(o.origName, false, "")
		_ = m.orch.Keystore.SetAgentAPIKey(o.origName, true, "")
	}
	if apiKey != "" {
		if err := m.orch.Keystore.SetAgentAPIKey(draft.Name, false, apiKey); err != nil {
			m.appendLog("Keystore", "Save failed: "+err.Error())
		}
	}
	_ = m.orch.Agents.SetDefaultAgentName(draft.Name)
	m.orch.SelectAgent(draft.Name)

	summary := fmt.Sprintf("Configured agent '%s' (%s, %s, streaming=%v, %s @ %s).",
		draft.Name, draft.Pronouns, draft.Color, draft.StreamingEnabled(), draft.Model, draft.BaseURL)
	m.appendLog("Setup", summary)
	m.refreshPromptAndSuggestions()
	m.syncLayout()

	var cmds []tea.Cmd
	cmds = append(cmds, m.showToast(toastSuccess, "Configured "+draft.Name))
	if isOAuth && !m.orch.OAuth.HasValidToken(context.Background()) {
		cmds = append(cmds, m.runOAuthCmd(""))
	} else if apiKey != "" || m.orch.Keystore.GetAgentAPIKey(draft.Name, false) != "" {
		cmds = append(cmds, m.verifyAgentCmd(draft))
	}
	if m.pendingInitialPrompt != "" {
		p := m.pendingInitialPrompt
		m.pendingInitialPrompt = ""
		cmds = append(cmds, m.submitInitialPrompt(p))
	}
	return tea.Batch(cmds...)
}

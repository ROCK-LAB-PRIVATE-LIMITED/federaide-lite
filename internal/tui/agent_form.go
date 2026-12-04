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
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/llm"
	"github.com/rock-lab/fedlite/internal/session"
)

type presetDef struct {
	id      string
	label   string
	baseURL string
	model   string
}

var providerPresets = []presetDef{
	{id: "openrouter", label: "OpenRouter", baseURL: "https://openrouter.ai/api/v1", model: "google/gemini-2.5-flash"},
	{id: "openai", label: "OpenAI", baseURL: "https://api.openai.com/v1", model: "gpt-6-luna"},
	{id: "anthropic", label: "Anthropic", baseURL: "https://api.anthropic.com/v1", model: "claude-sonnet-4-20250514"},
	{id: "gemini", label: "Google Gemini", baseURL: "https://generativelanguage.googleapis.com/v1beta", model: "gemini-3.5-flash-lite"},
	{id: "gemini_openai", label: "Google Gemini (OpenAI Compat)", baseURL: "https://generativelanguage.googleapis.com/v1beta/openai/", model: "gemini-3.5-flash-lite"},
	{id: "oauth", label: "ChatGPT Subscription (OAuth)", baseURL: "https://chatgpt.com/backend-api/codex", model: "gpt-6-luna"},
	{id: "custom", label: "Custom / Local (Ollama/vLLM)", baseURL: "http://localhost:11434/v1", model: "qwen2.5:7b"},
}

type agentFormState struct {
	form         *huh.Form
	isEdit       bool
	isOnboarding bool
	origName     string
	origBaseURL  string
	origModel    string
	origPreset   string

	name            string
	presetChoice    string
	baseURL         string
	model           string
	apiKey          string
	backstory       string
	pronouns        string
	colorChoice     string
	customColor     string
	visionCapable   bool
	enableStreaming bool
	reasoningEffort string
	temperatureStr  string
	maxTokensStr    string
	tokenCharStr    string

	enableEmotions bool
	enableNSFW     bool
	expressiveness string
	sensitivityStr string
	resilienceStr  string

	disableAllTools bool
	enabledTools    []string
	disabledTools   []string
	mcpTools        []string

	useBackup     bool
	backupModel   string
	backupBaseURL string
	backupAPIKey  string
}

func newHuhTheme(sty *Styles) *huh.Theme {
	t := huh.ThemeCharm()
	p := sty.Palette
	t.Group.Title = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Primary)).Bold(true)
	t.Group.Description = lipgloss.NewStyle().Foreground(lipgloss.Color(p.FgMoreSubtle))
	t.Focused.Base = t.Focused.Base.BorderForeground(lipgloss.Color(p.Primary))
	t.Focused.Title = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Accent)).Bold(true)
	t.Focused.Description = lipgloss.NewStyle().Foreground(lipgloss.Color(p.FgMoreSubtle))
	t.Focused.SelectSelector = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Secondary)).SetString("› ")
	t.Focused.SelectedOption = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Success)).Bold(true)
	t.Focused.MultiSelectSelector = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Secondary)).SetString("› ")
	t.Focused.TextInput.Prompt = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Primary)).Bold(true)
	t.Focused.TextInput.Text = lipgloss.NewStyle().Foreground(lipgloss.Color(p.FgBase))
	t.Focused.TextInput.Placeholder = lipgloss.NewStyle().Foreground(lipgloss.Color(p.FgMostSubtle))
	t.Focused.TextInput.Cursor = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Secondary))
	ink := ContrastInk(p.Primary, p.OnPrimary, p.FgBase)
	t.Focused.FocusedButton = lipgloss.NewStyle().Foreground(lipgloss.Color(ink)).Background(lipgloss.Color(p.Primary)).Padding(0, 2).Bold(true)
	t.Focused.BlurredButton = lipgloss.NewStyle().Foreground(lipgloss.Color(p.FgSubtle)).Background(lipgloss.Color(p.BgLessVisible)).Padding(0, 2)
	t.Focused.ErrorMessage = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Destructive)).Bold(true)
	t.Focused.ErrorIndicator = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Destructive)).SetString(" *")
	t.Blurred.Title = lipgloss.NewStyle().Foreground(lipgloss.Color(p.FgSubtle))
	t.Blurred.Description = lipgloss.NewStyle().Foreground(lipgloss.Color(p.FgMostSubtle))
	t.Blurred.TextInput.Text = lipgloss.NewStyle().Foreground(lipgloss.Color(p.FgSubtle))
	return t
}

func (af *agentFormState) isOAuthSelected() bool {
	if af.presetChoice == "oauth" {
		return true
	}
	u := strings.ToLower(strings.TrimSpace(af.baseURL))
	return strings.Contains(u, "chatgpt.com") || strings.Contains(u, "oauth")
}

func (af *agentFormState) resolvedBaseURL() string {
	u := strings.TrimSpace(af.baseURL)
	for _, p := range providerPresets {
		if p.id == af.presetChoice {
			if u == "" || (af.isEdit && af.presetChoice != af.origPreset && u == af.origBaseURL) {
				return p.baseURL
			}
		}
	}
	if u == "" {
		return af.origBaseURL
	}
	return u
}

func (af *agentFormState) resolvedModel() string {
	mod := strings.TrimSpace(af.model)
	for _, p := range providerPresets {
		if p.id == af.presetChoice {
			if mod == "" || (af.isEdit && af.presetChoice != af.origPreset && mod == af.origModel) {
				return p.model
			}
		}
	}
	if mod == "" {
		return af.origModel
	}
	return mod
}

func (m *Model) huhModalBoxSize() (modalW, innerW, innerH int) {
	w := m.width
	h := m.height
	if w <= 0 {
		w = 80
	}
	if h <= 0 {
		h = 28
	}
	modalW = minInt(maxInt(28, w-2), 92)
	if w >= 60 {
		modalW = minInt(w-8, 92)
	}
	innerW = maxInt(20, modalW-6)
	innerH = maxInt(6, h-10)
	return modalW, innerW, innerH
}

func (m *Model) startAgentForm(agentName string, editExisting bool, isOnboarding bool) tea.Cmd {
	cfg, exists := m.orch.Agents.GetAgent(agentName)
	if !exists {
		cfg = config.DefaultAgentConfig(agentName)
		editExisting = false
	}

	presetChoice := "openrouter"
	if editExisting {
		presetChoice = "keep"
		for _, p := range providerPresets {
			if strings.EqualFold(strings.TrimRight(cfg.BaseURL, "/"), strings.TrimRight(p.baseURL, "/")) {
				presetChoice = p.id
				break
			}
		}
	}

	colorOpts := []huh.Option[string]{
		huh.NewOption("Cyan (#00FFFF)", "#00FFFF"),
		huh.NewOption("Magenta (#FF00FF)", "#FF00FF"),
		huh.NewOption("Pink (#FF69B4)", "#FF69B4"),
		huh.NewOption("Purple (#BD93F9)", "#BD93F9"),
		huh.NewOption("Blue (#87CEFA)", "#87CEFA"),
		huh.NewOption("Green (#50FA7B)", "#50FA7B"),
		huh.NewOption("Yellow (#F1FA8C)", "#F1FA8C"),
		huh.NewOption("Gold (#FFD700)", "#FFD700"),
		huh.NewOption("Orange (#FFB86C)", "#FFB86C"),
		huh.NewOption("Red (#FF5555)", "#FF5555"),
		huh.NewOption("White (#F8F8F2)", "#F8F8F2"),
		huh.NewOption("Custom hex / ANSI...", "custom"),
	}
	colorChoice := "custom"
	curColor := normalizeAgentColor(cfg.Color, "#00FFFF")
	for _, opt := range colorOpts {
		if opt.Value != "custom" && strings.EqualFold(opt.Value, curColor) {
			colorChoice = opt.Value
			break
		}
	}

	pron := strings.ToLower(strings.TrimSpace(cfg.Pronouns))
	if pron != "he/him" && pron != "she/her" && pron != "neither" {
		pron = "she/her"
	}
	expr := strings.ToLower(strings.TrimSpace(cfg.EmotionalExpressiveness))
	if expr != "subtle" && expr != "balanced" && expr != "expressive" {
		expr = "balanced"
	}
	eff := strings.ToLower(strings.TrimSpace(cfg.ReasoningEffort))
	if eff != "none" && eff != "low" && eff != "medium" && eff != "high" {
		eff = "none"
	}

	baseURLInit := ""
	modelInit := ""
	if editExisting {
		baseURLInit = cfg.BaseURL
		modelInit = cfg.Model
	}

	af := &agentFormState{
		isEdit:          editExisting,
		isOnboarding:    isOnboarding,
		origName:        cfg.Name,
		origBaseURL:     cfg.BaseURL,
		origModel:       cfg.Model,
		origPreset:      presetChoice,
		name:            cfg.Name,
		presetChoice:    presetChoice,
		baseURL:         baseURLInit,
		model:           modelInit,
		apiKey:          m.orch.Keystore.GetAgentAPIKey(cfg.Name, false),
		backstory:       cfg.Backstory,
		pronouns:        pron,
		colorChoice:     colorChoice,
		customColor:     curColor,
		visionCapable:   cfg.IsCapableVision,
		enableStreaming: cfg.StreamingEnabled(),
		reasoningEffort: eff,
		temperatureStr:  fmt.Sprintf("%.2f", cfg.Temperature),
		maxTokensStr:    strconv.Itoa(maxInt(1000, cfg.MaxTokens)),
		tokenCharStr:    fmt.Sprintf("%.2f", cfg.TokenEquivalentCharNumber),
		enableEmotions:  cfg.EnableEmotions,
		enableNSFW:      cfg.EnableNSFWAffect,
		expressiveness:  expr,
		sensitivityStr:  fmt.Sprintf("%.2f", cfg.EmotionalSensitivity),
		resilienceStr:   fmt.Sprintf("%.2f", cfg.MoodResilience),
		disableAllTools: cfg.DisableAllTools,
		enabledTools:    append([]string(nil), cfg.EnabledTools...),
		disabledTools:   append([]string(nil), cfg.DisabledTools...),
		useBackup:       cfg.UseBackup,
		backupModel:     cfg.BackupModel,
		backupBaseURL:   cfg.BackupBaseURL,
		backupAPIKey:    m.orch.Keystore.GetAgentAPIKey(cfg.Name, true),
	}

	var presetOpts []huh.Option[string]
	if editExisting {
		presetOpts = append(presetOpts, huh.NewOption(fmt.Sprintf("Keep Current (%s)", cfg.BaseURL), "keep"))
	}
	for _, p := range providerPresets {
		presetOpts = append(presetOpts, huh.NewOption(fmt.Sprintf("%s (%s)", p.label, p.baseURL), p.id))
	}

	var safeOpts, disableOpts []huh.Option[string]
	for _, tool := range m.manageableTools() {
		opt := huh.NewOption(tool.label, tool.id)
		disableOpts = append(disableOpts, opt)
		if !tool.alwaysSafe {
			safeOpts = append(safeOpts, opt)
		}
		if strings.HasPrefix(tool.id, config.MCPToolPrefix) {
			af.mcpTools = append(af.mcpTools, tool.id)
			if cfg.ConfiguredToolPermission(tool.id) == config.ToolDisabled && !containsStr(af.disabledTools, tool.id) {
				af.disabledTools = append(af.disabledTools, tool.id)
			}
		}
	}
	for _, name := range []string{"visual_computer_operation", "send_file_to_telegram"} {
		disableOpts = append(disableOpts, huh.NewOption(name, name))
	}

	allAgents := m.orch.Agents.AllAgents()
	_, innerW, innerH := m.huhModalBoxSize()

	af.form = huh.NewForm(
		huh.NewGroup(
			huh.NewInput().
				Title("Agent Name").
				Description("Display name and @mention identifier for this specialist.").
				Value(&af.name).
				Validate(func(s string) error {
					trimmed := strings.TrimSpace(s)
					if trimmed == "" {
						return errors.New("agent name cannot be empty")
					}
					if !af.isEdit || !strings.EqualFold(trimmed, af.origName) {
						for _, existing := range allAgents {
							if strings.EqualFold(existing.Name, trimmed) {
								return fmt.Errorf("agent '%s' already exists", existing.Name)
							}
						}
					}
					return nil
				}),

			huh.NewSelect[string]().
				Title("LLM Provider Preset").
				Description("Select the API provider or ChatGPT OAuth subscription.").
				Options(presetOpts...).
				Height(minInt(len(presetOpts)+1, 8)).
				Value(&af.presetChoice),
		).Title("Step 1/6 · Identity & Provider"),

		huh.NewGroup(
			huh.NewInput().
				Title("API Base URL").
				DescriptionFunc(func() string {
					for _, p := range providerPresets {
						if p.id == af.presetChoice {
							return "Leave blank to use preset default: " + p.baseURL
						}
					}
					return "OpenAI-compatible base URL."
				}, &af.presetChoice).
				PlaceholderFunc(func() string {
					for _, p := range providerPresets {
						if p.id == af.presetChoice {
							return p.baseURL
						}
					}
					return af.origBaseURL
				}, &af.presetChoice).
				Value(&af.baseURL),

			huh.NewInput().
				Title("Model Identifier").
				DescriptionFunc(func() string {
					for _, p := range providerPresets {
						if p.id == af.presetChoice {
							return "Leave blank for preset default: " + p.model
						}
					}
					return "Model name passed to the provider API."
				}, &af.presetChoice).
				PlaceholderFunc(func() string {
					for _, p := range providerPresets {
						if p.id == af.presetChoice {
							return p.model
						}
					}
					return af.origModel
				}, &af.presetChoice).
				Value(&af.model),
		).Title("Step 2/6 · Endpoint & Model"),

		huh.NewGroup(
			huh.NewInput().
				Title("API Key").
				Description(func() string {
					if af.isEdit {
						return "Hidden input. Pre-populated from keystore; clear to remove or enter a new key."
					}
					return "Hidden input. Stored securely in your OS keychain / encrypted keystore."
				}()).
				EchoMode(huh.EchoModePassword).
				Value(&af.apiKey),
		).Title("Step 3/6 · Credentials").WithHideFunc(func() bool {
			return af.isOAuthSelected()
		}),

		huh.NewGroup(
			huh.NewText().
				Title("Backstory & Persona").
				Description("System persona instructions for this agent.").
				Lines(4).
				Value(&af.backstory),

			huh.NewSelect[string]().
				Title("Pronouns").
				Options(
					huh.NewOption("She/Her (female persona)", "she/her"),
					huh.NewOption("He/Him (male persona)", "he/him"),
					huh.NewOption("Neither (neutral)", "neither"),
				).
				Value(&af.pronouns),

			huh.NewSelect[string]().
				Title("Accent Color").
				Options(colorOpts...).
				Height(6).
				Value(&af.colorChoice),

			huh.NewConfirm().
				Title("Vision Capable?").
				Description("Enable image/screenshot attachment forwarding for this model.").
				Affirmative("Yes").
				Negative("No").
				Value(&af.visionCapable),
		).Title("Step 4/6 · Persona & Appearance"),

		huh.NewGroup(
			huh.NewInput().
				Title("Custom Accent Color").
				Description("Hex (#00FFFF), ANSI 0-255, or color name.").
				Value(&af.customColor),
		).Title("Step 4b/6 · Custom Accent Color").WithHideFunc(func() bool {
			return af.colorChoice != "custom"
		}),

		huh.NewGroup(
			huh.NewConfirm().
				Title("Stream Responses?").
				Description("Stream tokens live as they arrive (disable for non-streaming Invoke).").
				Affirmative("Yes").
				Negative("No").
				Value(&af.enableStreaming),

			huh.NewSelect[string]().
				Title("Reasoning Effort").
				Options(
					huh.NewOption("None / Default", "none"),
					huh.NewOption("Low", "low"),
					huh.NewOption("Medium", "medium"),
					huh.NewOption("High", "high"),
				).
				Value(&af.reasoningEffort),

			huh.NewInput().
				Title("Temperature").
				Value(&af.temperatureStr).
				Validate(func(s string) error {
					if _, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err != nil {
						return errors.New("must be a valid number (e.g. 1.0)")
					}
					return nil
				}),

			huh.NewInput().
				Title("Context Window Max Tokens").
				Value(&af.maxTokensStr).
				Validate(func(s string) error {
					n, err := strconv.Atoi(strings.TrimSpace(s))
					if err != nil || n < 1000 {
						return errors.New("must be an integer >= 1000")
					}
					return nil
				}),

			huh.NewInput().
				Title("Chars per Token Estimate").
				Value(&af.tokenCharStr).
				Validate(func(s string) error {
					f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
					if err != nil || f <= 0 {
						return errors.New("must be a positive number (default 3.9)")
					}
					return nil
				}),
		).Title("Step 5/6 · Inference Parameters"),

		huh.NewGroup(
			huh.NewConfirm().
				Title("Enable Emotions & 4-Timescale Inner Life?").
				Description("Tracks moods, drives, relational feelings, desires, and sentiments.").
				Affirmative("Yes").
				Negative("No").
				Value(&af.enableEmotions),
		).Title("Step 5b/6 · Inner Life"),

		huh.NewGroup(
			huh.NewSelect[string]().
				Title("Emotional Expressiveness").
				Options(
					huh.NewOption("Subtle", "subtle"),
					huh.NewOption("Balanced", "balanced"),
					huh.NewOption("Expressive", "expressive"),
				).
				Value(&af.expressiveness),

			huh.NewInput().
				Title("Emotional Sensitivity").
				Description("Multiplier for acute shifts (default 1.0, range 0.2–3.0).").
				Value(&af.sensitivityStr).
				Validate(func(s string) error {
					f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
					if err != nil || f <= 0 {
						return errors.New("must be > 0")
					}
					return nil
				}),

			huh.NewInput().
				Title("Mood Resilience").
				Description("Recovery speed for negative moods (default 1.0, range 0.25–4.0).").
				Value(&af.resilienceStr).
				Validate(func(s string) error {
					f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
					if err != nil || f <= 0 {
						return errors.New("must be > 0")
					}
					return nil
				}),

			huh.NewConfirm().
				Title("Enable NSFW Affect (Romance / Desire)?").
				Description("Disabled automatically if pronouns are set to 'neither'.").
				Affirmative("Yes").
				Negative("No").
				Value(&af.enableNSFW),
		).Title("Step 5c/6 · Emotion Tuning").WithHideFunc(func() bool {
			return !af.enableEmotions
		}),

		huh.NewGroup(
			huh.NewConfirm().
				Title("Disable All External Tools?").
				Description("Restricts agent to memory/intercom primitives only.").
				Affirmative("Yes").
				Negative("No").
				Value(&af.disableAllTools),

			huh.NewConfirm().
				Title("Configure Backup Provider?").
				Affirmative("Yes").
				Negative("No").
				Value(&af.useBackup),
		).Title("Step 6/6 · Tools & Failover"),

		huh.NewGroup(
			huh.NewMultiSelect[string]().
				Title("Safe-Mode (PLAN) Allowed Tools").
				Description("High-privilege tools allowed with confirmation in SAFE mode.").
				Options(safeOpts...).
				Height(minInt(len(safeOpts)+1, 7)).
				Value(&af.enabledTools),

			huh.NewMultiSelect[string]().
				Title("Force-Disabled Tools").
				Description("Tools blocked in all permission modes.").
				Options(disableOpts...).
				Height(minInt(len(disableOpts)+1, 7)).
				Value(&af.disabledTools),
		).Title("Step 6b/6 · Tool Permissions").WithHideFunc(func() bool {
			return af.disableAllTools
		}),

		huh.NewGroup(
			huh.NewInput().
				Title("Backup Model").
				Value(&af.backupModel),
			huh.NewInput().
				Title("Backup Base URL").
				Placeholder("https://openrouter.ai/api/v1").
				Value(&af.backupBaseURL),
			huh.NewInput().
				Title("Backup API Key").
				EchoMode(huh.EchoModePassword).
				Value(&af.backupAPIKey),
		).Title("Step 6c/6 · Backup Provider").WithHideFunc(func() bool {
			return !af.useBackup
		}),
	).
		WithTheme(newHuhTheme(&m.sty)).
		WithWidth(innerW).
		WithHeight(innerH).
		WithShowHelp(true).
		WithShowErrors(true)

	m.agentForm = af
	m.overlay = overlayAgentForm
	m.compOpen = false
	return af.form.Init()
}

func (m *Model) finishAgentForm() tea.Cmd {
	af := m.agentForm
	m.agentForm = nil
	m.overlay = overlayNone
	if af == nil {
		return nil
	}

	draft := config.DefaultAgentConfig(strings.TrimSpace(af.name))
	if af.isEdit {
		if existing, ok := m.orch.Agents.GetAgent(af.origName); ok {
			draft = existing
		}
	}
	draft.Name = strings.TrimSpace(af.name)
	draft.BaseURL = af.resolvedBaseURL()
	draft.Model = af.resolvedModel()
	draft.Backstory = strings.TrimSpace(af.backstory)
	if draft.Backstory == "" {
		draft.Backstory = fmt.Sprintf("You are %s, a general purpose specialist.", draft.Name)
	}
	draft.Pronouns = af.pronouns
	if af.colorChoice == "custom" {
		draft.Color = normalizeAgentColor(af.customColor, draft.Color)
	} else {
		draft.Color = af.colorChoice
	}
	draft.IsCapableVision = af.visionCapable
	es := af.enableStreaming
	draft.EnableStreaming = &es
	draft.ReasoningEffort = af.reasoningEffort
	if t, err := strconv.ParseFloat(strings.TrimSpace(af.temperatureStr), 64); err == nil {
		draft.Temperature = t
	}
	if mt, err := strconv.Atoi(strings.TrimSpace(af.maxTokensStr)); err == nil && mt > 0 {
		draft.MaxTokens = mt
	}
	if tc, err := strconv.ParseFloat(strings.TrimSpace(af.tokenCharStr), 64); err == nil && tc > 0 {
		draft.TokenEquivalentCharNumber = tc
	}
	draft.EnableEmotions = af.enableEmotions
	draft.EnableNSFWAffect = af.enableNSFW && af.enableEmotions && !strings.EqualFold(af.pronouns, "neither")
	draft.EmotionalExpressiveness = af.expressiveness
	if sens, err := strconv.ParseFloat(strings.TrimSpace(af.sensitivityStr), 64); err == nil && sens > 0 {
		draft.EmotionalSensitivity = sens
	}
	if res, err := strconv.ParseFloat(strings.TrimSpace(af.resilienceStr), 64); err == nil && res > 0 {
		draft.MoodResilience = res
	}
	draft.DisableAllTools = af.disableAllTools
	draft.EnabledTools = append([]string(nil), af.enabledTools...)
	draft.DisabledTools = append([]string(nil), af.disabledTools...)
	for _, name := range af.mcpTools {
		switch {
		case containsStr(draft.DisabledTools, name):
			draft.SetToolPermission(name, config.ToolDisabled)
		case containsStr(draft.EnabledTools, name):
			draft.SetToolPermission(name, config.ToolSafe)
		default:
			draft.SetToolPermission(name, config.ToolDefault)
		}
	}

	draft.UseBackup = af.useBackup
	draft.BackupModel = strings.TrimSpace(af.backupModel)
	draft.BackupBaseURL = strings.TrimSpace(af.backupBaseURL)
	if draft.BackupBaseURL == "" {
		draft.BackupBaseURL = "https://openrouter.ai/api/v1"
	}

	isOAuth := llm.IsChatGPTOAuthAgent(draft) || af.isOAuthSelected()
	apiKey := strings.TrimSpace(af.apiKey)
	if isOAuth && apiKey == "" {
		apiKey = llm.ChatGPTOAuthMarkerKey
	}

	if err := m.orch.Agents.SaveAgent(draft); err != nil {
		m.appendLog("System", "Failed to save agent: "+err.Error())
		m.syncLayout()
		return m.showToast(toastError, "Failed to save agent")
	}
	if af.isEdit && af.origName != "" && af.origName != draft.Name {
		m.orch.Agents.DeleteAgent(af.origName)
		_ = m.orch.Keystore.SetAgentAPIKey(af.origName, false, "")
		_ = m.orch.Keystore.SetAgentAPIKey(af.origName, true, "")
	}
	if apiKey != "" {
		if err := m.orch.Keystore.SetAgentAPIKey(draft.Name, false, apiKey); err != nil {
			m.appendLog("Keystore", "Save failed: "+err.Error())
			m.syncLayout()
			return m.showToast(toastError, "Keyring save failed")
		}
	}
	if af.useBackup {
		_ = m.orch.Keystore.SetAgentAPIKey(draft.Name, true, strings.TrimSpace(af.backupAPIKey))
	}
	if af.isOnboarding {
		_ = m.orch.Agents.SetDefaultAgentName(draft.Name)
	}
	m.orch.SelectAgent(draft.Name)
	m.refreshPromptAndSuggestions()
	m.syncLayout()

	var cmds []tea.Cmd
	cmds = append(cmds, m.showToast(toastSuccess, "Saved "+draft.Name))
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

func (m *Model) verifyAgentCmd(cfg config.AgentConfig) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		translated, err := m.orch.TranslateBackstory(ctx, cfg)
		if err == nil && translated != "" {
			cache := m.orch.Agents.LoadTranslatedBackstories()
			cache[cfg.Name] = session.BackstoryCacheEntry{
				Original:   cfg.Backstory,
				Translated: translated,
			}
			_ = m.orch.Agents.SaveTranslatedBackstories(cache)
		}
		return setupVerifiedMsg{agentName: cfg.Name, err: err}
	}
}

func (m *Model) renderAgentFormOverlay(w, h int) string {
	if m.agentForm == nil || m.agentForm.form == nil {
		return ""
	}
	modalW, innerW, _ := m.huhModalBoxSize()
	title := "Create Specialist Agent"
	if m.agentForm.isOnboarding {
		title = "Welcome to FED-LITE · Agent Onboarding"
	} else if m.agentForm.isEdit {
		title = "Edit Agent · " + m.agentForm.origName
	}
	hdr := RenderGradient(title, m.sty.Palette.Primary, m.sty.Palette.Secondary) + " " +
		RenderGradient("╱╱╱", m.sty.Palette.Secondary, m.sty.Palette.Accent)
	rule := m.sty.Divider.Render(strings.Repeat("─", innerW))
	footer := m.sty.DialogHint.Render("enter / tab next  •  shift+tab prev  •  esc cancel")

	body := hdr + "\n" + rule + "\n" + m.agentForm.form.View() + "\n" + rule + "\n" + footer
	modal := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(m.sty.Palette.Primary)).
		Padding(1, 2).
		Width(modalW).
		Render(body)
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, modal)
}

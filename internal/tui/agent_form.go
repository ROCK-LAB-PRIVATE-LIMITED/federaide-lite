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
	{id: "gemini", label: "Google Gemini", baseURL: config.DefaultAgentBaseURL, model: config.DefaultAgentModel},
	{id: "gemini_openai", label: "Google Gemini (OpenAI Compat)", baseURL: "https://generativelanguage.googleapis.com/v1beta/openai/", model: config.DefaultAgentModel},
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

	presetChoice := "gemini"
	if editExisting {
		presetChoice = "keep"
		for _, p := range providerPresets {
			if strings.EqualFold(strings.TrimRight(cfg.BaseURL, "/"), strings.TrimRight(p.baseURL, "/")) {
				presetChoice = p.id
				break
			}
		}
	}

	colorOpts := make([]huh.Option[string], 0, len(agentColorPresets)+1)
	for _, preset := range agentColorPresets {
		colorOpts = append(colorOpts, huh.NewOption(preset.Name+" ("+preset.Hex+")", preset.Hex))
	}
	colorOpts = append(colorOpts, huh.NewOption(uiText("custom_hex_ansi"), "custom"))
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
		presetOpts = append(presetOpts, huh.NewOption(fmt.Sprintf(uiText("keep_current_s"), cfg.BaseURL), "keep"))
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
				Title(uiText("agent_name")).
				Description(uiText("display_name_and_mention_identifier")).
				Value(&af.name).
				Validate(func(s string) error {
					trimmed := strings.TrimSpace(s)
					if trimmed == "" {
						return errors.New(uiText("agent_name_empty"))
					}
					if !af.isEdit || !strings.EqualFold(trimmed, af.origName) {
						for _, existing := range allAgents {
							if strings.EqualFold(existing.Name, trimmed) {
								return fmt.Errorf(uiText("agent_s_already_exists"), existing.Name)
							}
						}
					}
					return nil
				}),

			huh.NewSelect[string]().
				Title(uiText("llm_provider_preset")).
				Description(uiText("select_the_api_provider_or")).
				Options(presetOpts...).
				Height(minInt(len(presetOpts)+1, 8)).
				Value(&af.presetChoice),
		).Title(uiText("step_1_6_identity_provider")),

		huh.NewGroup(
			huh.NewInput().
				Title(uiText("api_base_url")).
				DescriptionFunc(func() string {
					for _, p := range providerPresets {
						if p.id == af.presetChoice {
							return uiText("leave_blank_to_use_preset_default") + p.baseURL
						}
					}
					return uiText("openai_compatible_base_url")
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
				Title(uiText("model_identifier")).
				DescriptionFunc(func() string {
					for _, p := range providerPresets {
						if p.id == af.presetChoice {
							return uiText("leave_blank_for_preset_default") + p.model
						}
					}
					return uiText("model_name_passed_to_the_provider_api")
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
		).Title(uiText("step_2_6_endpoint_model")),

		huh.NewGroup(
			huh.NewInput().
				Title(uiText("api_key")).
				Description(func() string {
					if af.isEdit {
						return uiText("hidden_input_pre_populated_from_keystore_clear")
					}
					return uiText("hidden_input_stored_securely_in_your_os")
				}()).
				EchoMode(huh.EchoModePassword).
				Value(&af.apiKey),
		).Title(uiText("step_3_6_credentials")).WithHideFunc(func() bool {
			return af.isOAuthSelected()
		}),

		huh.NewGroup(
			huh.NewText().
				Title(uiText("backstory_persona")).
				Description(uiText("system_persona_instructions_for_this")).
				Lines(4).
				Value(&af.backstory),

			huh.NewSelect[string]().
				Title(uiText("pronouns")).
				Options(
					huh.NewOption(uiText("she_her_female_persona"), "she/her"),
					huh.NewOption(uiText("he_him_male_persona"), "he/him"),
					huh.NewOption(uiText("neither_neutral"), "neither"),
				).
				Value(&af.pronouns),

			huh.NewSelect[string]().
				Title(uiText("accent_color")).
				Options(colorOpts...).
				Height(6).
				Value(&af.colorChoice),

			huh.NewConfirm().
				Title(uiText("vision_capable")).
				Description(uiText("enable_image_screenshot_attachment_forward")).
				Affirmative(uiText("yes")).
				Negative(uiText("no")).
				Value(&af.visionCapable),
		).Title(uiText("step_4_6_persona_appearance")),

		huh.NewGroup(
			huh.NewInput().
				Title(uiText("custom_accent_color")).
				Description(uiText("hex_00ffff_ansi_0_255")).
				Value(&af.customColor),
		).Title(uiText("step_4b_6_custom_accent")).WithHideFunc(func() bool {
			return af.colorChoice != "custom"
		}),

		huh.NewGroup(
			huh.NewConfirm().
				Title(uiText("stream_responses")).
				Description(uiText("stream_tokens_live_as_they")).
				Affirmative(uiText("yes")).
				Negative(uiText("no")).
				Value(&af.enableStreaming),

			huh.NewSelect[string]().
				Title(uiText("reasoning_effort")).
				Options(
					huh.NewOption(uiText("none_default"), "none"),
					huh.NewOption(uiText("low"), "low"),
					huh.NewOption(uiText("medium"), "medium"),
					huh.NewOption(uiText("high"), "high"),
				).
				Value(&af.reasoningEffort),

			huh.NewInput().
				Title(uiText("temperature")).
				Value(&af.temperatureStr).
				Validate(func(s string) error {
					if _, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err != nil {
						return errors.New(uiText("err_valid_number_example"))
					}
					return nil
				}),

			huh.NewInput().
				Title(uiText("context_window_max_tokens")).
				Value(&af.maxTokensStr).
				Validate(func(s string) error {
					n, err := strconv.Atoi(strings.TrimSpace(s))
					if err != nil || n < 1000 {
						return fmt.Errorf(uiText("must_be_an_integer_d"), 1000)
					}
					return nil
				}),

			huh.NewInput().
				Title(uiText("chars_per_token_estimate")).
				Value(&af.tokenCharStr).
				Validate(func(s string) error {
					f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
					if err != nil || f <= 0 {
						return errors.New(uiText("err_positive_number_default_39"))
					}
					return nil
				}),
		).Title(uiText("step_5_6_inference_parameters")),

		huh.NewGroup(
			huh.NewConfirm().
				Title(uiText("enable_emotions_4_timescale_inner")).
				Description(uiText("tracks_moods_drives_relational_feelings")).
				Affirmative(uiText("yes")).
				Negative(uiText("no")).
				Value(&af.enableEmotions),
		).Title(uiText("step_5b_6_inner_life")),

		huh.NewGroup(
			huh.NewSelect[string]().
				Title(uiText("emotional_expressiveness")).
				Options(
					huh.NewOption(uiText("subtle"), "subtle"),
					huh.NewOption(uiText("balanced"), "balanced"),
					huh.NewOption(uiText("expressive"), "expressive"),
				).
				Value(&af.expressiveness),

			huh.NewInput().
				Title(uiText("emotional_sensitivity")).
				Description(uiText("multiplier_for_acute_shifts_default")).
				Value(&af.sensitivityStr).
				Validate(func(s string) error {
					f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
					if err != nil || f <= 0 {
						return errors.New(uiText("must_be_0"))
					}
					return nil
				}),

			huh.NewInput().
				Title(uiText("mood_resilience")).
				Description(uiText("recovery_speed_for_negative_moods")).
				Value(&af.resilienceStr).
				Validate(func(s string) error {
					f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
					if err != nil || f <= 0 {
						return errors.New(uiText("must_be_0"))
					}
					return nil
				}),

			huh.NewConfirm().
				Title(uiText("enable_nsfw_affect_romance_desire")).
				Description(uiText("disabled_automatically_if_pronouns_are")).
				Affirmative(uiText("yes")).
				Negative(uiText("no")).
				Value(&af.enableNSFW),
		).Title(uiText("step_5c_6_emotion_tuning")).WithHideFunc(func() bool {
			return !af.enableEmotions
		}),

		huh.NewGroup(
			huh.NewConfirm().
				Title(uiText("disable_all_external_tools")).
				Description(uiText("restricts_agent_to_memory_intercom")).
				Affirmative(uiText("yes")).
				Negative(uiText("no")).
				Value(&af.disableAllTools),

			huh.NewConfirm().
				Title(uiText("configure_backup_provider")).
				Affirmative(uiText("yes")).
				Negative(uiText("no")).
				Value(&af.useBackup),
		).Title(uiText("step_6_6_tools_failover")),

		huh.NewGroup(
			huh.NewMultiSelect[string]().
				Title(uiText("safe_mode_plan_allowed_tools")).
				Description(uiText("high_privilege_tools_allowed_with")).
				Options(safeOpts...).
				Height(minInt(len(safeOpts)+1, 7)).
				Value(&af.enabledTools),

			huh.NewMultiSelect[string]().
				Title(uiText("force_disabled_tools")).
				Description(uiText("tools_blocked_in_all_permission")).
				Options(disableOpts...).
				Height(minInt(len(disableOpts)+1, 7)).
				Value(&af.disabledTools),
		).Title(uiText("step_6b_6_tool_permissions")).WithHideFunc(func() bool {
			return af.disableAllTools
		}),

		huh.NewGroup(
			huh.NewInput().
				Title(uiText("backup_model")).
				Value(&af.backupModel),
			huh.NewInput().
				Title(uiText("backup_base_url")).
				Placeholder("https://openrouter.ai/api/v1").
				Value(&af.backupBaseURL),
			huh.NewInput().
				Title(uiText("backup_api_key")).
				EchoMode(huh.EchoModePassword).
				Value(&af.backupAPIKey),
		).Title(uiText("step_6c_6_backup_provider")).WithHideFunc(func() bool {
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
		m.appendLog(uiText("system"), uiText("failed_to_save_agent_227")+err.Error())
		m.syncLayout()
		return m.showToast(toastError, uiText("failed_to_save_agent_226"))
	}
	if af.isEdit && af.origName != "" && af.origName != draft.Name {
		m.orch.Agents.DeleteAgent(af.origName)
		_ = m.orch.Keystore.SetAgentAPIKey(af.origName, false, "")
		_ = m.orch.Keystore.SetAgentAPIKey(af.origName, true, "")
	}
	if apiKey != "" {
		if err := m.orch.Keystore.SetAgentAPIKey(draft.Name, false, apiKey); err != nil {
			m.appendLog(uiText("keystore"), uiText("save_failed")+err.Error())
			m.syncLayout()
			return m.showToast(toastError, uiText("keyring_save_failed"))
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
	cmds = append(cmds, m.showToast(toastSuccess, uiText("saved")+draft.Name))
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
	title := uiText("create_specialist_agent")
	if m.agentForm.isOnboarding {
		title = uiText("welcome_to_fed_lite_agent")
	} else if m.agentForm.isEdit {
		title = uiText("edit_agent") + m.agentForm.origName
	}
	hdr := RenderGradient(title, m.sty.Palette.Primary, m.sty.Palette.Secondary) + " " +
		RenderGradient("╱╱╱", m.sty.Palette.Secondary, m.sty.Palette.Accent)
	rule := m.sty.Divider.Render(strings.Repeat("─", innerW))
	footer := m.sty.DialogHint.Render(uiText("enter_tab_next_shift_tab"))

	body := hdr + "\n" + rule + "\n" + m.agentForm.form.View() + "\n" + rule + "\n" + footer
	modal := m.sty.DialogBox.Width(modalW).Render(body)
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, modal)
}

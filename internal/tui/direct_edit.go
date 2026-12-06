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
	"fmt"
	"sort"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/rock-lab/fedlite/internal/affect"
	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/memory"
)

var agentSettingKeySet = map[string]bool{
	"name": true, "model": true, "base_url": true, "provider": true, "api_key": true,
	"backstory": true, "pronouns": true, "color": true, "is_capable_vision": true, "vision": true,
	"enable_streaming": true, "streaming": true, "reasoning_effort": true, "temperature": true,
	"max_tokens": true, "token_equivalent_char_number": true, "chars_per_token": true,
	"enable_emotions": true, "enable_nsfw_affect": true, "emotional_expressiveness": true,
	"emotional_sensitivity": true, "mood_resilience": true, "disable_all_tools": true,
	"enabled_tools": true, "disabled_tools": true, "use_backup": true,
	"backup_model": true, "backup_base_url": true, "backup_api_key": true,
}

func isAgentSettingKey(k string) bool {
	return agentSettingKeySet[strings.ToLower(strings.TrimSpace(k))]
}

func parseBoolFlag(s string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "1", "yes", "on":
		return true, true
	case "false", "0", "no", "off":
		return false, true
	default:
		return false, false
	}
}

func formatAllGlobalSettings(ks *config.Keystore, mem *memory.Engine) string {
	gs := config.LoadGlobalSettings()
	schema := affect.LoadAffectSchema(false)
	rows := []struct{ k, v string }{
		{"language", uiLanguages[uiLanguage.Load()]},
		{"user_name", gs.UserName},
		{"user_color", gs.UserColor},
		{string(userHighlightTarget), gs.UserMessageHighlightColor},
		{string(agentHighlightTarget), gs.AgentMessageHighlightColor},
		{"input_border", gs.InputBorder},
		{"input_highlight", boolString(gs.InputHighlight)},
		{"chat_width_percent", strconv.Itoa(gs.ChatWidthPercent)},
		{"chat_alignment", gs.ChatAlignment},
		{"embedding_provider", gs.EmbeddingProvider},
		{"embedding_model", gs.EmbeddingModel},
		{"embedding_base_url", gs.EmbeddingBaseURL},
		{"embedding_api_key", func() string {
			if ks != nil && ks.GetEmbeddingAPIKey() != "" {
				return uiText("status_set")
			}
			return uiText("status_missing")
		}()},
		{"tool_result_visibility", gs.ToolResultVisibility},
		{"precompress_mode", gs.PrecompressMode},
		{"keep_verbatim_count", strconv.Itoa(gs.KeepVerbatimCount)},
		{"use_os_keychain", boolString(gs.UseOSKeychain)},
		{"search_provider", gs.SearchProvider},
		{"searxng_url", gs.SearXNGURL},
		{"search_pacing_delay", fmt.Sprintf("%.1f", gs.SearchPacingDelay)},
		{"max_search_results", strconv.Itoa(gs.MaxSearchResults)},
		{"scraper_max_bytes", strconv.FormatInt(gs.ScraperMaxBytes, 10)},
		{"scraper_timeout", fmt.Sprintf("%.1f", gs.ScraperTimeout)},
		{"scraper_max_tokens", strconv.Itoa(gs.ScraperMaxTokens)},
		{"max_api_retries", strconv.Itoa(gs.MaxAPIRetries)},
		{"api_retry_delay", fmt.Sprintf("%.1f", gs.APIRetryDelay)},
		{"quota_retry_delay", fmt.Sprintf("%.1f", gs.QuotaRetryDelay)},
		{"stream_retry_delay", fmt.Sprintf("%.1f", gs.StreamRetryDelay)},
		{"mesh_relay_url", gs.MeshRelayURL},
		{"mesh_poll_interval", fmt.Sprintf("%.1f", gs.MeshPollInterval)},
		{"mesh_dispatch_wait_seconds", strconv.Itoa(gs.MeshDispatchWaitSeconds)},
		{"affect_max_acute_delta_per_turn", fmt.Sprintf("%.3g", schema.Limits.MaxAcuteDeltaPerTurn)},
		{"affect_max_drive_delta_per_turn", fmt.Sprintf("%.3g", schema.Limits.MaxDriveDeltaPerTurn)},
		{"affect_max_active_desires", strconv.Itoa(schema.Limits.MaxActiveDesires)},
		{"affect_sentiment_prompt_limit", strconv.Itoa(schema.Limits.SentimentPromptLimit)},
		{"affect_salience_core_threshold", fmt.Sprintf("%.3g", schema.Limits.SalienceCoreThreshold)},
		{"affect_acute_effective_weight", fmt.Sprintf("%.3g", schema.Limits.AcuteEffectiveWeight)},
		{"affect_episodic_semantic_weight", fmt.Sprintf("%.3g", schema.Limits.EpisodicBlend.Semantic)},
		{"affect_episodic_affect_weight", fmt.Sprintf("%.3g", schema.Limits.EpisodicBlend.Affect)},
		{"affect_episodic_salience_weight", fmt.Sprintf("%.3g", schema.Limits.EpisodicBlend.Salience)},
		{"affect_tts_speed_max_offset", fmt.Sprintf("%.3g", schema.Limits.TTSSpeedMaxOffset)},
		{"affect_intercom_contagion_gain", fmt.Sprintf("%.3g", schema.Limits.IntercomContagionGain)},
		{"affect_loneliness_sad_pull", fmt.Sprintf("%.3g", schema.Limits.LonelinessSadPull)},
		{"affect_low_purpose_sad_pull", fmt.Sprintf("%.3g", schema.Limits.LowPurposeSadPull)},
		{"affect_sentiment_bias_cap", fmt.Sprintf("%.3g", schema.Limits.SentimentBiasCap)},
	}
	var sb strings.Builder
	sb.WriteString(uiText("global_settings_change_directly_via_settings_key"))
	for _, r := range rows {
		sb.WriteString(fmt.Sprintf("\n  %-32s = %s", r.k, r.v))
	}
	sb.WriteString("\n\n" + formatAnimationSettings(gs.Animation))
	if mem != nil {
		sb.WriteString("\n\n")
		sb.WriteString(mem.DiagnosticStatus().Format())
	}
	return sb.String()
}

func formatAgentSettingsSummary(ag config.AgentConfig, hasKey, hasBackupKey bool) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf(uiText("agent_settings_for_s_edit_agent_s"), ag.Name, ag.Name))
	keyState := uiText("status_missing")
	if hasKey {
		keyState = uiText("status_set")
	}
	bKeyState := uiText("status_missing")
	if hasBackupKey {
		bKeyState = uiText("status_set")
	}
	sb.WriteString(fmt.Sprintf("\n  %-30s = %s", "name", ag.Name))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %s", "model", ag.Model))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %s", "base_url", ag.BaseURL))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %s", "api_key", keyState))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %s", "pronouns", ag.Pronouns))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %s", "color", ag.Color))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %v", "is_capable_vision", ag.IsCapableVision))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %v", "enable_streaming", ag.StreamingEnabled()))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %s", "reasoning_effort", ag.ReasoningEffort))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %.2f", "temperature", ag.Temperature))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %d", "max_tokens", ag.MaxTokens))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %.2f", "token_equivalent_char_number", ag.TokenEquivalentCharNumber))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %v", "enable_emotions", ag.EnableEmotions))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %v", "enable_nsfw_affect", ag.EnableNSFWAffect))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %s", "emotional_expressiveness", ag.EmotionalExpressiveness))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %.2f", "emotional_sensitivity", ag.EmotionalSensitivity))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %.2f", "mood_resilience", ag.MoodResilience))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %v", "disable_all_tools", ag.DisableAllTools))
	sb.WriteString(fmt.Sprintf("\n  %-30s = [%s]", "enabled_tools", strings.Join(ag.EnabledTools, ", ")))
	sb.WriteString(fmt.Sprintf("\n  %-30s = [%s]", "disabled_tools", strings.Join(ag.DisabledTools, ", ")))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %v", "use_backup", ag.UseBackup))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %s", "backup_model", ag.BackupModel))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %s", "backup_base_url", ag.BackupBaseURL))
	sb.WriteString(fmt.Sprintf("\n  %-30s = %s", "backup_api_key", bKeyState))
	return sb.String()
}

func (m *Model) editAgentConfiguration(name string) tea.Cmd {
	agent, ok := m.orch.Agents.GetAgent(name)
	if !ok {
		return m.showToast(toastWarn, uiText("agent_not_found_052")+name)
	}
	if iphoneMode.Load() {
		return m.startGuidedOnboarding(agent.Name, false)
	}
	return m.startAgentForm(agent.Name, true, false)
}

func (m *Model) handleEditAgentCmd(args []string) (tea.Cmd, bool) {
	if len(args) == 0 {
		return m.editAgentConfiguration(m.orch.ActiveAgent().Name), false
	}

	target := m.orch.ActiveAgent()
	rest := args

	if len(args) == 1 {
		a0 := strings.ToLower(args[0])
		if a0 == "list" {
			hasK := m.orch.Keystore.GetAgentAPIKey(target.Name, false) != ""
			hasBK := m.orch.Keystore.GetAgentAPIKey(target.Name, true) != ""
			m.appendLog(uiText("agent_046"), formatAgentSettingsSummary(target, hasK, hasBK))
			return nil, false
		}
		if isAgentSettingKey(a0) {
			hasK := m.orch.Keystore.GetAgentAPIKey(target.Name, false) != ""
			hasBK := m.orch.Keystore.GetAgentAPIKey(target.Name, true) != ""
			m.appendLog(uiText("agent_046"), formatAgentSettingsSummary(target, hasK, hasBK)+uiText("usage_edit_agent")+a0+" <value>")
			return nil, false
		}
		return m.editAgentConfiguration(args[0]), false
	}

	if ag, ok := m.orch.Agents.GetAgent(args[0]); ok && (strings.EqualFold(args[1], "list") || isAgentSettingKey(args[1])) {
		target = ag
		rest = args[1:]
	} else if !isAgentSettingKey(args[0]) {
		// Check multi-word agent name if opening modal
		joined := strings.Join(args, " ")
		if _, ok := m.orch.Agents.GetAgent(joined); ok {
			return m.editAgentConfiguration(joined), false
		}
		return m.showToast(toastWarn, uiText("unknown_agent_or_setting_key")+args[0]), false
	}

	key := strings.ToLower(strings.TrimSpace(rest[0]))
	if key == "list" {
		hasK := m.orch.Keystore.GetAgentAPIKey(target.Name, false) != ""
		hasBK := m.orch.Keystore.GetAgentAPIKey(target.Name, true) != ""
		m.appendLog(uiText("agent_046"), formatAgentSettingsSummary(target, hasK, hasBK))
		return nil, false
	}
	if len(rest) < 2 {
		return m.showToast(toastWarn, fmt.Sprintf(uiText("usage_edit_agent_s_s_604"), target.Name, key)), false
	}

	val := strings.TrimSpace(strings.Join(rest[1:], " "))
	wasActive := strings.EqualFold(m.orch.ActiveAgent().Name, target.Name)
	origName := target.Name
	msg := ""

	switch key {
	case "name":
		if val == "" {
			return m.showToast(toastError, uiText("name_cannot_be_empty")), false
		}
		if !strings.EqualFold(val, origName) {
			if _, exists := m.orch.Agents.GetAgent(val); exists {
				return m.showToast(toastError, uiText("agent_already_exists")+val), false
			}
			pKey := m.orch.Keystore.GetAgentAPIKey(origName, false)
			bKey := m.orch.Keystore.GetAgentAPIKey(origName, true)
			target.Name = val
			if err := m.orch.Agents.SaveAgent(target); err != nil {
				return m.showToast(toastError, uiText("save_failed")+err.Error()), false
			}
			if pKey != "" {
				_ = m.orch.Keystore.SetAgentAPIKey(val, false, pKey)
			}
			if bKey != "" {
				_ = m.orch.Keystore.SetAgentAPIKey(val, true, bKey)
			}
			m.orch.Agents.DeleteAgent(origName)
			_ = m.orch.Keystore.SetAgentAPIKey(origName, false, "")
			_ = m.orch.Keystore.SetAgentAPIKey(origName, true, "")
			if wasActive {
				m.orch.SelectAgent(val)
			}
			m.refreshPromptAndSuggestions()
			return m.showToast(toastSuccess, fmt.Sprintf(uiText("renamed_s_s"), origName, val)), false
		}
		msg = fmt.Sprintf(uiText("s_name_unchanged_s"), target.Name, val)

	case "model":
		target.Model = val
		msg = fmt.Sprintf("%s model = %s", target.Name, val)

	case "base_url":
		target.BaseURL = val
		msg = fmt.Sprintf("%s base_url = %s", target.Name, val)

	case "provider":
		switch strings.ToLower(val) {
		case "openrouter":
			target.BaseURL = "https://openrouter.ai/api/v1"
		case "openai":
			target.BaseURL = "https://api.openai.com/v1"
		case "anthropic":
			target.BaseURL = "https://api.anthropic.com/v1"
		case "gemini":
			target.BaseURL = "https://generativelanguage.googleapis.com/v1beta"
		case "gemini_openai":
			target.BaseURL = "https://generativelanguage.googleapis.com/v1beta/openai/"
		case "oauth", "chatgpt":
			target.BaseURL = "https://chatgpt.com/backend-api/codex"
		case "ollama", "local":
			target.BaseURL = "http://localhost:11434/v1"
		default:
			return m.showToast(toastError, uiText("unknown_provider_preset")+val), false
		}
		msg = fmt.Sprintf("%s base_url = %s", target.Name, target.BaseURL)

	case "api_key":
		if err := m.orch.Keystore.SetAgentAPIKey(target.Name, false, val); err != nil {
			return m.showToast(toastError, uiText("keystore_save_failed")+err.Error()), false
		}
		return m.showToast(toastSuccess, fmt.Sprintf(uiText("updated_s_api_key_in"), target.Name)), false

	case "backup_api_key":
		if err := m.orch.Keystore.SetAgentAPIKey(target.Name, true, val); err != nil {
			return m.showToast(toastError, uiText("keystore_save_failed")+err.Error()), false
		}
		return m.showToast(toastSuccess, fmt.Sprintf(uiText("updated_s_backup_api_key"), target.Name)), false

	case "backstory":
		target.Backstory = val
		msg = fmt.Sprintf(uiText("updated_s_backstory"), target.Name)

	case "pronouns":
		p := strings.ToLower(val)
		if p != "she/her" && p != "he/him" && p != "neither" {
			return m.showToast(toastError, uiText("pronouns_must_be_she_her")), false
		}
		target.Pronouns = p
		msg = fmt.Sprintf("%s pronouns = %s", target.Name, p)

	case "color":
		target.Color = normalizeAgentColor(val, target.Color)
		msg = fmt.Sprintf("%s color = %s", target.Name, target.Color)

	case "is_capable_vision", "vision":
		b, ok := parseBoolFlag(val)
		if !ok {
			return m.showToast(toastError, uiText("must_be_true_or_false")), false
		}
		target.IsCapableVision = b
		msg = fmt.Sprintf("%s is_capable_vision = %v", target.Name, b)

	case "enable_streaming", "streaming":
		b, ok := parseBoolFlag(val)
		if !ok {
			return m.showToast(toastError, uiText("must_be_true_or_false")), false
		}
		target.EnableStreaming = &b
		msg = fmt.Sprintf("%s enable_streaming = %v", target.Name, b)

	case "reasoning_effort":
		e := strings.ToLower(val)
		if e != "none" && e != "low" && e != "medium" && e != "high" {
			return m.showToast(toastError, uiText("reasoning_effort_must_be_none")), false
		}
		target.ReasoningEffort = e
		msg = fmt.Sprintf("%s reasoning_effort = %s", target.Name, e)

	case "temperature":
		f, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return m.showToast(toastError, uiText("invalid_float")+val), false
		}
		target.Temperature = f
		msg = fmt.Sprintf("%s temperature = %.2f", target.Name, f)

	case "max_tokens":
		n, err := strconv.Atoi(val)
		if err != nil || n < 1000 {
			return m.showToast(toastError, uiText("max_tokens_must_be_1000")), false
		}
		target.MaxTokens = n
		msg = fmt.Sprintf("%s max_tokens = %d", target.Name, n)

	case "token_equivalent_char_number", "chars_per_token":
		f, err := strconv.ParseFloat(val, 64)
		if err != nil || f <= 0 {
			return m.showToast(toastError, uiText("must_be_0")), false
		}
		target.TokenEquivalentCharNumber = f
		msg = fmt.Sprintf("%s token_equivalent_char_number = %.2f", target.Name, f)

	case "enable_emotions":
		b, ok := parseBoolFlag(val)
		if !ok {
			return m.showToast(toastError, uiText("must_be_true_or_false")), false
		}
		target.EnableEmotions = b
		msg = fmt.Sprintf("%s enable_emotions = %v", target.Name, b)

	case "enable_nsfw_affect":
		b, ok := parseBoolFlag(val)
		if !ok {
			return m.showToast(toastError, uiText("must_be_true_or_false")), false
		}
		if b && (!target.EnableEmotions || strings.EqualFold(target.Pronouns, "neither")) {
			return m.showToast(toastWarn, uiText("enable_nsfw_affect_requires_emotions")), false
		}
		target.EnableNSFWAffect = b
		msg = fmt.Sprintf("%s enable_nsfw_affect = %v", target.Name, b)

	case "emotional_expressiveness":
		e := strings.ToLower(val)
		if e != "subtle" && e != "balanced" && e != "expressive" {
			return m.showToast(toastError, uiText("must_be_subtle_balanced_or")), false
		}
		target.EmotionalExpressiveness = e
		msg = fmt.Sprintf("%s emotional_expressiveness = %s", target.Name, e)

	case "emotional_sensitivity":
		f, err := strconv.ParseFloat(val, 64)
		if err != nil || f <= 0 {
			return m.showToast(toastError, uiText("must_be_0")), false
		}
		target.EmotionalSensitivity = f
		msg = fmt.Sprintf("%s emotional_sensitivity = %.2f", target.Name, f)

	case "mood_resilience":
		f, err := strconv.ParseFloat(val, 64)
		if err != nil || f <= 0 {
			return m.showToast(toastError, uiText("must_be_0")), false
		}
		target.MoodResilience = f
		msg = fmt.Sprintf("%s mood_resilience = %.2f", target.Name, f)

	case "disable_all_tools":
		b, ok := parseBoolFlag(val)
		if !ok {
			return m.showToast(toastError, uiText("must_be_true_or_false")), false
		}
		target.DisableAllTools = b
		msg = fmt.Sprintf("%s disable_all_tools = %v", target.Name, b)

	case "use_backup":
		b, ok := parseBoolFlag(val)
		if !ok {
			return m.showToast(toastError, uiText("must_be_true_or_false")), false
		}
		target.UseBackup = b
		msg = fmt.Sprintf("%s use_backup = %v", target.Name, b)

	case "backup_model":
		target.BackupModel = val
		msg = fmt.Sprintf("%s backup_model = %s", target.Name, val)

	case "backup_base_url":
		target.BackupBaseURL = val
		msg = fmt.Sprintf("%s backup_base_url = %s", target.Name, val)

	case "enabled_tools", "disabled_tools":
		isDisabledList := (key == "disabled_tools")
		sub := strings.ToLower(strings.TrimSpace(rest[1]))
		curList := target.EnabledTools
		if isDisabledList {
			curList = target.DisabledTools
		}
		switch sub {
		case "list":
			m.appendLog(uiText("tools"), fmt.Sprintf("%s %s = [%s]", target.Name, key, strings.Join(curList, ", ")))
			return nil, false
		case "clear":
			curList = []string{}
		case "add":
			if len(rest) < 3 {
				return m.showToast(toastWarn, fmt.Sprintf(uiText("usage_edit_agent_s_s_605"), target.Name, key)), false
			}
			for _, t := range rest[2:] {
				if !containsStr(curList, t) {
					curList = append(curList, t)
				}
			}
		case "remove":
			if len(rest) < 3 {
				return m.showToast(toastWarn, fmt.Sprintf(uiText("usage_edit_agent_s_s_606"), target.Name, key)), false
			}
			for _, t := range rest[2:] {
				curList = removeStr(curList, t)
			}
		case "set":
			var next []string
			for _, part := range strings.Split(strings.Join(rest[2:], ","), ",") {
				if t := strings.TrimSpace(part); t != "" && !containsStr(next, t) {
					next = append(next, t)
				}
			}
			curList = next
		default:
			return m.showToast(toastWarn, fmt.Sprintf(uiText("usage_edit_agent_s_s_603"), target.Name, key)), false
		}
		sort.Strings(curList)
		if isDisabledList {
			target.DisabledTools = curList
		} else {
			target.EnabledTools = curList
		}
		msg = fmt.Sprintf("%s %s = [%s]", target.Name, key, strings.Join(curList, ", "))
	}

	if err := m.orch.Agents.SaveAgent(target); err != nil {
		return m.showToast(toastError, uiText("save_failed")+err.Error()), false
	}
	if wasActive {
		m.orch.SelectAgent(target.Name)
	}
	m.refreshPromptAndSuggestions()
	m.syncLayout()
	return m.showToast(toastSuccess, msg), false
}

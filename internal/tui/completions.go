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
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/rock-lab/fedlite/internal/affect"
	"github.com/rock-lab/fedlite/internal/config"
)

type CompletionCandidate struct {
	Insert   string
	Label    string
	Desc     string
	AutoGo   bool // standalone slash command executes immediately on Enter
	HintOnly bool // helper row only; Tab/Enter won't insert literal placeholder text
}

type CompletionContext struct {
	Agents       []config.AgentConfig
	ActiveAgent  config.AgentConfig
	WorkspaceDir string
	Themes       []string
	MCPTools     []string
	Global       config.GlobalSettings
	GetSessions  func() []SessionEntry
	GetMCPServs  func() []string
	GetTeams     func() []string
	GetPeerTeams func() []string
}

type cmdNode struct {
	Name     string
	Desc     string
	AutoGo   bool
	NeedsArg bool
	HintOnly bool
	Variadic bool // stays on this node for arbitrary recursion depth (10+ args deep)
	Children []cmdNode
	Dynamic  func(ctx CompletionContext, consumed []string, curTok string) []cmdNode
}

var builtinToolNames = []string{
	"dispatch_subagent", "read", "search_web", "fetch_url", "save_file", "edit_file", "renderpdf",
	"run_terminal_command", "resume_terminal_command", "send_team_dispatch",
	"visual_computer_operation", "send_file_to_telegram",
}

func boolString(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func globalSettingNodes(gs config.GlobalSettings) []cmdNode {
	schema := affect.LoadAffectSchema(false)
	listNode := cmdNode{Name: "list", Desc: uiText("show_all_global_settings_and"), AutoGo: true}

	makeOpts := func(vals []string, desc string) []cmdNode {
		out := make([]cmdNode, 0, len(vals))
		for _, v := range vals {
			out = append(out, cmdNode{Name: v, Desc: desc, AutoGo: true})
		}
		return out
	}
	valHint := func(placeholder, cur string) []cmdNode {
		return []cmdNode{{Name: placeholder, Desc: fmt.Sprintf(uiText("current_s"), cur), HintOnly: true}}
	}

	animationNodes := []cmdNode{{Name: "list", Desc: uiText("show_current_animation_timings"), AutoGo: true}}
	for _, p := range animationParameters(&gs.Animation) {
		cur := fmt.Sprintf(uiText("d_ms"), *p.value)
		animationNodes = append(animationNodes, cmdNode{Name: p.key, Desc: p.title + " (cur: " + cur + ")", NeedsArg: true, Children: valHint("<ms>", cur)})
	}

	highlightValues := []string{"true"}
	if gs.InputBorder != config.InputBorderNone {
		highlightValues = append(highlightValues, "false")
	}
	nodes := []cmdNode{
		listNode,
		{Name: "animation", Desc: uiText("scrolling_text_timings"), AutoGo: true, Children: []cmdNode{
			{Name: "parameters", Desc: uiText("inspect_or_edit_animation_parameters"), AutoGo: true, Children: animationNodes},
		}},
		{Name: "user_name", Desc: fmt.Sprintf(uiText("display_name_cur_s"), gs.UserName), NeedsArg: true, Children: valHint("<name>", gs.UserName)},
		{Name: "user_color", Desc: fmt.Sprintf(uiText("user_badge_color_cur_s"), gs.UserColor), NeedsArg: true, Children: valHint("<hex_or_color>", gs.UserColor)},
		{Name: "input_border", Desc: fmt.Sprintf(uiText("input_box_border_cur_s"), gs.InputBorder), NeedsArg: true, Children: makeOpts([]string{
			config.InputBorderDouble, config.InputBorderBold, config.InputBorderRounded, config.InputBorderNone,
		}, uiText("input_border_style"))},
		{Name: "input_highlight", Desc: fmt.Sprintf(uiText("theme_background_behind_input_cur"), boolString(gs.InputHighlight)), NeedsArg: true, Children: makeOpts(highlightValues, uiText("always_on_with_no_border"))},
		{Name: string(userHighlightTarget), Desc: uiText("user_message_highlight_cur") + gs.UserMessageHighlightColor + ")", AutoGo: true, Children: highlightCompletionNodes(userHighlightTarget)},
		{Name: string(agentHighlightTarget), Desc: uiText("agent_response_highlight_cur") + gs.AgentMessageHighlightColor + ")", AutoGo: true, Children: highlightCompletionNodes(agentHighlightTarget)},
		{Name: "chat_width_percent", Desc: fmt.Sprintf(uiText("chat_width_20_100_cur"), gs.ChatWidthPercent), NeedsArg: true, Children: makeOpts([]string{"60", "70", "80", "90", "100"}, uiText("chat_block_width_percentage"))},
		{Name: "chat_alignment", Desc: fmt.Sprintf(uiText("block_alignment_cur_s"), gs.ChatAlignment), NeedsArg: true, Children: makeOpts([]string{"user_right", "agents_right", "both_left", "both_right"}, uiText("chat_alignment_mode"))},
		{Name: "embedding_provider", Desc: fmt.Sprintf(uiText("embedding_backend_cur_s"), gs.EmbeddingProvider), NeedsArg: true, Children: makeOpts([]string{"disabled", "auto", "local", "gemini", "openai"}, uiText("embedding_provider_2"))},
		{Name: "embedding_model", Desc: fmt.Sprintf(uiText("episodic_embeddings_cur_s"), gs.EmbeddingModel), NeedsArg: true, Children: makeOpts([]string{
			"gemini-embedding-2",
			"gemini-embedding-2-preview",
			"gemini-embedding-001",
			"text-embedding-3-small",
			"text-embedding-3-large",
			"sentence-transformers/all-MiniLM-L6-v2",
			"sentence-transformers/all-MiniLM-L12-v2",
			"setu4993/LaBSE",
			"setu4993/LEALLA-small",
			"setu4993/LEALLA-base",
			"setu4993/LEALLA-large",
		}, uiText("embedding_model"))},
		{Name: "embedding_base_url", Desc: fmt.Sprintf(uiText("online_embedding_url_cur_s"), gs.EmbeddingBaseURL), NeedsArg: true, Children: makeOpts([]string{
			"https://generativelanguage.googleapis.com/v1beta",
			"https://api.openai.com/v1",
			"https://openrouter.ai/api/v1",
			"http://localhost:11434/v1",
		}, uiText("embedding_base_url"))},
		{Name: "embedding_api_key", Desc: uiText("api_key_for_online_embedding"), NeedsArg: true, Children: []cmdNode{{Name: "<api_key>", Desc: uiText("gemini_openai_openrouter_api_key"), HintOnly: true}}},
		{Name: "tool_result_visibility", Desc: fmt.Sprintf(uiText("intercom_tool_visibility_cur_s"), gs.ToolResultVisibility), NeedsArg: true, Children: makeOpts([]string{"private", "public"}, uiText("intercom_tool_output_visibility"))},
		{Name: "precompress_mode", Desc: fmt.Sprintf(uiText("pre_compress_model_cur_s"), gs.PrecompressMode), NeedsArg: true, Children: makeOpts([]string{"self", "borrow"}, uiText("pre_execution_compression_mode"))},
		{Name: "keep_verbatim_count", Desc: fmt.Sprintf(uiText("recent_turns_kept_verbatim_cur"), gs.KeepVerbatimCount), NeedsArg: true, Children: valHint("<int>=1", fmt.Sprintf("%d", gs.KeepVerbatimCount))},
		{Name: "use_os_keychain", Desc: fmt.Sprintf(uiText("use_os_keychain_cur_s"), boolString(gs.UseOSKeychain)), NeedsArg: true, Children: makeOpts([]string{"true", "false"}, uiText("toggle_os_keychain_vs_encrypted_file"))},
		{Name: "search_provider", Desc: fmt.Sprintf(uiText("web_search_backend_cur_s"), gs.SearchProvider), NeedsArg: true, Children: makeOpts([]string{"duckduckgo", "searxng"}, uiText("web_search_provider"))},
		{Name: "searxng_url", Desc: fmt.Sprintf(uiText("searxng_url_cur_s"), gs.SearXNGURL), NeedsArg: true, Children: valHint("<url>", gs.SearXNGURL)},
		{Name: "search_pacing_delay", Desc: fmt.Sprintf(uiText("search_delay_sec_cur_1f"), gs.SearchPacingDelay), NeedsArg: true, Children: valHint("<seconds>", fmt.Sprintf("%.1f", gs.SearchPacingDelay))},
		{Name: "max_search_results", Desc: fmt.Sprintf(uiText("max_search_results_cur_d"), gs.MaxSearchResults), NeedsArg: true, Children: valHint("<int>", fmt.Sprintf("%d", gs.MaxSearchResults))},
		{Name: "scraper_max_bytes", Desc: fmt.Sprintf(uiText("max_scrape_bytes_cur_d"), gs.ScraperMaxBytes), NeedsArg: true, Children: valHint("<bytes>", fmt.Sprintf("%d", gs.ScraperMaxBytes))},
		{Name: "scraper_timeout", Desc: fmt.Sprintf(uiText("scraper_timeout_sec_cur_1f"), gs.ScraperTimeout), NeedsArg: true, Children: valHint("<seconds>", fmt.Sprintf("%.1f", gs.ScraperTimeout))},
		{Name: "scraper_max_tokens", Desc: fmt.Sprintf(uiText("scraper_max_tokens_cur_d"), gs.ScraperMaxTokens), NeedsArg: true, Children: valHint("<tokens>", fmt.Sprintf("%d", gs.ScraperMaxTokens))},
		{Name: "max_api_retries", Desc: fmt.Sprintf(uiText("max_api_retries_cur_d"), gs.MaxAPIRetries), NeedsArg: true, Children: valHint("<int>", fmt.Sprintf("%d", gs.MaxAPIRetries))},
		{Name: "api_retry_delay", Desc: fmt.Sprintf(uiText("api_retry_delay_sec_cur"), gs.APIRetryDelay), NeedsArg: true, Children: valHint("<seconds>", fmt.Sprintf("%.1f", gs.APIRetryDelay))},
		{Name: "quota_retry_delay", Desc: fmt.Sprintf(uiText("quota_retry_delay_sec_cur"), gs.QuotaRetryDelay), NeedsArg: true, Children: valHint("<seconds>", fmt.Sprintf("%.1f", gs.QuotaRetryDelay))},
		{Name: "stream_retry_delay", Desc: fmt.Sprintf(uiText("stream_retry_delay_sec_cur"), gs.StreamRetryDelay), NeedsArg: true, Children: valHint("<seconds>", fmt.Sprintf("%.1f", gs.StreamRetryDelay))},
		{Name: "mesh_relay_url", Desc: fmt.Sprintf(uiText("default_mesh_relay_url_cur"), gs.MeshRelayURL), NeedsArg: true, Children: valHint("<url>", gs.MeshRelayURL)},
		{Name: "mesh_poll_interval", Desc: fmt.Sprintf(uiText("mesh_poll_interval_sec_cur"), gs.MeshPollInterval), NeedsArg: true, Children: valHint("<seconds>=10", fmt.Sprintf("%.1f", gs.MeshPollInterval))},
		{Name: "mesh_dispatch_wait_seconds", Desc: fmt.Sprintf(uiText("dispatch_wait_sec_cur_d"), gs.MeshDispatchWaitSeconds), NeedsArg: true, Children: valHint("<seconds>=10", fmt.Sprintf("%d", gs.MeshDispatchWaitSeconds))},
		{Name: "affect_max_acute_delta_per_turn", Desc: fmt.Sprintf(uiText("max_acute_delta_cur_3g"), schema.Limits.MaxAcuteDeltaPerTurn), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.MaxAcuteDeltaPerTurn))},
		{Name: "affect_max_drive_delta_per_turn", Desc: fmt.Sprintf(uiText("max_drive_delta_cur_3g"), schema.Limits.MaxDriveDeltaPerTurn), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.MaxDriveDeltaPerTurn))},
		{Name: "affect_max_active_desires", Desc: fmt.Sprintf(uiText("max_active_desires_cur_d"), schema.Limits.MaxActiveDesires), NeedsArg: true, Children: valHint("<int>", fmt.Sprintf("%d", schema.Limits.MaxActiveDesires))},
		{Name: "affect_sentiment_prompt_limit", Desc: fmt.Sprintf(uiText("sentiment_prompt_limit_cur_d"), schema.Limits.SentimentPromptLimit), NeedsArg: true, Children: valHint("<int>", fmt.Sprintf("%d", schema.Limits.SentimentPromptLimit))},
		{Name: "affect_salience_core_threshold", Desc: fmt.Sprintf(uiText("salience_threshold_cur_3g"), schema.Limits.SalienceCoreThreshold), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.SalienceCoreThreshold))},
		{Name: "affect_acute_effective_weight", Desc: fmt.Sprintf(uiText("acute_effective_weight_cur_3g"), schema.Limits.AcuteEffectiveWeight), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.AcuteEffectiveWeight))},
		{Name: "affect_episodic_semantic_weight", Desc: fmt.Sprintf(uiText("episodic_semantic_w_cur_3g"), schema.Limits.EpisodicBlend.Semantic), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.EpisodicBlend.Semantic))},
		{Name: "affect_episodic_affect_weight", Desc: fmt.Sprintf(uiText("episodic_affect_w_cur_3g"), schema.Limits.EpisodicBlend.Affect), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.EpisodicBlend.Affect))},
		{Name: "affect_episodic_salience_weight", Desc: fmt.Sprintf(uiText("episodic_salience_w_cur_3g"), schema.Limits.EpisodicBlend.Salience), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.EpisodicBlend.Salience))},
		{Name: "affect_tts_speed_max_offset", Desc: fmt.Sprintf(uiText("tts_speed_max_offset_cur"), schema.Limits.TTSSpeedMaxOffset), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.TTSSpeedMaxOffset))},
		{Name: "affect_intercom_contagion_gain", Desc: fmt.Sprintf(uiText("intercom_contagion_cur_3g"), schema.Limits.IntercomContagionGain), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.IntercomContagionGain))},
		{Name: "affect_loneliness_sad_pull", Desc: fmt.Sprintf(uiText("loneliness_sad_pull_cur_3g"), schema.Limits.LonelinessSadPull), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.LonelinessSadPull))},
		{Name: "affect_low_purpose_sad_pull", Desc: fmt.Sprintf(uiText("low_purpose_sad_pull_cur"), schema.Limits.LowPurposeSadPull), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.LowPurposeSadPull))},
		{Name: "affect_sentiment_bias_cap", Desc: fmt.Sprintf(uiText("sentiment_bias_cap_cur_3g"), schema.Limits.SentimentBiasCap), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.SentimentBiasCap))},
	}
	return nodes
}

func agentSettingNodesFor(ag config.AgentConfig, ctx CompletionContext) []cmdNode {
	makeOpts := func(vals []string, desc string) []cmdNode {
		out := make([]cmdNode, 0, len(vals))
		for _, v := range vals {
			out = append(out, cmdNode{Name: v, Desc: desc, AutoGo: true})
		}
		return out
	}
	valHint := func(placeholder, cur string) []cmdNode {
		return []cmdNode{{Name: placeholder, Desc: fmt.Sprintf(uiText("current_s"), cur), HintOnly: true}}
	}
	toolPickNodes := func() []cmdNode {
		seen := map[string]bool{}
		var out []cmdNode
		for _, t := range builtinToolNames {
			if t == "send_team_dispatch" && (ctx.GetPeerTeams == nil || len(ctx.GetPeerTeams()) == 0) {
				continue
			}
			if !seen[t] {
				seen[t] = true
				out = append(out, cmdNode{Name: t, Desc: uiText("built_in_tool"), AutoGo: true})
			}
		}
		for _, t := range ctx.MCPTools {
			if !seen[t] {
				seen[t] = true
				out = append(out, cmdNode{Name: t, Desc: uiText("mcp_tool"), AutoGo: true})
			}
		}
		return out
	}
	toolListChildren := func() []cmdNode {
		return []cmdNode{
			{Name: "list", Desc: uiText("list_tools_in_this_set"), AutoGo: true},
			{Name: "add", Desc: uiText("add_a_tool"), NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode { return toolPickNodes() }},
			{Name: "remove", Desc: uiText("remove_a_tool"), NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode { return toolPickNodes() }},
			{Name: "set", Desc: uiText("replace_list_comma_separated"), NeedsArg: true, Children: []cmdNode{{Name: "<t1,t2,...>", Desc: uiText("comma_separated_tool_names"), HintOnly: true, Variadic: true}}},
			{Name: "clear", Desc: uiText("clear_all_tools_from_this"), AutoGo: true},
		}
	}

	return []cmdNode{
		{Name: "list", Desc: fmt.Sprintf(uiText("show_all_settings_for_s"), ag.Name), AutoGo: true},
		{Name: "name", Desc: fmt.Sprintf(uiText("agent_name_cur_s"), ag.Name), NeedsArg: true, Children: valHint("<new_name>", ag.Name)},
		{Name: "model", Desc: fmt.Sprintf(uiText("model_identifier_cur_s"), ag.Model), NeedsArg: true, Children: valHint("<model_id>", ag.Model)},
		{Name: "base_url", Desc: fmt.Sprintf(uiText("api_base_url_cur_s"), ag.BaseURL), NeedsArg: true, Children: makeOpts([]string{
			"https://openrouter.ai/api/v1",
			"https://api.openai.com/v1",
			"https://api.anthropic.com/v1",
			"https://generativelanguage.googleapis.com/v1beta",
			"https://generativelanguage.googleapis.com/v1beta/openai/",
			"https://chatgpt.com/backend-api/codex",
			"http://localhost:11434/v1",
		}, uiText("provider_base_url"))},
		{Name: "provider", Desc: uiText("quick_preset_for_base_url"), NeedsArg: true, Children: makeOpts([]string{"openrouter", "openai", "anthropic", "gemini", "gemini_openai", "oauth", "ollama"}, uiText("provider_preset"))},
		{Name: "api_key", Desc: uiText("set_api_key_in_keystore"), NeedsArg: true, Children: []cmdNode{{Name: "<api_key>", Desc: uiText("stored_securely_in_keystore"), HintOnly: true}}},
		{Name: "backstory", Desc: uiText("persona_system_backstory"), NeedsArg: true, Children: []cmdNode{{Name: "<backstory_text...>", Desc: uiText("multi_word_backstory_allowed"), HintOnly: true, Variadic: true}}},
		{Name: "pronouns", Desc: fmt.Sprintf(uiText("pronouns_cur_s"), ag.Pronouns), NeedsArg: true, Children: makeOpts([]string{"she/her", "he/him", "neither"}, uiText("persona_pronouns"))},
		{Name: "color", Desc: fmt.Sprintf(uiText("accent_color_cur_s"), ag.Color), NeedsArg: true, Children: makeOpts([]string{"#00FFFF", "#FF00FF", "#FF69B4", "#BD93F9", "#87CEFA", "#50FA7B", "#F1FA8C", "#FFD700", "#FFB86C", "#FF5555", "#F8F8F2"}, uiText("color_hex_or_name"))},
		{Name: "is_capable_vision", Desc: fmt.Sprintf(uiText("vision_support_cur_s"), boolString(ag.IsCapableVision)), NeedsArg: true, Children: makeOpts([]string{"true", "false"}, uiText("toggle_vision_capability"))},
		{Name: "enable_streaming", Desc: fmt.Sprintf(uiText("stream_responses_cur_s"), boolString(ag.StreamingEnabled())), NeedsArg: true, Children: makeOpts([]string{"true", "false"}, uiText("toggle_streaming_vs_invoke"))},
		{Name: "reasoning_effort", Desc: fmt.Sprintf(uiText("reasoning_effort_cur_s"), ag.ReasoningEffort), NeedsArg: true, Children: makeOpts([]string{"none", "low", "medium", "high"}, uiText("reasoning_effort_level"))},
		{Name: "temperature", Desc: fmt.Sprintf(uiText("temperature_cur_2f"), ag.Temperature), NeedsArg: true, Children: makeOpts([]string{"0.0", "0.3", "0.7", "1.0"}, uiText("sampling_temperature"))},
		{Name: "max_tokens", Desc: fmt.Sprintf(uiText("max_context_tokens_cur_d"), ag.MaxTokens), NeedsArg: true, Children: makeOpts([]string{"32000", "64000", "128000", "256000", "1000000"}, uiText("context_limit"))},
		{Name: "token_equivalent_char_number", Desc: fmt.Sprintf(uiText("chars_token_est_cur_2f"), ag.TokenEquivalentCharNumber), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.2f", ag.TokenEquivalentCharNumber))},
		{Name: "enable_emotions", Desc: fmt.Sprintf(uiText("inner_life_enabled_cur_s"), boolString(ag.EnableEmotions)), NeedsArg: true, Children: makeOpts([]string{"true", "false"}, uiText("toggle_emotions_inner_life"))},
		{Name: "enable_nsfw_affect", Desc: fmt.Sprintf(uiText("nsfw_affect_cur_s"), boolString(ag.EnableNSFWAffect)), NeedsArg: true, Children: makeOpts([]string{"true", "false"}, uiText("toggle_nsfw_affect_axes"))},
		{Name: "emotional_expressiveness", Desc: fmt.Sprintf(uiText("expressiveness_cur_s"), ag.EmotionalExpressiveness), NeedsArg: true, Children: makeOpts([]string{"subtle", "balanced", "expressive"}, uiText("emotional_tone"))},
		{Name: "emotional_sensitivity", Desc: fmt.Sprintf(uiText("sensitivity_cur_2f"), ag.EmotionalSensitivity), NeedsArg: true, Children: valHint("<0.2..3.0>", fmt.Sprintf("%.2f", ag.EmotionalSensitivity))},
		{Name: "mood_resilience", Desc: fmt.Sprintf(uiText("mood_resilience_cur_2f"), ag.MoodResilience), NeedsArg: true, Children: valHint("<0.25..4.0>", fmt.Sprintf("%.2f", ag.MoodResilience))},
		{Name: "disable_all_tools", Desc: fmt.Sprintf(uiText("disable_external_tools_cur_s"), boolString(ag.DisableAllTools)), NeedsArg: true, Children: makeOpts([]string{"true", "false"}, uiText("lock_external_tools"))},
		{Name: "enabled_tools", Desc: fmt.Sprintf(uiText("safe_mode_tools_d"), len(ag.EnabledTools)), NeedsArg: true, Children: toolListChildren()},
		{Name: "disabled_tools", Desc: fmt.Sprintf(uiText("force_disabled_tools_d"), len(ag.DisabledTools)), NeedsArg: true, Children: toolListChildren()},
		{Name: "use_backup", Desc: fmt.Sprintf(uiText("use_backup_model_cur_s"), boolString(ag.UseBackup)), NeedsArg: true, Children: makeOpts([]string{"true", "false"}, uiText("toggle_backup_provider"))},
		{Name: "backup_model", Desc: fmt.Sprintf(uiText("backup_model_cur_s"), ag.BackupModel), NeedsArg: true, Children: valHint("<model_id>", ag.BackupModel)},
		{Name: "backup_base_url", Desc: fmt.Sprintf(uiText("backup_base_url_cur_s"), ag.BackupBaseURL), NeedsArg: true, Children: valHint("<url>", ag.BackupBaseURL)},
		{Name: "backup_api_key", Desc: uiText("set_backup_api_key_in"), NeedsArg: true, Children: []cmdNode{{Name: "<api_key>", Desc: uiText("stored_securely_in_keystore"), HintOnly: true}}},
	}
}

func buildSlashCommandTree(ctx CompletionContext) []cmdNode {
	mcpToolNodes := func() []cmdNode {
		out := make([]cmdNode, 0, len(ctx.MCPTools))
		for _, name := range ctx.MCPTools {
			out = append(out, cmdNode{Name: name, Desc: uiText("mcp_tool"), AutoGo: true})
		}
		return out
	}

	return []cmdNode{
		{Name: "/help", Desc: uiText("show_all_commands_shortcuts"), AutoGo: true},
		{Name: "/theme", Desc: uiText("interactive_theme_picker_or_theme"), AutoGo: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
			var out []cmdNode
			for _, t := range c.Themes {
				out = append(out, cmdNode{Name: t, Desc: uiText("apply_save_theme"), AutoGo: true})
			}
			return out
		}},
		{Name: "/agents", Desc: uiText("interactive_agent_switcher_editor"), AutoGo: true},
		{Name: "/sessions", Desc: uiText("browse_and_load_saved_sessions"), AutoGo: true},
		{Name: "/onboarding", Desc: uiText("add_an_agent_with_guided"), AutoGo: true},
		{Name: "/ide", Desc: uiText("browse_files_or_open_the"), NeedsArg: true, Children: []cmdNode{
			{Name: "/runsettings", Desc: uiText("configure_ide_executables_and_flags")},
			{Name: "<path>", Desc: uiText("file_or_directory_to_open"), HintOnly: true, NeedsArg: true},
		}},
		{Name: "/edit_agent", Desc: uiText("configure_an_existing_agent_or"), NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
			var out []cmdNode
			for _, a := range c.Agents {
				agCopy := a
				out = append(out, cmdNode{
					Name:     agCopy.Name,
					Desc:     fmt.Sprintf(uiText("target_agent_s"), agCopy.Model),
					NeedsArg: true,
					Dynamic: func(c2 CompletionContext, _ []string, _ string) []cmdNode {
						return agentSettingNodesFor(agCopy, c2)
					},
				})
			}
			out = append(out, agentSettingNodesFor(c.ActiveAgent, c)...)
			return out
		}},
		{Name: "/delete_agent", Desc: uiText("delete_an_agent"), NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
			var out []cmdNode
			for _, a := range c.Agents {
				out = append(out, cmdNode{Name: a.Name, Desc: a.Model, AutoGo: true})
			}
			return out
		}},
		{Name: "/select", Desc: uiText("switch_active_agent"), NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
			var out []cmdNode
			for _, a := range c.Agents {
				out = append(out, cmdNode{Name: a.Name, Desc: a.Model, AutoGo: true})
			}
			return out
		}},
		{Name: "/settings", Desc: uiText("open_settings_modal_or_set"), AutoGo: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
			return append([]cmdNode{{
				Name: "language", Desc: uiText("language_setting"), NeedsArg: true, Children: uiLanguageOptions(),
			}}, globalSettingNodes(c.Global)...)
		}},
		{Name: "/width", Desc: uiText("set_chat_block_width_percentage"), NeedsArg: true, Children: []cmdNode{
			{Name: "60", Desc: uiText("60_width"), AutoGo: true},
			{Name: "70", Desc: uiText("70_width"), AutoGo: true},
			{Name: "80", Desc: uiText("80_width_default"), AutoGo: true},
			{Name: "90", Desc: uiText("90_width"), AutoGo: true},
			{Name: "100", Desc: uiText("full_width"), AutoGo: true},
		}},
		{Name: "/align", Desc: uiText("cycle_or_set_chat_alignment"), AutoGo: true, Children: []cmdNode{
			{Name: "user_right", Desc: uiText("user_right_agents_left_default_636"), AutoGo: true},
			{Name: "agents_right", Desc: uiText("user_left_agents_right_634"), AutoGo: true},
			{Name: "both_left", Desc: uiText("both_user_and_agents_left"), AutoGo: true},
			{Name: "both_right", Desc: uiText("both_user_and_agents_right"), AutoGo: true},
		}},
		{Name: "/mcp", Desc: uiText("edit_mcp_config_and_refresh"), AutoGo: true, Children: []cmdNode{
			{Name: "list", Desc: uiText("list_loaded_mcp_tools"), AutoGo: true},
			{Name: "reload", Desc: uiText("reload_all_mcp_servers"), AutoGo: true},
			{Name: "add", Desc: uiText("add_an_mcp_server"), NeedsArg: true, Children: []cmdNode{
				{Name: "<server_name>", Desc: uiText("unique_mcp_server_name"), HintOnly: true, NeedsArg: true, Children: []cmdNode{
					{Name: "<command_or_url>", Desc: uiText("executable_npx_uvx_or_http"), HintOnly: true, NeedsArg: true, Children: []cmdNode{
						{Name: "[args...]", Desc: uiText("optional_cli_arguments_for_command"), HintOnly: true, Variadic: true},
					}},
				}},
			}},
			{Name: "del", Desc: uiText("remove_an_mcp_server"), NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
				if c.GetMCPServs == nil {
					return nil
				}
				var out []cmdNode
				for _, s := range c.GetMCPServs() {
					out = append(out, cmdNode{Name: s, Desc: uiText("delete_mcp_server"), AutoGo: true})
				}
				return out
			}},
			{Name: "enable", Desc: uiText("unblock_a_tool_on_active"), NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode { return mcpToolNodes() }},
			{Name: "disable", Desc: uiText("force_disable_a_tool_on"), NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode { return mcpToolNodes() }},
			{Name: "safe_allow", Desc: uiText("allow_tool_with_confirm_in"), NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode { return mcpToolNodes() }},
			{Name: "safe_remove", Desc: uiText("remove_tool_from_safe_mode"), NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode { return mcpToolNodes() }},
		}},
		{Name: "/tools", Desc: uiText("manage_active_agent_tools_ctrl"), AutoGo: true},
		{Name: "/mode", Desc: uiText("set_permission_mode"), NeedsArg: true, Children: []cmdNode{
			{Name: "safe", Desc: uiText("only_enabled_tools_allowed_all"), AutoGo: true},
			{Name: "semi", Desc: uiText("all_tools_allowed_high_priv"), AutoGo: true},
			{Name: "full", Desc: uiText("all_tools_allowed_without_confirmation"), AutoGo: true},
		}},
		{Name: "/arm", Desc: uiText("cycle_permission_mode"), AutoGo: true},
		{Name: "/safe", Desc: uiText("switch_to_safe_mode"), AutoGo: true},
		{Name: "/memory", Desc: uiText("inspect_active_agent_core_memory"), AutoGo: true},
		{Name: "/skills", Desc: uiText("list_passive_skills"), AutoGo: true},
		{Name: "/consolidate", Desc: uiText("consolidate_prune_core_memorylets"), AutoGo: true},
		{Name: "/inner_life", Desc: uiText("inspect_tune_4_timescale_emotions"), AutoGo: true},
		{Name: "/mood", Desc: uiText("open_inner_life_affect_inspector"), AutoGo: true},
		{Name: "/redraw", Desc: uiText("repaint_the_terminal_and_keep"), AutoGo: true},
		{Name: "/reindex_memory", Desc: uiText("re_index_episodic_memory_resumes"), AutoGo: true, Children: []cmdNode{
			{Name: "fresh", Desc: uiText("wipe_all_embeddings_and_rebuild"), AutoGo: true},
		}},
		{Name: "/compress", Desc: uiText("compress_active_agent_history"), AutoGo: true},
		{Name: "/new", Desc: uiText("start_fresh_chat_session"), AutoGo: true},
		{Name: "/new_nomem", Desc: uiText("start_fresh_no_memory_session"), AutoGo: true},
		{Name: "/backstory", Desc: uiText("translate_all_agent_backstories"), AutoGo: true},
		{Name: "/load", Desc: uiText("load_saved_session_json"), NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
			if c.GetSessions == nil {
				return nil
			}
			var out []cmdNode
			for _, s := range c.GetSessions() {
				out = append(out, cmdNode{
					Name:   s.FilePath,
					Desc:   fmt.Sprintf("%s (%s, %s)", s.Title, s.Agent, s.ModTime),
					AutoGo: true,
				})
			}
			return out
		}},
		{Name: "/team", Desc: uiText("teams_git_remotes_encrypted_mesh"), NeedsArg: true, Children: []cmdNode{
			{Name: "list", Desc: uiText("list_registered_team_workspaces"), AutoGo: true},
			{Name: "create", Desc: uiText("create_switch_to_a_new"), NeedsArg: true, Children: []cmdNode{
				{Name: "<team_name>", Desc: uiText("display_name_for_new_team"), HintOnly: true, NeedsArg: true, Children: []cmdNode{
					{Name: "[folder_or_path]", Desc: uiText("optional_directory_name_or_path"), HintOnly: true},
				}},
			}},
			{Name: "switch", Desc: uiText("switch_active_team_workspace"), NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
				if c.GetTeams == nil {
					return nil
				}
				var out []cmdNode
				for _, t := range c.GetTeams() {
					out = append(out, cmdNode{Name: t, Desc: uiText("switch_to_team") + t, AutoGo: true})
				}
				return out
			}},
			{Name: "delete", Desc: uiText("unregister_or_purge_a_team"), NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
				if c.GetTeams == nil {
					return nil
				}
				var out []cmdNode
				for _, t := range c.GetTeams() {
					out = append(out, cmdNode{
						Name:     t,
						Desc:     uiText("team_to_remove"),
						NeedsArg: true,
						Children: []cmdNode{{Name: "purge", Desc: uiText("also_delete_team_files_from"), AutoGo: true}},
					})
				}
				return out
			}},
			{Name: "readme", Desc: uiText("view_or_update_team_charter"), NeedsArg: true, Children: []cmdNode{
				{Name: "[charter_text...]", Desc: uiText("leave_empty_to_view_or_293"), HintOnly: true, Variadic: true},
			}},
			{Name: "git", Desc: uiText("configure_team_git_remote_pat"), NeedsArg: true, Children: []cmdNode{
				{Name: "<remote_url>", Desc: uiText("https_git_remote_url"), HintOnly: true, NeedsArg: true, Children: []cmdNode{
					{Name: "<username>", Desc: uiText("git_username"), HintOnly: true, NeedsArg: true, Children: []cmdNode{
						{Name: "<pat>", Desc: uiText("personal_access_token"), HintOnly: true},
					}},
				}},
			}},
			{Name: "pull", Desc: uiText("pull_merge_from_team_remote"), AutoGo: true},
			{Name: "push", Desc: uiText("push_team_commits_to_remote"), AutoGo: true},
			{Name: "sync", Desc: uiText("bi_directional_team_git_sync"), AutoGo: true},
			{Name: "auto_merge", Desc: uiText("attempt_automatic_merge_on_conflict"), AutoGo: true},
			{Name: "force_push", Desc: uiText("overwrite_remote_with_local_state"), AutoGo: true},
			{Name: "reset_remote", Desc: uiText("reset_local_team_state_to"), AutoGo: true},
			{Name: "relay", Desc: uiText("configure_encrypted_mesh_relay_repo"), NeedsArg: true, Children: []cmdNode{
				{Name: "<relay_url>", Desc: uiText("https_relay_repo_url"), HintOnly: true, NeedsArg: true, Children: []cmdNode{
					{Name: "<username>", Desc: uiText("relay_git_username"), HintOnly: true, NeedsArg: true, Children: []cmdNode{
						{Name: "<pat>", Desc: uiText("relay_personal_access_token"), HintOnly: true},
					}},
				}},
			}},
			{Name: "psk", Desc: uiText("show_or_set_mesh_channel"), NeedsArg: true, Children: []cmdNode{
				{Name: "[passphrase...]", Desc: uiText("leave_empty_to_view_or_292"), HintOnly: true, Variadic: true},
			}},
			{Name: "peers", Desc: uiText("sync_list_peer_teams_on"), AutoGo: true},
			{Name: "poll", Desc: uiText("poll_mesh_relay_inbox_now"), AutoGo: true},
		}},
		{Name: "/send_team", Desc: uiText("send_encrypted_dispatch_to_peer"), NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
			var out []cmdNode
			if c.GetPeerTeams != nil {
				for _, pt := range c.GetPeerTeams() {
					out = append(out, cmdNode{
						Name:     pt,
						Desc:     uiText("target_peer_team"),
						NeedsArg: true,
						Children: []cmdNode{{Name: "<instruction...>", Desc: uiText("task_message_and_optional_file"), HintOnly: true, Variadic: true}},
					})
				}
			}
			if len(out) == 0 {
				out = append(out, cmdNode{
					Name:     "<target_team>",
					Desc:     uiText("peer_team_name_on_relay"),
					HintOnly: true,
					NeedsArg: true,
					Children: []cmdNode{{Name: "<instruction...>", Desc: uiText("task_message_and_optional_file"), HintOnly: true, Variadic: true}},
				})
			}
			return out
		}},
		{Name: "/rollback", Desc: uiText("roll_back_team_git_history"), NeedsArg: true, Children: []cmdNode{
			{Name: "1", Desc: uiText("roll_back_1_commit_head"), AutoGo: true},
			{Name: "2", Desc: uiText("roll_back_2_commits_head"), AutoGo: true},
			{Name: "3", Desc: uiText("roll_back_3_commits_head"), AutoGo: true},
			{Name: "5", Desc: uiText("roll_back_5_commits_head"), AutoGo: true},
		}},
		{Name: "/oauth", Desc: uiText("authenticate_chatgpt_oauth_subscription"), AutoGo: true, Children: []cmdNode{
			{Name: "device", Desc: uiText("device_code_flow_recommended_for"), AutoGo: true},
			{Name: "local", Desc: uiText("localhost_browser_callback_flow"), AutoGo: true},
		}},
		{Name: "/expand", Desc: uiText("toggle_expanded_tool_thinking_blocks"), AutoGo: true},
		{Name: "/copy", Desc: uiText("copy_last_ai_response_to"), AutoGo: true},
		{Name: "/mouse", Desc: uiText("toggle_mouse_wheel_capture"), AutoGo: true},
		{Name: "/uninstall", Desc: uiText("uninstall_title"), AutoGo: true, Children: []cmdNode{
			{Name: "normal", Desc: uiText("uninstall_normal"), AutoGo: true},
			{Name: "thorough", Desc: uiText("uninstall_thorough"), AutoGo: true},
			{Name: "extreme", Desc: uiText("uninstall_extreme"), AutoGo: true},
			{Name: "confirm", Desc: uiText("uninstall_confirm_hint"), AutoGo: true},
			{Name: "cancel", Desc: uiText("uninstall_cancel_hint"), AutoGo: true},
		}},
		{Name: "/update", Desc: uiText("install_the_latest_release_for"), AutoGo: true},
		{Name: "/quit", Desc: uiText("exit_fed_lite"), AutoGo: true},
	}
}

func splitSlashTokens(raw string) (tokens []string, curStart int, trailingSpace bool) {
	i := 0
	n := len(raw)
	for i < n {
		for i < n && (raw[i] == ' ' || raw[i] == '\t') {
			i++
		}
		if i >= n {
			return tokens, n, true
		}
		curStart = i
		var quote byte
		var tok strings.Builder
		for i < n {
			c := raw[i]
			if quote != 0 {
				if c == '\\' && i+1 < n {
					tok.WriteByte(raw[i+1])
					i += 2
					continue
				}
				if c == quote {
					quote = 0
					i++
					continue
				}
				tok.WriteByte(c)
				i++
			} else {
				if c == ' ' || c == '\t' {
					break
				}
				if c == '"' || c == '\'' {
					quote = c
					i++
					continue
				}
				tok.WriteByte(c)
				i++
			}
		}
		tokens = append(tokens, tok.String())
		if i < n && (raw[i] == ' ' || raw[i] == '\t') {
			j := i
			for j < n && (raw[j] == ' ' || raw[j] == '\t') {
				j++
			}
			if j == n {
				return tokens, n, true
			}
		}
	}
	return tokens, curStart, false
}

func nodeChildren(n cmdNode, ctx CompletionContext, consumed []string, curTok string) []cmdNode {
	var out []cmdNode
	if len(n.Children) > 0 {
		out = append(out, n.Children...)
	}
	if n.Dynamic != nil {
		out = append(out, n.Dynamic(ctx, consumed, curTok)...)
	}
	return out
}

func findExactNode(nodes []cmdNode, tok string) (cmdNode, bool) {
	for _, n := range nodes {
		if !n.HintOnly && strings.EqualFold(n.Name, tok) {
			return n, true
		}
	}
	for _, n := range nodes {
		if n.HintOnly {
			return n, true
		}
	}
	return cmdNode{}, false
}

func rankAndFilterNodes(nodes []cmdNode, query string, isRoot bool) []cmdNode {
	if query == "" {
		return nodes
	}
	qLow := strings.ToLower(query)
	qNoSlash := strings.TrimPrefix(qLow, "/")

	type ranked struct {
		node cmdNode
		rank int
		idx  int
	}
	var matches []ranked
	var hints []cmdNode

	for idx, n := range nodes {
		if n.HintOnly {
			hints = append(hints, n)
			continue
		}
		nLow := strings.ToLower(n.Name)
		rank := -1
		switch {
		case nLow == qLow:
			rank = 0
		case strings.HasPrefix(nLow, qLow):
			rank = 1
		case strings.Contains(nLow, qNoSlash):
			rank = 2
		case !isRoot && strings.Contains(strings.ToLower(n.Desc), qNoSlash):
			rank = 3
		}
		if rank >= 0 {
			matches = append(matches, ranked{node: n, rank: rank, idx: idx})
		}
	}
	if len(matches) == 0 && len(hints) > 0 {
		return hints
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].rank != matches[j].rank {
			return matches[i].rank < matches[j].rank
		}
		return matches[i].idx < matches[j].idx
	})
	out := make([]cmdNode, len(matches))
	for i, m := range matches {
		out[i] = m.node
	}
	return out
}

func nodesToCandidates(nodes []cmdNode) []CompletionCandidate {
	out := make([]CompletionCandidate, 0, len(nodes))
	for _, n := range nodes {
		if n.HintOnly {
			out = append(out, CompletionCandidate{
				Label:    n.Name,
				Desc:     n.Desc,
				HintOnly: true,
			})
			continue
		}
		ins := n.Name
		if strings.ContainsAny(ins, " \t") {
			ins = `"` + strings.ReplaceAll(ins, `"`, `\"`) + `"`
		}
		if n.NeedsArg || len(n.Children) > 0 || n.Dynamic != nil {
			ins += " "
		}
		label := n.Name
		if n.NeedsArg && !strings.HasPrefix(label, "<") && !strings.HasPrefix(label, "[") {
			// Show subcommand names cleanly in label
			if len(n.Children) > 0 {
				var subNames []string
				for i, ch := range n.Children {
					if i >= 4 {
						subNames = append(subNames, "...")
						break
					}
					subNames = append(subNames, ch.Name)
				}
				label = fmt.Sprintf("%s <%s>", n.Name, strings.Join(subNames, "|"))
			}
		}
		out = append(out, CompletionCandidate{
			Insert: ins,
			Label:  label,
			Desc:   n.Desc,
			AutoGo: n.AutoGo,
		})
	}
	return out
}

func completeAmpersandOrMention(raw string, ctx CompletionContext) (int, []CompletionCandidate, bool) {
	// Look for &file / &folder token
	if lastAmp := strings.LastIndex(raw, "&"); lastAmp != -1 && (lastAmp == 0 || raw[lastAmp-1] == ' ' || raw[lastAmp-1] == '\t') {
		partial := raw[lastAmp+1:]
		hasUnescapedSpace := false
		for i := 0; i < len(partial); i++ {
			if (partial[i] == ' ' || partial[i] == '\t') && (i == 0 || partial[i-1] != '\\') {
				hasUnescapedSpace = true
				break
			}
		}
		if !hasUnescapedSpace && ctx.WorkspaceDir != "" {
			searchStr := strings.ReplaceAll(partial, `\ `, " ")
			dirPart := filepath.Dir(searchStr)
			basePart := filepath.Base(searchStr)
			if searchStr == "" || strings.HasSuffix(searchStr, "/") || strings.HasSuffix(searchStr, string(filepath.Separator)) {
				dirPart = strings.TrimRight(searchStr, "/\\")
				if dirPart == "" {
					dirPart = "."
				}
				basePart = ""
			}
			targetDir := ctx.WorkspaceDir
			if dirPart != "." && dirPart != "" {
				cand := filepath.Clean(filepath.Join(ctx.WorkspaceDir, dirPart))
				if rel, err := filepath.Rel(ctx.WorkspaceDir, cand); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					targetDir = cand
				} else {
					return 0, nil, true
				}
			}
			if entries, err := os.ReadDir(targetDir); err == nil {
				var items []CompletionCandidate
				baseLow := strings.ToLower(basePart)
				for _, ent := range entries {
					name := ent.Name()
					if name == ".git" || name == "node_modules" || name == "__pycache__" {
						continue
					}
					if basePart != "" && !strings.HasPrefix(strings.ToLower(name), baseLow) {
						continue
					}
					full := filepath.Join(targetDir, name)
					rel, err := filepath.Rel(ctx.WorkspaceDir, full)
					if err != nil {
						continue
					}
					relSlash := filepath.ToSlash(rel)
					ins := "&" + strings.ReplaceAll(relSlash, " ", `\ `)
					desc := uiText("file_2")
					if ent.IsDir() {
						relSlash += "/"
						ins += "/"
						desc = uiText("directory_attach_text_files")
					} else {
						ext := strings.ToLower(filepath.Ext(name))
						if ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" || ext == ".webp" {
							desc = uiText("image_attachment")
						} else if ext == ".pdf" {
							desc = uiText("pdf_attachment_renders_pages_as_png")
						} else if info, iErr := ent.Info(); iErr == nil {
							desc = fmt.Sprintf(uiText("file_1f_kb"), float64(info.Size())/1024.0)
						}
						ins += " "
					}
					items = append(items, CompletionCandidate{
						Insert: ins,
						Label:  "&" + relSlash,
						Desc:   desc,
					})
				}
				sort.Slice(items, func(i, j int) bool { return items[i].Label < items[j].Label })
				return lastAmp, items, true
			}
		}
	}

	// Look for @ or @@ token at cursor end
	lastSpace := strings.LastIndexAny(raw, " \t")
	tok := raw[lastSpace+1:]
	if strings.HasPrefix(tok, "@@") {
		q := strings.ToLower(strings.TrimPrefix(tok, "@@"))
		var items []CompletionCandidate
		for _, a := range ctx.Agents {
			if strings.Contains(strings.ToLower(a.Name), q) {
				items = append(items, CompletionCandidate{
					Insert: "@@" + a.Name + " ",
					Label:  "@@" + a.Name,
					Desc:   uiText("parallel_dispatch") + a.Model + ")",
				})
			}
		}
		return lastSpace + 1, items, true
	}
	if strings.HasPrefix(tok, "@") {
		q := strings.ToLower(strings.TrimPrefix(tok, "@"))
		var items []CompletionCandidate
		specials := []CompletionCandidate{
			{Insert: "@team ", Label: "@team", Desc: uiText("broadcast_to_all_team_agents")},
			{Insert: "@room ", Label: "@room", Desc: uiText("broadcast_to_active_session_agents")},
			{Insert: "@resume", Label: "@resume", Desc: uiText("resume_paused_agent_queue"), AutoGo: true},
		}
		for _, sp := range specials {
			if strings.Contains(strings.ToLower(sp.Label), q) {
				items = append(items, sp)
			}
		}
		for _, a := range ctx.Agents {
			if strings.Contains(strings.ToLower(a.Name), q) {
				items = append(items, CompletionCandidate{
					Insert: "@" + a.Name + " ",
					Label:  "@" + a.Name,
					Desc:   uiText("sequential_handoff") + a.Model + ")",
				})
			}
		}
		return lastSpace + 1, items, true
	}
	return 0, nil, false
}

func ComputeCompletions(raw string, ctx CompletionContext) (tokenStart int, items []CompletionCandidate) {
	if raw == "" {
		return 0, nil
	}
	trimmedLeft := strings.TrimLeft(raw, " \t")
	if strings.HasPrefix(trimmedLeft, "/") {
		// Allow &file completion inside slash commands like /send_team alpha msg &file
		if st, ampItems, handled := completeAmpersandOrMention(raw, ctx); handled && len(ampItems) > 0 && strings.Contains(trimmedLeft, " ") {
			return st, ampItems
		}

		tokens, curStart, trailingSpace := splitSlashTokens(raw)
		rootNodes := buildSlashCommandTree(ctx)
		if len(tokens) == 0 {
			return 0, nil
		}
		if len(tokens) == 1 && !trailingSpace {
			filtered := rankAndFilterNodes(rootNodes, tokens[0], true)
			return curStart, nodesToCandidates(filtered)
		}

		// Walk arbitrarily deep through subcommand nodes
		depthLimit := len(tokens)
		if !trailingSpace {
			depthLimit--
		}
		curNodes := rootNodes
		var activeVariadic *cmdNode
		for d := 0; d < depthLimit; d++ {
			matched, ok := findExactNode(curNodes, tokens[d])
			if !ok {
				if activeVariadic != nil {
					continue
				}
				return curStart, nil
			}
			if matched.Variadic {
				vCopy := matched
				activeVariadic = &vCopy
				curNodes = []cmdNode{matched}
				continue
			}
			nextChildren := nodeChildren(matched, ctx, tokens[:d+1], "")
			if len(nextChildren) == 0 {
				if activeVariadic != nil {
					curNodes = []cmdNode{*activeVariadic}
					continue
				}
				return curStart, nil
			}
			curNodes = nextChildren
		}

		curTok := ""
		if !trailingSpace && len(tokens) > 0 {
			curTok = tokens[len(tokens)-1]
		}
		filtered := rankAndFilterNodes(curNodes, curTok, false)
		return curStart, nodesToCandidates(filtered)
	}

	st, mItems, _ := completeAmpersandOrMention(raw, ctx)
	return st, mItems
}

// Keep each command and description together so only the description can roll.
func renderSlashCompletionsPopup(sty Styles, items []CompletionCandidate, selected, width, height int, rollDescription func(string, int) string) string {
	compact := iphoneMode.Load()
	maxEntries := 4
	if compact {
		maxEntries = 3
	}
	boxed := !compact && height >= 4 && width >= 8
	if boxed {
		frameWidth, frameHeight := sty.PopupBox.GetFrameSize()
		width, height = min(92, width-frameWidth), height-frameHeight
	}
	count := min(maxEntries, height/2, len(items))
	if count < 1 || width < 3 {
		return ""
	}
	start := min(len(items)-count, max(0, selected-count+1))
	rows := make([]string, 0, 2*count)
	for i := start; i < start+count; i++ {
		item := items[i]
		bg := sty.Palette.BgBase
		if i%2 != 0 {
			bg = sty.Palette.BgLeastVisible
		}
		row := filledStyle(bg)
		labelStyle := row.Foreground(lipgloss.Color(sty.Palette.FgBase)).Bold(true)
		descStyle := row.Foreground(lipgloss.Color(sty.Palette.FgMoreSubtle))
		marker := "  "
		if item.HintOnly {
			labelStyle = labelStyle.Foreground(lipgloss.Color(sty.Palette.Accent))
		} else if i == selected {
			marker = "› "
			if compact {
				marker = "> "
			}
			labelStyle = sty.PopupSelected.Padding(0)
			descStyle = labelStyle.Bold(false)
		}
		label := marker + TruncateANSI(oneLine(item.Label), width-2, "…")
		description := oneLine(item.Desc)
		if i == selected {
			description = rollDescription(description, width-2)
		} else {
			description = TruncateANSI(description, width-2, "…")
		}
		rows = append(rows,
			labelStyle.Render(label+strings.Repeat(" ", max(0, width-lipgloss.Width(label)))),
			descStyle.Render("  "+description+strings.Repeat(" ", max(0, width-2-lipgloss.Width(description)))),
		)
	}
	popup := strings.Join(rows, "\n")
	if boxed {
		return sty.PopupBox.Render(popup)
	}
	return popup
}

func RenderCompletionsPopup(sty Styles, items []CompletionCandidate, selected int, maxWidth int) string {
	clip := func(text string, width int) string {
		return TruncateANSI(text, width, "…")
	}
	if len(items) > 0 && strings.HasPrefix(items[0].Label, "/") {
		return renderSlashCompletionsPopup(sty, items, selected, maxWidth, 10, clip)
	}
	return renderCompletionsPopup(sty, items, selected, maxWidth, clip)
}

func renderCompletionsPopup(sty Styles, items []CompletionCandidate, selected int, maxWidth int, rollSelected func(string, int) string) string {
	if len(items) == 0 {
		return ""
	}
	if iphoneMode.Load() {
		maxShow := 6
		start := 0
		if selected >= maxShow {
			start = selected - maxShow + 1
		}
		end := minInt(len(items), start+maxShow)
		w := max(1, maxWidth)
		normal := sty.PopupNormal.Padding(0).Inline(true)
		active := sty.PopupSelected.Padding(0).Inline(true)
		var rows []string
		for i := start; i < end; i++ {
			it := items[i]
			line := it.Label + "  " + it.Desc
			style := normal
			if i == selected && !it.HintOnly {
				line = "> " + rollSelected(line, w-2)
				style = active
			} else {
				line = TruncateANSI("  "+line, w, "…")
			}
			line += strings.Repeat(" ", max(0, w-lipgloss.Width(line)))
			rows = append(rows, style.Render(line))
		}
		return strings.Join(rows, "\n")
	}
	maxShow := 8
	start := 0
	if selected >= maxShow {
		start = selected - maxShow + 1
	}
	end := minInt(len(items), start+maxShow)
	w := minInt(maxInt(8, maxWidth-6), 96)

	colW := 22
	for i := start; i < end; i++ {
		lw := lipgloss.Width(items[i].Label)
		if lw > colW && lw <= 36 {
			colW = lw
		}
	}

	var rows []string
	for i := start; i < end; i++ {
		it := items[i]
		lbl := TruncateANSI(it.Label, colW, "…")
		pad := strings.Repeat(" ", maxInt(0, colW-lipgloss.Width(lbl)))
		desc := it.Desc
		if i == selected && !it.HintOnly {
			pad := strings.Repeat(" ", max(0, colW-lipgloss.Width(it.Label)))
			line := rollSelected(it.Label+pad+"  "+desc, w-4)
			rows = append(rows, sty.PopupSelected.Width(w-2).Render(line))
		} else {
			lColor := sty.Palette.FgBase
			if it.HintOnly {
				lColor = sty.Palette.Accent
			}
			lStyled := lipgloss.NewStyle().Foreground(lipgloss.Color(lColor)).Bold(true).Render(lbl + pad)
			dStyled := sty.PopupDesc.Render("  " + desc)
			rows = append(rows, sty.PopupNormal.Width(w-2).Render(TruncateANSI(lStyled+dStyled, w-4, "…")))
		}
	}
	return sty.PopupBox.Render(strings.Join(rows, "\n"))
}

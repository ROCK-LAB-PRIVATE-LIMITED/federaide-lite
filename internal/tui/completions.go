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
	GetSecrets   func() []string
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
	"read", "search_web", "fetch_url", "save_file", "edit_file", "renderpdf",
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
	listNode := cmdNode{Name: "list", Desc: "Show all global settings and current values", AutoGo: true}

	makeOpts := func(vals []string, desc string) []cmdNode {
		out := make([]cmdNode, 0, len(vals))
		for _, v := range vals {
			out = append(out, cmdNode{Name: v, Desc: desc, AutoGo: true})
		}
		return out
	}
	valHint := func(placeholder, cur string) []cmdNode {
		return []cmdNode{{Name: placeholder, Desc: fmt.Sprintf("Current: %s", cur), HintOnly: true}}
	}

	animationNodes := []cmdNode{{Name: "list", Desc: "Show current animation timings", AutoGo: true}}
	for _, p := range animationParameters(&gs.Animation) {
		cur := fmt.Sprintf("%d ms", *p.value)
		animationNodes = append(animationNodes, cmdNode{Name: p.key, Desc: p.title + " (cur: " + cur + ")", NeedsArg: true, Children: valHint("<ms>", cur)})
	}

	highlightValues := []string{"true"}
	if gs.InputBorder != config.InputBorderNone {
		highlightValues = append(highlightValues, "false")
	}
	nodes := []cmdNode{
		listNode,
		{Name: "animation", Desc: "Scrolling text timings", AutoGo: true, Children: []cmdNode{
			{Name: "parameters", Desc: "Inspect or edit animation parameters", AutoGo: true, Children: animationNodes},
		}},
		{Name: "user_name", Desc: fmt.Sprintf("Display name (cur: %s)", gs.UserName), NeedsArg: true, Children: valHint("<name>", gs.UserName)},
		{Name: "user_color", Desc: fmt.Sprintf("User badge color (cur: %s)", gs.UserColor), NeedsArg: true, Children: valHint("<hex_or_color>", gs.UserColor)},
		{Name: "input_border", Desc: fmt.Sprintf("Input box border (cur: %s)", gs.InputBorder), NeedsArg: true, Children: makeOpts([]string{
			config.InputBorderDouble, config.InputBorderBold, config.InputBorderRounded, config.InputBorderNone,
		}, "Input border style")},
		{Name: "input_highlight", Desc: fmt.Sprintf("Theme background behind input (cur: %s)", boolString(gs.InputHighlight)), NeedsArg: true, Children: makeOpts(highlightValues, "Always on with no border")},
		{Name: string(userHighlightTarget), Desc: "User message highlight (cur: " + gs.UserMessageHighlightColor + ")", AutoGo: true, Children: highlightCompletionNodes(userHighlightTarget)},
		{Name: string(agentHighlightTarget), Desc: "Agent response highlight (cur: " + gs.AgentMessageHighlightColor + ")", AutoGo: true, Children: highlightCompletionNodes(agentHighlightTarget)},
		{Name: "chat_width_percent", Desc: fmt.Sprintf("Chat width 20..100%% (cur: %d)", gs.ChatWidthPercent), NeedsArg: true, Children: makeOpts([]string{"60", "70", "80", "90", "100"}, "Chat block width percentage")},
		{Name: "chat_alignment", Desc: fmt.Sprintf("Block alignment (cur: %s)", gs.ChatAlignment), NeedsArg: true, Children: makeOpts([]string{"user_right", "agents_right", "both_left", "both_right"}, "Chat alignment mode")},
		{Name: "embedding_provider", Desc: fmt.Sprintf("Embedding backend (cur: %s)", gs.EmbeddingProvider), NeedsArg: true, Children: makeOpts([]string{"disabled", "auto", "local", "gemini", "openai"}, "Embedding provider")},
		{Name: "embedding_model", Desc: fmt.Sprintf("Episodic embeddings (cur: %s)", gs.EmbeddingModel), NeedsArg: true, Children: makeOpts([]string{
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
		}, "Embedding model")},
		{Name: "embedding_base_url", Desc: fmt.Sprintf("Online embedding URL (cur: %s)", gs.EmbeddingBaseURL), NeedsArg: true, Children: makeOpts([]string{
			"https://generativelanguage.googleapis.com/v1beta",
			"https://api.openai.com/v1",
			"https://openrouter.ai/api/v1",
			"http://localhost:11434/v1",
		}, "Embedding base URL")},
		{Name: "embedding_api_key", Desc: "API key for online embedding model (stored in keystore)", NeedsArg: true, Children: []cmdNode{{Name: "<api_key>", Desc: "Gemini / OpenAI / OpenRouter API key", HintOnly: true}}},
		{Name: "tool_result_visibility", Desc: fmt.Sprintf("Intercom tool visibility (cur: %s)", gs.ToolResultVisibility), NeedsArg: true, Children: makeOpts([]string{"private", "public"}, "Intercom tool output visibility")},
		{Name: "precompress_mode", Desc: fmt.Sprintf("Pre-compress model (cur: %s)", gs.PrecompressMode), NeedsArg: true, Children: makeOpts([]string{"self", "borrow"}, "Pre-execution compression mode")},
		{Name: "keep_verbatim_count", Desc: fmt.Sprintf("Recent turns kept verbatim (cur: %d)", gs.KeepVerbatimCount), NeedsArg: true, Children: valHint("<int>=1", fmt.Sprintf("%d", gs.KeepVerbatimCount))},
		{Name: "use_os_keychain", Desc: fmt.Sprintf("Use OS keychain (cur: %s)", boolString(gs.UseOSKeychain)), NeedsArg: true, Children: makeOpts([]string{"true", "false"}, "Toggle OS keychain vs encrypted file")},
		{Name: "search_provider", Desc: fmt.Sprintf("Web search backend (cur: %s)", gs.SearchProvider), NeedsArg: true, Children: makeOpts([]string{"duckduckgo", "searxng"}, "Web search provider")},
		{Name: "searxng_url", Desc: fmt.Sprintf("SearXNG URL (cur: %s)", gs.SearXNGURL), NeedsArg: true, Children: valHint("<url>", gs.SearXNGURL)},
		{Name: "search_pacing_delay", Desc: fmt.Sprintf("Search delay sec (cur: %.1f)", gs.SearchPacingDelay), NeedsArg: true, Children: valHint("<seconds>", fmt.Sprintf("%.1f", gs.SearchPacingDelay))},
		{Name: "max_search_results", Desc: fmt.Sprintf("Max search results (cur: %d)", gs.MaxSearchResults), NeedsArg: true, Children: valHint("<int>", fmt.Sprintf("%d", gs.MaxSearchResults))},
		{Name: "scraper_max_bytes", Desc: fmt.Sprintf("Max scrape bytes (cur: %d)", gs.ScraperMaxBytes), NeedsArg: true, Children: valHint("<bytes>", fmt.Sprintf("%d", gs.ScraperMaxBytes))},
		{Name: "scraper_timeout", Desc: fmt.Sprintf("Scraper timeout sec (cur: %.1f)", gs.ScraperTimeout), NeedsArg: true, Children: valHint("<seconds>", fmt.Sprintf("%.1f", gs.ScraperTimeout))},
		{Name: "scraper_max_tokens", Desc: fmt.Sprintf("Scraper max tokens (cur: %d)", gs.ScraperMaxTokens), NeedsArg: true, Children: valHint("<tokens>", fmt.Sprintf("%d", gs.ScraperMaxTokens))},
		{Name: "max_api_retries", Desc: fmt.Sprintf("Max API retries (cur: %d)", gs.MaxAPIRetries), NeedsArg: true, Children: valHint("<int>", fmt.Sprintf("%d", gs.MaxAPIRetries))},
		{Name: "api_retry_delay", Desc: fmt.Sprintf("API retry delay sec (cur: %.1f)", gs.APIRetryDelay), NeedsArg: true, Children: valHint("<seconds>", fmt.Sprintf("%.1f", gs.APIRetryDelay))},
		{Name: "quota_retry_delay", Desc: fmt.Sprintf("Quota retry delay sec (cur: %.1f)", gs.QuotaRetryDelay), NeedsArg: true, Children: valHint("<seconds>", fmt.Sprintf("%.1f", gs.QuotaRetryDelay))},
		{Name: "stream_retry_delay", Desc: fmt.Sprintf("Stream retry delay sec (cur: %.1f)", gs.StreamRetryDelay), NeedsArg: true, Children: valHint("<seconds>", fmt.Sprintf("%.1f", gs.StreamRetryDelay))},
		{Name: "mesh_relay_url", Desc: fmt.Sprintf("Default mesh relay URL (cur: %s)", gs.MeshRelayURL), NeedsArg: true, Children: valHint("<url>", gs.MeshRelayURL)},
		{Name: "mesh_poll_interval", Desc: fmt.Sprintf("Mesh poll interval sec (cur: %.1f)", gs.MeshPollInterval), NeedsArg: true, Children: valHint("<seconds>=10", fmt.Sprintf("%.1f", gs.MeshPollInterval))},
		{Name: "mesh_dispatch_wait_seconds", Desc: fmt.Sprintf("Dispatch wait sec (cur: %d)", gs.MeshDispatchWaitSeconds), NeedsArg: true, Children: valHint("<seconds>=10", fmt.Sprintf("%d", gs.MeshDispatchWaitSeconds))},
		{Name: "affect_max_acute_delta_per_turn", Desc: fmt.Sprintf("Max acute delta (cur: %.3g)", schema.Limits.MaxAcuteDeltaPerTurn), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.MaxAcuteDeltaPerTurn))},
		{Name: "affect_max_drive_delta_per_turn", Desc: fmt.Sprintf("Max drive delta (cur: %.3g)", schema.Limits.MaxDriveDeltaPerTurn), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.MaxDriveDeltaPerTurn))},
		{Name: "affect_max_active_desires", Desc: fmt.Sprintf("Max active desires (cur: %d)", schema.Limits.MaxActiveDesires), NeedsArg: true, Children: valHint("<int>", fmt.Sprintf("%d", schema.Limits.MaxActiveDesires))},
		{Name: "affect_sentiment_prompt_limit", Desc: fmt.Sprintf("Sentiment prompt limit (cur: %d)", schema.Limits.SentimentPromptLimit), NeedsArg: true, Children: valHint("<int>", fmt.Sprintf("%d", schema.Limits.SentimentPromptLimit))},
		{Name: "affect_salience_core_threshold", Desc: fmt.Sprintf("Salience threshold (cur: %.3g)", schema.Limits.SalienceCoreThreshold), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.SalienceCoreThreshold))},
		{Name: "affect_acute_effective_weight", Desc: fmt.Sprintf("Acute effective weight (cur: %.3g)", schema.Limits.AcuteEffectiveWeight), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.AcuteEffectiveWeight))},
		{Name: "affect_episodic_semantic_weight", Desc: fmt.Sprintf("Episodic semantic w (cur: %.3g)", schema.Limits.EpisodicBlend.Semantic), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.EpisodicBlend.Semantic))},
		{Name: "affect_episodic_affect_weight", Desc: fmt.Sprintf("Episodic affect w (cur: %.3g)", schema.Limits.EpisodicBlend.Affect), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.EpisodicBlend.Affect))},
		{Name: "affect_episodic_salience_weight", Desc: fmt.Sprintf("Episodic salience w (cur: %.3g)", schema.Limits.EpisodicBlend.Salience), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.EpisodicBlend.Salience))},
		{Name: "affect_tts_speed_max_offset", Desc: fmt.Sprintf("TTS speed max offset (cur: %.3g)", schema.Limits.TTSSpeedMaxOffset), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.TTSSpeedMaxOffset))},
		{Name: "affect_intercom_contagion_gain", Desc: fmt.Sprintf("Intercom contagion (cur: %.3g)", schema.Limits.IntercomContagionGain), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.IntercomContagionGain))},
		{Name: "affect_loneliness_sad_pull", Desc: fmt.Sprintf("Loneliness sad pull (cur: %.3g)", schema.Limits.LonelinessSadPull), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.LonelinessSadPull))},
		{Name: "affect_low_purpose_sad_pull", Desc: fmt.Sprintf("Low-purpose sad pull (cur: %.3g)", schema.Limits.LowPurposeSadPull), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.LowPurposeSadPull))},
		{Name: "affect_sentiment_bias_cap", Desc: fmt.Sprintf("Sentiment bias cap (cur: %.3g)", schema.Limits.SentimentBiasCap), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.3g", schema.Limits.SentimentBiasCap))},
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
		return []cmdNode{{Name: placeholder, Desc: fmt.Sprintf("Current: %s", cur), HintOnly: true}}
	}
	toolPickNodes := func() []cmdNode {
		seen := map[string]bool{}
		var out []cmdNode
		for _, t := range builtinToolNames {
			if !seen[t] {
				seen[t] = true
				out = append(out, cmdNode{Name: t, Desc: "Built-in tool", AutoGo: true})
			}
		}
		for _, t := range ctx.MCPTools {
			if !seen[t] {
				seen[t] = true
				out = append(out, cmdNode{Name: t, Desc: "MCP tool", AutoGo: true})
			}
		}
		return out
	}
	toolListChildren := func() []cmdNode {
		return []cmdNode{
			{Name: "list", Desc: "List tools in this set", AutoGo: true},
			{Name: "add", Desc: "Add a tool", NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode { return toolPickNodes() }},
			{Name: "remove", Desc: "Remove a tool", NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode { return toolPickNodes() }},
			{Name: "set", Desc: "Replace list (comma-separated)", NeedsArg: true, Children: []cmdNode{{Name: "<t1,t2,...>", Desc: "Comma-separated tool names", HintOnly: true, Variadic: true}}},
			{Name: "clear", Desc: "Clear all tools from this list", AutoGo: true},
		}
	}

	return []cmdNode{
		{Name: "list", Desc: fmt.Sprintf("Show all settings for %s", ag.Name), AutoGo: true},
		{Name: "name", Desc: fmt.Sprintf("Agent name (cur: %s)", ag.Name), NeedsArg: true, Children: valHint("<new_name>", ag.Name)},
		{Name: "model", Desc: fmt.Sprintf("Model identifier (cur: %s)", ag.Model), NeedsArg: true, Children: valHint("<model_id>", ag.Model)},
		{Name: "base_url", Desc: fmt.Sprintf("API base URL (cur: %s)", ag.BaseURL), NeedsArg: true, Children: makeOpts([]string{
			"https://openrouter.ai/api/v1",
			"https://api.openai.com/v1",
			"https://api.anthropic.com/v1",
			"https://generativelanguage.googleapis.com/v1beta",
			"https://generativelanguage.googleapis.com/v1beta/openai/",
			"https://chatgpt.com/backend-api/codex",
			"http://localhost:11434/v1",
		}, "Provider base URL")},
		{Name: "provider", Desc: "Quick preset for base_url", NeedsArg: true, Children: makeOpts([]string{"openrouter", "openai", "anthropic", "gemini", "gemini_openai", "oauth", "ollama"}, "Provider preset")},
		{Name: "api_key", Desc: "Set API key in keystore", NeedsArg: true, Children: []cmdNode{{Name: "<api_key>", Desc: "Stored securely in keystore", HintOnly: true}}},
		{Name: "backstory", Desc: "Persona system backstory", NeedsArg: true, Children: []cmdNode{{Name: "<backstory_text...>", Desc: "Multi-word backstory allowed", HintOnly: true, Variadic: true}}},
		{Name: "pronouns", Desc: fmt.Sprintf("Pronouns (cur: %s)", ag.Pronouns), NeedsArg: true, Children: makeOpts([]string{"she/her", "he/him", "neither"}, "Persona pronouns")},
		{Name: "color", Desc: fmt.Sprintf("Accent color (cur: %s)", ag.Color), NeedsArg: true, Children: makeOpts([]string{"#00FFFF", "#FF00FF", "#FF69B4", "#BD93F9", "#87CEFA", "#50FA7B", "#F1FA8C", "#FFD700", "#FFB86C", "#FF5555", "#F8F8F2"}, "Color hex or name")},
		{Name: "is_capable_vision", Desc: fmt.Sprintf("Vision support (cur: %s)", boolString(ag.IsCapableVision)), NeedsArg: true, Children: makeOpts([]string{"true", "false"}, "Toggle vision capability")},
		{Name: "enable_streaming", Desc: fmt.Sprintf("Stream responses (cur: %s)", boolString(ag.StreamingEnabled())), NeedsArg: true, Children: makeOpts([]string{"true", "false"}, "Toggle streaming vs Invoke")},
		{Name: "reasoning_effort", Desc: fmt.Sprintf("Reasoning effort (cur: %s)", ag.ReasoningEffort), NeedsArg: true, Children: makeOpts([]string{"none", "low", "medium", "high"}, "Reasoning effort level")},
		{Name: "temperature", Desc: fmt.Sprintf("Temperature (cur: %.2f)", ag.Temperature), NeedsArg: true, Children: makeOpts([]string{"0.0", "0.3", "0.7", "1.0"}, "Sampling temperature")},
		{Name: "max_tokens", Desc: fmt.Sprintf("Max context tokens (cur: %d)", ag.MaxTokens), NeedsArg: true, Children: makeOpts([]string{"32000", "64000", "128000", "256000", "1000000"}, "Context limit")},
		{Name: "token_equivalent_char_number", Desc: fmt.Sprintf("Chars/token est (cur: %.2f)", ag.TokenEquivalentCharNumber), NeedsArg: true, Children: valHint("<float>", fmt.Sprintf("%.2f", ag.TokenEquivalentCharNumber))},
		{Name: "enable_emotions", Desc: fmt.Sprintf("Inner life enabled (cur: %s)", boolString(ag.EnableEmotions)), NeedsArg: true, Children: makeOpts([]string{"true", "false"}, "Toggle emotions/inner life")},
		{Name: "enable_nsfw_affect", Desc: fmt.Sprintf("NSFW affect (cur: %s)", boolString(ag.EnableNSFWAffect)), NeedsArg: true, Children: makeOpts([]string{"true", "false"}, "Toggle NSFW affect axes")},
		{Name: "emotional_expressiveness", Desc: fmt.Sprintf("Expressiveness (cur: %s)", ag.EmotionalExpressiveness), NeedsArg: true, Children: makeOpts([]string{"subtle", "balanced", "expressive"}, "Emotional tone")},
		{Name: "emotional_sensitivity", Desc: fmt.Sprintf("Sensitivity (cur: %.2f)", ag.EmotionalSensitivity), NeedsArg: true, Children: valHint("<0.2..3.0>", fmt.Sprintf("%.2f", ag.EmotionalSensitivity))},
		{Name: "mood_resilience", Desc: fmt.Sprintf("Mood resilience (cur: %.2f)", ag.MoodResilience), NeedsArg: true, Children: valHint("<0.25..4.0>", fmt.Sprintf("%.2f", ag.MoodResilience))},
		{Name: "disable_all_tools", Desc: fmt.Sprintf("Disable external tools (cur: %s)", boolString(ag.DisableAllTools)), NeedsArg: true, Children: makeOpts([]string{"true", "false"}, "Lock external tools")},
		{Name: "enabled_tools", Desc: fmt.Sprintf("SAFE-mode tools (%d)", len(ag.EnabledTools)), NeedsArg: true, Children: toolListChildren()},
		{Name: "disabled_tools", Desc: fmt.Sprintf("Force-disabled tools (%d)", len(ag.DisabledTools)), NeedsArg: true, Children: toolListChildren()},
		{Name: "use_backup", Desc: fmt.Sprintf("Use backup model (cur: %s)", boolString(ag.UseBackup)), NeedsArg: true, Children: makeOpts([]string{"true", "false"}, "Toggle backup provider")},
		{Name: "backup_model", Desc: fmt.Sprintf("Backup model (cur: %s)", ag.BackupModel), NeedsArg: true, Children: valHint("<model_id>", ag.BackupModel)},
		{Name: "backup_base_url", Desc: fmt.Sprintf("Backup base URL (cur: %s)", ag.BackupBaseURL), NeedsArg: true, Children: valHint("<url>", ag.BackupBaseURL)},
		{Name: "backup_api_key", Desc: "Set backup API key in keystore", NeedsArg: true, Children: []cmdNode{{Name: "<api_key>", Desc: "Stored securely in keystore", HintOnly: true}}},
	}
}

func buildSlashCommandTree(ctx CompletionContext) []cmdNode {
	mcpToolNodes := func() []cmdNode {
		out := make([]cmdNode, 0, len(ctx.MCPTools))
		for _, name := range ctx.MCPTools {
			out = append(out, cmdNode{Name: name, Desc: "MCP tool", AutoGo: true})
		}
		return out
	}

	return []cmdNode{
		{Name: "/help", Desc: "Show all commands & shortcuts", AutoGo: true},
		{Name: "/theme", Desc: "Interactive theme picker or /theme <name>", AutoGo: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
			var out []cmdNode
			for _, t := range c.Themes {
				out = append(out, cmdNode{Name: t, Desc: "Apply & save theme", AutoGo: true})
			}
			return out
		}},
		{Name: "/agents", Desc: "Interactive agent switcher & editor", AutoGo: true},
		{Name: "/sessions", Desc: "Browse and load saved sessions", AutoGo: true},
		{Name: "/onboarding", Desc: "Add an agent with guided setup", AutoGo: true},
		{Name: "/ide", Desc: "Browse files or open the editor", NeedsArg: true, Children: []cmdNode{
			{Name: "/runsettings", Desc: "Configure IDE executables and flags"},
			{Name: "<path>", Desc: "File or directory to open", HintOnly: true, NeedsArg: true},
		}},
		{Name: "/edit_agent", Desc: "Configure an existing agent or edit a single setting", NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
			var out []cmdNode
			for _, a := range c.Agents {
				agCopy := a
				out = append(out, cmdNode{
					Name:     agCopy.Name,
					Desc:     fmt.Sprintf("Target agent (%s)", agCopy.Model),
					NeedsArg: true,
					Dynamic: func(c2 CompletionContext, _ []string, _ string) []cmdNode {
						return agentSettingNodesFor(agCopy, c2)
					},
				})
			}
			out = append(out, agentSettingNodesFor(c.ActiveAgent, c)...)
			return out
		}},
		{Name: "/delete_agent", Desc: "Delete an agent", NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
			var out []cmdNode
			for _, a := range c.Agents {
				out = append(out, cmdNode{Name: a.Name, Desc: a.Model, AutoGo: true})
			}
			return out
		}},
		{Name: "/select", Desc: "Switch active agent", NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
			var out []cmdNode
			for _, a := range c.Agents {
				out = append(out, cmdNode{Name: a.Name, Desc: a.Model, AutoGo: true})
			}
			return out
		}},
		{Name: "/settings", Desc: "Open settings modal or set directly (/settings <key> <val>)", AutoGo: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
			return globalSettingNodes(c.Global)
		}},
		{Name: "/width", Desc: "Set chat block width percentage (20-100)", NeedsArg: true, Children: []cmdNode{
			{Name: "60", Desc: "60% width", AutoGo: true},
			{Name: "70", Desc: "70% width", AutoGo: true},
			{Name: "80", Desc: "80% width (default)", AutoGo: true},
			{Name: "90", Desc: "90% width", AutoGo: true},
			{Name: "100", Desc: "Full width", AutoGo: true},
		}},
		{Name: "/align", Desc: "Cycle or set chat alignment", AutoGo: true, Children: []cmdNode{
			{Name: "user_right", Desc: "User right, agents left (default)", AutoGo: true},
			{Name: "agents_right", Desc: "User left, agents right", AutoGo: true},
			{Name: "both_left", Desc: "Both user and agents left", AutoGo: true},
			{Name: "both_right", Desc: "Both user and agents right", AutoGo: true},
		}},
		{Name: "/secrets", Desc: "Manage %mnemonic% secrets", NeedsArg: true, Children: []cmdNode{
			{Name: "list", Desc: "List stored team secret mnemonics", AutoGo: true},
			{Name: "add", Desc: "Add or update a secret", NeedsArg: true, Children: []cmdNode{
				{Name: "<MNEMONIC>", Desc: "Placeholder name (without %)", HintOnly: true, NeedsArg: true, Children: []cmdNode{
					{Name: "<VALUE...>", Desc: "Secret value (>=3 chars)", HintOnly: true, Variadic: true},
				}},
			}},
			{Name: "del", Desc: "Remove a stored secret", NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
				if c.GetSecrets == nil {
					return nil
				}
				var out []cmdNode
				for _, m := range c.GetSecrets() {
					out = append(out, cmdNode{Name: m, Desc: "Delete secret %" + m + "%", AutoGo: true})
				}
				return out
			}},
		}},
		{Name: "/mcp", Desc: "Edit MCP config and refresh tools", AutoGo: true, Children: []cmdNode{
			{Name: "list", Desc: "List loaded MCP tools", AutoGo: true},
			{Name: "reload", Desc: "Reload all MCP servers", AutoGo: true},
			{Name: "add", Desc: "Add an MCP server", NeedsArg: true, Children: []cmdNode{
				{Name: "<server_name>", Desc: "Unique MCP server name", HintOnly: true, NeedsArg: true, Children: []cmdNode{
					{Name: "<command_or_url>", Desc: "Executable (npx/uvx/...) or HTTP/SSE URL", HintOnly: true, NeedsArg: true, Children: []cmdNode{
						{Name: "[args...]", Desc: "Optional CLI arguments for command", HintOnly: true, Variadic: true},
					}},
				}},
			}},
			{Name: "del", Desc: "Remove an MCP server", NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
				if c.GetMCPServs == nil {
					return nil
				}
				var out []cmdNode
				for _, s := range c.GetMCPServs() {
					out = append(out, cmdNode{Name: s, Desc: "Delete MCP server", AutoGo: true})
				}
				return out
			}},
			{Name: "enable", Desc: "Unblock a tool on active agent", NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode { return mcpToolNodes() }},
			{Name: "disable", Desc: "Force-disable a tool on active agent", NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode { return mcpToolNodes() }},
			{Name: "safe_allow", Desc: "Allow tool (with confirm) in SAFE mode", NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode { return mcpToolNodes() }},
			{Name: "safe_remove", Desc: "Remove tool from SAFE-mode allowlist", NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode { return mcpToolNodes() }},
		}},
		{Name: "/tools", Desc: "Manage active agent tools (Ctrl+O)", AutoGo: true},
		{Name: "/mode", Desc: "Set permission mode", NeedsArg: true, Children: []cmdNode{
			{Name: "safe", Desc: "Only enabled_tools allowed, all require confirmation", AutoGo: true},
			{Name: "semi", Desc: "All tools allowed, high-priv require confirmation", AutoGo: true},
			{Name: "full", Desc: "All tools allowed without confirmation (YOLO)", AutoGo: true},
		}},
		{Name: "/arm", Desc: "Cycle permission mode", AutoGo: true},
		{Name: "/safe", Desc: "Switch to SAFE mode", AutoGo: true},
		{Name: "/memory", Desc: "Inspect active agent core memory & skills", AutoGo: true},
		{Name: "/skills", Desc: "List passive skills", AutoGo: true},
		{Name: "/consolidate", Desc: "Consolidate & prune core memorylets", AutoGo: true},
		{Name: "/inner_life", Desc: "Inspect & tune 4-timescale emotions, drives & sentiments", AutoGo: true},
		{Name: "/mood", Desc: "Open Inner Life & Affect Inspector", AutoGo: true},
		{Name: "/redraw", Desc: "Repaint the terminal and keep the current chat", AutoGo: true},
		{Name: "/reindex_memory", Desc: "Re-index episodic memory (resumes automatically)", AutoGo: true, Children: []cmdNode{
			{Name: "fresh", Desc: "Wipe all embeddings and rebuild from scratch", AutoGo: true},
		}},
		{Name: "/compress", Desc: "Compress active agent history", AutoGo: true},
		{Name: "/new", Desc: "Start fresh chat session", AutoGo: true},
		{Name: "/new_nomem", Desc: "Start fresh no-memory session", AutoGo: true},
		{Name: "/backstory", Desc: "Translate all agent backstories", AutoGo: true},
		{Name: "/load", Desc: "Load saved session JSON", NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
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
		{Name: "/team", Desc: "Teams, Git remotes & encrypted mesh relay", NeedsArg: true, Children: []cmdNode{
			{Name: "list", Desc: "List registered team workspaces", AutoGo: true},
			{Name: "create", Desc: "Create & switch to a new team", NeedsArg: true, Children: []cmdNode{
				{Name: "<team_name>", Desc: "Display name for new team", HintOnly: true, NeedsArg: true, Children: []cmdNode{
					{Name: "[folder_or_path]", Desc: "Optional directory name or path", HintOnly: true},
				}},
			}},
			{Name: "switch", Desc: "Switch active team workspace", NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
				if c.GetTeams == nil {
					return nil
				}
				var out []cmdNode
				for _, t := range c.GetTeams() {
					out = append(out, cmdNode{Name: t, Desc: "Switch to team " + t, AutoGo: true})
				}
				return out
			}},
			{Name: "delete", Desc: "Unregister or purge a team", NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
				if c.GetTeams == nil {
					return nil
				}
				var out []cmdNode
				for _, t := range c.GetTeams() {
					out = append(out, cmdNode{
						Name:     t,
						Desc:     "Team to remove",
						NeedsArg: true,
						Children: []cmdNode{{Name: "purge", Desc: "Also delete team files from disk", AutoGo: true}},
					})
				}
				return out
			}},
			{Name: "readme", Desc: "View or update team charter README.md", NeedsArg: true, Children: []cmdNode{
				{Name: "[charter_text...]", Desc: "Leave empty to view, or enter new charter text", HintOnly: true, Variadic: true},
			}},
			{Name: "git", Desc: "Configure team Git remote & PAT", NeedsArg: true, Children: []cmdNode{
				{Name: "<remote_url>", Desc: "HTTPS Git remote URL", HintOnly: true, NeedsArg: true, Children: []cmdNode{
					{Name: "<username>", Desc: "Git username", HintOnly: true, NeedsArg: true, Children: []cmdNode{
						{Name: "<pat>", Desc: "Personal Access Token", HintOnly: true},
					}},
				}},
			}},
			{Name: "pull", Desc: "Pull & merge from team remote", AutoGo: true},
			{Name: "push", Desc: "Push team commits to remote", AutoGo: true},
			{Name: "sync", Desc: "Bi-directional team Git sync", AutoGo: true},
			{Name: "auto_merge", Desc: "Attempt automatic merge on conflict", AutoGo: true},
			{Name: "force_push", Desc: "Overwrite remote with local state", AutoGo: true},
			{Name: "reset_remote", Desc: "Reset local team state to remote HEAD", AutoGo: true},
			{Name: "relay", Desc: "Configure encrypted mesh relay repo", NeedsArg: true, Children: []cmdNode{
				{Name: "<relay_url>", Desc: "HTTPS relay repo URL", HintOnly: true, NeedsArg: true, Children: []cmdNode{
					{Name: "<username>", Desc: "Relay Git username", HintOnly: true, NeedsArg: true, Children: []cmdNode{
						{Name: "<pat>", Desc: "Relay Personal Access Token", HintOnly: true},
					}},
				}},
			}},
			{Name: "psk", Desc: "Show or set mesh channel PSK", NeedsArg: true, Children: []cmdNode{
				{Name: "[passphrase...]", Desc: "Leave empty to view, or enter new PSK", HintOnly: true, Variadic: true},
			}},
			{Name: "peers", Desc: "Sync & list peer teams on relay", AutoGo: true},
			{Name: "poll", Desc: "Poll mesh relay inbox now", AutoGo: true},
		}},
		{Name: "/send_team", Desc: "Send encrypted dispatch to peer team", NeedsArg: true, Dynamic: func(c CompletionContext, _ []string, _ string) []cmdNode {
			var out []cmdNode
			if c.GetPeerTeams != nil {
				for _, pt := range c.GetPeerTeams() {
					out = append(out, cmdNode{
						Name:     pt,
						Desc:     "Target peer team",
						NeedsArg: true,
						Children: []cmdNode{{Name: "<instruction...>", Desc: "Task message (and optional &file)", HintOnly: true, Variadic: true}},
					})
				}
			}
			if len(out) == 0 {
				out = append(out, cmdNode{
					Name:     "<target_team>",
					Desc:     "Peer team name on relay",
					HintOnly: true,
					NeedsArg: true,
					Children: []cmdNode{{Name: "<instruction...>", Desc: "Task message (and optional &file)", HintOnly: true, Variadic: true}},
				})
			}
			return out
		}},
		{Name: "/rollback", Desc: "Roll back team Git history", NeedsArg: true, Children: []cmdNode{
			{Name: "1", Desc: "Roll back 1 commit (HEAD~1)", AutoGo: true},
			{Name: "2", Desc: "Roll back 2 commits (HEAD~2)", AutoGo: true},
			{Name: "3", Desc: "Roll back 3 commits (HEAD~3)", AutoGo: true},
			{Name: "5", Desc: "Roll back 5 commits (HEAD~5)", AutoGo: true},
		}},
		{Name: "/oauth", Desc: "Authenticate ChatGPT OAuth subscription", AutoGo: true, Children: []cmdNode{
			{Name: "device", Desc: "Device-code flow (recommended for iSH/SSH)", AutoGo: true},
			{Name: "local", Desc: "Localhost browser callback flow", AutoGo: true},
		}},
		{Name: "/expand", Desc: "Toggle expanded tool & thinking blocks", AutoGo: true},
		{Name: "/copy", Desc: "Copy last AI response to clipboard", AutoGo: true},
		{Name: "/mouse", Desc: "Toggle mouse wheel capture", AutoGo: true},
		{Name: "/quit", Desc: "Exit FED-LITE", AutoGo: true},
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
					desc := "File"
					if ent.IsDir() {
						relSlash += "/"
						ins += "/"
						desc = "Directory (attach text files)"
					} else {
						ext := strings.ToLower(filepath.Ext(name))
						if ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" || ext == ".webp" {
							desc = "Image attachment"
						} else if ext == ".pdf" {
							desc = "PDF attachment (renders pages as PNG)"
						} else if info, iErr := ent.Info(); iErr == nil {
							desc = fmt.Sprintf("File (%.1f KB)", float64(info.Size())/1024.0)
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
					Desc:   "Parallel dispatch (" + a.Model + ")",
				})
			}
		}
		return lastSpace + 1, items, true
	}
	if strings.HasPrefix(tok, "@") {
		q := strings.ToLower(strings.TrimPrefix(tok, "@"))
		var items []CompletionCandidate
		specials := []CompletionCandidate{
			{Insert: "@team ", Label: "@team", Desc: "Broadcast to all team agents"},
			{Insert: "@room ", Label: "@room", Desc: "Broadcast to active session agents"},
			{Insert: "@resume", Label: "@resume", Desc: "Resume paused agent queue", AutoGo: true},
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
					Desc:   "Sequential handoff (" + a.Model + ")",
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

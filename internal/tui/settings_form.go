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
	"errors"
	"fmt"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
	"github.com/rock-lab/fedlite/internal/affect"
	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/memory"
)

type settingsFormState struct {
	form            *huh.Form
	animationOnly   bool
	animationValues []string

	userName             string
	userColor            string
	inputBorder          string
	inputHighlight       bool
	chatWidthPctStr      string
	chatAlignment        string
	embeddingProvider    string
	embeddingModel       string
	embeddingBaseURL     string
	embeddingAPIKey      string
	toolResultVisibility string
	precompressMode      string
	keepVerbatimStr      string
	useOSKeychain        bool

	userMessageHighlightColor  string
	agentMessageHighlightColor string

	searchProvider    string
	searxngURL        string
	searchPacingStr   string
	maxSearchStr      string
	scraperMaxBytes   string
	scraperTimeoutStr string
	scraperMaxTokStr  string

	maxRetriesStr   string
	retryDelayStr   string
	quotaDelayStr   string
	streamRetryStr  string
	meshRelayURL    string
	meshPollStr     string
	meshDispatchStr string

	affMaxAcuteStr   string
	affMaxDriveStr   string
	affMaxDesiresStr string
	affSentLimitStr  string
	affSalThreshStr  string
	affAcuteWStr     string
	affEpSemStr      string
	affEpAffStr      string
	affEpSalStr      string
	affTTSOffStr     string
	affContagionStr  string
	affLonelyPullStr string
	affPurpPullStr   string
	affSentBiasStr   string
}

func floatValidator(minVal *float64, maxVal *float64) func(string) error {
	return func(s string) error {
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return errors.New("must be a valid number")
		}
		if minVal != nil && f < *minVal {
			return fmt.Errorf("must be >= %.3g", *minVal)
		}
		if maxVal != nil && f > *maxVal {
			return fmt.Errorf("must be <= %.3g", *maxVal)
		}
		return nil
	}
}

func intValidator(minVal int) func(string) error {
	return func(s string) error {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || n < minVal {
			return fmt.Errorf("must be an integer >= %d", minVal)
		}
		return nil
	}
}

func (m *Model) startSettingsForm() tea.Cmd {
	gs := config.LoadGlobalSettings()
	schema := affect.LoadAffectSchema(false)

	embedOpts := []huh.Option[string]{
		huh.NewOption("gemini-embedding-2 (Online Gemini)", "gemini-embedding-2"),
		huh.NewOption("gemini-embedding-2-preview (Online Gemini)", "gemini-embedding-2-preview"),
		huh.NewOption("gemini-embedding-001 (Online Gemini)", "gemini-embedding-001"),
		huh.NewOption("text-embedding-3-small (Online OpenAI)", "text-embedding-3-small"),
		huh.NewOption("text-embedding-3-large (Online OpenAI)", "text-embedding-3-large"),
		huh.NewOption("all-MiniLM-L6-v2 (Local Offline, 384d)", "sentence-transformers/all-MiniLM-L6-v2"),
		huh.NewOption("all-MiniLM-L12-v2 (Local Offline, 384d)", "sentence-transformers/all-MiniLM-L12-v2"),
		huh.NewOption("LaBSE (Local Multilingual, 768d)", "setu4993/LaBSE"),
		huh.NewOption("LEALLA-small (Local Multilingual, 192d)", "setu4993/LEALLA-small"),
		huh.NewOption("LEALLA-base (Local Multilingual, 256d)", "setu4993/LEALLA-base"),
		huh.NewOption("LEALLA-large (Local Multilingual, 512d)", "setu4993/LEALLA-large"),
	}
	foundEmbed := false
	for _, opt := range embedOpts {
		if opt.Value == gs.EmbeddingModel {
			foundEmbed = true
			break
		}
	}
	if !foundEmbed && gs.EmbeddingModel != "" {
		embedOpts = append([]huh.Option[string]{huh.NewOption(gs.EmbeddingModel+" (Custom)", gs.EmbeddingModel)}, embedOpts...)
	}

	sf := &settingsFormState{
		userName:             gs.UserName,
		userColor:            gs.UserColor,
		inputBorder:          gs.InputBorder,
		inputHighlight:       gs.InputHighlight,
		chatWidthPctStr:      strconv.Itoa(gs.ChatWidthPercent),
		chatAlignment:        gs.ChatAlignment,
		embeddingProvider:    gs.EmbeddingProvider,
		embeddingModel:       gs.EmbeddingModel,
		embeddingBaseURL:     gs.EmbeddingBaseURL,
		embeddingAPIKey:      m.orch.Keystore.GetEmbeddingAPIKey(),
		toolResultVisibility: gs.ToolResultVisibility,
		precompressMode:      gs.PrecompressMode,
		keepVerbatimStr:      strconv.Itoa(gs.KeepVerbatimCount),
		useOSKeychain:        gs.UseOSKeychain,

		userMessageHighlightColor:  gs.UserMessageHighlightColor,
		agentMessageHighlightColor: gs.AgentMessageHighlightColor,

		searchProvider:    gs.SearchProvider,
		searxngURL:        gs.SearXNGURL,
		searchPacingStr:   fmt.Sprintf("%.1f", gs.SearchPacingDelay),
		maxSearchStr:      strconv.Itoa(gs.MaxSearchResults),
		scraperMaxBytes:   strconv.FormatInt(gs.ScraperMaxBytes, 10),
		scraperTimeoutStr: fmt.Sprintf("%.1f", gs.ScraperTimeout),
		scraperMaxTokStr:  strconv.Itoa(gs.ScraperMaxTokens),

		maxRetriesStr:   strconv.Itoa(gs.MaxAPIRetries),
		retryDelayStr:   fmt.Sprintf("%.1f", gs.APIRetryDelay),
		quotaDelayStr:   fmt.Sprintf("%.1f", gs.QuotaRetryDelay),
		streamRetryStr:  fmt.Sprintf("%.1f", gs.StreamRetryDelay),
		meshRelayURL:    gs.MeshRelayURL,
		meshPollStr:     fmt.Sprintf("%.1f", gs.MeshPollInterval),
		meshDispatchStr: strconv.Itoa(gs.MeshDispatchWaitSeconds),

		affMaxAcuteStr:   fmt.Sprintf("%.3g", schema.Limits.MaxAcuteDeltaPerTurn),
		affMaxDriveStr:   fmt.Sprintf("%.3g", schema.Limits.MaxDriveDeltaPerTurn),
		affMaxDesiresStr: strconv.Itoa(schema.Limits.MaxActiveDesires),
		affSentLimitStr:  strconv.Itoa(schema.Limits.SentimentPromptLimit),
		affSalThreshStr:  fmt.Sprintf("%.3g", schema.Limits.SalienceCoreThreshold),
		affAcuteWStr:     fmt.Sprintf("%.3g", schema.Limits.AcuteEffectiveWeight),
		affEpSemStr:      fmt.Sprintf("%.3g", schema.Limits.EpisodicBlend.Semantic),
		affEpAffStr:      fmt.Sprintf("%.3g", schema.Limits.EpisodicBlend.Affect),
		affEpSalStr:      fmt.Sprintf("%.3g", schema.Limits.EpisodicBlend.Salience),
		affTTSOffStr:     fmt.Sprintf("%.3g", schema.Limits.TTSSpeedMaxOffset),
		affContagionStr:  fmt.Sprintf("%.3g", schema.Limits.IntercomContagionGain),
		affLonelyPullStr: fmt.Sprintf("%.3g", schema.Limits.LonelinessSadPull),
		affPurpPullStr:   fmt.Sprintf("%.3g", schema.Limits.LowPurposeSadPull),
		affSentBiasStr:   fmt.Sprintf("%.3g", schema.Limits.SentimentBiasCap),
	}

	fZero := 0.0
	fPos := 0.001
	fOne := 1.0
	fTen := 10.0

	sf.form = huh.NewForm(
		huh.NewGroup(
			huh.NewInput().Title("User Name").Value(&sf.userName),
			huh.NewInput().Title("User Color").Value(&sf.userColor),
			huh.NewSelect[string]().
				Title("Input Border").
				Options(
					huh.NewOption("Double", config.InputBorderDouble),
					huh.NewOption("Bold", config.InputBorderBold),
					huh.NewOption("Thin Rounded", config.InputBorderRounded),
					huh.NewOption("None", config.InputBorderNone),
				).
				Value(&sf.inputBorder),
			huh.NewConfirm().
				Title("Input Highlight").
				Description("Use the theme background behind the input. Always on with no border.").
				Affirmative("On").
				Negative("Off").
				Value(&sf.inputHighlight),
			sf.highlightSelect(userHighlightTarget, m.sty.Palette.BgLessVisible),
			sf.highlightSelect(agentHighlightTarget, m.sty.Palette.BgLessVisible),
			huh.NewInput().
				Title("Chat Width (%)").
				Description("Percentage of terminal width for chat blocks (20–100, default 80).").
				Value(&sf.chatWidthPctStr).
				Validate(func(s string) error {
					n, err := strconv.Atoi(strings.TrimSpace(s))
					if err != nil || n < 20 || n > 100 {
						return errors.New("must be an integer from 20 to 100")
					}
					return nil
				}),
			huh.NewSelect[string]().
				Title("Chat Alignment").
				Description("Position of user vs agent blocks (text stays left-aligned inside each block).").
				Options(
					huh.NewOption("User Right, Agents Left (Default)", "user_right"),
					huh.NewOption("User Left, Agents Right", "agents_right"),
					huh.NewOption("Both Left", "both_left"),
					huh.NewOption("Both Right", "both_right"),
				).
				Value(&sf.chatAlignment),
			huh.NewSelect[string]().
				Title("Embedding Provider").
				Options(
					huh.NewOption("Disabled (Turn off semantic search)", "disabled"),
					huh.NewOption("Auto (Infer from model/URL)", "auto"),
					huh.NewOption("Local Offline (Cybertron)", "local"),
					huh.NewOption("Google Gemini API", "gemini"),
					huh.NewOption("OpenAI / Compatible API", "openai"),
				).
				Value(&sf.embeddingProvider),
			huh.NewSelect[string]().
				Title("Embedding Model (Episodic Memory)").
				Options(embedOpts...).
				Height(7).
				Value(&sf.embeddingModel),
			huh.NewInput().
				Title("Embedding Base URL (Optional)").
				Placeholder("Default: Google Gemini or OpenAI endpoint").
				Value(&sf.embeddingBaseURL),
			huh.NewInput().
				Title("Embedding API Key (Online Models)").
				EchoMode(huh.EchoModePassword).
				Value(&sf.embeddingAPIKey),
			huh.NewSelect[string]().
				Title("Tool Result Visibility (Intercom)").
				Options(
					huh.NewOption("Private (Token Efficient Stub)", "private"),
					huh.NewOption("Public (Broadcast Full Output)", "public"),
				).
				Value(&sf.toolResultVisibility),
			huh.NewSelect[string]().
				Title("Pre-Compress Mode").
				Options(
					huh.NewOption("Self (Agent's own model)", "self"),
					huh.NewOption("Borrow (Delegate to last responder)", "borrow"),
				).
				Value(&sf.precompressMode),
			huh.NewInput().
				Title("Keep Verbatim Count").
				Value(&sf.keepVerbatimStr).
				Validate(intValidator(1)),
			huh.NewConfirm().
				Title("Use OS Keychain?").
				Description("Disable to force the Argon2id encrypted file keystore directly.").
				Affirmative("Yes").
				Negative("Encrypted File").
				Value(&sf.useOSKeychain),
		).Title("Page 1/5 · Identity, Memory & Context"),

		huh.NewGroup(
			huh.NewSelect[string]().
				Title("Search Provider").
				Options(
					huh.NewOption("DuckDuckGo (Built-in)", "duckduckgo"),
					huh.NewOption("SearXNG Instance", "searxng"),
				).
				Value(&sf.searchProvider),
			huh.NewInput().
				Title("SearXNG URL").
				Value(&sf.searxngURL),
			huh.NewInput().
				Title("Search Pacing Delay (Seconds)").
				Value(&sf.searchPacingStr).
				Validate(floatValidator(&fZero, nil)),
			huh.NewInput().
				Title("Max Web Search Results").
				Value(&sf.maxSearchStr).
				Validate(intValidator(1)),
			huh.NewInput().
				Title("Scraper Max Size (Bytes)").
				Value(&sf.scraperMaxBytes).
				Validate(intValidator(1024)),
			huh.NewInput().
				Title("Scraper Timeout (Seconds)").
				Value(&sf.scraperTimeoutStr).
				Validate(floatValidator(&fPos, nil)),
			huh.NewInput().
				Title("Scraper Max Tokens").
				Value(&sf.scraperMaxTokStr).
				Validate(intValidator(100)),
		).Title("Page 2/5 · Web Search & Scraper"),

		huh.NewGroup(
			huh.NewInput().
				Title("Max API Retries").
				Value(&sf.maxRetriesStr).
				Validate(intValidator(1)),
			huh.NewInput().
				Title("API Retry Delay (Seconds)").
				Value(&sf.retryDelayStr).
				Validate(floatValidator(&fPos, nil)),
			huh.NewInput().
				Title("Quota Retry Delay (Seconds)").
				Value(&sf.quotaDelayStr).
				Validate(floatValidator(&fPos, nil)),
			huh.NewInput().
				Title("Stream Retry Delay (Seconds)").
				Description("Wait duration before retrying an interrupted/429 stream (default 75s).").
				Value(&sf.streamRetryStr).
				Validate(floatValidator(&fPos, nil)),
			huh.NewInput().
				Title("Default Mesh Relay URL").
				Value(&sf.meshRelayURL),
			huh.NewInput().
				Title("Mesh Poll Interval (Seconds)").
				Value(&sf.meshPollStr).
				Validate(floatValidator(&fTen, nil)),
			huh.NewInput().
				Title("Mesh Dispatch Wait (Seconds)").
				Value(&sf.meshDispatchStr).
				Validate(intValidator(10)),
		).Title("Page 3/5 · API Retries & Team Mesh"),

		huh.NewGroup(
			huh.NewInput().Title("Max Acute Delta / Turn").Value(&sf.affMaxAcuteStr).Validate(floatValidator(&fPos, &fOne)),
			huh.NewInput().Title("Max Drive Delta / Turn").Value(&sf.affMaxDriveStr).Validate(floatValidator(&fPos, &fOne)),
			huh.NewInput().Title("Max Active Desires").Value(&sf.affMaxDesiresStr).Validate(intValidator(1)),
			huh.NewInput().Title("Sentiments Prompt Limit").Value(&sf.affSentLimitStr).Validate(intValidator(1)),
			huh.NewInput().Title("Salience Core Threshold").Value(&sf.affSalThreshStr).Validate(floatValidator(&fZero, &fOne)),
			huh.NewInput().Title("Acute-to-Effective Weight").Value(&sf.affAcuteWStr).Validate(floatValidator(&fZero, nil)),
			huh.NewInput().Title("Episodic Semantic Weight").Value(&sf.affEpSemStr).Validate(floatValidator(&fZero, &fOne)),
			huh.NewInput().Title("Episodic Affect Weight").Value(&sf.affEpAffStr).Validate(floatValidator(&fZero, &fOne)),
			huh.NewInput().Title("Episodic Salience Weight").Value(&sf.affEpSalStr).Validate(floatValidator(&fZero, &fOne)),
			huh.NewInput().Title("TTS Speed Max Offset").Value(&sf.affTTSOffStr).Validate(floatValidator(&fZero, &fOne)),
			huh.NewInput().Title("Intercom Contagion Gain").Value(&sf.affContagionStr).Validate(floatValidator(&fZero, &fOne)),
			huh.NewInput().Title("Loneliness Sadness Pull / Hr").Value(&sf.affLonelyPullStr).Validate(floatValidator(&fZero, &fOne)),
			huh.NewInput().Title("Low-Purpose Sadness Pull / Hr").Value(&sf.affPurpPullStr).Validate(floatValidator(&fZero, &fOne)),
			huh.NewInput().Title("Sentiment Bond Bias Cap").Value(&sf.affSentBiasStr).Validate(floatValidator(&fZero, &fOne)),
		).Title("Page 4/5 · 4-Timescale Affect & Decay Limits"),
		sf.animationGroup(gs.Animation, "Page 5/5 · Animation Parameters"),
	)
	return m.openSettingsForm(sf)
}

func (m *Model) openSettingsForm(sf *settingsFormState) tea.Cmd {
	_, innerW, innerH := m.huhModalBoxSize()
	sf.form.WithTheme(newHuhTheme(&m.sty)).
		WithWidth(innerW).
		WithHeight(innerH).
		WithShowHelp(true).
		WithShowErrors(true)

	m.settingsForm = sf
	m.overlay = overlaySettingsForm
	m.compOpen = false
	return sf.form.Init()
}

func (m *Model) finishSettingsForm() tea.Cmd {
	sf := m.settingsForm
	m.settingsForm = nil
	m.overlay = overlayNone
	if sf == nil {
		return nil
	}

	gs := config.LoadGlobalSettings()
	if err := sf.applyAnimationValues(&gs.Animation); err != nil {
		return m.showToast(toastError, err.Error())
	}
	if sf.animationOnly {
		return m.saveAnimationSettings(gs, "Saved animation parameters")
	}
	if u := strings.TrimSpace(sf.userName); u != "" {
		gs.UserName = u
	}
	if c := strings.TrimSpace(sf.userColor); c != "" {
		gs.UserColor = c
	}
	gs.InputBorder = sf.inputBorder
	gs.InputHighlight = sf.inputHighlight || gs.InputBorder == config.InputBorderNone
	gs.UserMessageHighlightColor = sf.userMessageHighlightColor
	gs.AgentMessageHighlightColor = sf.agentMessageHighlightColor
	if n, err := strconv.Atoi(strings.TrimSpace(sf.chatWidthPctStr)); err == nil && n >= 20 && n <= 100 {
		gs.ChatWidthPercent = n
	}
	gs.ChatAlignment = sf.chatAlignment
	gs.EmbeddingProvider = sf.embeddingProvider
	if sf.embeddingModel != "" {
		gs.EmbeddingModel = sf.embeddingModel
	}
	gs.EmbeddingBaseURL = strings.TrimSpace(sf.embeddingBaseURL)
	gs.ToolResultVisibility = sf.toolResultVisibility
	gs.PrecompressMode = sf.precompressMode
	if n, err := strconv.Atoi(strings.TrimSpace(sf.keepVerbatimStr)); err == nil && n >= 1 {
		gs.KeepVerbatimCount = n
	}
	gs.UseOSKeychain = sf.useOSKeychain

	gs.SearchProvider = sf.searchProvider
	if su := strings.TrimSpace(sf.searxngURL); su != "" {
		gs.SearXNGURL = su
	}
	if f, err := strconv.ParseFloat(strings.TrimSpace(sf.searchPacingStr), 64); err == nil && f >= 0 {
		gs.SearchPacingDelay = f
	}
	if n, err := strconv.Atoi(strings.TrimSpace(sf.maxSearchStr)); err == nil && n >= 1 {
		gs.MaxSearchResults = n
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(sf.scraperMaxBytes), 10, 64); err == nil && n >= 1024 {
		gs.ScraperMaxBytes = n
	}
	if f, err := strconv.ParseFloat(strings.TrimSpace(sf.scraperTimeoutStr), 64); err == nil && f > 0 {
		gs.ScraperTimeout = f
	}
	if n, err := strconv.Atoi(strings.TrimSpace(sf.scraperMaxTokStr)); err == nil && n >= 100 {
		gs.ScraperMaxTokens = n
	}
	if n, err := strconv.Atoi(strings.TrimSpace(sf.maxRetriesStr)); err == nil && n >= 1 {
		gs.MaxAPIRetries = n
	}
	if f, err := strconv.ParseFloat(strings.TrimSpace(sf.retryDelayStr), 64); err == nil && f > 0 {
		gs.APIRetryDelay = f
	}
	if f, err := strconv.ParseFloat(strings.TrimSpace(sf.quotaDelayStr), 64); err == nil && f > 0 {
		gs.QuotaRetryDelay = f
	}
	if f, err := strconv.ParseFloat(strings.TrimSpace(sf.streamRetryStr), 64); err == nil && f > 0 {
		gs.StreamRetryDelay = f
	}
	gs.MeshRelayURL = strings.TrimSpace(sf.meshRelayURL)
	if f, err := strconv.ParseFloat(strings.TrimSpace(sf.meshPollStr), 64); err == nil && f >= 10 {
		gs.MeshPollInterval = f
	}
	if n, err := strconv.Atoi(strings.TrimSpace(sf.meshDispatchStr)); err == nil && n >= 10 {
		gs.MeshDispatchWaitSeconds = n
	}

	schema := affect.LoadAffectSchema(false)
	parseF := func(raw string, cur float64) float64 {
		if f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64); err == nil {
			return f
		}
		return cur
	}
	parseI := func(raw string, cur int) int {
		if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && n >= 1 {
			return n
		}
		return cur
	}

	gs.AffectMaxAcuteDeltaPerTurn = parseF(sf.affMaxAcuteStr, gs.AffectMaxAcuteDeltaPerTurn)
	gs.AffectMaxDriveDeltaPerTurn = parseF(sf.affMaxDriveStr, gs.AffectMaxDriveDeltaPerTurn)
	gs.AffectMaxActiveDesires = parseI(sf.affMaxDesiresStr, gs.AffectMaxActiveDesires)
	gs.AffectSentimentPromptLimit = parseI(sf.affSentLimitStr, gs.AffectSentimentPromptLimit)
	gs.AffectSalienceCoreThreshold = parseF(sf.affSalThreshStr, gs.AffectSalienceCoreThreshold)
	gs.AffectAcuteEffectiveWeight = parseF(sf.affAcuteWStr, gs.AffectAcuteEffectiveWeight)
	gs.AffectEpisodicSemanticWeight = parseF(sf.affEpSemStr, gs.AffectEpisodicSemanticWeight)
	gs.AffectEpisodicAffectWeight = parseF(sf.affEpAffStr, gs.AffectEpisodicAffectWeight)
	gs.AffectEpisodicSalienceWeight = parseF(sf.affEpSalStr, gs.AffectEpisodicSalienceWeight)
	gs.AffectTTSSpeedMaxOffset = parseF(sf.affTTSOffStr, gs.AffectTTSSpeedMaxOffset)
	gs.AffectIntercomContagionGain = parseF(sf.affContagionStr, gs.AffectIntercomContagionGain)
	gs.AffectLonelinessSadPull = parseF(sf.affLonelyPullStr, gs.AffectLonelinessSadPull)
	gs.AffectLowPurposeSadPull = parseF(sf.affPurpPullStr, gs.AffectLowPurposeSadPull)
	gs.AffectSentimentBiasCap = parseF(sf.affSentBiasStr, gs.AffectSentimentBiasCap)

	schema.Limits.MaxAcuteDeltaPerTurn = gs.AffectMaxAcuteDeltaPerTurn
	schema.Limits.MaxDriveDeltaPerTurn = gs.AffectMaxDriveDeltaPerTurn
	schema.Limits.MaxActiveDesires = gs.AffectMaxActiveDesires
	schema.Limits.SentimentPromptLimit = gs.AffectSentimentPromptLimit
	schema.Limits.SalienceCoreThreshold = gs.AffectSalienceCoreThreshold
	schema.Limits.AcuteEffectiveWeight = gs.AffectAcuteEffectiveWeight
	schema.Limits.EpisodicBlend = affect.EpisodicBlend{
		Semantic: gs.AffectEpisodicSemanticWeight,
		Affect:   gs.AffectEpisodicAffectWeight,
		Salience: gs.AffectEpisodicSalienceWeight,
	}
	schema.Limits.TTSSpeedMaxOffset = gs.AffectTTSSpeedMaxOffset
	schema.Limits.IntercomContagionGain = gs.AffectIntercomContagionGain
	schema.Limits.LonelinessSadPull = gs.AffectLonelinessSadPull
	schema.Limits.LowPurposeSadPull = gs.AffectLowPurposeSadPull
	schema.Limits.SentimentBiasCap = gs.AffectSentimentBiasCap

	if err := config.SaveGlobalSettings(gs); err != nil {
		m.appendLog("Settings", "Save failed: "+err.Error())
		m.syncLayout()
		return m.showToast(toastError, "Failed to save settings")
	}
	m.applyChatAppearance(gs)
	m.applyAnimationSettings(gs.Animation)
	if m.orch.Keystore != nil {
		_ = m.orch.Keystore.SetEmbeddingAPIKey(sf.embeddingAPIKey)
	}
	_ = affect.SaveAffectSchema(schema)
	SetChatWidthPercent(gs.ChatWidthPercent)
	SetChatAlignment(gs.ChatAlignment)
	m.orch.Keystore.SetUseOSKeychain(gs.UseOSKeychain)
	if m.orch.Keystore.NeedsUnlock() {
		m.mode = modeUnlock
		m.resetActiveInput()
	}
	m.refreshPromptAndSuggestions()
	m.syncLayout()
	if m.orch.Memory != nil {
		st := m.orch.Memory.DiagnosticStatus()
		if !st.Ready && !(st.ResolvedProvider == "local" && memory.LocalEmbeddingsDisabled()) {
			m.appendLog("Memory", st.Format())
			return m.showToast(toastWarn, "Settings saved ("+st.MissingReason+")")
		}
	}
	return m.showToast(toastSuccess, "Saved global settings")
}

func (m *Model) renderSettingsFormOverlay(w, h int) string {
	if m.settingsForm == nil || m.settingsForm.form == nil {
		return ""
	}
	modalW, innerW, _ := m.huhModalBoxSize()
	title := "Global Harness Settings"
	if m.settingsForm.animationOnly {
		title = "Animation Parameters"
	}
	hdr := RenderGradient(title, m.sty.Palette.Primary, m.sty.Palette.Secondary) + " " +
		RenderGradient("╱╱╱", m.sty.Palette.Secondary, m.sty.Palette.Accent)
	rule := m.sty.Divider.Render(strings.Repeat("─", innerW))
	footer := m.sty.DialogHint.Render("enter / tab next  •  shift+tab prev  •  esc cancel")

	body := hdr + "\n" + rule + "\n" + m.settingsForm.form.View() + "\n" + rule + "\n" + footer
	modal := m.sty.DialogBox.Width(modalW).Render(body)
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, modal)
}

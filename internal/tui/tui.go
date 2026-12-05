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
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/atotto/clipboard"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/rock-lab/fedlite/internal/affect"
	"github.com/rock-lab/fedlite/internal/compress"
	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/debuglog"
	"github.com/rock-lab/fedlite/internal/llm"
	"github.com/rock-lab/fedlite/internal/mcp"
	"github.com/rock-lab/fedlite/internal/memory"
	"github.com/rock-lab/fedlite/internal/mesh"
	"github.com/rock-lab/fedlite/internal/orchestrator"
	"github.com/rock-lab/fedlite/internal/react"
	"github.com/rock-lab/fedlite/internal/session"
	"github.com/rock-lab/fedlite/internal/teamgit"
)

var (
	throttleSleepRe      = regexp.MustCompile(`Throttling search to prevent abuse \(sleeping (\d+)s\)`)
	replayIntercomRe     = regexp.MustCompile(`(?s)^<AGENT_INTERCOM\s+sender="([^"]+)"[^>]*>([\s\S]*?)</AGENT_INTERCOM>$`)
	replayIntercomToolRe = regexp.MustCompile(`(?s)^<AGENT_INTERCOM_TOOL_RESPONSE\s+agent="([^"]+)"\s+tool="([^"]+)"[^>]*>([\s\S]*?)</AGENT_INTERCOM_TOOL_RESPONSE>$`)
	replayTimePrefixRe   = regexp.MustCompile(`(?i)^\s*(?:\[(?:Time|Today's date)[^\]]*\]\s*)+`)
	replayTimeExtractRe  = regexp.MustCompile(`(?i)\[Time:\s*(\d{1,2}:\d{2})\]`)
	replayB64TagRe       = regexp.MustCompile(`\[ImageBase64:\s*[^\]]+\]`)
	replayB64DataRe      = regexp.MustCompile(`data:image/[a-zA-Z]+;base64,[A-Za-z0-9+/=\s]{20,}`)
	replayAttachDirRe    = regexp.MustCompile(`(?s)<!--\s*FEDLITE_ATTACH_DIR\s+path="([^"]*)"\s+count="(\d+)"\s+files="([^"]*)"\s*-->[\s\S]*?<!--\s*/FEDLITE_ATTACH_DIR\s*-->`)
	replayAttachFileRe   = regexp.MustCompile(`(?s)<!--\s*FEDLITE_ATTACH_FILE\s+path="([^"]*)"\s+lines="(\d+)"\s*-->[\s\S]*?<!--\s*/FEDLITE_ATTACH_FILE\s*-->`)
	replayLegacyFileRe   = regexp.MustCompile(`(?s)---\s+Content of\s+([^\n]+?)\s+---\n[\s\S]*?\n---\s+End of\s+[^\n]+?\s+---`)
	replayAttachImgRe    = regexp.MustCompile(`\[Attached Image:\s*([^\]]+)\]`)
	pasteTokenRe         = regexp.MustCompile(`(?:\[(\d+) characters pasted\]|\[image pasted\])`)
	pasteTokenEndRe      = regexp.MustCompile(`(?:\[(\d+) characters pasted\]|\[image pasted\])$`)
	replayPasteWrapRe    = regexp.MustCompile(`(?s)<!--\s*FEDLITE_PASTE\s+label="([^"]*)"\s*-->[\s\S]*?<!--\s*/FEDLITE_PASTE\s*-->`)
	replayImgB64TokenRe  = regexp.MustCompile(`\[ImageBase64:\s*data:image/[^\]]+\]`)
	pastedDataImgURIRe   = regexp.MustCompile(`^data:(image/[a-zA-Z0-9+.-]+);base64,([A-Za-z0-9+/=\r\n\s]+)$`)
)

type pasteBlock struct {
	count   int
	isImage bool
	mime    string
	content string
}

type promptHistoryItem struct {
	display string
	blocks  []pasteBlock
}

// --- Bubble Tea Messages & Orchestrator Hooks ---

type logMsg struct {
	agent string
	text  string
}

type turnStartMsg struct {
	agent string
	at    time.Time
}

type turnEndMsg struct {
	agent string
}

type aiStartMsg struct {
	agent string
	color string
}

type aiDeltaMsg struct {
	agent    string
	fullText string
}

type aiEndMsg struct {
	agent string
}

type thoughtMsg struct {
	agent string
	text  string
}

type toolCallMsg struct {
	agent    string
	color    string
	toolName string
	args     map[string]any
}

type terminalFileChangesMsg struct {
	agent, tool, changes string
}

type toolResultMsg struct {
	agent    string
	color    string
	toolName string
	summary  string
}

type toolErrorMsg struct {
	agent    string
	color    string
	toolName string
	errMsg   string
}

type confirmReply struct {
	approved bool
	comment  string
}

type confirmReqMsg struct {
	agent    string
	toolName string
	args     map[string]any
	replyCh  chan confirmReply
}

type clarifyReqMsg struct {
	agent   string
	options []string
	replyCh chan string
}

type termInputReply struct {
	action string
	input  string
}

type termInputReqMsg struct {
	agent     string
	command   string
	sessionID string
	prompt    string
	isSecret  bool
	replyCh   chan termInputReply
}

type dispatchReqMsg struct {
	sender      string
	instruction string
	attachments []string
	replyCh     chan bool
}

type oauthPromptMsg struct {
	url  string
	code string
}

type oauthDoneMsg struct {
	err error
}

type setupVerifiedMsg struct {
	agentName string
	err       error
}

type animTickMsg time.Time

type embeddingDownloadMsg memory.EmbeddingDownload

type clearToastMsg struct {
	seq uint64
}

type reindexProgressMsg struct {
	done     int
	total    int
	embedded int
	skipped  int
	waitSecs int
	waitNote string
}

type reindexDoneMsg struct {
	embedded int
	skipped  int
	total    int
	err      error
}

type cmdOutputMsg struct {
	title string
	text  string
}

type initialPromptMsg struct {
	prompt string
}

type altScreenEnteredMsg struct{}
type altScreenExitedMsg struct{ preserveChat bool }
type clearScrollbackMsg struct{}

// Hooks implements react.Hooks by forwarding events to Bubble Tea via a non-blocking FIFO queue.
type Hooks struct {
	mu     sync.Mutex
	cond   *sync.Cond
	p      *tea.Program
	queue  []tea.Msg
	closed bool
}

func NewHooks() *Hooks {
	h := &Hooks{}
	h.cond = sync.NewCond(&h.mu)
	return h
}

func (h *Hooks) SetProgram(p *tea.Program) {
	h.mu.Lock()
	h.p = p
	h.mu.Unlock()
	go h.dispatchLoop()
}

func (h *Hooks) Close() {
	h.mu.Lock()
	h.closed = true
	h.mu.Unlock()
	h.cond.Broadcast()
}

func (h *Hooks) Pending() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.queue)
}

func (h *Hooks) dispatchLoop() {
	defer debuglog.Recover("hooks.dispatchLoop")
	debuglog.Log("thread started: hooks.dispatchLoop")
	defer debuglog.Log("thread stopped: hooks.dispatchLoop")
	for {
		h.mu.Lock()
		for len(h.queue) == 0 && !h.closed {
			h.cond.Wait()
		}
		if h.closed && len(h.queue) == 0 {
			h.mu.Unlock()
			return
		}
		msg := h.queue[0]
		h.queue = h.queue[1:]
		p := h.p
		h.mu.Unlock()

		if p != nil {
			p.Send(msg)
		}
	}
}

func (h *Hooks) send(msg tea.Msg) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.queue = append(h.queue, msg)
	h.mu.Unlock()
	h.cond.Signal()
}

func (h *Hooks) OnTurnStart(agentName string) {
	h.send(turnStartMsg{agent: agentName, at: time.Now()})
}

func (h *Hooks) OnTurnEnd(agentName string) {
	h.send(turnEndMsg{agent: agentName})
}

func (h *Hooks) OnEmbeddingDownload(progress memory.EmbeddingDownload) {
	h.send(embeddingDownloadMsg(progress))
}

func (h *Hooks) OnLog(agentName, msg string) {
	h.send(logMsg{agent: agentName, text: msg})
}

func (h *Hooks) OnAIMessageStart(agentName, color string) {
	h.send(aiStartMsg{agent: agentName, color: color})
}

func (h *Hooks) OnAIMessageDelta(agentName, fullText string) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	for i := len(h.queue) - 1; i >= 0; i-- {
		if d, ok := h.queue[i].(aiDeltaMsg); ok && d.agent == agentName {
			h.queue[i] = aiDeltaMsg{agent: agentName, fullText: fullText}
			h.mu.Unlock()
			return
		}
		if _, ok := h.queue[i].(aiStartMsg); ok {
			break
		}
		if _, ok := h.queue[i].(aiEndMsg); ok {
			break
		}
	}
	h.queue = append(h.queue, aiDeltaMsg{agent: agentName, fullText: fullText})
	h.mu.Unlock()
	h.cond.Signal()
}

func (h *Hooks) OnAIMessageEnd(agentName string) {
	h.send(aiEndMsg{agent: agentName})
}

func (h *Hooks) OnThought(agentName, thought string) {
	h.send(thoughtMsg{agent: agentName, text: thought})
}

func (h *Hooks) OnToolCall(agentName, color, toolName string, args map[string]any) {
	h.send(toolCallMsg{agent: agentName, color: color, toolName: toolName, args: args})
}

func (h *Hooks) OnTerminalFileChanges(agent, tool, changes string) {
	h.send(terminalFileChangesMsg{agent, tool, changes})
}

func (h *Hooks) OnToolResult(agentName, color, toolName, summary string) {
	h.send(toolResultMsg{agent: agentName, color: color, toolName: toolName, summary: summary})
}

func (h *Hooks) OnToolError(agentName, color, toolName, errMsg string) {
	h.send(toolErrorMsg{agent: agentName, color: color, toolName: toolName, errMsg: errMsg})
}

func (h *Hooks) ConfirmToolExecution(ctx context.Context, agentName, toolName string, args map[string]any) (bool, string) {
	ch := make(chan confirmReply, 1)
	h.send(confirmReqMsg{
		agent:    agentName,
		toolName: toolName,
		args:     args,
		replyCh:  ch,
	})
	select {
	case <-ctx.Done():
		return false, ""
	case r := <-ch:
		return r.approved, r.comment
	}
}

func (h *Hooks) ConfirmTeamDispatch(ctx context.Context, senderTeam, instruction string, attachments []string) bool {
	ch := make(chan bool, 1)
	h.send(dispatchReqMsg{
		sender:      senderTeam,
		instruction: instruction,
		attachments: attachments,
		replyCh:     ch,
	})
	select {
	case <-ctx.Done():
		return true
	case ans := <-ch:
		return ans
	}
}

func (h *Hooks) RequestClarification(ctx context.Context, agentName string, options []string) string {
	ch := make(chan string, 1)
	h.send(clarifyReqMsg{
		agent:   agentName,
		options: options,
		replyCh: ch,
	})
	select {
	case <-ctx.Done():
		return ""
	case ans := <-ch:
		return ans
	}
}

func (h *Hooks) RequestTerminalInput(ctx context.Context, agentName, command, sessionID, promptText string, isSecret bool) (string, string) {
	ch := make(chan termInputReply, 1)
	h.send(termInputReqMsg{
		agent:     agentName,
		command:   command,
		sessionID: sessionID,
		prompt:    promptText,
		isSecret:  isSecret,
		replyCh:   ch,
	})
	select {
	case <-ctx.Done():
		return "abort", ""
	case rep := <-ch:
		return rep.action, rep.input
	}
}

// --- Inline State Machine ---

type inputMode int

const (
	modeChat inputMode = iota
	modeUnlock
	modeConfirm
	modeClarify
	modeDispatch
	modeTermInput
	modeOnboarding
)

type toastKind int

const (
	toastInfo toastKind = iota
	toastSuccess
	toastWarn
	toastError
)

type agentTurnState struct {
	startedAt    time.Time
	toolDuration time.Duration
	toolCount    int
	waitStarted  time.Time
	waitDuration time.Duration
}

var iphoneMode atomic.Bool

func SetIPhoneMode(v bool) {
	iphoneMode.Store(v)
	animPlainMode.Store(v)
	if v {
		AnimFrameInterval = time.Second / 5
	} else {
		AnimFrameInterval = time.Second / animFPS
	}
}

func IsIPhoneMode() bool {
	return iphoneMode.Load()
}

type Model struct {
	orch  *orchestrator.Orchestrator
	hooks *Hooks
	sty   Styles

	sizeReady               bool
	flushedCount            int
	inAltScreen             bool
	altScreenPending        bool
	altScreenExiting        bool
	ideAltScreen            bool
	pendingClearBeforeFlush bool
	mouseOn                 bool
	ideMouseCapture         bool
	chatViewport            *chatViewport

	input       textarea.Model
	passInput   textinput.Model
	inputBorder string
	inputWidth  int
	mode        inputMode

	width     int
	height    int
	wasBusy   bool
	idleTicks int
	quitting  bool
	expanded  bool

	history      []promptHistoryItem
	histIdx      int
	pastedBlocks []pasteBlock

	items       []ChatItem
	activeAI    map[string]*AIMsgItem
	activeTools map[string][]*ToolCallItem
	agentTurns  map[string]*agentTurnState

	pendingResumeOffset    int
	initialPrompt          string
	pendingInitialPrompt   string
	pendingReqs            []any
	activeReq              any
	clarifyCursor          int
	agentForm              *agentFormState
	settingsForm           *settingsFormState
	mcpPanel               *mcpPanel
	toolPicker             *toolPicker
	ideRunSetup            *ideRunSetup
	idePreferences         *idePreferences
	idePreferencesWriter   *idePreferencesWriter
	idePreferencesRevision uint64
	ide                    *ideScreen
	ideScreens             []*ideScreen
	ideStartup             tea.Cmd

	compOpen      bool
	compItems     []CompletionCandidate
	compCursor    int
	compStart     int
	compNavigated bool
	compLastQuery string

	overlay       overlayKind
	overlayCursor int
	origTheme     ThemePalette
	themeList     []string
	themeNames    []string
	themeFilter   string
	customThemes  map[string]ThemePalette
	themeRefresh  uint64
	agentList     []config.AgentConfig
	sessionList   []SessionEntry
	ilAgentIdx    int
	ilAxisIdx     int
	ilEntityIdx   int
	ilScroll      int

	statusAnim      *Anim
	animRunning     bool
	bgBusy          bool
	bgCancel        context.CancelFunc
	bgLabel         string
	onb             *onboardingState
	shownPersonas   map[string]map[string]bool
	pendingFocusCmd tea.Cmd
	gitBranch       string
	cachedMood      string
	cachedCtxPct    int
	cachedRel       string
	lastMoodAt      time.Time
	lastCtxAt       time.Time
	lastDeltaDraw   time.Time

	toastText    string
	toastType    toastKind
	toastSeq     uint64
	toastShownAt time.Time
	toastQueue   []toastNotice
	startupToast tea.Cmd

	rollFrame       uint64
	rollNow         time.Time
	rollVisible     bool
	rollTickPending bool
	rollOnlyRedraw  bool
	rollingLines    map[string]rollingLine

	embeddingDownload memory.EmbeddingDownload
	downloadStarted   time.Time
}

func NewModel(orch *orchestrator.Orchestrator, hooks *Hooks) Model {
	initGS := config.LoadGlobalSettings()
	SetChatWidthPercent(initGS.ChatWidthPercent)
	SetChatAlignment(initGS.ChatAlignment)
	ts := orch.Paths.LoadTeamSettings()
	customThemes, _ := readCustomThemes()
	sty := buildStyles(themePalette(ts.Theme, customThemes))

	ta := textarea.New()
	ta.ShowLineNumbers = false
	ta.CharLimit = 0
	ta.Prompt = ""
	ta.FocusedStyle.CursorLine = lipgloss.NewStyle()
	ta.KeyMap.InsertNewline.SetEnabled(false)
	ta.SetWidth(80)
	ta.SetHeight(1)
	ta.Focus()

	pi := textinput.New()
	pi.CharLimit = 0
	pi.Width = 80
	pi.Prompt = ""
	pi.EchoMode = textinput.EchoPassword
	pi.EchoCharacter = '*'
	styleComposerInputs(sty.Palette, &ta, &pi)

	m := Model{
		orch:         orch,
		hooks:        hooks,
		sty:          sty,
		customThemes: customThemes,
		themeNames:   themeNames(customThemes),
		mouseOn:      false,
		input:        ta,
		passInput:    pi,
		inputBorder:  initGS.InputBorder,
		inputWidth:   80,
		mode:         modeChat,
		width:        100,
		height:       30,
		histIdx:      -1,
		activeAI:     map[string]*AIMsgItem{},
		activeTools:  map[string][]*ToolCallItem{},
		agentTurns:   map[string]*agentTurnState{},
		gitBranch:    readGitBranch(orch.Paths.WorkspaceDir()),
	}

	m.statusAnim = NewAnim(AnimSettings{
		ID:          "global-status",
		Label:       "Working",
		LabelColor:  sty.Palette.FgSubtle,
		GradColorA:  sty.Palette.Primary,
		GradColorB:  sty.Palette.Secondary,
		SuffixColor: sty.Palette.FgMostSubtle,
	})

	if !iphoneMode.Load() {
		m.chatViewport = newChatViewport()
		m.mouseOn = true
	}

	if orch.Keystore.NeedsUnlock() {
		m.mode = modeUnlock
		m.input.Blur()
		m.passInput.Focus()
	} else {
		m.items = append(m.items, m.newBannerItem())
		m.maybeStartOnboarding()
	}
	m.refreshPromptAndSuggestions()
	m.syncLayout()
	return m
}

func (m *Model) isPasswordMode() bool {
	if m.mode == modeUnlock {
		return true
	}
	if m.mode == modeOnboarding && m.onb != nil {
		return m.onb.step == onbStepAPIKey && !m.onb.usesOAuth()
	}
	if m.mode == modeTermInput {
		if req, ok := m.activeReq.(termInputReqMsg); ok {
			return req.isSecret
		}
	}
	return false
}

func (m *Model) activeInputValue() string {
	if m.isPasswordMode() {
		return m.passInput.Value()
	}
	return m.input.Value()
}

func (m *Model) setActiveInputValue(s string) {
	if m.isPasswordMode() {
		m.passInput.SetValue(s)
		m.passInput.CursorEnd()
		return
	}
	m.input.SetHeight(5)
	m.input.SetValue(s)
	m.updateComposerHeight()
}

func (m *Model) resetActiveInput() {
	m.passInput.Reset()
	m.input.Reset()
	m.input.SetHeight(1)
}

func (m *Model) syncInputFocus() {
	if m.isPasswordMode() {
		if m.input.Focused() {
			m.input.Blur()
		}
		if !m.passInput.Focused() {
			m.pendingFocusCmd = tea.Batch(m.pendingFocusCmd, m.passInput.Focus())
		}
	} else {
		if m.passInput.Focused() {
			m.passInput.Blur()
		}
		if !m.input.Focused() {
			m.pendingFocusCmd = tea.Batch(m.pendingFocusCmd, m.input.Focus())
		}
	}
}

func (m *Model) updateComposerHeight() {
	if m.isPasswordMode() {
		return
	}
	w := m.inputWidth
	if w < 16 {
		w = 16
	}
	lines := strings.Split(m.input.Value(), "\n")
	curLine := m.input.Line()
	li := m.input.LineInfo()
	visual := 0
	for i, l := range lines {
		if i == curLine && li.Height > 0 {
			visual += li.Height
			continue
		}
		lw := lipgloss.Width(l)
		if lw == 0 {
			visual++
		} else {
			visual += (lw + w - 1) / w
		}
	}
	if visual < 1 {
		visual = 1
	}
	if visual > 5 {
		visual = 5
	}
	m.input.SetHeight(visual)
}

func (m *Model) maybeStartOnboarding() tea.Cmd {
	active := m.orch.ActiveAgent()
	if active.Name == "" {
		return m.startGuidedOnboarding("", true)
	}
	_, _, key := m.orch.LLMClient.ResolveEndpoint(active)
	if key == "" && !(llm.IsChatGPTOAuthAgent(active) && m.orch.OAuth.HasValidToken(context.Background())) {
		if iphoneMode.Load() {
			return m.startGuidedOnboarding(active.Name, false)
		}
		m.appendLog("Setup", fmt.Sprintf("Welcome to FED-LITE! Active agent '%s' needs an API key.\n  Guided wizard: /onboarding\n  Full modal:    /setup %s\n  Quick CLI:     /edit_agent %s api_key <your-api-key>", active.Name, active.Name, active.Name))
		m.syncLayout()
	}
	return nil
}

func (m *Model) refreshPromptAndSuggestions() {
	m.syncInputFocus()
	switch m.mode {
	case modeUnlock:
		m.passInput.Placeholder = "Master password (or reset:<new_password>)..."
	case modeConfirm:
		m.input.Placeholder = "y (allow) / n (deny) / comment..."

	case modeClarify:
		m.input.Placeholder = "Type response or use ↑/↓ + Enter..."
	case modeDispatch:
		m.input.Placeholder = "y (accept) / n (dismiss)"
	case modeTermInput:
		if req, ok := m.activeReq.(termInputReqMsg); ok && req.isSecret {
			m.passInput.Placeholder = "Terminal password (hidden, never sent to agent; Tab: defer; Esc: cancel)..."
		} else {
			m.input.Placeholder = "Terminal input (Enter: send to PTY; Tab: defer to agent; Esc: cancel)..."
		}
	case modeOnboarding:
		m.input.Placeholder = ""
		if m.onb != nil {
			switch {
			case m.onb.step == onbStepAPIKey && m.onb.usesOAuth():
				m.input.Placeholder = "Enter or → to continue"
			case m.onb.step == onbStepAPIKey:
				m.passInput.Placeholder = "API key (hidden)"
			}
		}
	default:
		m.input.Placeholder = "Message, &file, &folder, @agent, @@parallel, @team, or /help  (Shift+Enter: newline)"
	}
}

func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{textarea.Blink, textinput.Blink, m.startupToast}
	m.startupToast = nil
	if m.ideStartup != nil {
		cmds = append(cmds, m.ideStartup)
		m.ideStartup = nil
	}
	if cmd := m.ensureAnimTick(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if m.chatViewport == nil && m.overlay != overlayNone && !m.inAltScreen {
		m.inAltScreen = true
		m.altScreenPending = true
		m.ideAltScreen = m.overlay == overlayIDE
		cmds = append(cmds, tea.Sequence(tea.EnterAltScreen, func() tea.Msg { return altScreenEnteredMsg{} }))
	}
	if m.overlay == overlayAgentForm && m.agentForm != nil && m.agentForm.form != nil {
		cmds = append(cmds, m.agentForm.form.Init())
	}
	if strings.TrimSpace(m.initialPrompt) != "" {
		p := m.initialPrompt
		cmds = append(cmds, func() tea.Msg {
			return initialPromptMsg{prompt: p}
		})
	}
	if m.pendingFocusCmd != nil {
		cmds = append(cmds, m.pendingFocusCmd)
		m.pendingFocusCmd = nil
	}
	return tea.Batch(cmds...)
}

func (m *Model) hasSpinning() bool {
	if m.orch.IsBusy() || m.bgBusy {
		return true
	}
	for _, it := range m.items {
		if it.IsSpinning() {
			return true
		}
	}
	return false
}

func (m *Model) ensureAnimTick() tea.Cmd {
	if m.animRunning || !m.hasSpinning() {
		return nil
	}
	m.animRunning = true
	return tea.Tick(AnimFrameInterval, func(t time.Time) tea.Msg {
		return animTickMsg(t)
	})
}

func (m *Model) newBannerItem() *BannerItem {
	return &BannerItem{}
}

func (m *Model) appendLog(source, text string) {
	m.items = append(m.items, &SystemLogItem{
		Source:    source,
		Text:      text,
		Timestamp: time.Now(),
	})
}

func (m *Model) finalizeActiveAI(agent string) {
	if it, ok := m.activeAI[agent]; ok && it != nil {
		if it.pendingContent != "" {
			it.Content = it.pendingContent
			it.pendingContent = ""
		}
		it.Streaming = false
		if it.FinishedAt.IsZero() {
			it.FinishedAt = time.Now()
		}
		if turn, hasTurn := m.agentTurns[agent]; hasTurn && turn != nil {
			it.TurnStartedAt = turn.startedAt
			it.WaitDuration = turn.waitDuration
			it.ToolDuration = turn.toolDuration
			it.ToolCount = turn.toolCount
		}
		delete(m.activeAI, agent)
	}
}

func (m *Model) finalizeAllOnIdle() {
	if m.chatViewport != nil {
		m.chatViewport.dirty = true
	}
	for ag := range m.activeAI {
		m.finalizeActiveAI(ag)
	}
	for k, list := range m.activeTools {
		for _, tc := range list {
			if tc.Status == ToolStatusRunning || tc.Status == ToolStatusAwaitingPermission || tc.Status == ToolStatusQueued {
				tc.Status = ToolStatusSuccess
				tc.FinishedAt = time.Now()
			}
		}
		delete(m.activeTools, k)
	}
	m.agentTurns = map[string]*agentTurnState{}
}

func (m *Model) finalizeAllOnAbort() {
	if m.chatViewport != nil {
		m.chatViewport.dirty = true
	}
	for ag := range m.activeAI {
		m.finalizeActiveAI(ag)
	}
	for k, list := range m.activeTools {
		for _, tc := range list {
			if tc.Status == ToolStatusRunning || tc.Status == ToolStatusAwaitingPermission || tc.Status == ToolStatusQueued {
				tc.Status = ToolStatusCanceled
				tc.FinishedAt = time.Now()
			}
		}
		delete(m.activeTools, k)
	}
	m.agentTurns = map[string]*agentTurnState{}
}

func (m *Model) activeToolForAgent(agent, toolName string) *ToolCallItem {
	if toolName != "" {
		if list := m.activeTools[agent+"::"+toolName]; len(list) > 0 {
			return list[0]
		}
	}
	prefix := agent + "::"
	for k, list := range m.activeTools {
		if strings.HasPrefix(k, prefix) && len(list) > 0 {
			return list[0]
		}
	}
	return nil
}

func (m *Model) hasActiveTool(agent string) bool {
	prefix := agent + "::"
	for k, list := range m.activeTools {
		if strings.HasPrefix(k, prefix) && len(list) > 0 {
			return true
		}
	}
	return false
}

func (m *Model) popTool(agent, toolName string) *ToolCallItem {
	key := agent + "::" + toolName
	list := m.activeTools[key]
	if len(list) == 0 {
		return nil
	}
	tc := list[0]
	rest := list[1:]
	if len(rest) == 0 {
		delete(m.activeTools, key)
	} else {
		m.activeTools[key] = rest
		rest[0].Status = ToolStatusRunning
		rest[0].StartedAt = time.Now()
	}
	return tc
}

func (m *Model) syncLayout() {
	if m.width <= 0 || m.height <= 0 {
		return
	}
	inputW := m.width - 10
	if inputW < 8 {
		inputW = 8
	}
	m.inputWidth = inputW
	m.input.SetHeight(5)
	m.input.SetWidth(inputW)
	m.passInput.Width = inputW
	m.updateComposerHeight()
}

func isChatItemFinalized(it ChatItem) bool {
	switch x := it.(type) {
	case *AIMsgItem:
		return !x.Streaming
	case *ToolCallItem:
		return !x.checkingIDE && (x.Status == ToolStatusSuccess || x.Status == ToolStatusError || x.Status == ToolStatusCanceled)
	default:
		return true
	}
}

func (m *Model) syncAltScreenCmd() tea.Cmd {
	if m.chatViewport != nil {
		return nil
	}
	if m.overlay != overlayNone && !m.inAltScreen {
		m.inAltScreen = true
		m.altScreenPending = true
		m.altScreenExiting = false
		m.ideAltScreen = m.overlay == overlayIDE
		if m.ideAltScreen {
			return tea.Sequence(tea.ClearScreen, tea.EnterAltScreen, func() tea.Msg { return altScreenEnteredMsg{} })
		}
		if iphoneMode.Load() {
			return tea.Sequence(func() tea.Msg { _, _ = os.Stdout.WriteString("\x1b[3J"); return clearScrollbackMsg{} }, tea.ClearScreen, tea.EnterAltScreen, func() tea.Msg { return altScreenEnteredMsg{} })
		}
		return tea.Sequence(tea.ClearScreen, tea.EnterAltScreen, func() tea.Msg { return altScreenEnteredMsg{} })
	}
	if m.overlay == overlayNone && m.inAltScreen {
		m.inAltScreen = false
		m.altScreenPending = false
		m.altScreenExiting = true
		if m.ideAltScreen {
			m.ideAltScreen = false
			return tea.Sequence(tea.ExitAltScreen, func() tea.Msg { return altScreenExitedMsg{preserveChat: true} })
		}
		return tea.Sequence(tea.ExitAltScreen, tea.ClearScreen, func() tea.Msg { return altScreenExitedMsg{} })
	}
	return nil
}

func (m *Model) flushFinalizedCmd() tea.Cmd {
	if m.chatViewport != nil || !m.sizeReady || m.overlay != overlayNone || m.inAltScreen || m.altScreenPending || m.altScreenExiting {
		return nil
	}
	var cmds []tea.Cmd
	if m.pendingClearBeforeFlush {
		m.pendingClearBeforeFlush = false
		cmds = append(cmds, func() tea.Msg {
			_, _ = os.Stdout.WriteString("\x1b[3J")
			return clearScrollbackMsg{}
		}, tea.ClearScreen)
	}
	if m.flushedCount < len(m.items) {
		var chunks []string
		for m.flushedCount < len(m.items) {
			it := m.items[m.flushedCount]
			if !isChatItemFinalized(it) {
				break
			}
			rendered := it.Render(m.sty, m.width, m.expanded)
			if strings.TrimSpace(rendered) != "" {
				chunks = append(chunks, rendered)
			}
			m.flushedCount++
		}
		if len(chunks) > 0 {
			cmds = append(cmds, tea.Println(strings.Join(chunks, "\n\n")+"\n"))
		}
	}
	if len(cmds) == 0 {
		return nil
	}
	if len(cmds) == 1 {
		return cmds[0]
	}
	return tea.Sequence(cmds...)
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	_, m.rollOnlyRedraw = msg.(rollTickMsg)
	if m.rollOnlyRedraw {
		m.rollTickPending = false
		if m.quitting {
			return m, nil
		}
		return m, m.ensureRollTick(false)
	}
	colorPicker := m.mode == modeOnboarding && m.onb != nil && m.onb.step == onbStepColor
	inIDE := m.overlay == overlayIDE && m.ide != nil
	canOpenIDE := m.mode == modeChat && m.overlay == overlayNone && m.ideRunSetup == nil
	if key, ok := msg.(tea.KeyMsg); ok && !key.Paste {
		legacyToggle := inIDE && !m.ide.inExecution() && m.ide.search == nil && m.ide.jump == nil &&
			(m.ide.buffer == nil || !m.ide.buffer.marked)
		// Legacy terminals send the same byte for Ctrl+I and Tab.
		if key.String() == "alt+i" && (inIDE || canOpenIDE) ||
			key.Type == tea.KeyTab && !key.Alt && (legacyToggle || canOpenIDE && !m.compOpen) {
			msg = openIDEShortcutMsg{}
		}
	}
	msg = normalizeTerminalKey(msg, m.overlay == overlayIDE || colorPicker)
	if msg == nil {
		return m, nil
	}
	if key, ok := msg.(tea.KeyMsg); ok && key.Type == tea.KeyCtrlBackslash && !key.Alt && !key.Paste && (inIDE || canOpenIDE) {
		msg = openIDEShortcutMsg{}
	}
	if key, ok := msg.(tea.KeyMsg); ok && key.Type == tea.KeyCtrlQ && !key.Alt && !key.Paste {
		if m.onb != nil {
			m.onb.cancelAuth()
		}
		if m.bgCancel != nil {
			m.bgCancel()
		}
		m.quitting = true
		return m, tea.Quit
	}
	if _, ok := msg.(openIDEShortcutMsg); ok && !canOpenIDE && !inIDE {
		msg = tea.KeyMsg{Type: tea.KeyTab}
	}
	previousCount, previousExpanded, previousTheme := len(m.items), m.expanded, m.sty.ThemeName
	previousActivityRows := m.activityRows()
	_, cmd := m.updateInner(msg)
	if m.chatViewport != nil {
		m.updateChatViewport(msg, previousCount, previousExpanded, previousTheme)
	}
	if m.quitting {
		return m, cmd
	}
	altCmd := m.syncAltScreenCmd()
	flushCmd := m.flushFinalizedCmd()
	animCmd := m.ensureAnimTick()
	probe := false
	switch msg.(type) {
	case tea.KeyMsg, tea.MouseMsg, tea.WindowSizeMsg, openIDEShortcutMsg,
		altScreenEnteredMsg, altScreenExitedMsg, logMsg, clearToastMsg, embeddingDownloadMsg,
		ideOpenedMsg, ideBrowserExpandMsg, ideClipboardMsg, ideExternalMsg, ideSearchMsg, mcpPanelDoneMsg,
		confirmReqMsg, clarifyReqMsg:
		probe = true
	}
	rollCmd := m.ensureRollTick(probe)

	var seq []tea.Cmd
	if altCmd != nil {
		seq = append(seq, altCmd)
	}
	if flushCmd != nil {
		seq = append(seq, flushCmd)
	}
	if mouseCmd := m.syncIDEMouseCmd(); mouseCmd != nil {
		seq = append(seq, mouseCmd)
	}
	if m.overlay == overlayIDE && m.ide != nil && m.ide.inExecution() && previousActivityRows != m.activityRows() {
		seq = append(seq, resizeIDETerminal(m.ide.terminal, m.width, m.ideBodyRows(m.ideViewHeight())))
	}
	var postCmd tea.Cmd
	if len(seq) == 1 {
		postCmd = seq[0]
	} else if len(seq) > 1 {
		postCmd = tea.Sequence(seq...)
	}
	focusCmd := m.pendingFocusCmd
	m.pendingFocusCmd = nil
	toastCmd := m.startupToast
	m.startupToast = nil
	return m, tea.Batch(cmd, postCmd, animCmd, focusCmd, rollCmd, toastCmd)
}

func (m *Model) updateInner(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case ideRunSetupMsg:
		if m.ideRunSetup == msg.setup {
			m.finishIDERunSetup(msg)
		}
		return m, nil

	case idePreferencesSavedMsg:
		if msg.err != nil && msg.revision == m.idePreferencesRevision {
			if m.ide != nil {
				m.ide.message = "IDE preference save failed: " + msg.err.Error()
				return m, nil
			}
			return m, m.showToast(toastError, "IDE preference save failed: "+msg.err.Error())
		}
		return m, nil

	case ideOpenedMsg:
		s := msg.screen
		if !slices.Contains(m.ideScreens, s) {
			return m, nil
		}
		s.pending, s.message = false, ""
		switch {
		case msg.err != nil:
			s.message = msg.err.Error()
		case msg.dir != nil:
			if s.browser == nil {
				s.browser = &ideBrowser{marks: make(map[string]bool)}
			}
			s.browser.setDirectory(msg.dir)
		default:
			if existing := m.ideFileScreen(msg.disk.path); existing != nil && existing != s {
				current := m.ide == s
				if s.browser == nil && s.disk.path == "" {
					m.removeIDEScreen(s)
					if current {
						m.ide = existing
					}
				}
				if current && m.overlay == overlayIDE {
					return m, m.activateIDE(existing)
				}
				return m, nil
			}
			if m.idePreferences == nil {
				m.idePreferences = msg.prefs
				m.idePreferencesWriter = &idePreferencesWriter{}
			}
			s.disk, s.opened, s.buffer, s.table = msg.disk, msg.disk, msg.buffer, msg.table
			if s.buffer != nil {
				s.buffer.hardWrap = m.idePreferences.HardWrap
			}
			s.returnBrowser, s.browser = s.browser, nil
		}
		return m, nil

	case ideClipboardMsg:
		if slices.Contains(m.ideScreens, msg.screen) {
			m.finishIDEClipboard(msg)
		}
		return m, nil

	case ideSearchMsg:
		if slices.Contains(m.ideScreens, msg.screen) && msg.screen.search != nil {
			m.finishIDESearch(msg)
		}
		return m, nil

	case ideBrowserExpandMsg:
		if slices.Contains(m.ideScreens, msg.screen) {
			m.finishIDEFolderExpansion(msg)
		}
		return m, nil

	case ideBrowserActionMsg:
		s := msg.screen
		if !slices.Contains(m.ideScreens, s) {
			return m, nil
		}
		s.pending = false
		if msg.err != nil {
			s.message = msg.err.Error()
		} else if msg.forward {
			if m.ide == s && m.overlay == overlayIDE {
				m.closeIDE()
			}
			m.appendUserPrompt(msg.message)
			m.wasBusy = true
			m.idleTicks = 0
		} else {
			s.message = msg.message
		}
		return m, nil

	case ideSavedMsg:
		s := msg.screen
		if !slices.Contains(m.ideScreens, s) {
			return m, nil
		}
		s.pending = false
		var refresh tea.Cmd
		if msg.saved {
			s.disk = msg.disk
			s.setIDEDiff(msg.change)
			if s.buffer != nil {
				s.buffer.dirty, s.buffer.newFile = false, false
				s.buffer.saved = s.buffer.revision
			}
			s.tableDraft = nil
			s.diskConflict = false
		}
		if s.refreshAfterSave {
			s.refreshAfterSave = false
			refresh = m.checkIDEChanges(nil)
		}
		refresh = tea.Batch(refresh, m.queuedIDEDiffKey(s))
		if msg.err != nil {
			s.message = msg.err.Error()
		} else if msg.terminal != nil {
			s.terminal, s.outputOffset, s.message, s.editorVisible = msg.terminal, 0, "", false
			if m.overlay == overlayIDE && m.ide == s {
				return m, tea.Batch(refresh, m.watchIDETerminal(msg.terminal), resizeIDETerminal(msg.terminal, m.width, m.ideBodyRows(m.ideViewHeight())))
			}
		} else {
			s.message = "Saved " + filepath.Base(s.disk.path)
		}
		return m, refresh

	case ideExternalMsg:
		return m, m.finishIDEChanges(msg)

	case ideTableRestoreMsg:
		s := msg.screen
		if slices.Contains(m.ideScreens, s) {
			s.pending, s.diffUpdating = false, false
			if msg.err != nil {
				s.message = msg.err.Error()
			} else {
				current := s.disk
				if s.tableDraft != nil {
					current = *s.tableDraft
				}
				from, to := &s.tableUndo, &s.tableRedo
				if msg.redo {
					from, to = to, from
				}
				*from = slices.Delete(*from, len(*from)-1, len(*from))
				*to = pushIDETableVersion(*to, current)
				s.table, s.tableDraft = msg.table, nil
				if !sameIDEDiskContent(msg.target, s.disk) {
					s.tableDraft = &msg.target
					s.message = "Restored in viewer · Ctrl+S Save"
				}
				s.setIDEDiff(msg.change)
			}
			if s.refreshAfterSave {
				s.refreshAfterSave = false
				return m, tea.Batch(m.checkIDEChanges(nil), m.queuedIDEDiffKey(s))
			}
			return m, m.queuedIDEDiffKey(s)
		}
		return m, nil

	case ideUndoDiffMsg:
		s := msg.screen
		if slices.Contains(m.ideScreens, s) {
			s.pending, s.diffUpdating = false, false
			s.setIDEDiff(msg.change)
			if s.refreshAfterSave {
				s.refreshAfterSave = false
				return m, tea.Batch(m.checkIDEChanges(nil), m.queuedIDEDiffKey(s))
			}
			return m, m.queuedIDEDiffKey(s)
		}
		return m, nil

	case ideDiffKeyMsg:
		s := msg.screen
		if s == m.ide && m.overlay == overlayIDE && !s.pending && len(s.diffKeys) != 0 {
			key := s.diffKeys[0]
			s.diffKeys = s.diffKeys[1:]
			cmd := m.handleIDEKey(key)
			return m, tea.Batch(cmd, m.queuedIDEDiffKey(s))
		}
		return m, nil

	case ideTickMsg:
		msg.terminal.tickScheduled = false
		if m.overlay == overlayIDE && m.ide != nil && m.ide.inExecution() && m.ide.terminal == msg.terminal {
			if finished, _ := msg.terminal.status(); !finished {
				return m, m.watchIDETerminal(msg.terminal)
			}
			m.ide.message = ""
			return m, m.checkIDEChanges(nil)
		}
		return m, nil

	case themeRefreshMsg:
		return m, m.finishThemeRefresh(msg)

	case noMemoryShortcutMsg:
		if m.mode == modeChat && m.overlay == overlayNone {
			return m, m.startFreshChat(true)
		}
		return m, nil

	case openIDEShortcutMsg:
		return m, m.toggleIDE()

	case altScreenEnteredMsg:
		m.altScreenPending = false
		m.resizeActiveHuhForms()
		m.syncLayout()
		return m, nil

	case clearScrollbackMsg:
		return m, nil

	case altScreenExitedMsg:
		m.altScreenExiting = false
		if msg.preserveChat {
			// IDE entry cleared the primary screen. Redraw the current chat items,
			// including live tool cards and notices that are outside saved history.
			m.flushedCount = 0
			m.pendingClearBeforeFlush = true
			m.syncLayout()
			return m, nil
		}
		for _, it := range m.items {
			it.Restyle(m.sty)
		}
		if m.chatViewport == nil && !m.orch.IsBusy() && len(m.items) > 0 {
			if m.hasChatHistory() {
				m.replayChat(true)
			} else {
				m.flushedCount = 0
				m.pendingClearBeforeFlush = true
			}
		} else if len(m.items) > 0 {
			m.flushedCount = 0
			m.pendingClearBeforeFlush = true
		}
		m.syncLayout()
		return m, nil

	case toolPickerSavedMsg:
		return m, m.finishToolPickerSave(msg)

	case mcpPanelLoadedMsg:
		m.finishMCPLoad(msg)
		return m, nil

	case mcpPanelDoneMsg:
		m.finishMCPSave(msg)
		return m, nil

	case tea.WindowSizeMsg:
		resized := m.sizeReady && (m.width != msg.Width || m.height != msg.Height)
		m.resizeMCPPanel(msg.Width, msg.Height)
		m.width = msg.Width
		m.height = msg.Height
		m.sizeReady = true
		if m.chatViewport == nil || !resized {
			m.gitBranch = readGitBranch(m.orch.Paths.WorkspaceDir())
		}
		m.resizeActiveHuhForms()
		m.syncLayout()
		if m.ide != nil {
			m.ide.path.Width = max(1, m.width-8)
			if m.ide.terminal != nil {
				cmds = append(cmds, resizeIDETerminal(m.ide.terminal, m.width, m.ideBodyRows(m.ideViewHeight())))
			}
		}
		if m.chatViewport != nil && resized {
			cmds = append(cmds, tea.ClearScreen)
		}
		return m, tea.Batch(cmds...)

	case clearToastMsg:
		return m, m.advanceToast(msg.seq)

	case embeddingDownloadMsg:
		if msg.Done {
			m.embeddingDownload = memory.EmbeddingDownload{}
			if msg.Err != nil {
				if errors.Is(msg.Err, context.Canceled) {
					return m, m.showToast(toastInfo, "Embedding download canceled · "+msg.Model)
				}
				return m, m.showToast(toastError, "Embedding download failed · "+msg.Model+" · "+msg.Err.Error())
			}
			return m, m.showToast(toastSuccess, "Embedding model downloaded · "+msg.Model)
		}
		if m.embeddingDownload.Model != msg.Model {
			m.downloadStarted = time.Now()
		}
		m.embeddingDownload = memory.EmbeddingDownload(msg)
		return m, nil

	case animTickMsg:
		m.animRunning = false
		busy := m.orch.IsBusy()
		if busy {
			m.idleTicks = 0
		} else if m.wasBusy {
			if m.hooks.Pending() == 0 {
				m.idleTicks++
				if m.idleTicks >= 3 {
					m.finalizeAllOnIdle()
					m.wasBusy = false
					m.idleTicks = 0
					m.syncLayout()
				}
			} else {
				m.idleTicks = 0
			}
		}

		changed := false
		if busy {
			running := m.orch.RunningAgents()
			statusLabel := "Working"
			if len(running) > 0 {
				ag := running[0]
				if tc := m.activeToolForAgent(ag, ""); tc != nil {
					if !tc.WaitUntil.IsZero() && time.Until(tc.WaitUntil) > 0 {
						lbl := strings.TrimSuffix(tc.WaitLabel, ":")
						if lbl == "" {
							lbl = "cooldown"
						}
						statusLabel = fmt.Sprintf("%s · %s (%s %ds)", ag, tc.PrettyName, lbl, int(time.Until(tc.WaitUntil).Seconds()+0.9))
					} else {
						statusLabel = fmt.Sprintf("%s · %s", ag, tc.PrettyName)
					}
				} else {
					statusLabel = strings.Join(running, ", ")
				}
			}
			m.statusAnim.SetLabel(statusLabel)
			changed = m.statusAnim.Advance()
		} else if m.bgBusy {
			lbl := m.bgLabel
			if lbl == "" {
				lbl = "Working"
			}
			m.statusAnim.SetLabel(lbl)
			changed = m.statusAnim.Advance()
		}
		for _, it := range m.items {
			if it.IsSpinning() {
				if m.chatViewport != nil {
					m.chatViewport.dirty = true
				}
				if it.Advance() {
					changed = true
				}
			}
		}
		_ = changed
		if cmd := m.ensureAnimTick(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		return m, tea.Batch(cmds...)

	case logMsg:
		if strings.HasPrefix(msg.text, "Provider ") || strings.HasPrefix(msg.text, "Execution Error (") {
			m.appendLog(msg.agent, msg.text)
			m.syncLayout()
			level := toastWarn
			if strings.HasPrefix(msg.text, "Execution Error (") {
				level = toastError
			}
			return m, m.showToast(level, msg.text)
		}
		if m.handleToolLogHook(msg) {
			m.syncLayout()
			return m, nil
		}
		if strings.EqualFold(msg.agent, "SECURITY") {
			return m, m.showToast(toastError, msg.text)
		}
		if msg.agent == "Files" {
			m.appendLog(msg.agent, msg.text)
			m.syncLayout()
			return m, nil
		}
		if tc := m.activeToolForAgent(msg.agent, ""); tc != nil &&
			(tc.ToolName == "run_terminal_command" || tc.ToolName == "resume_terminal_command") &&
			tc.Status == ToolStatusRunning {
			if strings.HasPrefix(msg.text, "[TERM_WAIT] ") {
				if secs, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(msg.text, "[TERM_WAIT] "))); err == nil && secs > 0 {
					tc.WaitLabel = "Timeout in:"
					tc.WaitUntil = time.Now().Add(time.Duration(secs) * time.Second)
					m.syncLayout()
				}
				return m, nil
			}
			if !strings.HasPrefix(msg.text, "Running command: ") &&
				!strings.HasPrefix(msg.text, "Resuming ") &&
				!strings.HasPrefix(msg.text, "Waiting on ") &&
				!strings.HasPrefix(msg.text, "Sending EOF ") {
				var lines []string
				if strings.TrimSpace(tc.Summary) != "" {
					lines = strings.Split(tc.Summary, "\n")
				}
				lines = append(lines, msg.text)
				if len(lines) > 10 {
					lines = lines[len(lines)-10:]
				}
				tc.Summary = strings.Join(lines, "\n")
				m.syncLayout()
				return m, nil
			}
		}
		if strings.HasPrefix(msg.text, "Stream interrupted") {
			return m, m.showToast(toastWarn, msg.text)
		}
		lowerTxt := strings.ToLower(msg.text)
		if strings.Contains(lowerTxt, "error") || strings.Contains(lowerTxt, "failed") || strings.Contains(msg.text, "CONFLICT") {
			return m, m.showToast(toastError, msg.text)
		}
		return m, nil

	case reindexProgressMsg:
		if tc := m.activeToolForAgent("Memory", "reindex_memory"); tc != nil {
			rem := msg.total - msg.done
			if rem < 0 {
				rem = 0
			}
			tc.Summary = fmt.Sprintf("Progress: %d/%d messages (%d new, %d skipped/resumed, %d remaining)", msg.done, msg.total, msg.embedded, msg.skipped, rem)
			if msg.waitSecs > 0 {
				tc.WaitLabel = msg.waitNote + ":"
				tc.WaitUntil = time.Now().Add(time.Duration(msg.waitSecs) * time.Second)
				m.bgLabel = fmt.Sprintf("Re-indexing %d/%d · %s", msg.done, msg.total, msg.waitNote)
			} else {
				tc.WaitUntil = time.Time{}
				tc.WaitLabel = ""
				m.bgLabel = fmt.Sprintf("Re-indexing %d/%d (%d new, %d skipped)", msg.done, msg.total, msg.embedded, msg.skipped)
			}
		}
		m.syncLayout()
		return m, nil

	case reindexDoneMsg:
		m.bgBusy = false
		m.bgCancel = nil
		m.bgLabel = ""
		if tc := m.popTool("Memory", "reindex_memory"); tc != nil {
			tc.WaitUntil = time.Time{}
			tc.WaitLabel = ""
			tc.FinishedAt = time.Now()
			switch {
			case msg.err == nil:
				tc.Status = ToolStatusSuccess
				tc.Summary = fmt.Sprintf("Complete: %d/%d messages indexed (%d newly embedded, %d skipped/resumed).", msg.embedded+msg.skipped, msg.total, msg.embedded, msg.skipped)
			case errors.Is(msg.err, context.Canceled):
				tc.Status = ToolStatusCanceled
				tc.Summary = fmt.Sprintf("Canceled at %d/%d (%d newly embedded, %d skipped). Run /reindex_memory again to resume.", msg.embedded+msg.skipped, msg.total, msg.embedded, msg.skipped)
			default:
				debuglog.Log("reindex failed done=%d total=%d err=%s", msg.embedded+msg.skipped, msg.total, debuglog.CompactErr(msg.err))
				tc.Status = ToolStatusError
				tc.Summary = fmt.Sprintf("Stopped at %d/%d (%d newly embedded, %d skipped saved — re-run /reindex_memory to resume).\nError: %v", msg.embedded+msg.skipped, msg.total, msg.embedded, msg.skipped, msg.err)
			}
		}
		m.syncLayout()
		if msg.err == nil {
			return m, m.showToast(toastSuccess, fmt.Sprintf("Indexed %d new (%d resumed)", msg.embedded, msg.skipped))
		}
		if errors.Is(msg.err, context.Canceled) {
			return m, m.showToast(toastWarn, "Re-index canceled (progress saved)")
		}
		return m, m.showToast(toastError, "Re-index stopped — re-run /reindex_memory to resume")

	case cmdOutputMsg:
		m.appendLog(msg.title, msg.text)
		m.syncLayout()
		return m, nil

	case initialPromptMsg:
		m.initialPrompt = ""
		if strings.TrimSpace(msg.prompt) != "" {
			return m, m.submitInitialPrompt(msg.prompt)
		}
		return m, nil

	case thoughtMsg:
		if strings.TrimSpace(msg.text) == "" {
			return m, nil
		}
		it, exists := m.activeAI[msg.agent]
		if !exists {
			agColor, modelName := m.agentMeta(msg.agent)
			it = NewAIMsgItem(m.sty, msg.agent, agColor, modelName)
			m.activeAI[msg.agent] = it
			m.items = append(m.items, it)
		}
		it.Thinking += msg.text
		m.syncLayout()
		if cmd := m.ensureAnimTick(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		return m, tea.Batch(cmds...)

	case turnStartMsg:
		m.agentTurns[msg.agent] = &agentTurnState{startedAt: msg.at}
		return m, nil

	case turnEndMsg:
		m.finalizeActiveAI(msg.agent)
		delete(m.agentTurns, msg.agent)
		m.syncLayout()
		return m, nil

	case aiStartMsg:
		if existing, ok := m.activeAI[msg.agent]; ok && existing != nil && existing.Content == "" {
			existing.AgentColor = msg.color
		} else {
			_, modelName := m.agentMeta(msg.agent)
			it := NewAIMsgItem(m.sty, msg.agent, msg.color, modelName)
			m.activeAI[msg.agent] = it
			m.items = append(m.items, it)
		}
		m.syncLayout()
		if cmd := m.ensureAnimTick(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		return m, tea.Batch(cmds...)

	case aiDeltaMsg:
		it, exists := m.activeAI[msg.agent]
		if !exists {
			agColor, modelName := m.agentMeta(msg.agent)
			it = NewAIMsgItem(m.sty, msg.agent, agColor, modelName)
			m.activeAI[msg.agent] = it
			m.items = append(m.items, it)
		}
		it.pendingContent = msg.fullText
		if !iphoneMode.Load() || time.Since(m.lastDeltaDraw) >= 150*time.Millisecond {
			m.lastDeltaDraw = time.Now()
			it.Content = msg.fullText
		}
		return m, nil

	case aiEndMsg:
		m.finalizeActiveAI(msg.agent)
		m.syncLayout()
		return m, nil

	case toolCallMsg:
		m.finalizeActiveAI(msg.agent)
		queued := m.hasActiveTool(msg.agent)
		tc := NewToolCallItem(m.sty, msg.agent, msg.color, msg.toolName, msg.args, queued)
		key := msg.agent + "::" + msg.toolName
		m.activeTools[key] = append(m.activeTools[key], tc)
		m.items = append(m.items, tc)
		m.syncLayout()
		if cmd := m.ensureAnimTick(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		return m, tea.Batch(cmds...)

	case terminalFileChangesMsg:
		if list := m.activeTools[msg.agent+"::"+msg.tool]; len(list) > 0 {
			list[0].fileChanges = msg.changes
			list[0].cachedFinalOut = ""
		}
		return m, nil

	case toolResultMsg:
		tc := m.popTool(msg.agent, msg.toolName)
		if tc != nil {
			tc.Summary = msg.summary
			tc.WaitUntil = time.Time{}
			tc.WaitLabel = ""
			if strings.HasPrefix(msg.summary, "Error:") || strings.HasPrefix(msg.summary, "MCP Error:") || strings.HasPrefix(msg.summary, "MCP Tool Execution Failed:") {
				tc.Status = ToolStatusError
			} else {
				tc.Status = ToolStatusSuccess
			}
			tc.FinishedAt = time.Now()
			if !strings.Contains(msg.summary, "was rejected by the user") {
				if turn, ok := m.agentTurns[msg.agent]; ok && turn != nil {
					turn.toolDuration += tc.FinishedAt.Sub(tc.StartedAt)
					turn.toolCount++
				}
			}
		} else {
			tc = NewToolCallItem(m.sty, msg.agent, msg.color, msg.toolName, nil, false)
			tc.Summary = msg.summary
			tc.Status = ToolStatusSuccess
			tc.FinishedAt = time.Now()
			m.items = append(m.items, tc)
		}
		m.promoteNextQueuedTool(msg.agent)
		m.syncLayout()
		switch msg.toolName {
		case "run_terminal_command", "resume_terminal_command":
			return m, m.checkIDEChanges(tc)
		case "edit_file", "save_file":
			return m, m.checkIDEChanges(nil)
		}
		return m, nil

	case toolErrorMsg:
		if tc := m.popTool(msg.agent, msg.toolName); tc != nil {
			tc.Summary = msg.errMsg
			tc.WaitUntil = time.Time{}
			tc.WaitLabel = ""
			tc.Status = ToolStatusError
			tc.FinishedAt = time.Now()
			if !strings.Contains(msg.errMsg, "was rejected by the user") && !strings.Contains(msg.errMsg, "aborted by user") {
				if turn, ok := m.agentTurns[msg.agent]; ok && turn != nil {
					turn.toolDuration += tc.FinishedAt.Sub(tc.StartedAt)
					turn.toolCount++
				}
			}
		} else {
			tc := NewToolCallItem(m.sty, msg.agent, msg.color, msg.toolName, nil, false)
			tc.Summary = msg.errMsg
			tc.Status = ToolStatusError
			tc.FinishedAt = time.Now()
			m.items = append(m.items, tc)
		}
		m.promoteNextQueuedTool(msg.agent)
		m.syncLayout()
		return m, nil

	case confirmReqMsg:
		if tc := m.activeToolForAgent(msg.agent, msg.toolName); tc != nil {
			tc.Status = ToolStatusAwaitingPermission
		}
		if turn, ok := m.agentTurns[msg.agent]; ok && turn != nil && turn.waitStarted.IsZero() {
			turn.waitStarted = time.Now()
		}
		m.pendingReqs = append(m.pendingReqs, msg)
		if m.activeReq == nil {
			m.popNextInteractiveReq()
		}
		m.syncLayout()
		return m, nil

	case clarifyReqMsg:
		if turn, ok := m.agentTurns[msg.agent]; ok && turn != nil && turn.waitStarted.IsZero() {
			turn.waitStarted = time.Now()
		}
		m.pendingReqs = append(m.pendingReqs, msg)
		if m.activeReq == nil {
			m.popNextInteractiveReq()
		}
		m.syncLayout()
		return m, nil

	case dispatchReqMsg:
		m.pendingReqs = append(m.pendingReqs, msg)
		if m.activeReq == nil {
			m.popNextInteractiveReq()
		}
		m.syncLayout()
		return m, nil

	case termInputReqMsg:
		if tc := m.activeToolForAgent(msg.agent, ""); tc != nil {
			tc.Status = ToolStatusAwaitingPermission
			tc.WaitUntil = time.Time{}
			if msg.isSecret {
				tc.WaitLabel = "Awaiting hidden terminal password..."
			} else {
				tc.WaitLabel = "Awaiting terminal input..."
			}
		}
		if turn, ok := m.agentTurns[msg.agent]; ok && turn != nil && turn.waitStarted.IsZero() {
			turn.waitStarted = time.Now()
		}
		m.pendingReqs = append(m.pendingReqs, msg)
		if m.activeReq == nil {
			m.popNextInteractiveReq()
		}
		m.syncLayout()
		return m, nil

	case onboardingAuthPromptMsg:
		if m.onb != nil && m.onb.auth == msg.auth {
			m.onb.auth.url, m.onb.auth.code = msg.url, msg.code
			_ = openBrowserURL(msg.url)
		}
		return m, nil

	case onboardingSavedMsg:
		return m, m.completeGuidedOnboarding(msg)

	case onboardingAuthDoneMsg:
		if m.onb == nil || m.onb.auth != msg.auth {
			return m, nil
		}
		m.onb.cancelAuth()
		if msg.err != nil {
			return m, m.showToast(toastError, "OAuth failed: "+msg.err.Error())
		}
		m.onb.authorized = true
		return m, m.advanceOnboarding("")

	case oauthPromptMsg:
		_ = openBrowserURL(msg.url)
		txt := fmt.Sprintf("Open in browser: %s", msg.url)
		if msg.code != "" {
			txt = fmt.Sprintf("Open %s and enter code: %s", msg.url, msg.code)
		}
		m.appendLog("OAuth", txt)
		m.syncLayout()
		return m, m.showToast(toastInfo, txt)

	case oauthDoneMsg:
		if msg.err != nil {
			debuglog.Log("oauth failed: %s", debuglog.CompactErr(msg.err))
			cmds = append(cmds, m.showToast(toastError, "OAuth failed: "+msg.err.Error()))
		} else {
			cmds = append(cmds, m.showToast(toastSuccess, "OAuth authorized"))
		}
		m.syncLayout()
		return m, tea.Batch(cmds...)

	case setupVerifiedMsg:
		if msg.err != nil {
			debuglog.Log("agent verify failed agent=%s err=%s", msg.agentName, debuglog.CompactErr(msg.err))
			cmds = append(cmds, m.showToast(toastWarn, "Saved "+msg.agentName+" (verify failed)"))
		} else {
			cmds = append(cmds, m.showToast(toastSuccess, msg.agentName+" verified"))
		}
		m.syncLayout()
		return m, tea.Batch(cmds...)

	default:
		if m.overlay == overlayAgentForm || m.overlay == overlaySettingsForm {
			return m.updateActiveHuhForm(msg)
		}
		if m.overlay == overlayIDE && m.ide.jump != nil {
			var cmd tea.Cmd
			*m.ide.jump, cmd = m.ide.jump.Update(msg)
			return m, cmd
		}
		if m.overlay == overlayIDE && m.ide.search != nil {
			var cmd tea.Cmd
			search := m.ide.search
			active := search.activeInput()
			*active, cmd = active.Update(msg)
			if search.input.Value() != search.query {
				search.match = nil
			}
			return m, cmd
		}

	case tea.MouseMsg:
		if m.overlay == overlayIDE {
			if m.ideTabRows(m.ideViewHeight()) != 0 && msg.Y == 1 && !tea.MouseEvent(msg).IsWheel() {
				if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
					if tab := m.ideTabAtColumn(msg.X); tab != nil {
						m.ide.dragging = false
						return m, m.activateIDE(tab)
					}
				}
				if msg.Action == tea.MouseActionRelease {
					m.ide.dragging = false
				}
				return m, nil
			}
			m.handleIDEMouse(tea.MouseEvent(msg))
			return m, nil
		}
		if m.overlay == overlayAgentForm || m.overlay == overlaySettingsForm {
			return m.updateActiveHuhForm(msg)
		}
		if m.chatViewport != nil && m.overlay == overlayNone && m.mouseOn {
			vp := m.chatViewport
			if tea.MouseEvent(msg).IsWheel() {
				var cmd tea.Cmd
				vp.model, cmd = vp.model.Update(msg)
				vp.followTail = vp.model.AtBottom()
				return m, cmd
			}
			if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
				if target := detectClickedURL(vp.visible, msg.X, msg.Y-vp.screenTop); target != "" {
					return m, func() tea.Msg {
						openBrowserURL(target)
						return nil
					}
				}
			}
		}
		return m, nil

	case tea.KeyMsg:
		if m.mode == modeOnboarding && m.onb != nil && m.onb.saving {
			return m, nil
		}
		if m.ideRunSetup != nil {
			return m, m.handleIDERunSetupKey(msg)
		}
		if m.overlay == overlayIDE {
			return m, m.handleIDEKey(msg)
		}
		if m.overlay == overlayMCP {
			return m, m.handleMCPPanelKey(msg)
		}
		if m.overlay == overlayTools {
			return m, m.handleToolPickerKey(msg)
		}
		if m.overlay == overlayAgentForm || m.overlay == overlaySettingsForm {
			if msg.String() == "ctrl+c" {
				return m, nil
			}
			if msg.String() == "esc" {
				m.overlay = overlayNone
				m.agentForm = nil
				m.settingsForm = nil
				m.pendingInitialPrompt = ""
				m.syncLayout()
				return m, nil
			}
			return m.updateActiveHuhForm(msg)
		}
		if m.overlay != overlayNone {
			return m.handleOverlayKey(msg)
		}
		if m.chatViewport != nil && m.mode == modeChat && m.scrollChatViewport(msg) {
			return m, nil
		}

		if m.mode == modeChat {
			if msg.Paste {
				pasted := normalizePastedText(string(msg.Runes))
				if pasted == "" {
					if mime, imgBytes, ok := readClipboardImage(); ok {
						m.insertPastedImage(mime, imgBytes)
					}
					return m, nil
				}
				if !m.tryInsertDataImageURI(pasted) {
					m.insertPastedBlock(pasted)
				}
				return m, nil
			}
			if msg.String() == "ctrl+v" {
				if mime, imgBytes, ok := readClipboardImage(); ok {
					m.insertPastedImage(mime, imgBytes)
					return m, nil
				}
				if clipText, err := clipboard.ReadAll(); err == nil {
					pasted := normalizePastedText(clipText)
					if pasted != "" {
						if !m.tryInsertDataImageURI(pasted) {
							m.insertPastedBlock(pasted)
						}
						return m, nil
					}
				}
			}
		}

		switch msg.String() {
		case "ctrl+a":
			if m.mode == modeOnboarding && m.onb != nil && m.onb.auth != nil {
				return m, m.cancelGuidedOnboarding()
			}
			if m.orch.IsBusy() {
				m.orch.Abort()
				m.drainPendingReqsOnAbort()
				m.finalizeAllOnAbort()
				m.refreshPromptAndSuggestions()
				m.syncLayout()
				return m, m.showToast(toastWarn, "Aborted active tasks")
			}
			if m.bgBusy && m.bgCancel != nil {
				m.bgCancel()
				m.bgCancel = nil
				m.bgBusy = false
				m.bgLabel = ""
				if tc := m.popTool("Memory", "reindex_memory"); tc != nil {
					tc.WaitUntil = time.Time{}
					tc.WaitLabel = ""
					tc.Status = ToolStatusCanceled
					tc.FinishedAt = time.Now()
					tc.Summary = "Canceled by user. Progress saved — run /reindex_memory to resume."
				}
				m.syncLayout()
				return m, m.showToast(toastWarn, "Aborted re-index (progress saved)")
			}
			if m.mode == modeChat {
				m.resetActiveInput()
				m.pastedBlocks = nil
				m.histIdx = -1
				m.updateCompletions()
				m.syncLayout()
				return m, nil
			}

		case "ctrl+k":
			if m.mode == modeChat {
				return m, m.startFreshChat(false)
			}
		case "ctrl+l":
			if m.mode == modeChat {
				m.openLoadChat()
				return m, nil
			}

		case "ctrl+o":
			if m.mode == modeChat {
				m.openToolPicker()
				return m, nil
			}

		case "ctrl+t":
			if m.mode == modeChat {
				newMode := m.orch.CycleMode()
				m.refreshPromptAndSuggestions()
				m.syncLayout()
				return m, m.showToast(toastInfo, "Mode: "+friendlyMode(newMode))
			}

		case "ctrl+g":
			if m.mode == modeChat {
				all := m.orch.Agents.AllAgents()
				if len(all) > 1 {
					curr := m.orch.ActiveAgent().Name
					idx := 0
					for i, a := range all {
						if a.Name == curr {
							idx = (i + 1) % len(all)
							break
						}
					}
					m.orch.SelectAgent(all[idx].Name)
					m.refreshPromptAndSuggestions()
					m.syncLayout()
					return m, m.showToast(toastInfo, "Agent: "+all[idx].Name)
				}
			}

		case "ctrl+e":
			m.expanded = !m.expanded
			label := "Collapsed tool outputs"
			if m.expanded {
				label = "Expanded tool outputs"
			}
			for _, it := range m.items {
				it.Restyle(m.sty)
			}
			if m.chatViewport == nil && !m.orch.IsBusy() && len(m.items) > 0 {
				if m.hasChatHistory() {
					m.replayChat(true)
				} else {
					m.flushedCount = 0
					m.pendingClearBeforeFlush = true
				}
			} else {
				m.syncLayout()
			}
			return m, m.showToast(toastInfo, label)

		case "ctrl+c", "ctrl+y":
			if msg.Type == tea.KeyCtrlC && m.mode != modeChat {
				return m, nil
			}
			return m, m.copyLastAIResponse()

		case "shift+enter", "alt+enter", "ctrl+j":
			if m.mode == modeChat && !m.isPasswordMode() {
				m.input.SetHeight(5)
				m.input.InsertString("\n")
				m.updateCompletions()
				m.syncLayout()
				return m, nil
			}
		}

		if m.mode == modeTermInput && (msg.String() == "tab" || msg.String() == "esc") {
			if req, ok := m.activeReq.(termInputReqMsg); ok {
				if turn, ok := m.agentTurns[req.agent]; ok && turn != nil && !turn.waitStarted.IsZero() {
					turn.waitDuration += time.Since(turn.waitStarted)
					turn.waitStarted = time.Time{}
				}
				if tc := m.activeToolForAgent(req.agent, ""); tc != nil {
					tc.Status = ToolStatusRunning
					tc.WaitLabel = ""
					tc.StartedAt = time.Now()
				}
				m.resetActiveInput()
				if msg.String() == "esc" {
					req.replyCh <- termInputReply{action: "abort"}
					m.popNextInteractiveReq()
					m.syncLayout()
					return m, m.showToast(toastWarn, "Canceled terminal command")
				}
				req.replyCh <- termInputReply{action: "delegate"}
				m.popNextInteractiveReq()
				m.syncLayout()
				return m, m.showToast(toastInfo, "Deferred prompt to "+req.agent)
			}
		}

		if m.mode == modeOnboarding && m.onb != nil {
			if model, cmd, handled := m.handleOnboardingKey(msg); handled {
				return model, cmd
			}
		}

		if m.mode == modeClarify {
			if req, ok := m.activeReq.(clarifyReqMsg); ok && len(req.options) > 0 && m.activeInputValue() == "" {
				if msg.String() == "up" {
					if m.clarifyCursor > 0 {
						m.clarifyCursor--
					} else {
						m.clarifyCursor = len(req.options) - 1
					}
					m.syncLayout()
					return m, nil
				}
				if msg.String() == "down" {
					m.clarifyCursor = (m.clarifyCursor + 1) % len(req.options)
					m.syncLayout()
					return m, nil
				}
			}
		}

		if m.mode == modeChat && m.compOpen && len(m.compItems) > 0 {
			switch msg.String() {
			case "up":
				if m.compCursor > 0 {
					m.compCursor--
				} else {
					m.compCursor = len(m.compItems) - 1
				}
				m.compNavigated = true
				m.syncLayout()
				return m, nil
			case "down":
				m.compCursor = (m.compCursor + 1) % len(m.compItems)
				m.compNavigated = true
				m.syncLayout()
				return m, nil
			case "tab":
				if !m.compItems[m.compCursor].HintOnly {
					m.acceptCompletion(false)
					m.updateCompletions()
					m.syncLayout()
				}
				return m, nil
			case "esc":
				m.compOpen = false
				m.compNavigated = false
				m.syncLayout()
				return m, nil
			case "enter":
				if iphoneMode.Load() && !m.compNavigated {
					break
				}
				chosen := m.compItems[m.compCursor]
				rawVal := m.activeInputValue()
				suffix := ""
				if m.compStart <= len(rawVal) {
					suffix = rawVal[m.compStart:]
				}
				if !chosen.HintOnly {
					sameTok := strings.TrimSpace(suffix) == strings.TrimSpace(chosen.Insert)
					hasTypedPrefix := strings.TrimSpace(suffix) != ""
					if !chosen.AutoGo && ((hasTypedPrefix && !sameTok) || (suffix == "" && m.compNavigated)) {
						m.acceptCompletion(false)
						m.updateCompletions()
						m.syncLayout()
						return m, nil
					}
					if chosen.AutoGo && ((hasTypedPrefix && !sameTok) || (suffix == "" && m.compNavigated)) {
						m.acceptCompletion(true)
						val := m.activeInputValue()
						m.resetActiveInput()
						m.compOpen = false
						m.compNavigated = false
						cmd, quit := m.handleSubmit(val)
						if cmd != nil {
							cmds = append(cmds, cmd)
						}
						if quit {
							m.quitting = true
							cmds = append(cmds, tea.Quit)
						}
						m.syncLayout()
						return m, tea.Batch(cmds...)
					}
				}
			}
		}

		switch msg.String() {
		case "up":
			if m.mode == modeChat && len(m.history) > 0 {
				li := m.input.LineInfo()
				atTop := m.input.Line() == 0 && li.RowOffset == 0
				isSingleVisualLine := m.input.LineCount() == 1 && li.Height <= 1
				recalling := m.chatViewport != nil && m.histIdx >= 0
				if recalling || atTop && (m.histIdx != -1 || m.input.Value() == "" || isSingleVisualLine) {
					if m.histIdx == -1 {
						m.histIdx = len(m.history) - 1
					} else if m.histIdx > 0 {
						m.histIdx--
					}
					hItem := m.history[m.histIdx]
					m.pastedBlocks = append([]pasteBlock(nil), hItem.blocks...)
					m.setActiveInputValue(hItem.display)
					m.updateCompletions()
					m.syncLayout()
					return m, nil
				}
			}

		case "down":
			if m.mode == modeChat && m.histIdx != -1 {
				li := m.input.LineInfo()
				atBottom := m.input.Line() >= m.input.LineCount()-1 && li.RowOffset >= li.Height-1
				if m.chatViewport != nil || atBottom {
					if m.histIdx < len(m.history)-1 {
						m.histIdx++
						hItem := m.history[m.histIdx]
						m.pastedBlocks = append([]pasteBlock(nil), hItem.blocks...)
						m.setActiveInputValue(hItem.display)
					} else {
						m.histIdx = -1
						m.pastedBlocks = nil
						m.setActiveInputValue("")
					}
					m.updateCompletions()
					m.syncLayout()
					return m, nil
				}
			}

		case "backspace":
			if m.mode == modeChat && !m.isPasswordMode() && len(m.pastedBlocks) > 0 {
				val := m.input.Value()
				curByte := m.cursorByteOffset()
				before := val[:curByte]
				if loc := pasteTokenEndRe.FindStringIndex(before); loc != nil {
					runeLen := utf8.RuneCountInString(before[loc[0]:loc[1]])
					for i := 0; i < runeLen; i++ {
						m.input, _ = m.input.Update(tea.KeyMsg{Type: tea.KeyBackspace})
					}
					m.pastedBlocks = reconcilePastedBlocks(m.input.Value(), m.pastedBlocks)
					m.updateCompletions()
					m.syncLayout()
					return m, nil
				}
			}

		case "enter":
			val := m.activeInputValue()
			pasted := m.pastedBlocks
			m.pastedBlocks = nil
			m.resetActiveInput()
			m.compOpen = false
			m.histIdx = -1
			var cmd tea.Cmd
			var quit bool
			if m.mode == modeChat {
				cmd, quit = m.handleChatSubmit(val, pasted)
			} else {
				cmd, quit = m.handleSubmit(val)
			}
			if cmd != nil {
				cmds = append(cmds, cmd)
			}
			if quit {
				m.quitting = true
				cmds = append(cmds, tea.Quit)
			}
			m.syncLayout()
			if aCmd := m.ensureAnimTick(); aCmd != nil {
				cmds = append(cmds, aCmd)
			}
			return m, tea.Batch(cmds...)
		}
	}

	var inCmd tea.Cmd
	if m.isPasswordMode() {
		m.passInput, inCmd = m.passInput.Update(msg)
	} else {
		m.input.SetHeight(5)
		m.input, inCmd = m.input.Update(msg)
	}
	if inCmd != nil {
		cmds = append(cmds, inCmd)
	}
	if m.mode == modeChat {
		m.pastedBlocks = reconcilePastedBlocks(m.input.Value(), m.pastedBlocks)
		m.updateCompletions()
	}
	m.syncLayout()
	return m, tea.Batch(cmds...)
}

func (m *Model) promoteNextQueuedTool(agent string) {
	prefix := agent + "::"
	for k, list := range m.activeTools {
		if strings.HasPrefix(k, prefix) {
			for _, tc := range list {
				if tc.Status == ToolStatusRunning || tc.Status == ToolStatusAwaitingPermission {
					return
				}
			}
		}
	}
	for _, it := range m.items {
		if tc, ok := it.(*ToolCallItem); ok && tc.AgentName == agent && tc.Status == ToolStatusQueued {
			tc.Status = ToolStatusRunning
			tc.StartedAt = time.Now()
			return
		}
	}
}

func (m *Model) handleToolLogHook(msg logMsg) bool {
	if msg.agent == "System" {
		if msg.text == "All session contexts cleared." ||
			strings.HasPrefix(msg.text, "System operating mode set to:") ||
			strings.HasPrefix(msg.text, "System operating mode cycled to:") {
			return true
		}
	}
	if matches := throttleSleepRe.FindStringSubmatch(msg.text); len(matches) == 2 {
		if secs, err := strconv.Atoi(matches[1]); err == nil {
			if tc := m.activeToolForAgent(msg.agent, "search_web"); tc != nil {
				tc.Status = ToolStatusRunning
				tc.WaitUntil = time.Now().Add(time.Duration(secs) * time.Second)
				tc.WaitLabel = ""
				return true
			}
		}
	}
	if strings.HasPrefix(msg.text, "Searching for: ") {
		if tc := m.activeToolForAgent(msg.agent, "search_web"); tc != nil {
			tc.Status = ToolStatusRunning
			tc.WaitUntil = time.Time{}
			tc.WaitLabel = "Searching..."
			tc.StartedAt = time.Now()
			return true
		}
	}
	return false
}

func (m *Model) completionContext() CompletionContext {
	var mcpTools []string
	for _, mt := range m.orch.MCP.AllTools() {
		mcpTools = append(mcpTools, mt.Name)
	}
	sort.Strings(mcpTools)
	gs := config.LoadGlobalSettings()
	return CompletionContext{
		Agents:       m.orch.Agents.AllAgents(),
		ActiveAgent:  m.orch.ActiveAgent(),
		WorkspaceDir: m.orch.Paths.WorkspaceDir(),
		Themes:       m.themeNames,
		MCPTools:     mcpTools,
		Global:       gs,
		GetSessions: func() []SessionEntry {
			return LoadSessionEntries(m.orch.Paths)
		},
		GetMCPServs: m.orch.MCP.ServerNames,
		GetSecrets: func() []string {
			var out []string
			for _, sp := range m.orch.Keystore.LoadTeamSecrets() {
				out = append(out, sp.Mnemonic)
			}
			return out
		},
		GetTeams: func() []string {
			var out []string
			for _, t := range config.LoadGlobalSettings().RegisteredTeams {
				if strings.TrimSpace(t.Name) != "" {
					out = append(out, t.Name)
				}
			}
			return out
		},
		GetPeerTeams: func() []string {
			var out []string
			for p := range mesh.DiscoverPeerTeams(m.orch.Paths, "") {
				out = append(out, p)
			}
			sort.Strings(out)
			return out
		},
	}
}

func (m *Model) updateCompletions() {
	if m.ideRunSetup != nil {
		m.compOpen = false
		return
	}
	val := m.activeInputValue()
	if m.chatViewport != nil && m.histIdx >= 0 {
		if val == m.history[m.histIdx].display {
			m.compOpen = false
			m.compNavigated = false
			return
		}
		m.histIdx = -1
	}
	if strings.Contains(val, "\n") {
		m.compOpen = false
		m.compItems = nil
		m.compNavigated = false
		return
	}
	start, items := ComputeCompletions(val, m.completionContext())
	if len(items) == 0 {
		m.compOpen = false
		m.compItems = nil
		m.compCursor = 0
		m.compNavigated = false
		m.compLastQuery = val
		return
	}
	if val != m.compLastQuery {
		m.compCursor = 0
		m.compNavigated = false
		m.compLastQuery = val
	}
	m.compOpen = true
	m.compStart = start
	m.compItems = items
	if m.compCursor >= len(items) {
		m.compCursor = 0
	}
}

func (m *Model) acceptCompletion(exact bool) {
	if !m.compOpen || len(m.compItems) == 0 {
		return
	}
	chosen := m.compItems[m.compCursor]
	raw := m.activeInputValue()
	prefix := ""
	if m.compStart > 0 && m.compStart <= len(raw) {
		prefix = raw[:m.compStart]
	}
	ins := chosen.Insert
	if exact {
		ins = strings.TrimSpace(ins)
	}
	m.setActiveInputValue(prefix + ins)
	m.compOpen = false
}

func (m *Model) handleOverlayKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.overlay {
	case overlayTheme:
		switch msg.Type {
		case tea.KeyEsc:
			m.applyThemePalette(m.origTheme)
			m.overlay = overlayNone
			m.syncLayout()
			return m, nil
		case tea.KeyUp:
			if m.overlayCursor == 0 {
				m.previewTheme(len(m.themeList) - 1)
			} else {
				m.previewTheme(m.overlayCursor - 1)
			}
		case tea.KeyDown:
			if len(m.themeList) > 0 {
				m.previewTheme((m.overlayCursor + 1) % len(m.themeList))
			}
		case tea.KeyPgUp:
			m.previewTheme(m.overlayCursor - max(1, m.height-10))
		case tea.KeyPgDown:
			m.previewTheme(m.overlayCursor + max(1, m.height-10))
		case tea.KeyHome:
			m.previewTheme(0)
		case tea.KeyEnd:
			m.previewTheme(len(m.themeList) - 1)
		case tea.KeyBackspace:
			if m.themeFilter != "" {
				_, n := utf8.DecodeLastRuneInString(m.themeFilter)
				m.editThemeFilter(m.themeFilter[:len(m.themeFilter)-n])
			}
		case tea.KeyCtrlU:
			m.editThemeFilter("")
		case tea.KeyRunes, tea.KeySpace:
			if !msg.Alt {
				text := string(msg.Runes)
				if msg.Type == tea.KeySpace && text == "" {
					text = " "
				}
				m.appendThemeFilter(text)
			}
		case tea.KeyEnter:
			if len(m.themeList) > 0 {
				chosen := m.themeList[m.overlayCursor]
				m.overlay = overlayNone
				return m, m.saveTheme(chosen)
			}
		}
		return m, nil

	case overlayAgents:
		switch msg.String() {
		case "esc":
			m.overlay = overlayNone
			return m, nil
		case "up", "k":
			if len(m.agentList) > 0 {
				if m.overlayCursor > 0 {
					m.overlayCursor--
				} else {
					m.overlayCursor = len(m.agentList) - 1
				}
			}
			return m, nil
		case "down", "j":
			if len(m.agentList) > 0 {
				m.overlayCursor = (m.overlayCursor + 1) % len(m.agentList)
			}
			return m, nil
		case "enter":
			if m.overlayCursor >= 0 && m.overlayCursor < len(m.agentList) {
				chosen := m.agentList[m.overlayCursor]
				m.orch.SelectAgent(chosen.Name)
				m.overlay = overlayNone
				m.refreshPromptAndSuggestions()
				m.syncLayout()
				return m, m.showToast(toastSuccess, "Active agent: "+chosen.Name)
			}
			m.overlay = overlayNone
			return m, nil
		case "e":
			if m.overlayCursor >= 0 && m.overlayCursor < len(m.agentList) {
				chosen := m.agentList[m.overlayCursor]
				m.overlay = overlayNone
				if iphoneMode.Load() {
					hasK := m.orch.Keystore.GetAgentAPIKey(chosen.Name, false) != ""
					hasBK := m.orch.Keystore.GetAgentAPIKey(chosen.Name, true) != ""
					m.appendLog("Agent", formatAgentSettingsSummary(chosen, hasK, hasBK))
					m.syncLayout()
					return m, m.showToast(toastInfo, "Use /edit_agent "+chosen.Name+" <key> <val>")
				}
				cmd := m.startAgentForm(chosen.Name, true, false)
				m.syncLayout()
				return m, cmd
			}
		case "n":
			m.overlay = overlayNone
			cmd, _ := m.handleSlashCommand("/setup")
			m.syncLayout()
			return m, cmd
		}

	case overlayInnerLife:
		return m.handleInnerLifeKey(msg)

	case overlaySessions:
		switch msg.String() {
		case "esc":
			m.overlay = overlayNone
			return m, nil
		case "up", "k":
			if len(m.sessionList) > 0 {
				if m.overlayCursor > 0 {
					m.overlayCursor--
				} else {
					m.overlayCursor = len(m.sessionList) - 1
				}
			}
			return m, nil
		case "down", "j":
			if len(m.sessionList) > 0 {
				m.overlayCursor = (m.overlayCursor + 1) % len(m.sessionList)
			}
			return m, nil
		case "enter":
			if m.overlayCursor >= 0 && m.overlayCursor < len(m.sessionList) {
				chosen := m.sessionList[m.overlayCursor]
				m.overlay = overlayNone
				if err := m.orch.LoadChatFile(chosen.FilePath); err != nil {
					return m, m.showToast(toastError, "Load failed: "+err.Error())
				}
				m.refreshPromptAndSuggestions()
				m.replayChat(true)
				return m, m.showToast(toastSuccess, "Loaded: "+chosen.Title)
			}
			m.overlay = overlayNone
			return m, nil
		}
	}
	return m, nil
}

func (m *Model) applyTheme(name string) {
	m.applyThemePalette(themePalette(name, m.customThemes))
}

func (m *Model) applyThemePalette(palette ThemePalette) {
	m.sty = buildStyles(palette)
	styleComposerInputs(m.sty.Palette, &m.input, &m.passInput)
	if m.input.Focused() {
		m.pendingFocusCmd = tea.Batch(m.pendingFocusCmd, m.input.Focus())
	}
	if m.statusAnim != nil {
		m.statusAnim.SetColors(m.sty.Palette.FgSubtle, m.sty.Palette.Primary, m.sty.Palette.Secondary, m.sty.Palette.FgMostSubtle)
	}
	for _, it := range m.items {
		it.Restyle(m.sty)
	}
}

func styleComposerInputs(p ThemePalette, input *textarea.Model, password *textinput.Model) {
	text := lipgloss.NewStyle().Foreground(lipgloss.Color(p.FgBase))
	placeholder := text.Foreground(lipgloss.Color(p.FgMostSubtle))
	input.FocusedStyle.Base = text
	input.FocusedStyle.Text = text
	input.FocusedStyle.Placeholder = placeholder
	input.Cursor.Style = text
	password.TextStyle = text
	password.PlaceholderStyle = placeholder
	password.Cursor.Style = text
}

func (m *Model) popNextInteractiveReq() {
	if len(m.pendingReqs) == 0 {
		m.activeReq = nil
		m.mode = modeChat
		m.refreshPromptAndSuggestions()
		return
	}
	m.activeReq = m.pendingReqs[0]
	m.pendingReqs = m.pendingReqs[1:]
	switch m.activeReq.(type) {
	case confirmReqMsg:
		m.mode = modeConfirm
	case clarifyReqMsg:
		m.mode = modeClarify
		m.clarifyCursor = 0
	case dispatchReqMsg:
		m.mode = modeDispatch
	case termInputReqMsg:
		m.mode = modeTermInput
	}
	m.resetActiveInput()
	m.refreshPromptAndSuggestions()
}

func (m *Model) openLoadChat() {
	m.sessionList = LoadSessionEntries(m.orch.Paths)
	m.overlayCursor = 0
	m.overlay = overlaySessions
}

func (m *Model) startFreshChat(noMemory bool) tea.Cmd {
	m.orch.ClearAllContexts(noMemory)
	m.resetChatView()
	if noMemory {
		return m.showToast(toastInfo, "Started new no-memory session")
	}
	return m.showToast(toastSuccess, "Started new session")
}

func (m *Model) resetChatAfterTeamSwitch() {
	m.applyTheme(m.orch.Paths.LoadTeamSettings().Theme)
	m.history = nil
	m.resetChatView()
}

func (m *Model) resetChatView() {
	m.drainPendingReqsOnAbort()
	m.activeAI = map[string]*AIMsgItem{}
	m.activeTools = map[string][]*ToolCallItem{}
	m.agentTurns = map[string]*agentTurnState{}
	m.items = []ChatItem{m.newBannerItem()}
	m.flushedCount = 0
	m.pendingClearBeforeFlush = true
	m.lastMoodAt = time.Time{}
	m.lastCtxAt = time.Time{}
	m.wasBusy = false
	m.idleTicks = 0
	m.pastedBlocks = nil
	m.histIdx = -1
	m.resetActiveInput()
	m.compOpen = false
	m.refreshPromptAndSuggestions()
	m.syncLayout()
}

func (m *Model) drainPendingReqsOnAbort() {
	sendCancel := func(r any) {
		switch req := r.(type) {
		case confirmReqMsg:
			select {
			case req.replyCh <- confirmReply{approved: false}:
			default:
			}
		case clarifyReqMsg:
			select {
			case req.replyCh <- "":
			default:
			}
		case dispatchReqMsg:
			select {
			case req.replyCh <- false:
			default:
			}
		case termInputReqMsg:
			select {
			case req.replyCh <- termInputReply{action: "abort"}:
			default:
			}
		}
	}
	if m.activeReq != nil {
		sendCancel(m.activeReq)
	}
	for _, r := range m.pendingReqs {
		sendCancel(r)
	}
	m.activeReq = nil
	m.pendingReqs = nil
	m.mode = modeChat
}

func (m *Model) handleSubmit(raw string) (tea.Cmd, bool) {
	trimmed := strings.TrimSpace(raw)

	switch m.mode {
	case modeUnlock:
		if strings.HasPrefix(trimmed, "reset:") {
			newPwd := strings.TrimSpace(strings.TrimPrefix(trimmed, "reset:"))
			if err := m.orch.Keystore.ResetFallbackKeystore(newPwd); err != nil {
				m.appendLog("Keystore", "Reset failed: "+err.Error())
				return m.showToast(toastError, "Reset failed"), false
			}
			m.mode = modeChat
			m.items = []ChatItem{m.newBannerItem()}
			m.flushedCount = 0
			m.pendingClearBeforeFlush = true
			oCmd := m.maybeStartOnboarding()
			if m.pendingResumeOffset > 0 {
				off := m.pendingResumeOffset
				m.pendingResumeOffset = 0
				m.ApplyResumeFlag(off)
			}
			var pCmd tea.Cmd
			if m.pendingInitialPrompt != "" && m.overlay != overlayAgentForm {
				p := m.pendingInitialPrompt
				m.pendingInitialPrompt = ""
				pCmd = m.submitInitialPrompt(p)
			}
			m.refreshPromptAndSuggestions()
			return tea.Batch(m.showToast(toastSuccess, "Keystore reset & unlocked"), oCmd, pCmd), false
		}
		if err := m.orch.Keystore.Unlock(trimmed); err != nil {
			m.appendLog("Keystore", "Unlock failed: "+err.Error())
			return m.showToast(toastError, "Invalid password"), false
		}
		m.mode = modeChat
		m.items = []ChatItem{m.newBannerItem()}
		m.flushedCount = 0
		m.pendingClearBeforeFlush = true
		oCmd := m.maybeStartOnboarding()
		if m.pendingResumeOffset > 0 {
			off := m.pendingResumeOffset
			m.pendingResumeOffset = 0
			m.ApplyResumeFlag(off)
		}
		var pCmd tea.Cmd
		if m.pendingInitialPrompt != "" && m.overlay != overlayAgentForm {
			p := m.pendingInitialPrompt
			m.pendingInitialPrompt = ""
			pCmd = m.submitInitialPrompt(p)
		}
		m.refreshPromptAndSuggestions()
		return tea.Batch(m.showToast(toastSuccess, "Keystore unlocked"), oCmd, pCmd), false

	case modeConfirm:
		req := m.activeReq.(confirmReqMsg)
		if turn, ok := m.agentTurns[req.agent]; ok && turn != nil && !turn.waitStarted.IsZero() {
			turn.waitDuration += time.Since(turn.waitStarted)
			turn.waitStarted = time.Time{}
		}
		lower := strings.ToLower(trimmed)
		var rep confirmReply
		switch {
		case lower == "y" || lower == "yes":
			rep = confirmReply{approved: true}
			if tc := m.activeToolForAgent(req.agent, req.toolName); tc != nil {
				tc.Status = ToolStatusRunning
				tc.StartedAt = time.Now()
			}
		case lower == "n" || lower == "no" || lower == "":
			rep = confirmReply{approved: false}
			if tc := m.activeToolForAgent(req.agent, req.toolName); tc != nil {
				tc.StartedAt = time.Now()
			}
		default:
			rep = confirmReply{approved: false, comment: trimmed}
			if tc := m.activeToolForAgent(req.agent, req.toolName); tc != nil {
				tc.StartedAt = time.Now()
			}
		}
		req.replyCh <- rep
		m.popNextInteractiveReq()
		return nil, false

	case modeTermInput:
		req := m.activeReq.(termInputReqMsg)
		if turn, ok := m.agentTurns[req.agent]; ok && turn != nil && !turn.waitStarted.IsZero() {
			turn.waitDuration += time.Since(turn.waitStarted)
			turn.waitStarted = time.Time{}
		}
		if tc := m.activeToolForAgent(req.agent, ""); tc != nil {
			tc.Status = ToolStatusRunning
			tc.WaitLabel = ""
			tc.StartedAt = time.Now()
		}
		req.replyCh <- termInputReply{action: "send", input: raw}
		m.popNextInteractiveReq()
		return nil, false

	case modeDispatch:
		req := m.activeReq.(dispatchReqMsg)
		lower := strings.ToLower(trimmed)
		acc := (lower == "" || lower == "y" || lower == "yes")
		req.replyCh <- acc
		m.popNextInteractiveReq()
		return nil, false

	case modeOnboarding:
		return m.advanceOnboarding(raw), false

	case modeClarify:
		req := m.activeReq.(clarifyReqMsg)
		if turn, ok := m.agentTurns[req.agent]; ok && turn != nil && !turn.waitStarted.IsZero() {
			turn.waitDuration += time.Since(turn.waitStarted)
			turn.waitStarted = time.Time{}
		}
		ans := trimmed
		if ans == "" && len(req.options) > 0 && m.clarifyCursor >= 0 && m.clarifyCursor < len(req.options) {
			ans = req.options[m.clarifyCursor]
		} else {
			for i, opt := range req.options {
				if trimmed == strconv.Itoa(i+1) {
					ans = opt
					break
				}
			}
		}
		req.replyCh <- ans
		m.popNextInteractiveReq()
		return nil, false

	}

	return m.handleChatSubmit(raw, nil)
}

func (m *Model) handleChatSubmit(displayRaw string, pasted []pasteBlock) (tea.Cmd, bool) {
	displayTrimmed := strings.TrimSpace(displayRaw)
	if displayTrimmed == "" {
		return nil, false
	}
	m.history = append(m.history, promptHistoryItem{
		display: displayRaw,
		blocks:  append([]pasteBlock(nil), pasted...),
	})

	actualPrompt := strings.TrimSpace(expandPastedBlocks(displayRaw, pasted))
	if strings.HasPrefix(actualPrompt, "/") && !strings.Contains(actualPrompt, "\n") {
		return m.handleSlashCommand(actualPrompt)
	}

	m.appendUserPrompt(displayTrimmed)
	if err := m.orch.SubmitPrompt(actualPrompt); err != nil {
		m.appendLog("System", "Error: "+err.Error())
		return m.showToast(toastError, err.Error()), false
	}
	m.wasBusy = true
	m.idleTicks = 0
	return nil, false
}

func (m *Model) appendUserPrompt(text string) {
	gs := config.LoadGlobalSettings()
	userName := gs.UserName
	if userName == "" {
		userName = "User"
	}
	userColor := gs.UserColor
	if userColor == "" {
		userColor = m.sty.Palette.Primary
	}
	m.items = append(m.items, &UserMsgItem{
		Author:    userName,
		Color:     userColor,
		Text:      text,
		Timestamp: time.Now(),
	})

}

func (m *Model) runOAuthCmd(mode string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		err := m.orch.OAuth.RunAuth(ctx, mode, func(u, code string) {
			m.hooks.send(oauthPromptMsg{url: u, code: code})
		})
		return oauthDoneMsg{err: err}
	}
}

func applyGlobalSettingKV(k, v string, ks *config.Keystore) (string, bool) {
	gs := config.LoadGlobalSettings()
	switch strings.ToLower(k) {
	case "user_name":
		gs.UserName = v
	case "user_color":
		gs.UserColor = v
	case "input_border":
		v = strings.ToLower(strings.TrimSpace(v))
		switch v {
		case config.InputBorderDouble, config.InputBorderBold, config.InputBorderRounded:
			gs.InputBorder = v
		default:
			return "input_border must be double, bold, or rounded", false
		}
	case "chat_width_percent":
		n, err := strconv.Atoi(v)
		if err != nil || n < 20 || n > 100 {
			return "chat_width_percent must be between 20 and 100", false
		}
		gs.ChatWidthPercent = n
		SetChatWidthPercent(n)
	case "chat_alignment":
		norm := strings.ToLower(strings.TrimSpace(v))
		switch norm {
		case "user_right", "ur":
			norm = "user_right"
		case "agents_right", "user_left", "ar", "ul":
			norm = "agents_right"
		case "both_left", "left", "bl":
			norm = "both_left"
		case "both_right", "right", "br":
			norm = "both_right"
		default:
			return "chat_alignment must be user_right, agents_right, both_left, or both_right", false
		}
		gs.ChatAlignment = norm
		SetChatAlignment(norm)
	case "embedding_provider":
		l := strings.ToLower(strings.TrimSpace(v))
		if l != "disabled" && l != "auto" && l != "local" && l != "gemini" && l != "openai" {
			return "embedding_provider must be disabled, auto, local, gemini, or openai", false
		}
		gs.EmbeddingProvider = l
	case "embedding_model":
		gs.EmbeddingModel = strings.TrimSpace(v)
	case "embedding_base_url":
		gs.EmbeddingBaseURL = strings.TrimSpace(v)
	case "embedding_api_key":
		if ks == nil {
			return "keystore unavailable", false
		}
		if err := ks.SetEmbeddingAPIKey(v); err != nil {
			return fmt.Sprintf("keystore save failed: %v", err), false
		}
		if strings.TrimSpace(v) == "" {
			return "Cleared embedding_api_key from keystore", true
		}
		return "Updated embedding_api_key in keystore", true
	case "tool_result_visibility":
		if v != "private" && v != "public" {
			return "tool_result_visibility must be 'private' or 'public'", false
		}
		gs.ToolResultVisibility = v
	case "precompress_mode":
		if v != "self" && v != "borrow" {
			return "precompress_mode must be 'self' or 'borrow'", false
		}
		gs.PrecompressMode = v
	case "search_pacing_delay":
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return "invalid float: " + v, false
		}
		gs.SearchPacingDelay = f
	case "keep_verbatim_count":
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return "keep_verbatim_count must be >= 1", false
		}
		gs.KeepVerbatimCount = n
	case "max_api_retries":
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return "max_api_retries must be >= 1", false
		}
		gs.MaxAPIRetries = n
	case "api_retry_delay":
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return "invalid float: " + v, false
		}
		gs.APIRetryDelay = f
	case "quota_retry_delay":
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return "invalid float: " + v, false
		}
		gs.QuotaRetryDelay = f
	case "stream_retry_delay":
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f <= 0 {
			return "stream_retry_delay must be > 0", false
		}
		gs.StreamRetryDelay = f
	case "use_os_keychain":
		b, ok := parseBoolFlag(v)
		if !ok {
			return "use_os_keychain must be true or false", false
		}
		gs.UseOSKeychain = b
	case "search_provider":
		l := strings.ToLower(strings.TrimSpace(v))
		if l != "duckduckgo" && l != "searxng" {
			return "search_provider must be 'duckduckgo' or 'searxng'", false
		}
		gs.SearchProvider = l
	case "searxng_url":
		gs.SearXNGURL = v
	case "max_search_results":
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return "max_search_results must be >= 1", false
		}
		gs.MaxSearchResults = n
	case "scraper_max_bytes":
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1024 {
			return "scraper_max_bytes must be >= 1024", false
		}
		gs.ScraperMaxBytes = n
	case "scraper_timeout":
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f <= 0 {
			return "scraper_timeout must be > 0", false
		}
		gs.ScraperTimeout = f
	case "scraper_max_tokens":
		n, err := strconv.Atoi(v)
		if err != nil || n < 100 {
			return "scraper_max_tokens must be >= 100", false
		}
		gs.ScraperMaxTokens = n
	case "mesh_relay_url":
		gs.MeshRelayURL = strings.TrimSpace(v)
	case "mesh_poll_interval":
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 10 {
			return "mesh_poll_interval must be >= 10", false
		}
		gs.MeshPollInterval = f
	case "mesh_dispatch_wait_seconds":
		n, err := strconv.Atoi(v)
		if err != nil || n < 10 {
			return "mesh_dispatch_wait_seconds must be >= 10", false
		}
		gs.MeshDispatchWaitSeconds = n
	case "affect_max_acute_delta_per_turn", "affect_max_drive_delta_per_turn", "affect_salience_core_threshold",
		"affect_episodic_semantic_weight", "affect_episodic_affect_weight", "affect_episodic_salience_weight",
		"affect_tts_speed_max_offset", "affect_intercom_contagion_gain", "affect_loneliness_sad_pull",
		"affect_low_purpose_sad_pull", "affect_sentiment_bias_cap", "affect_acute_effective_weight":
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return "invalid float: " + v, false
		}
		schema := affect.LoadAffectSchema(false)
		switch strings.ToLower(k) {
		case "affect_max_acute_delta_per_turn":
			gs.AffectMaxAcuteDeltaPerTurn = f
			schema.Limits.MaxAcuteDeltaPerTurn = f
		case "affect_max_drive_delta_per_turn":
			gs.AffectMaxDriveDeltaPerTurn = f
			schema.Limits.MaxDriveDeltaPerTurn = f
		case "affect_salience_core_threshold":
			gs.AffectSalienceCoreThreshold = f
			schema.Limits.SalienceCoreThreshold = f
		case "affect_episodic_semantic_weight":
			gs.AffectEpisodicSemanticWeight = f
			schema.Limits.EpisodicBlend.Semantic = f
		case "affect_episodic_affect_weight":
			gs.AffectEpisodicAffectWeight = f
			schema.Limits.EpisodicBlend.Affect = f
		case "affect_episodic_salience_weight":
			gs.AffectEpisodicSalienceWeight = f
			schema.Limits.EpisodicBlend.Salience = f
		case "affect_tts_speed_max_offset":
			gs.AffectTTSSpeedMaxOffset = f
			schema.Limits.TTSSpeedMaxOffset = f
		case "affect_intercom_contagion_gain":
			gs.AffectIntercomContagionGain = f
			schema.Limits.IntercomContagionGain = f
		case "affect_loneliness_sad_pull":
			gs.AffectLonelinessSadPull = f
			schema.Limits.LonelinessSadPull = f
		case "affect_low_purpose_sad_pull":
			gs.AffectLowPurposeSadPull = f
			schema.Limits.LowPurposeSadPull = f
		case "affect_sentiment_bias_cap":
			gs.AffectSentimentBiasCap = f
			schema.Limits.SentimentBiasCap = f
		case "affect_acute_effective_weight":
			gs.AffectAcuteEffectiveWeight = f
			schema.Limits.AcuteEffectiveWeight = f
		}
		_ = affect.SaveAffectSchema(schema)
	case "affect_max_active_desires", "affect_sentiment_prompt_limit":
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return k + " must be >= 1", false
		}
		schema := affect.LoadAffectSchema(false)
		if strings.ToLower(k) == "affect_max_active_desires" {
			gs.AffectMaxActiveDesires = n
			schema.Limits.MaxActiveDesires = n
		} else {
			gs.AffectSentimentPromptLimit = n
			schema.Limits.SentimentPromptLimit = n
		}
		_ = affect.SaveAffectSchema(schema)
	default:
		return "unknown setting key: " + k, false
	}
	if err := config.SaveGlobalSettings(gs); err != nil {
		return fmt.Sprintf("save failed: %v", err), false
	}
	return fmt.Sprintf("Updated %s = %s", k, v), true
}

func (m *Model) handleSlashCommand(cmdLine string) (tea.Cmd, bool) {
	parts := strings.Fields(cmdLine)
	cmd := strings.ToLower(parts[0])
	args := parts[1:]

	switch cmd {
	case "/quit", "/exit":
		return nil, true

	case "/theme":
		if len(args) == 0 {
			return m.openThemePicker(), false
		}
		name := strings.ToLower(args[0])
		if !validThemeName(name) || len(args) != 1 {
			return m.showToast(toastError, "Usage: /theme [name]"), false
		}
		if _, custom := m.customThemes[name]; !custom {
			if _, ok := lookupTheme(name, nil); ok {
				m.themeRefresh++
				return m.saveTheme(name), false
			}
		}
		return m.refreshThemes(name), false

	case "/agents":
		m.agentList = m.orch.Agents.AllAgents()
		m.overlayCursor = 0
		curr := m.orch.ActiveAgent().Name
		for i, a := range m.agentList {
			if a.Name == curr {
				m.overlayCursor = i
				break
			}
		}
		m.overlay = overlayAgents
		return nil, false

	case "/sessions":
		m.openLoadChat()
		return nil, false

	case "/expand":
		m.expanded = !m.expanded
		for _, it := range m.items {
			it.Restyle(m.sty)
		}
		if m.chatViewport == nil && !m.orch.IsBusy() && len(m.items) > 0 {
			if m.hasChatHistory() {
				m.replayChat(true)
			} else {
				m.flushedCount = 0
				m.pendingClearBeforeFlush = true
			}
		} else {
			m.syncLayout()
		}
		if m.expanded {
			return m.showToast(toastInfo, "Expanded tool outputs"), false
		}
		return m.showToast(toastInfo, "Collapsed tool outputs"), false

	case "/copy":
		return m.copyLastAIResponse(), false

	case "/mouse":
		m.mouseOn = !m.mouseOn
		if m.mouseOn {
			return tea.Batch(tea.EnableMouseCellMotion, m.showToast(toastInfo, "Mouse capture enabled")), false
		}
		if m.chatViewport != nil {
			return tea.Batch(tea.DisableMouse, m.showToast(toastInfo, "Mouse scroll disabled (terminal selection)")), false
		}
		return tea.Batch(tea.DisableMouse, m.showToast(toastInfo, "Mouse capture disabled (native scrollback & selection)")), false

	case "/onboarding":
		return m.startGuidedOnboarding(strings.Join(args, " "), true), false

	case "/runsettings":
		return m.startIDERunSetup(args), false

	case "/ide":
		path := strings.TrimSpace(cmdLine[len(parts[0]):])
		if len(path) >= 2 && (path[0] == '"' && path[len(path)-1] == '"' ||
			path[0] == '\'' && path[len(path)-1] == '\'') {
			path = path[1 : len(path)-1]
		}
		return m.openIDE(path), false

	case "/setup", "/new_agent":
		if iphoneMode.Load() && len(args) == 0 {
			return m.startGuidedOnboarding("", true), false
		}
		target := "Rita"
		edit := false
		if len(args) > 0 {
			target = strings.Join(args, " ")
			_, edit = m.orch.Agents.GetAgent(target)
		} else {
			i := 1
			for {
				candidate := fmt.Sprintf("Agent%d", i)
				if _, exists := m.orch.Agents.GetAgent(candidate); !exists {
					target = candidate
					break
				}
				i++
			}
		}
		if iphoneMode.Load() {
			return m.startGuidedOnboarding(target, !edit), false
		}
		return m.startAgentForm(target, edit, false), false

	case "/edit_agent":
		return m.handleEditAgentCmd(args)

	case "/delete_agent":
		if len(args) == 0 {
			return m.showToast(toastWarn, "Usage: /delete_agent <name>"), false
		}
		name := strings.Join(args, " ")
		if len(m.orch.Agents.AllAgents()) <= 1 {
			return m.showToast(toastError, "Cannot delete last agent"), false
		}
		a, ok := m.orch.Agents.GetAgent(name)
		if !ok {
			return m.showToast(toastError, "Agent not found: "+name), false
		}
		m.orch.Agents.DeleteAgent(a.Name)
		_ = m.orch.Keystore.SetAgentAPIKey(a.Name, false, "")
		_ = m.orch.Keystore.SetAgentAPIKey(a.Name, true, "")
		if m.orch.ActiveAgent().Name == a.Name {
			next := m.orch.Agents.AllAgents()[0]
			m.orch.SelectAgent(next.Name)
			m.refreshPromptAndSuggestions()
		}
		return m.showToast(toastSuccess, "Deleted "+a.Name), false

	case "/settings":
		if len(args) == 1 {
			if strings.EqualFold(args[0], "list") {
				m.appendLog("Settings", formatAllGlobalSettings(m.orch.Keystore, m.orch.Memory))
				return nil, false
			}
			m.appendLog("Settings", formatAllGlobalSettings(m.orch.Keystore, m.orch.Memory)+"\n\nUsage: /settings "+args[0]+" <value>")
			return nil, false
		}
		if len(args) >= 2 {
			value := strings.Join(args[1:], " ")
			msg, ok := applyGlobalSettingKV(args[0], value, m.orch.Keystore)
			if ok {
				switch strings.ToLower(args[0]) {
				case "input_border":
					m.inputBorder = strings.ToLower(value)
				case "use_os_keychain":
					m.orch.Keystore.SetUseOSKeychain(config.LoadGlobalSettings().UseOSKeychain)
					if m.orch.Keystore.NeedsUnlock() {
						m.mode = modeUnlock
						m.resetActiveInput()
					}
				}
				if strings.HasPrefix(strings.ToLower(args[0]), "embedding_") && m.orch.Memory != nil {
					st := m.orch.Memory.DiagnosticStatus()
					m.appendLog("Memory", st.Format())
					if !st.Ready {
						return m.showToast(toastWarn, msg+" — "+st.MissingReason), false
					}
				}
				m.refreshPromptAndSuggestions()
				m.syncLayout()
				return m.showToast(toastSuccess, msg), false
			}
			return m.showToast(toastError, msg), false
		}
		if iphoneMode.Load() {
			m.appendLog("Settings", formatAllGlobalSettings(m.orch.Keystore, m.orch.Memory))
			return nil, false
		}
		return m.startSettingsForm(), false

	case "/align":
		modes := []string{"user_right", "agents_right", "both_left", "both_right"}
		nextMode := ""
		if len(args) == 0 {
			cur := GetChatAlignment()
			for i, mName := range modes {
				if mName == cur {
					nextMode = modes[(i+1)%len(modes)]
					break
				}
			}
			if nextMode == "" {
				nextMode = "user_right"
			}
		} else {
			nextMode = args[0]
		}
		msg, ok := applyGlobalSettingKV("chat_alignment", nextMode, nil)
		if !ok {
			return m.showToast(toastError, msg), false
		}
		m.syncLayout()
		return m.showToast(toastSuccess, "Alignment: "+GetChatAlignment()), false

	case "/width":
		if len(args) == 0 {
			return m.showToast(toastInfo, fmt.Sprintf("Chat width: %d%% (usage: /width <20-100>)", GetChatWidthPercent())), false
		}
		raw := strings.TrimSuffix(strings.TrimSpace(args[0]), "%")
		msg, ok := applyGlobalSettingKV("chat_width_percent", raw, nil)
		if !ok {
			return m.showToast(toastError, msg), false
		}
		m.syncLayout()
		return m.showToast(toastSuccess, fmt.Sprintf("Chat width set to %s%%", raw)), false

	case "/secrets":
		m.appendLog("Secrets", m.handleSecretsCmd(args))
		return nil, false

	case "/mcp":
		return m.handleMCPCmd(args), false

	case "/arm":
		newMode := m.orch.CycleMode()
		m.refreshPromptAndSuggestions()
		return m.showToast(toastInfo, "Mode: "+friendlyMode(newMode)), false

	case "/safe":
		m.orch.SetMode(react.ModeSafe)
		m.refreshPromptAndSuggestions()
		return m.showToast(toastInfo, "Mode: SAFE"), false

	case "/mode":
		if len(args) == 0 {
			return m.showToast(toastInfo, "Mode: "+friendlyMode(m.orch.Mode())), false
		}
		switch strings.ToLower(args[0]) {
		case "safe", "plan":
			m.orch.SetMode(react.ModeSafe)
		case "semi", "semi-auto", "intermediate":
			m.orch.SetMode(react.ModeSemiAuto)
		case "full", "full-auto", "execute":
			m.orch.SetMode(react.ModeFullAuto)
		default:
			return m.showToast(toastWarn, "Usage: /mode <safe|semi|full>"), false
		}
		m.refreshPromptAndSuggestions()
		return m.showToast(toastSuccess, "Mode: "+friendlyMode(m.orch.Mode())), false

	case "/select", "/select_agent":
		if len(args) == 0 {
			return m.showToast(toastWarn, "Usage: /select <agent_name>"), false
		}
		name := strings.Join(args, " ")
		if m.orch.SelectAgent(name) {
			m.refreshPromptAndSuggestions()
			return m.showToast(toastSuccess, "Active agent: "+m.orch.ActiveAgent().Name), false
		}
		return m.showToast(toastError, "Agent not found: "+name), false

	case "/tools":
		m.openToolPicker()
		return nil, false

	case "/compress":
		return func() tea.Msg {
			if err := m.orch.CompressActiveAgent(context.Background()); err != nil {
				return cmdOutputMsg{title: "Compress", text: "Compress error: " + err.Error()}
			}
			return nil
		}, false

	case "/new", "/clear", "/clear_all":
		return m.startFreshChat(false), false

	case "/new_nomem", "/clear_nomem":
		return m.startFreshChat(true), false

	case "/backstory":
		go m.orch.ForceUpdateAllBackstories(context.Background())
		return m.showToast(toastInfo, "Updating backstories..."), false

	case "/load":
		if len(args) == 0 {
			m.openLoadChat()
			return nil, false
		}
		if err := m.orch.LoadChatFile(strings.Join(args, " ")); err != nil {
			return m.showToast(toastError, "Load error: "+err.Error()), false
		}
		m.refreshPromptAndSuggestions()
		m.replayChat(true)
		return m.showToast(toastSuccess, "Session loaded"), false

	case "/team", "/teams":
		return m.handleTeamCmd(args), false

	case "/rollback":
		steps := "1"
		if len(args) > 0 {
			steps = args[0]
		}
		target, err := m.orch.RollbackTeam(steps)
		if err != nil {
			return m.showToast(toastError, err.Error()), false
		}
		m.refreshPromptAndSuggestions()
		if m.orch.ActiveAgent().Name == "" {
			return tea.Batch(m.showToast(toastSuccess, "Rolled back to "+target), m.maybeStartOnboarding()), false
		}
		return m.showToast(toastSuccess, "Rolled back to "+target), false

	case "/send_team":
		if len(args) < 2 {
			return m.showToast(toastWarn, "Usage: /send_team <target_team> <instruction> [&file...]"), false
		}
		target := args[0]
		var files []string
		var words []string
		for _, a := range args[1:] {
			if strings.HasPrefix(a, "&") {
				files = append(files, strings.TrimPrefix(a, "&"))
			} else {
				words = append(words, a)
			}
		}
		inst := strings.Join(words, " ")
		return func() tea.Msg {
			res := mesh.SendDispatch(m.orch.Paths, m.orch.Keystore, target, inst, files, "", func(alert string) {
				m.hooks.OnLog("SECURITY", alert)
			})
			return cmdOutputMsg{title: "Mesh", text: res}
		}, false

	case "/skills":
		ag := m.orch.ActiveAgent()
		m.appendLog("Skills", memory.ListSkills(m.orch.Paths, ag.Name))
		return nil, false

	case "/memory":
		ag := m.orch.ActiveAgent()
		m.appendLog("Memory", memory.FormatPromptSections(m.orch.Paths, ag.Name, m.orch.Sessions.IsNoMemory()))
		return nil, false

	case "/inner_life", "/mood":
		all := m.orch.Agents.AllAgents()
		curr := m.orch.ActiveAgent().Name
		m.ilAgentIdx = 0
		for i, a := range all {
			if a.Name == curr {
				m.ilAgentIdx = i
				break
			}
		}
		m.ilAxisIdx = 0
		m.ilEntityIdx = 0
		m.ilScroll = 0
		m.overlay = overlayInnerLife
		return nil, false

	case "/consolidate":
		if err := m.orch.ConsolidateMemories(); err != nil {
			return m.showToast(toastError, err.Error()), false
		}
		m.wasBusy = true
		m.idleTicks = 0
		return m.showToast(toastInfo, "Consolidating memory..."), false

	case "/reindex_memory", "/reindex_memories":
		if m.bgBusy {
			return m.showToast(toastWarn, "Re-indexing is already running"), false
		}
		forceFresh := len(args) > 0 && (strings.EqualFold(args[0], "fresh") || strings.EqualFold(args[0], "reset") || strings.EqualFold(args[0], "--fresh"))
		st := m.orch.Memory.DiagnosticStatus()
		if !st.Ready {
			m.appendLog("Memory", st.Format())
			return m.showToast(toastError, st.MissingReason), false
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		m.bgBusy = true
		m.bgCancel = cancel
		m.bgLabel = "Re-indexing · " + st.Model
		tc := NewToolCallItem(m.sty, "Memory", m.sty.Palette.Info, "reindex_memory", map[string]any{"model": st.Model, "provider": st.ResolvedProvider, "fresh": forceFresh}, false)
		tc.Summary = "Scanning sessions…"
		m.activeTools["Memory::reindex_memory"] = []*ToolCallItem{tc}
		m.items = append(m.items, tc)
		m.syncLayout()
		return func() tea.Msg {
			defer cancel()
			res, err := m.orch.Memory.ReindexAllSessionsProgress(ctx, m.orch.Paths.SessionsDir(), st.Model, forceFresh, func(p memory.ReindexProgress) {
				m.hooks.send(reindexProgressMsg{
					done:     p.Done,
					total:    p.Total,
					embedded: p.Embedded,
					skipped:  p.Skipped,
					waitSecs: p.WaitSecs,
					waitNote: p.WaitNote,
				})
			})
			return reindexDoneMsg{embedded: res.Embedded, skipped: res.Skipped, total: res.Total, err: err}
		}, false
	case "/oauth":
		mode := ""
		if len(args) > 0 {
			mode = args[0]
		}
		return m.runOAuthCmd(mode), false

	case "/help":
		help := `Commands:
  /theme [name]          Search themes with live preview
  /agents                Interactive agent switcher & editor
  /sessions              Browse & restore saved chat sessions
  /onboarding [name]     Add an agent with guided provider, sign-in, and profile setup
  /ide [path]            Open a file or browse a directory (Ctrl+I opens the workspace)
  /runsettings [lang]    Configure IDE executables and flags
  /setup [name]          Create or configure an agent inline
  /edit_agent [name]     Open full agent modal (or /edit_agent [agent] <key> <val> directly)
  /delete_agent <name>   Delete an agent
  /select <name>         Switch active agent (or press Ctrl+G)
  /settings [list|k v]   Open global settings modal or inspect/set <key> <value> directly
  /width [20-100]        Set chat block width percentage (default 80%)
  /align [mode]          Cycle or set alignment (user_right|agents_right|both_left|both_right)
  /secrets <list|add|del>Manage %mnemonic% secrets in keystore
  /mcp                  Edit MCP server JSON and refresh tools
  /mcp <list|add|del|reload|enable|disable|safe_allow|safe_remove>
  /tools                 Manage active agent tools (Ctrl+O)
  /mode <safe|semi|full> Set permission mode (or press Ctrl+T)
  /memory | /skills      Inspect active agent's core memory & skills
  /inner_life | /mood    Inspect & tune 4-timescale emotions, drives, desires & sentiments
  /consolidate           Consolidate and prune core memorylets
  /reindex_memory        Re-index episodic memory DB (resumes automatically; pass fresh to reset)
  /compress              Compress active agent conversation history
  /new                   Start a fresh chat (Ctrl+K)
  /new_nomem             Start a no-memory chat (Ctrl+Shift+K)
  /load [path]           Open the saved-chat picker (Ctrl+L) or load a path
  /expand                Toggle expanded tool & thinking outputs (Ctrl+E)
	  /copy                  Copy last AI response to clipboard (Ctrl+C)
  /mouse                 Toggle mouse wheel scrolling vs terminal select
  /backstory             Translate all agent backstories to 3rd person
  /load <file.json>      Restore a saved session
  /team <subcmd>         Manage teams, Git remotes & encrypted mesh relay
  /send_team <t> <msg>   Send encrypted dispatch to a peer team
  /rollback [N]          Roll back active team Git history by N commits
  /oauth [device|local]  Authenticate ChatGPT OAuth (device flow default on iPhone)
	  /quit                  Purge checkpoints and exit (Ctrl+Q)
	  Ctrl+A                 Cancel the active chat prompt
	  Esc                    Jump to the latest message in the chat viewport`
		m.appendLog("Help", help)
		return nil, false

	default:
		return m.showToast(toastWarn, "Unknown command: "+cmd), false
	}
}

func (m *Model) copyLastAIResponse() tea.Cmd {
	var text string
	for i := len(m.items) - 1; i >= 0; i-- {
		if ai, ok := m.items[i].(*AIMsgItem); ok {
			c := ai.Content
			if strings.TrimSpace(c) == "" {
				c = ai.pendingContent
			}
			if strings.TrimSpace(c) != "" {
				text = c
				break
			}
		}
	}
	if text == "" {
		return m.showToast(toastWarn, "No AI response to copy")
	}
	b64 := base64.StdEncoding.EncodeToString([]byte(text))
	_, _ = fmt.Fprintf(os.Stdout, "\x1b]52;c;%s\a", b64)

	go func(s string) {
		defer debuglog.RecoverWorker("tui.clipboardCopy")
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		cmd := clipboardTextCommand(ctx)
		if cmd != nil {
			cmd.Stdin = strings.NewReader(s)
			_ = cmd.Run()
		}
	}(text)

	return m.showToast(toastSuccess, "Copied last response")
}

func (m *Model) handleSecretsCmd(args []string) string {
	if len(args) == 0 || args[0] == "list" {
		pairs := m.orch.Keystore.LoadTeamSecrets()
		if len(pairs) == 0 {
			return "No team secrets stored. Use: /secrets add <MNEMONIC> <VALUE>"
		}
		var sb strings.Builder
		sb.WriteString("Team Secrets:")
		for _, p := range pairs {
			sb.WriteString(fmt.Sprintf("\n  %%%s%% (len=%d)", p.Mnemonic, len(p.Secret)))
		}
		return sb.String()
	}
	switch args[0] {
	case "add":
		if len(args) < 3 {
			return "Usage: /secrets add <MNEMONIC> <VALUE>"
		}
		mnemonic := strings.Trim(args[1], "%")
		val := strings.Join(args[2:], " ")
		if len(val) < 3 {
			return "Secret must be at least 3 characters."
		}
		pairs := m.orch.Keystore.LoadTeamSecrets()
		replaced := false
		for i := range pairs {
			if strings.EqualFold(pairs[i].Mnemonic, mnemonic) {
				pairs[i].Secret = val
				replaced = true
				break
			}
		}
		if !replaced {
			pairs = append(pairs, config.SecretPair{Mnemonic: mnemonic, Secret: val})
		}
		if err := m.orch.Keystore.SaveTeamSecrets(pairs); err != nil {
			return fmt.Sprintf("Failed to save secret: %v", err)
		}
		return fmt.Sprintf("Saved secret %%%s%%.", mnemonic)
	case "del":
		if len(args) < 2 {
			return "Usage: /secrets del <MNEMONIC>"
		}
		target := strings.Trim(args[1], "%")
		pairs := m.orch.Keystore.LoadTeamSecrets()
		var filtered []config.SecretPair
		for _, p := range pairs {
			if !strings.EqualFold(p.Mnemonic, target) {
				filtered = append(filtered, p)
			}
		}
		if err := m.orch.Keystore.SaveTeamSecrets(filtered); err != nil {
			return fmt.Sprintf("Failed to delete secret: %v", err)
		}
		return fmt.Sprintf("Removed %%%s%%.", target)
	default:
		return "Usage: /secrets <list|add|del>"
	}
}

func (m *Model) handleMCPCmd(args []string) tea.Cmd {
	if len(args) == 0 {
		return m.openMCPPanel()
	}
	if args[0] == "list" {
		tools := m.orch.MCP.AllTools()
		if len(tools) == 0 {
			m.appendLog("MCP", "No MCP tools loaded. Use: /mcp add <name> <command> [args...]")
			return nil
		}
		var sb strings.Builder
		sb.WriteString("Loaded MCP Tools:")
		for _, t := range tools {
			sb.WriteString(fmt.Sprintf("\n  %s / %s — %s", t.ServerName, t.RemoteName, t.Name))
		}
		m.appendLog("MCP", sb.String())
		return nil
	}

	switch args[0] {
	case "reload":
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			if err := m.orch.InitMCP(ctx, true); err != nil {
				return cmdOutputMsg{title: "MCP", text: "Reload error: " + err.Error()}
			}
			return cmdOutputMsg{title: "MCP", text: fmt.Sprintf("Reloaded (%d tools).", len(m.orch.MCP.AllTools()))}
		}

	case "add", "del":
		if args[0] == "add" && len(args) < 3 {
			return m.showToast(toastWarn, "Usage: /mcp add <server_name> <command_or_url> [args...]")
		}
		if len(args) < 2 {
			return m.showToast(toastWarn, "Usage: /mcp del <server_name>")
		}
		orch := m.orch
		team := orch.Paths.TeamDir()
		return func() tea.Msg {
			if team != orch.Paths.TeamDir() {
				return cmdOutputMsg{title: "MCP", text: "Active team changed. Run the command again."}
			}
			if err := editMCPServer(orch.MCP, args); err != nil {
				return cmdOutputMsg{title: "MCP", text: "Save failed: " + err.Error()}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			if err := orch.InitMCP(ctx, true); err != nil {
				return cmdOutputMsg{title: "MCP", text: "Saved. Refresh issues: " + err.Error()}
			}
			return cmdOutputMsg{title: "MCP", text: fmt.Sprintf("Saved and refreshed (%d tools).", len(orch.MCP.AllTools()))}
		}

	case "enable", "disable", "safe_allow", "safe_remove":
		if len(args) < 2 {
			return m.showToast(toastWarn, "Usage: /mcp "+args[0]+" <tool_name>")
		}
		toolName := args[1]
		ag := m.orch.ActiveAgent()
		if _, ok := m.orch.MCP.GetTool(toolName); !ok {
			return m.showToast(toastWarn, "Use the scoped tool ID from /mcp list, or open /tools.")
		}
		switch args[0] {
		case "enable":
			permission := config.ToolDefault
			if containsStr(ag.EnabledTools, toolName) {
				permission = config.ToolSafe
			}
			ag.SetToolPermission(toolName, permission)
		case "disable":
			ag.SetToolPermission(toolName, config.ToolDisabled)
		case "safe_allow":
			ag.SetToolPermission(toolName, config.ToolSafe)
		case "safe_remove":
			if ag.ConfiguredToolPermission(toolName) == config.ToolSafe {
				ag.SetToolPermission(toolName, config.ToolDefault)
			}
		}

		if err := m.orch.Agents.SaveAgent(ag); err != nil {
			return m.showToast(toastError, "Failed to update agent: "+err.Error())
		}
		m.orch.SelectAgent(ag.Name)
		return m.showToast(toastSuccess, fmt.Sprintf("Updated %s (%s)", toolName, args[0]))

	default:
		return m.showToast(toastWarn, "Usage: /mcp <list|add|del|reload|enable|disable|safe_allow|safe_remove>")
	}
}

// Keep the remaining JSON intact when a legacy subcommand edits one server.
func editMCPServer(manager *mcp.Manager, args []string) error {
	raw, err := manager.LoadConfigRaw()
	if err != nil {
		return err
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return err
	}
	if doc == nil {
		return fmt.Errorf("MCP config must be a JSON object")
	}
	servers := make(map[string]json.RawMessage)
	if data := doc["mcpServers"]; len(data) > 0 {
		if err := json.Unmarshal(data, &servers); err != nil {
			return err
		}
	}
	if args[0] == "del" {
		delete(servers, args[1])
	} else {
		if servers == nil {
			servers = make(map[string]json.RawMessage)
		}
		var server mcp.ServerConfig
		if target := args[2]; strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
			server.URL = target
		} else {
			server.Command, server.Args = args[2], args[3:]
		}
		servers[args[1]], err = json.Marshal(server)
		if err != nil {
			return err
		}
	}
	doc["mcpServers"], err = json.Marshal(servers)
	if err != nil {
		return err
	}
	updated, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return manager.SaveConfigRaw(string(updated))
}

func (m *Model) handleTeamCmd(args []string) tea.Cmd {
	alertFn := func(alert string) { m.hooks.OnLog("SECURITY", alert) }
	if len(args) == 0 || args[0] == "list" {
		gs := config.LoadGlobalSettings()
		curr := m.orch.Paths.TeamDir()
		var sb strings.Builder
		sb.WriteString("Registered Teams:")
		for _, t := range gs.RegisteredTeams {
			abs := config.ExpandPath(t.Path)
			mark := " "
			if abs == curr {
				mark = "*"
			}
			remote, _, _ := teamgit.GetTeamGitCredentials(m.orch.Paths, m.orch.Keystore, abs)
			rInfo := ""
			if remote != "" {
				rInfo = " | remote: " + remote
			}
			sb.WriteString(fmt.Sprintf("\n %s %s (%s%s)", mark, t.Name, abs, rInfo))
		}
		sb.WriteString("\nSubcommands: list | create <name> [dir] | switch <name> | delete <name> [purge] | readme [text] | git <url> <user> <pat> | pull | push | sync | auto_merge | force_push | reset_remote | relay <url> <user> <pat> | psk [phrase] | peers | poll")
		m.appendLog("Team", sb.String())
		return nil
	}

	sub := strings.ToLower(args[0])
	rest := args[1:]
	switch sub {
	case "create":
		if len(rest) < 1 {
			return m.showToast(toastWarn, "Usage: /team create <name> [folder_or_path]")
		}
		name := rest[0]
		folder := ""
		if len(rest) >= 2 {
			folder = rest[1]
		} else {
			safe := strings.ToLower(strings.ReplaceAll(name, " ", "_"))
			folder = filepath.Join(config.SysDir(), "teams", safe)
		}
		if !filepath.IsAbs(folder) && !strings.HasPrefix(folder, "~/") {
			folder = filepath.Join(config.SysDir(), "teams", folder)
		}
		if err := m.orch.SwitchTeam(folder, name); err != nil {
			return m.showToast(toastError, "Create failed: "+err.Error())
		}
		m.resetChatAfterTeamSwitch()
		oCmd := m.maybeStartOnboarding()
		return tea.Batch(m.showToast(toastSuccess, "Created & switched to "+name), oCmd)

	case "switch":
		if len(rest) < 1 {
			return m.showToast(toastWarn, "Usage: /team switch <name_or_path>")
		}
		target := strings.Join(rest, " ")
		gs := config.LoadGlobalSettings()
		resolvedPath := ""
		resolvedName := ""
		for _, t := range gs.RegisteredTeams {
			if strings.EqualFold(t.Name, target) || config.ExpandPath(t.Path) == config.ExpandPath(target) {
				resolvedPath = t.Path
				resolvedName = t.Name
				break
			}
		}
		if resolvedPath == "" {
			resolvedPath = target
		}
		if err := m.orch.SwitchTeam(resolvedPath, resolvedName); err != nil {
			return m.showToast(toastError, "Switch failed: "+err.Error())
		}
		m.resetChatAfterTeamSwitch()
		if m.orch.ActiveAgent().Name == "" {
			return tea.Batch(m.showToast(toastSuccess, "Team: "+m.orch.Paths.TeamName()), m.maybeStartOnboarding())
		}
		return m.showToast(toastSuccess, "Team: "+m.orch.Paths.TeamName())

	case "delete":
		if len(rest) < 1 {
			return m.showToast(toastWarn, "Usage: /team delete <name> [purge]")
		}
		target := rest[0]
		purge := len(rest) > 1 && strings.EqualFold(rest[1], "purge")
		gs := config.LoadGlobalSettings()
		if len(gs.RegisteredTeams) <= 1 {
			return m.showToast(toastError, "Cannot delete the only remaining team")
		}
		var delPath, delName string
		var kept []config.TeamEntry
		for _, t := range gs.RegisteredTeams {
			if strings.EqualFold(t.Name, target) && delPath == "" {
				delPath = config.ExpandPath(t.Path)
				delName = t.Name
				continue
			}
			kept = append(kept, t)
		}
		if delPath == "" {
			return m.showToast(toastError, "Team not found: "+target)
		}
		if delPath == m.orch.Paths.TeamDir() {
			if err := m.orch.SwitchTeam(kept[0].Path, kept[0].Name); err != nil {
				return m.showToast(toastError, "Switch failed: "+err.Error())
			}
			m.resetChatAfterTeamSwitch()
			gs = config.LoadGlobalSettings()
		}
		gs.RegisteredTeams = kept
		_ = config.SaveGlobalSettings(gs)
		go mesh.UnpublishTeam(m.orch.Paths, m.orch.Keystore, delName, delPath, alertFn)
		if purge && len(delPath) > 3 && delPath != config.HomeDir() {
			_ = os.RemoveAll(mesh.RelayLocalDir(m.orch.Paths, delPath))
			_ = os.RemoveAll(delPath)
		}
		if m.orch.ActiveAgent().Name == "" {
			return tea.Batch(m.showToast(toastSuccess, "Deleted team "+delName), m.maybeStartOnboarding())
		}
		return m.showToast(toastSuccess, "Deleted team "+delName)

	case "readme":
		readmePath := filepath.Join(m.orch.Paths.TeamDir(), "README.md")
		if len(rest) == 0 {
			b, err := os.ReadFile(readmePath)
			if err != nil {
				m.appendLog("Team", "No README.md set for this team.")
				return nil
			}
			m.appendLog("Team", string(b))
			return nil
		}
		txt := strings.Join(rest, " ")
		if err := os.WriteFile(readmePath, []byte(txt), 0o644); err != nil {
			return m.showToast(toastError, "Write failed: "+err.Error())
		}
		go mesh.PublishTeamManifest(m.orch.Paths, m.orch.Keystore, m.orch.Paths.TeamName(), txt, "", "", alertFn)
		return m.showToast(toastSuccess, "Updated team README.md")

	case "git":
		if len(rest) < 3 {
			u, usr, _ := teamgit.GetTeamGitCredentials(m.orch.Paths, m.orch.Keystore, "")
			m.appendLog("Git", fmt.Sprintf("Current remote: %s (user: %s)\nUsage: /team git <remote_url> <username> <pat>", u, usr))
			return nil
		}
		if err := teamgit.SaveTeamGitCredentials(m.orch.Paths, m.orch.Keystore, rest[0], rest[1], rest[2], ""); err != nil {
			return m.showToast(toastError, "Save failed: "+err.Error())
		}
		return m.showToast(toastSuccess, "Saved team Git remote & PAT")

	case "pull", "push", "sync", "auto_merge", "force_push", "reset_remote":
		act := strings.ReplaceAll(sub, "_", "-")
		if act == "reset-remote" {
			act = "hard-reset-remote"
		}
		return func() tea.Msg {
			ok, msg := teamgit.SyncTeamRemote(m.orch.Paths, m.orch.Keystore, m.orch.DB, act, "", alertFn)
			if ok {
				if act == "pull" || act == "sync" || act == "hard-reset-remote" {
					m.orch.Agents.LoadAgents()
					go m.orch.Sessions.SyncAllSessions()
				}
				return cmdOutputMsg{title: "Git", text: act + ": " + msg}
			}
			if msg == "CONFLICT" {
				return cmdOutputMsg{title: "Git", text: "CONFLICT detected! Resolve via: /team auto_merge | /team force_push | /team reset_remote"}
			}
			return cmdOutputMsg{title: "Git", text: act + " failed: " + msg}
		}

	case "relay":
		if len(rest) < 3 {
			u, usr, _ := mesh.GetRelayCredentials(m.orch.Paths, m.orch.Keystore, "")
			m.appendLog("Mesh", fmt.Sprintf("Current relay: %s (user: %s)\nUsage: /team relay <relay_url> <username> <pat>", u, usr))
			return nil
		}
		if err := mesh.SaveRelayCredentials(m.orch.Paths, m.orch.Keystore, rest[0], rest[1], rest[2], ""); err != nil {
			return m.showToast(toastError, "Save failed: "+err.Error())
		}
		return func() tea.Msg {
			ok := mesh.AutoPublishManifest(m.orch.Paths, m.orch.Keystore, "", alertFn)
			if ok {
				return cmdOutputMsg{title: "Mesh", text: "Relay configured and team manifest published."}
			}
			return cmdOutputMsg{title: "Mesh", text: "Relay credentials saved, but sync/publish failed. Check URL/PAT."}
		}

	case "psk":
		if len(rest) == 0 {
			seed, err := mesh.GetOrCreateSeed(m.orch.Paths, m.orch.Keystore, "")
			if err != nil {
				return m.showToast(toastError, err.Error())
			}
			m.appendLog("Mesh", "Current Channel PSK: "+seed)
			return nil
		}
		if err := mesh.SetSeed(m.orch.Paths, m.orch.Keystore, strings.Join(rest, " "), ""); err != nil {
			return m.showToast(toastError, err.Error())
		}
		go mesh.AutoPublishManifest(m.orch.Paths, m.orch.Keystore, "", alertFn)
		return m.showToast(toastSuccess, "Updated Channel PSK")

	case "peers":
		return func() tea.Msg {
			_ = mesh.SyncRelayRepo(m.orch.Paths, m.orch.Keystore, "", alertFn)
			peers := mesh.DiscoverPeerTeams(m.orch.Paths, "")
			if len(peers) == 0 {
				return cmdOutputMsg{title: "Mesh", text: "No peer teams detected on this channel yet."}
			}
			var sb strings.Builder
			sb.WriteString("Peer Teams:")
			for pName, desc := range peers {
				sb.WriteString(fmt.Sprintf("\n - %s: %s", pName, desc))
			}
			return cmdOutputMsg{title: "Mesh", text: sb.String()}
		}

	case "poll":
		go m.orch.CheckMeshInbox()
		return m.showToast(toastInfo, "Polling mesh relay inbox...")

	default:
		return m.showToast(toastWarn, "Unknown /team subcommand: "+sub)
	}
}

// --- Rendering ---

func (m *Model) renderHeader() string {
	w := max(1, m.width)
	ag := m.orch.ActiveAgent()
	brand := RenderGradient("FED-LITE", m.sty.Palette.Primary, m.sty.Palette.Secondary)
	diag := RenderGradient(" ╱╱╱ ", m.sty.Palette.Secondary, m.sty.Palette.Accent)

	teamPart := m.sty.HeaderTitle.Render(m.orch.Paths.TeamName())
	agColor := safeColor(ag.Color)
	if agColor == "39" {
		agColor = m.sty.Palette.Accent
	}
	agPart := lipgloss.NewStyle().Foreground(lipgloss.Color(agColor)).Bold(true).Render(ag.Name)
	modelChip := m.sty.HeaderSubtle.Render(ag.Model)
	moodChip := ""
	relChip := ""
	isNoMem := m.orch.Sessions.IsNoMemory()
	if affect.IsAgentEmotionsEnabled(ag, isNoMem) {
		if !m.rollOnlyRedraw && time.Since(m.lastMoodAt) > 5*time.Second {
			sid := m.orch.Sessions.CurrentSessionID()
			m.cachedMood = affect.GetMoodLabel(m.orch.Paths, ag, isNoMem, sid)
			relSt := affect.GetReleaseStatus(m.orch.Paths, ag, "", nil, isNoMem, sid, m.orch.Agents.AllAgents())
			if relSt.Available {
				m.cachedRel = "✦ ready"
			} else if relSt.RecentActivation {
				m.cachedRel = "✧ afterglow"
			} else {
				m.cachedRel = ""
			}
			m.lastMoodAt = time.Now()
		}
		if m.cachedMood != "" {
			moodChip = m.sty.HeaderSubtle.Italic(true).Render("[" + m.cachedMood + "]")
		}
		if m.cachedRel != "" {
			relChip = lipgloss.NewStyle().Foreground(lipgloss.Color(m.sty.Palette.Secondary)).Render(m.cachedRel)
		}
	}
	modelPart := modelChip
	if moodChip != "" {
		modelPart += " " + moodChip
	}
	if relChip != "" {
		modelPart += " " + relChip
	}

	if !m.rollOnlyRedraw && time.Since(m.lastCtxAt) > 2*time.Second {
		maxTok := ag.MaxTokens
		if maxTok <= 0 {
			maxTok = 256000
		}
		estTok := compress.EstimateHistoryTokens(m.orch.Sessions.GetHistory(ag.Name), ag)
		pct := int((estTok / float64(maxTok)) * 100)
		if pct > 100 {
			pct = 100
		}
		m.cachedCtxPct = pct
		m.lastCtxAt = time.Now()
	}
	ctxStr := m.sty.HeaderSubtle.Render(fmt.Sprintf("%d%%", m.cachedCtxPct))

	ws := shortenHomePath(m.orch.Paths.WorkspaceDir())
	if m.gitBranch != "" {
		ws += " (" + m.gitBranch + ")"
	}
	wsPart := m.sty.HeaderSubtle.Render(ws)

	sep := m.sty.HeaderSep.Render(" • ")
	brandPart := brand + diag + teamPart
	left := brandPart + sep + agPart + " " + modelPart
	right := ctxStr + sep + wsPart

	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)
	var headerBody string
	safeW := max(1, w-1)
	if lw+rw+2 <= safeW {
		headerBody = left + strings.Repeat(" ", safeW-lw-rw) + right
	} else {
		type hdrPiece struct {
			text string
			sep  string
		}
		pieces := []hdrPiece{
			{text: brandPart},
			{text: agPart, sep: sep},
			{text: modelChip, sep: " "},
		}
		if moodChip != "" {
			pieces = append(pieces, hdrPiece{text: moodChip, sep: " "})
		}
		if relChip != "" {
			pieces = append(pieces, hdrPiece{text: relChip, sep: " "})
		}
		pieces = append(pieces,
			hdrPiece{text: ctxStr, sep: sep},
			hdrPiece{text: wsPart, sep: sep},
		)
		var lines []string
		cur := ""
		for i, p := range pieces {
			if cur == "" {
				cur = m.rollLine("header."+strconv.Itoa(i), p.text, w, false)
				continue
			}
			cand := cur + p.sep + p.text
			if lipgloss.Width(cand) <= w {
				cur = cand
			} else {
				lines = append(lines, cur)
				cur = m.rollLine("header."+strconv.Itoa(i), p.text, w, false)
			}
		}
		if cur != "" {
			lines = append(lines, cur)
		}
		headerBody = strings.Join(lines, "\n")
	}

	rule := m.sty.Divider.Render(strings.Repeat("─", max(1, w-1)))
	if m.chatViewport != nil {
		return headerBody + "\n" + rule
	}
	return rule + "\n" + headerBody
}

func (m *Model) renderBottomArea() string {
	w := m.width
	if w < 16 {
		w = 80
	}
	var parts []string

	if (m.orch.IsBusy() || m.bgBusy) && m.mode == modeChat {
		const hint = "ctrl+a to abort"
		status := m.statusAnim.Render() + "  " + m.sty.DialogHint.Render(hint)
		if ansi.StringWidth(status) > w {
			prefix := ansi.Cut(status, 0, 1) + " "
			line := m.sty.HeaderMeta.Render(m.statusAnim.settings.Label) + "  " + m.sty.DialogHint.Render(hint)
			status = prefix + m.rollLine("active-status", line, w-2, false)
		}
		parts = append(parts, status)
	}

	switch m.mode {
	case modeUnlock:
		parts = append(parts, renderUnlockCard(m.sty, w))

	case modeConfirm:
		if req, ok := m.activeReq.(confirmReqMsg); ok {
			parts = append(parts, renderConfirmCard(m.sty, req, w))
		}

	case modeClarify:
		if req, ok := m.activeReq.(clarifyReqMsg); ok {
			parts = append(parts, m.renderClarifyCard(req, m.clarifyCursor, m.activeInputValue(), w))
		}
	case modeDispatch:
		if req, ok := m.activeReq.(dispatchReqMsg); ok {
			parts = append(parts, renderDispatchCard(m.sty, req, w))
		}
	case modeTermInput:
		if req, ok := m.activeReq.(termInputReqMsg); ok {
			parts = append(parts, renderTerminalInputCard(m.sty, req, w))
		}
	case modeOnboarding:
		if m.onb != nil {
			parts = append(parts, m.renderOnboardingCard(m.onb, m.activeInputValue(), w, m.height))
			if m.onb.step == onbStepColor {
				return m.bottomWithActivity(parts, w)
			}
		}
	}

	if m.mode == modeChat && m.compOpen && len(m.compItems) > 0 {
		parts = append(parts, renderCompletionsPopup(m.sty, m.compItems, m.compCursor, w, func(line string, width int) string {
			return m.rollLine("completion", line, width, false)
		}))
	}

	ag := m.orch.ActiveAgent()
	agColor := safeColor(ag.Color)
	if agColor == "39" {
		agColor = m.sty.Palette.Primary
	}
	var inputView string
	var rows int
	if m.isPasswordMode() {
		inputView = m.passInput.View()
		rows = 1
	} else {
		inputView = m.input.View()
		rows = m.input.Height()
		if rows < 1 {
			rows = 1
		}
	}

	gutterStyle := m.sty.ComposerPrompt.Bold(false).Foreground(lipgloss.Color(m.sty.Palette.FgMostSubtle))
	promptFirst := m.sty.ComposerPrompt.Foreground(lipgloss.Color(agColor)).Render(" >> ")
	if m.mode != modeChat {
		promptFirst = m.sty.ComposerPrompt.Foreground(lipgloss.Color(m.sty.Palette.Warning)).Render("  ? ")
	}
	promptCont := gutterStyle.Render("::: ")
	var promptCol []string
	promptCol = append(promptCol, promptFirst)
	for r := 1; r < rows; r++ {
		promptCol = append(promptCol, promptCont)
	}
	composerBody := lipgloss.JoinHorizontal(lipgloss.Top, strings.Join(promptCol, "\n"), inputView)

	composer := m.sty.ComposerBox.
		Border(composerBorder(m.inputBorder)).
		BorderForeground(lipgloss.Color(agColor)).
		Width(maxInt(10, w-2)).
		Render(composerBody)
	parts = append(parts, composer)

	var modeBadge string
	switch m.orch.Mode() {
	case react.ModeSafe:
		modeBadge = m.sty.ModePlanBadge.Render("SAFE")
	case react.ModeSemiAuto:
		modeBadge = m.sty.ModeSemiBadge.Render("SEMI")
	case react.ModeFullAuto:
		modeBadge = m.sty.ModeYoloBadge.Render("YOLO")
	}

	helpPairs := []struct{ k, d string }{
		{"ctrl+t", "mode"},
		{"ctrl+g", "agent"},
		{"ctrl+o", "tools"},
		{"ctrl+i", "IDE"},
		{"ctrl+e", "expand"},
		{"ctrl+c", "copy"},
		{"ctrl+k", "new"},
		{"ctrl+l", "load"},
		{"/theme", "themes"},
		{"/help", "help"},
	}
	var hStr []string
	for _, p := range helpPairs {
		hStr = append(hStr, m.sty.StatusHelpKey.Render(p.k)+" "+m.sty.StatusHelpDesc.Render(p.d))
	}
	prefix := modeBadge + "  "
	shortcuts := strings.Join(hStr, m.sty.StatusHelpSep.Render(" · "))
	parts = append(parts, prefix+m.rollLine("shortcuts", shortcuts, min(w, m.width)-ansi.StringWidth(prefix), false))
	if m.chatViewport == nil {
		parts = append(parts, m.renderHeader())
	}

	return m.bottomWithActivity(parts, w)
}

func (m *Model) renderActiveOverlay(w, h int) string {
	switch m.overlay {
	case overlayMCP:
		return m.sty.Panel.Width(w).Height(h).Render(m.renderMCPPanel(w))
	case overlayTools:
		return m.sty.Panel.Width(w).Height(h).Render(m.renderToolPicker(w, h))
	case overlayIDE:
		return m.renderIDE(w, h)
	case overlayTheme:
		filter := m.themeFilter
		if filter == "" {
			filter = "type to search"
		}
		modal := m.renderOverlayModal(
			"Themes",
			fmt.Sprintf("Filter · %s  (%d of %d)", filter, len(m.themeList), len(m.themeNames)),
			m.themeList,
			m.overlayCursor,
			"↑/↓ preview  ·  PgUp/PgDn page  ·  Enter apply  ·  Esc cancel",
			w, h,
		)
		return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, modal)

	case overlayAgents:
		var rows []string
		curr := m.orch.ActiveAgent().Name
		for _, a := range m.agentList {
			mark := " "
			if a.Name == curr {
				mark = "*"
			}
			swatch := lipgloss.NewStyle().Foreground(lipgloss.Color(safeColor(a.Color))).Render("■")
			rows = append(rows, fmt.Sprintf("%s %s %-14s  %s", mark, swatch, a.Name, a.Model))
		}
		modal := m.renderOverlayModal(
			"Agents",
			"Select active agent, edit config, or create a new specialist",
			rows,
			m.overlayCursor,
			"↑/↓ move  •  enter select  •  e edit  •  n new  •  esc close",
			w, h,
		)
		return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, modal)

	case overlayInnerLife:
		return m.renderInnerLifeOverlay(w, h)

	case overlayAgentForm:
		return m.renderAgentFormOverlay(w, h)

	case overlaySettingsForm:
		return m.renderSettingsFormOverlay(w, h)

	case overlaySessions:
		var rows []string
		for i, s := range m.sessionList {
			title := oneLine(s.Title)
			if i != m.overlayCursor {
				title = TruncateANSI(title, 28, "…")
			}
			rows = append(rows, fmt.Sprintf("%-28s  %-10s  %s", title, s.Agent, s.ModTime))
		}
		modal := m.renderOverlayModal(
			"Sessions",
			"Restore a saved conversation from this team",
			rows,
			m.overlayCursor,
			"↑/↓ move  •  enter load  •  esc close",
			w, h,
		)
		return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, modal)
	}
	return ""
}

func (m *Model) View() string {
	if m.quitting || !m.sizeReady {
		return ""
	}
	m.rollFrame++
	m.rollNow = time.Now()
	m.rollVisible = false
	if m.chatViewport != nil {
		return m.renderChatViewport()
	}
	if m.overlay != overlayNone {
		if m.altScreenPending {
			return m.renderBottomArea()
		}
		w := m.width
		h := m.height
		if w <= 0 {
			w = 80
		}
		if h <= 0 {
			h = 24
		}
		return m.renderOverlayWithActivity(w, h)
	}

	bot := m.renderBottomArea()
	w := m.width
	if w < 16 {
		w = 16
	}
	botLines := strings.Split(bot, "\n")
	for i, l := range botLines {
		if lipgloss.Width(l) > w {
			botLines[i] = TruncateANSI(l, w, "…")
		}
	}
	availH := m.height - 1 - len(botLines)
	if availH <= 0 {
		if m.height > 1 && len(botLines) > m.height-1 {
			botLines = botLines[len(botLines)-(m.height-1):]
		}
		return strings.Join(botLines, "\n")
	}

	var liveBlocks []string
	for i := m.flushedCount; i < len(m.items); i++ {
		rendered := m.items[i].Render(m.sty, w, m.expanded)
		if strings.TrimSpace(rendered) != "" {
			liveBlocks = append(liveBlocks, rendered)
		}
	}
	if len(liveBlocks) == 0 {
		return strings.Join(botLines, "\n")
	}

	liveStr := strings.Join(liveBlocks, "\n\n")
	liveLines := strings.Split(liveStr, "\n")
	for i, l := range liveLines {
		if lipgloss.Width(l) > w {
			liveLines[i] = TruncateANSI(l, w, "…")
		}
	}
	maxLive := availH - 1
	if maxLive <= 0 {
		if len(liveLines) > availH {
			liveLines = liveLines[len(liveLines)-availH:]
		}
		return strings.Join(liveLines, "\n") + "\n" + strings.Join(botLines, "\n")
	}
	if len(liveLines) > maxLive {
		if maxLive >= 2 {
			hidden := len(liveLines) - (maxLive - 1)
			notice := m.sty.ThinkingLabel.Render(fmt.Sprintf("… (%d earlier lines streaming — full output prints when done)", hidden))
			liveLines = append([]string{TruncateANSI(notice, w, "…")}, liveLines[len(liveLines)-(maxLive-1):]...)
		} else {
			liveLines = liveLines[len(liveLines)-maxLive:]
		}
	}
	return strings.Join(liveLines, "\n") + "\n\n" + strings.Join(botLines, "\n")
}

func cleanReplayUserAttachments(s string) string {
	s = replayPasteWrapRe.ReplaceAllString(s, "$1")
	s = replayImgB64TokenRe.ReplaceAllString(s, "[image pasted]")
	s = replayAttachDirRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := replayAttachDirRe.FindStringSubmatch(m)
		if len(sub) != 4 {
			return "[Attached folder]"
		}
		return fmt.Sprintf("\n[Attached folder: %s (%s files: %s)]\n", sub[1], sub[2], sub[3])
	})
	s = replayAttachFileRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := replayAttachFileRe.FindStringSubmatch(m)
		if len(sub) != 3 {
			return "[Attached file]"
		}
		return fmt.Sprintf("\n[Attached file: %s (%s lines)]\n", sub[1], sub[2])
	})
	s = replayLegacyFileRe.ReplaceAllString(s, "\n[Attached file: $1]\n")
	s = replayAttachImgRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := replayAttachImgRe.FindStringSubmatch(m)
		if len(sub) != 2 {
			return "[Attached image]"
		}
		return fmt.Sprintf("\n[Attached image: %s]\n", filepath.Base(strings.TrimSpace(sub[1])))
	})
	return strings.TrimSpace(s)
}

func scrubReplayText(s string) string {
	s = replayB64TagRe.ReplaceAllString(s, "[ImageBase64: <data_transmitted>]")
	s = replayB64DataRe.ReplaceAllString(s, "<base64_data_omitted>")
	return s
}

func replayToolStatus(raw string) ToolStatus {
	t := strings.TrimSpace(raw)
	if strings.HasPrefix(t, "Error:") || strings.HasPrefix(t, "Error ") ||
		strings.HasPrefix(t, "MCP Error:") || strings.HasPrefix(t, "MCP Tool Execution Failed:") {
		return ToolStatusError
	}
	return ToolStatusSuccess
}

func (m *Model) activeReplayHistory() (string, []session.HistoryMessage) {
	owner := m.orch.ActiveAgent().Name
	hist := m.orch.Sessions.GetHistory(owner)
	for _, hm := range hist {
		if hm.Role != "system" {
			return owner, hist
		}
	}
	for _, cand := range m.orch.Sessions.ActiveAgentNames() {
		ch := m.orch.Sessions.GetHistory(cand)
		for _, hm := range ch {
			if hm.Role != "system" {
				return cand, ch
			}
		}
	}
	return owner, hist
}

func (m *Model) hasChatHistory() bool {
	_, hist := m.activeReplayHistory()
	for _, hm := range hist {
		if hm.Role != "system" {
			return true
		}
	}
	return false
}

func (m *Model) replayChat(scrollToBottom bool) {
	owner, hist := m.activeReplayHistory()
	m.activeAI = map[string]*AIMsgItem{}
	m.activeTools = map[string][]*ToolCallItem{}
	m.agentTurns = map[string]*agentTurnState{}

	gs := config.LoadGlobalSettings()
	uName := gs.UserName
	if uName == "" {
		uName = "User"
	}
	uColor := gs.UserColor
	if uColor == "" {
		uColor = m.sty.Palette.Primary
	}

	agColor, agModel := m.agentMeta(owner)
	newItems := []ChatItem{m.newBannerItem()}

	for idx := 0; idx < len(hist); idx++ {
		hm := hist[idx]
		if hm.Role == "system" {
			continue
		}

		switch hm.Role {
		case "ai":
			pending := append([]session.ToolOutputRecord(nil), hm.ToolOutputs...)
			for _, tc := range hm.ToolCalls {
				var matched *session.ToolOutputRecord
				for j, out := range pending {
					if (tc.ID != "" && out.ToolCallID == tc.ID) || (tc.ID == "" && out.Name == tc.Name) {
						matched = &pending[j]
						pending = append(pending[:j], pending[j+1:]...)
						break
					}
				}
				tcItem := NewToolCallItem(m.sty, owner, agColor, tc.Name, tc.Args, false)
				tcItem.StartedAt = time.Time{}
				tcItem.FinishedAt = time.Time{}
				if matched != nil {
					rawOut := matched.Content
					if rawOut == "" {
						rawOut = matched.CompressedContent
					}
					tcItem.Summary = scrubReplayText(rawOut)
					tcItem.Status = replayToolStatus(rawOut)
				} else if session.PrivateInternalTools[tc.Name] {
					tcItem.Status = ToolStatusSuccess
					tcItem.Summary = "(Private internal tool output)"
				} else {
					tcItem.Status = ToolStatusCanceled
				}
				newItems = append(newItems, tcItem)
			}
			for _, out := range pending {
				rawOut := out.Content
				if rawOut == "" {
					rawOut = out.CompressedContent
				}
				tcItem := NewToolCallItem(m.sty, owner, agColor, out.Name, nil, false)
				tcItem.StartedAt = time.Time{}
				tcItem.FinishedAt = time.Time{}
				tcItem.Summary = scrubReplayText(rawOut)
				tcItem.Status = replayToolStatus(rawOut)
				newItems = append(newItems, tcItem)
			}

			cleanAI := affect.StripAffectTags(hm.Content)
			if strings.TrimSpace(cleanAI) != "" {
				aiItem := NewAIMsgItem(m.sty, owner, agColor, agModel)
				aiItem.Streaming = false
				aiItem.StartedAt = time.Time{}
				aiItem.FinishedAt = time.Time{}
				aiItem.Content = cleanAI
				newItems = append(newItems, aiItem)
			}

		case "human":
			trimmed := strings.TrimSpace(hm.Content)
			if mm := replayIntercomRe.FindStringSubmatch(trimmed); len(mm) == 3 {
				sender := strings.TrimSpace(mm[1])
				body := strings.TrimSpace(replayTimePrefixRe.ReplaceAllString(mm[2], ""))
				sColor, sModel := m.agentMeta(sender)

				lookIdx := idx + 1
				for lookIdx < len(hist) && hist[lookIdx].Role == "human" {
					mTool := replayIntercomToolRe.FindStringSubmatch(strings.TrimSpace(hist[lookIdx].Content))
					if len(mTool) == 4 && strings.TrimSpace(mTool[1]) == sender {
						tName := strings.TrimSpace(mTool[2])
						tBody := strings.TrimSpace(mTool[3])
						tcItem := NewToolCallItem(m.sty, sender, sColor, tName, nil, false)
						tcItem.StartedAt = time.Time{}
						tcItem.FinishedAt = time.Time{}
						tcItem.Summary = scrubReplayText(tBody)
						tcItem.Status = replayToolStatus(tBody)
						newItems = append(newItems, tcItem)
						lookIdx++
					} else {
						break
					}
				}

				body = affect.StripAffectTags(body)
				if strings.TrimSpace(body) != "" {
					aiItem := NewAIMsgItem(m.sty, sender, sColor, sModel)
					aiItem.Streaming = false
					aiItem.StartedAt = time.Time{}
					aiItem.FinishedAt = time.Time{}
					aiItem.Content = body
					newItems = append(newItems, aiItem)
				}
				idx = lookIdx - 1
				continue
			}

			if mTool := replayIntercomToolRe.FindStringSubmatch(trimmed); len(mTool) == 4 {
				tAgent := strings.TrimSpace(mTool[1])
				tName := strings.TrimSpace(mTool[2])
				tBody := strings.TrimSpace(mTool[3])
				sColor, _ := m.agentMeta(tAgent)
				tcItem := NewToolCallItem(m.sty, tAgent, sColor, tName, nil, false)
				tcItem.StartedAt = time.Time{}
				tcItem.FinishedAt = time.Time{}
				tcItem.Summary = scrubReplayText(tBody)
				tcItem.Status = replayToolStatus(tBody)
				newItems = append(newItems, tcItem)
				continue
			}

			var ts time.Time
			if tm := replayTimeExtractRe.FindStringSubmatch(hm.Content); len(tm) > 1 {
				if parsed, err := time.Parse("15:04", tm[1]); err == nil {
					ts = parsed
				}
			}
			cleanUser := cleanReplayUserAttachments(strings.TrimSpace(replayTimePrefixRe.ReplaceAllString(hm.Content, "")))
			if cleanUser != "" {
				newItems = append(newItems, &UserMsgItem{
					Author:    uName,
					Color:     uColor,
					Text:      cleanUser,
					Timestamp: ts,
				})
			}
		}
	}

	m.items = newItems
	m.flushedCount = 0
	m.pendingClearBeforeFlush = true
	m.syncLayout()
}

func (m *Model) ApplyPromptFlag(prompt string) {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return
	}
	m.initialPrompt = trimmed
}

func (m *Model) submitInitialPrompt(raw string) tea.Cmd {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if m.orch.Keystore.NeedsUnlock() || m.mode == modeOnboarding || m.overlay == overlayAgentForm {
		m.pendingInitialPrompt = trimmed
		return nil
	}
	cmd, quit := m.handleSubmit(trimmed)
	if quit {
		m.quitting = true
		return tea.Batch(cmd, tea.Quit)
	}
	m.syncLayout()
	if aCmd := m.ensureAnimTick(); aCmd != nil {
		return tea.Batch(cmd, aCmd)
	}
	return cmd
}

func (m *Model) ApplyResumeFlag(offset int) {
	if offset <= 0 {
		return
	}
	if m.orch.Keystore.NeedsUnlock() {
		m.pendingResumeOffset = offset
		return
	}
	if err := m.orch.ResumeLast(offset); err != nil {
		m.appendLog("System", err.Error())
		m.syncLayout()
		return
	}
	if m.overlay == overlayAgentForm && m.agentForm != nil && m.agentForm.isOnboarding {
		ag := m.orch.ActiveAgent()
		_, _, key := m.orch.LLMClient.ResolveEndpoint(ag)
		if key != "" || (llm.IsChatGPTOAuthAgent(ag) && m.orch.OAuth.HasValidToken(context.Background())) {
			m.overlay = overlayNone
			m.agentForm = nil
		}
	}
	if m.mode == modeOnboarding && m.onb != nil {
		ag := m.orch.ActiveAgent()
		_, _, key := m.orch.LLMClient.ResolveEndpoint(ag)
		if key != "" || (llm.IsChatGPTOAuthAgent(ag) && m.orch.OAuth.HasValidToken(context.Background())) {
			m.mode = modeChat
			m.onb = nil
		}
	}
	if m.mode == modeOnboarding && m.onb != nil {
		ag := m.orch.ActiveAgent()
		_, _, key := m.orch.LLMClient.ResolveEndpoint(ag)
		if key != "" || (llm.IsChatGPTOAuthAgent(ag) && m.orch.OAuth.HasValidToken(context.Background())) {
			m.mode = modeChat
			m.onb = nil
		}
	}
	m.refreshPromptAndSuggestions()
	m.replayChat(true)
	m.startupToast = m.showToast(toastSuccess, fmt.Sprintf("Resumed session (-r %d)", offset))
	m.syncLayout()
}

func normalizePastedText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return s
}

func (m *Model) cursorByteOffset() int {
	val := m.input.Value()
	if val == "" {
		return 0
	}
	lines := strings.Split(val, "\n")
	curLine := m.input.Line()
	if curLine < 0 {
		curLine = 0
	}
	if curLine > len(lines) {
		curLine = len(lines)
	}
	off := 0
	for i := 0; i < curLine && i < len(lines); i++ {
		off += len(lines[i]) + 1
	}
	if curLine < len(lines) {
		li := m.input.LineInfo()
		lineRunes := []rune(lines[curLine])
		approxRunes := li.StartColumn + li.CharOffset
		if approxRunes < 0 {
			approxRunes = 0
		}
		if approxRunes > len(lineRunes) {
			approxRunes = len(lineRunes)
		}
		off += len(string(lineRunes[:approxRunes]))
	}
	if off > len(val) {
		off = len(val)
	}
	return off
}

type pasteKey struct {
	isImage bool
	count   int
}

func reconcilePastedBlocks(val string, blocks []pasteBlock) []pasteBlock {
	if len(blocks) == 0 {
		return nil
	}
	countsInText := map[pasteKey]int{}
	for _, sm := range pasteTokenRe.FindAllStringSubmatch(val, -1) {
		if sm[1] == "" {
			countsInText[pasteKey{isImage: true}]++
		} else if n, err := strconv.Atoi(sm[1]); err == nil {
			countsInText[pasteKey{count: n}]++
		}
	}
	kept := make([]pasteBlock, 0, len(blocks))
	used := map[pasteKey]int{}
	for _, b := range blocks {
		k := pasteKey{isImage: b.isImage, count: b.count}
		if b.isImage {
			k.count = 0
		}
		if used[k] < countsInText[k] {
			kept = append(kept, b)
			used[k]++
		}
	}
	return kept
}

func (m *Model) insertPasteEntry(label string, blk pasteBlock) {
	m.histIdx = -1
	m.pastedBlocks = reconcilePastedBlocks(m.input.Value(), m.pastedBlocks)

	val := m.input.Value()
	curByte := m.cursorByteOffset()
	before := val[:curByte]
	insertAt := len(pasteTokenRe.FindAllStringIndex(before, -1))
	if insertAt > len(m.pastedBlocks) {
		insertAt = len(m.pastedBlocks)
	}

	m.pastedBlocks = append(m.pastedBlocks, pasteBlock{})
	copy(m.pastedBlocks[insertAt+1:], m.pastedBlocks[insertAt:])
	m.pastedBlocks[insertAt] = blk

	m.input.SetHeight(5)
	m.input.InsertString(label)
	m.updateCompletions()
	m.syncLayout()
}

func (m *Model) insertPastedBlock(pasted string) {
	if pasted == "" {
		return
	}
	count := utf8.RuneCountInString(pasted)
	label := fmt.Sprintf("[%d characters pasted]", count)
	m.insertPasteEntry(label, pasteBlock{count: count, content: pasted})
}

func (m *Model) insertPastedImage(mimeType string, rawBytes []byte) {
	if len(rawBytes) == 0 {
		return
	}
	if mimeType == "" {
		mimeType = "image/png"
	}
	dataURI := fmt.Sprintf("data:%s;base64,%s", mimeType, base64.StdEncoding.EncodeToString(rawBytes))
	m.insertPasteEntry("[image pasted]", pasteBlock{isImage: true, mime: mimeType, content: dataURI})
}

func (m *Model) tryInsertDataImageURI(pasted string) bool {
	trimmed := strings.TrimSpace(pasted)
	mm := pastedDataImgURIRe.FindStringSubmatch(trimmed)
	if len(mm) != 3 {
		return false
	}
	b64 := strings.NewReplacer("\n", "", "\r", "", " ", "").Replace(mm[2])
	dec, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(dec) == 0 {
		return false
	}
	m.insertPastedImage(strings.ToLower(mm[1]), dec)
	return true
}

func expandPastedBlocks(raw string, blocks []pasteBlock) string {
	if len(blocks) == 0 {
		return raw
	}
	locs := pasteTokenRe.FindAllStringSubmatchIndex(raw, -1)
	if len(locs) == 0 {
		return raw
	}

	isSlash := strings.HasPrefix(strings.TrimSpace(raw), "/") && !strings.Contains(raw, "\n")
	used := make([]bool, len(blocks))
	var out strings.Builder
	cursor := 0
	lastResolvedEnd := -1
	lastResolvedWasImage := false
	lastResolvedContent := ""

	for _, loc := range locs {
		start, end := loc[0], loc[1]
		isImg := loc[2] < 0
		n := 0
		if !isImg {
			var err error
			n, err = strconv.Atoi(raw[loc[2]:loc[3]])
			if err != nil {
				continue
			}
		}
		matchedIdx := -1
		for i, b := range blocks {
			if used[i] {
				continue
			}
			if isImg && b.isImage {
				matchedIdx = i
				break
			}
			if !isImg && !b.isImage && b.count == n {
				matchedIdx = i
				break
			}
		}
		if matchedIdx == -1 {
			out.WriteString(raw[cursor:end])
			cursor = end
			lastResolvedEnd = -1
			continue
		}

		used[matchedIdx] = true
		blk := blocks[matchedIdx]
		out.WriteString(raw[cursor:start])
		if lastResolvedEnd == start {
			if blk.isImage || lastResolvedWasImage || (!strings.HasSuffix(lastResolvedContent, "\n") && !strings.HasPrefix(blk.content, "\n")) {
				out.WriteByte('\n')
			}
		}
		if blk.isImage {
			out.WriteString(fmt.Sprintf("[ImageBase64: %s]", blk.content))
		} else if isSlash {
			out.WriteString(blk.content)
		} else {
			label := fmt.Sprintf("[%d characters pasted]", blk.count)
			out.WriteString(fmt.Sprintf("<!-- FEDLITE_PASTE label=%q -->%s<!-- /FEDLITE_PASTE -->", label, blk.content))
		}
		lastResolvedEnd = end
		lastResolvedWasImage = blk.isImage
		lastResolvedContent = blk.content
		cursor = end
	}
	out.WriteString(raw[cursor:])
	return out.String()
}

// --- Helpers ---

func (m *Model) agentMeta(name string) (color, model string) {
	if ag, ok := m.orch.Agents.GetAgent(name); ok {
		return ag.Color, ag.Model
	}
	return "", ""
}

func readGitBranch(ws string) string {
	headPath := filepath.Join(ws, ".git", "HEAD")
	raw, err := os.ReadFile(headPath)
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(raw))
	if strings.HasPrefix(line, "ref: refs/heads/") {
		return strings.TrimPrefix(line, "ref: refs/heads/")
	}
	if len(line) >= 7 {
		return line[:7]
	}
	return ""
}

func shortenHomePath(p string) string {
	h := config.HomeDir()
	if h != "" && strings.HasPrefix(p, h) {
		return "~" + strings.TrimPrefix(p, h)
	}
	return p
}

func friendlyMode(mode react.OperatingMode) string {
	switch mode {
	case react.ModeSafe:
		return "SAFE"
	case react.ModeSemiAuto:
		return "SEMI-AUTO"
	case react.ModeFullAuto:
		return "FULL-AUTO"
	default:
		return string(mode)
	}
}

func normalizeAgentColor(val, fallback string) string {
	s := strings.TrimSpace(val)
	if s == "" {
		if strings.TrimSpace(fallback) != "" {
			return fallback
		}
		return "#00FFFF"
	}
	for _, preset := range agentColorPresets {
		if strings.EqualFold(s, preset.Name) {
			return preset.Hex
		}
	}
	return s
}

func safeColor(c string) string {
	if strings.TrimSpace(c) == "" {
		return "39"
	}
	return c
}

func containsStr(slice []string, s string) bool {
	for _, x := range slice {
		if x == s {
			return true
		}
	}
	return false
}

func removeStr(slice []string, s string) []string {
	out := make([]string, 0, len(slice))
	for _, x := range slice {
		if x != s {
			out = append(out, x)
		}
	}
	return out
}

func (m *Model) resizeActiveHuhForms() {
	_, innerW, innerH := m.huhModalBoxSize()
	if m.agentForm != nil && m.agentForm.form != nil {
		m.agentForm.form.WithWidth(innerW).WithHeight(innerH)
	}
	if m.settingsForm != nil && m.settingsForm.form != nil {
		m.settingsForm.form.WithWidth(innerW).WithHeight(innerH)
	}
}

func (m *Model) updateActiveHuhForm(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m.overlay {
	case overlayAgentForm:
		if m.agentForm == nil || m.agentForm.form == nil {
			m.overlay = overlayNone
			return m, nil
		}
		fModel, cmd := m.agentForm.form.Update(msg)
		if f, ok := fModel.(*huh.Form); ok {
			m.agentForm.form = f
		}
		if m.agentForm.form.State == huh.StateAborted {
			m.agentForm = nil
			m.overlay = overlayNone
			m.pendingInitialPrompt = ""
			m.syncLayout()
			return m, nil
		}
		if m.agentForm.form.State == huh.StateCompleted {
			finishCmd := m.finishAgentForm()
			m.syncLayout()
			return m, tea.Batch(cmd, finishCmd)
		}
		return m, cmd

	case overlaySettingsForm:
		if m.settingsForm == nil || m.settingsForm.form == nil {
			m.overlay = overlayNone
			return m, nil
		}
		fModel, cmd := m.settingsForm.form.Update(msg)
		if f, ok := fModel.(*huh.Form); ok {
			m.settingsForm.form = f
		}
		if m.settingsForm.form.State == huh.StateAborted {
			m.settingsForm = nil
			m.overlay = overlayNone
			m.syncLayout()
			return m, nil
		}
		if m.settingsForm.form.State == huh.StateCompleted {
			finishCmd := m.finishSettingsForm()
			m.syncLayout()
			return m, tea.Batch(cmd, finishCmd)
		}
		return m, cmd
	}
	return m, nil
}

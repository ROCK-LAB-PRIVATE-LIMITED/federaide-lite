package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/rock-lab/fedlite/internal/mcp"
)

type mcpPanel struct {
	editor       textarea.Model
	results      viewport.Model
	team         string
	saved        string
	status       string
	report       string
	showTools    bool
	loaded       bool
	confirmClose bool
	cancel       context.CancelFunc
}

type mcpPanelLoadedMsg struct {
	panel *mcpPanel
	raw   string
	team  string
	tools []mcp.BoundTool
	err   error
}

type mcpPanelDoneMsg struct {
	panel   *mcpPanel
	raw     string
	saved   bool
	refresh bool
	tools   []mcp.BoundTool
	err     error
}

func (m *Model) loadMCPAfterUnlock() tea.Cmd {
	orch := m.orch
	load := func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := orch.InitMCP(ctx, true); err != nil {
			return cmdOutputMsg{title: "MCP", text: "Load failed: " + err.Error()}
		}
		return nil
	}
	if m.pendingInitialPrompt == "" || m.overlay == overlayAgentForm {
		return load
	}
	prompt := m.pendingInitialPrompt
	m.pendingInitialPrompt = ""
	return tea.Sequence(load, func() tea.Msg {
		return initialPromptMsg{prompt: prompt}
	})
}

func (m *Model) openMCPPanel() tea.Cmd {
	editor := textarea.New()
	editor.ShowLineNumbers = true
	editor.Prompt = ""
	editor.CharLimit = 0
	editor.MaxHeight = 0
	editor.FocusedStyle.CursorLine = editor.BlurredStyle.CursorLine
	editor.Cursor.SetMode(cursor.CursorStatic)
	editor.Focus()
	panel := &mcpPanel{editor: editor, results: viewport.New(0, 0), status: "Loading configuration…"}
	m.mcpPanel = panel
	m.overlay = overlayMCP
	m.resizeMCPPanel(m.width, m.height)
	paths, manager := m.orch.Paths, m.orch.MCP
	return func() tea.Msg {
		raw, err := manager.LoadConfigRaw()
		return mcpPanelLoadedMsg{panel: panel, raw: raw, tools: manager.AllTools(), err: err, team: paths.TeamName()}
	}
}

func (m *Model) finishMCPLoad(msg mcpPanelLoadedMsg) {
	panel := m.mcpPanel
	if panel != msg.panel {
		return
	}
	panel.team = msg.team
	panel.report = mcpToolReport(msg.tools)
	panel.updateResults()
	if msg.err != nil {
		panel.status = uiText("load_failed") + msg.err.Error()
		return
	}
	panel.editor.SetValue(msg.raw)
	panel.editor, _ = panel.editor.Update(tea.KeyMsg{Type: tea.KeyCtrlHome})
	panel.saved = panel.editor.Value()
	panel.loaded = true
	panel.status = ""
}

func (m *Model) resizeMCPPanel(w, h int) {
	if panel := m.mcpPanel; panel != nil {
		panel.editor.SetWidth(max(1, w-1))
		panel.editor.SetHeight(max(1, h-6))
		panel.results.Width = max(1, w-1)
		panel.results.Height = max(1, h-6)
		panel.updateResults()
	}
}

func (p *mcpPanel) updateResults() {
	p.results.SetContent(ansi.Hardwrap(p.report, max(1, p.results.Width), true))
}

func (m *Model) handleMCPPanelKey(msg tea.KeyMsg) tea.Cmd {
	panel := m.mcpPanel
	switch msg.String() {
	case "esc":
		if panel.cancel != nil {
			panel.cancel()
			panel.status = uiText("canceling")
			return nil
		}
		if panel.loaded && panel.editor.Value() != panel.saved && !panel.confirmClose {
			panel.status = uiText("unsaved_edits_press_esc_again")
			panel.confirmClose = true
			return nil
		}
		m.mcpPanel, m.overlay = nil, overlayNone
		m.syncLayout()
		return nil

	case "tab":
		panel.confirmClose = false
		panel.showTools = !panel.showTools
		return nil

	case "ctrl+s", "ctrl+r":
		if !panel.loaded || panel.cancel != nil {
			return nil
		}
		panel.confirmClose = false
		return m.saveMCPPanel(msg.String() == "ctrl+r")
	}

	panel.confirmClose = false
	if panel.showTools {
		var cmd tea.Cmd
		panel.results, cmd = panel.results.Update(msg)
		return cmd
	}
	if !panel.loaded || panel.cancel != nil {
		return nil
	}
	var cmd tea.Cmd
	panel.editor, cmd = panel.editor.Update(msg)
	return cmd
}

func (m *Model) saveMCPPanel(refresh bool) tea.Cmd {
	panel := m.mcpPanel
	raw := panel.editor.Value()
	orch := m.orch
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	panel.cancel = cancel
	panel.status = uiText("saving_configuration")
	if refresh {
		panel.status = uiText("saving_and_querying_mcp_servers")
	}
	return func() tea.Msg {
		defer cancel()
		result := mcpPanelDoneMsg{panel: panel, raw: raw, refresh: refresh}
		if ctx.Err() != nil {
			result.err = ctx.Err()
			return result
		}
		if err := orch.MCP.SaveConfigRaw(raw); err != nil {
			result.err = err
			return result
		}
		result.saved = true
		if refresh {
			result.err = orch.InitMCP(ctx, true)
			result.tools = orch.MCP.AllTools()
		}
		return result
	}
}

func (m *Model) finishMCPSave(msg mcpPanelDoneMsg) {
	panel := m.mcpPanel
	if panel != msg.panel {
		return
	}
	panel.cancel = nil
	if !msg.saved {
		panel.status = uiText("save_failed") + msg.err.Error()
		panel.showTools = false
		return
	}
	panel.saved = msg.raw
	panel.status = uiText("saved_ctrl_r_applies_the")
	if msg.refresh {
		panel.report = mcpToolReport(msg.tools)
		panel.status = uiText("saved_and_refreshed")
		if msg.err != nil {
			panel.report = "Refresh issues\n" + msg.err.Error() + "\n\n" + panel.report
			panel.status = uiText("saved_see_refresh_issues_under")
		}
		panel.report = cleanMCPText(panel.report)
		panel.showTools = true
		panel.updateResults()
		panel.results.GotoTop()
	}
}

func (m *Model) renderMCPPanel(w int) string {
	panel := m.mcpPanel
	tab := "JSON"
	var body string
	if panel.showTools {
		tab, body = "Tools", panel.results.View()
	} else {
		body = panel.editor.View()
	}
	title := uiText("mcp") + tab
	if panel.team != "" {
		title += " · " + panel.team
	}
	if panel.loaded && panel.editor.Value() != panel.saved {
		title += " (unsaved)"
	}
	return strings.Join([]string{
		m.rollLine("mcp.title", oneLine(cleanMCPText(title)), w, false), "", body,
		m.rollLine("mcp.status", oneLine(cleanMCPText(panel.status)), w, false),
		"Tab JSON / tools   Esc Close",
		"Ctrl+S Save   Ctrl+R Save + refresh",
	}, "\n")
}

func mcpToolReport(tools []mcp.BoundTool) string {
	if len(tools) == 0 {
		return "No MCP tools loaded. Add a server in JSON, then use Ctrl+R."
	}
	slices.SortFunc(tools, func(a, b mcp.BoundTool) int {
		if a.ServerName != b.ServerName {
			return strings.Compare(a.ServerName, b.ServerName)
		}
		return strings.Compare(a.RemoteName, b.RemoteName)
	})
	var report strings.Builder
	fmt.Fprintf(&report, "%d tools\n", len(tools))
	var server string
	for _, tool := range tools {
		if server != tool.ServerName {
			server = tool.ServerName
			fmt.Fprintf(&report, "\n%s\n", server)
		}
		desc, _, _ := strings.Cut(tool.Description, "\n\nParameters:")
		desc = strings.TrimPrefix(desc, "["+server+" MCP] ")
		fmt.Fprintf(&report, "  %s", tool.RemoteName)
		if desc != "" && desc != tool.RemoteName {
			fmt.Fprintf(&report, " — %s", desc)
		}
		report.WriteByte('\n')
	}
	return cleanMCPText(report.String())
}

func cleanMCPText(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, ansi.Strip(s))
}

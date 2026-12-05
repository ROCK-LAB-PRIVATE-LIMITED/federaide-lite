package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/mesh"
)

type manageableTool struct {
	id, label, description string
	alwaysSafe             bool
}

var externalBuiltinTools = []manageableTool{
	{id: "dispatch_subagent", label: "dispatch_subagent", description: "Run a task in a private context and return its report", alwaysSafe: true},
	{id: "read", label: "read", description: "Read workspace files, folders, and media"},
	{id: "search_web", label: "search_web", description: "Search the web", alwaysSafe: true},
	{id: "fetch_url", label: "fetch_url", description: "Fetch web pages"},
	{id: "save_file", label: "save_file", description: "Create or overwrite workspace files"},
	{id: "edit_file", label: "edit_file", description: "Edit workspace files"},
	{id: "renderpdf", label: "renderpdf", description: "Render Markdown to PDF"},
	{id: "run_terminal_command", label: "run_terminal_command", description: "Run and resume terminal commands"},
}

func (m *Model) manageableTools() []manageableTool {
	items := slices.Clone(externalBuiltinTools)
	if len(mesh.PeerTeamNames(m.orch.Paths, "")) > 0 {
		items = append(items, manageableTool{id: "send_team_dispatch", label: "send_team_dispatch", description: "Send a message to another team on the relay", alwaysSafe: true})
	}
	for _, tool := range m.orch.MCP.AllTools() {
		items = append(items, manageableTool{
			id: tool.Name, label: cleanMCPText(tool.ServerName + " / " + tool.RemoteName), description: tool.ServerName + " MCP",
		})
	}
	return items
}

type toolPicker struct {
	team       string
	agent      string
	items      []manageableTool
	draft      config.AgentConfig
	changed    map[string]config.ToolPermission
	allChanged bool
	saving     bool
	cursor     int
	offset     int
}

type toolPickerSavedMsg struct {
	picker *toolPicker
	err    error
}

func (m *Model) openToolPicker() {
	agent := m.orch.ActiveAgent()
	m.toolPicker = &toolPicker{
		team: m.orch.Paths.TeamDir(), agent: agent.Name, items: m.manageableTools(),
		draft: agent, changed: make(map[string]config.ToolPermission),
	}
	m.overlay = overlayTools
	m.syncLayout()
}

func (m *Model) handleToolPickerKey(msg tea.KeyMsg) tea.Cmd {
	p := m.toolPicker
	if p.saving {
		return nil
	}
	rows := max(1, m.height-7)
	switch msg.String() {
	case "esc":
		m.toolPicker, m.overlay = nil, overlayNone
		m.syncLayout()
		return nil
	case "up", "k":
		p.cursor = max(0, p.cursor-1)
	case "down", "j":
		p.cursor = min(len(p.items)-1, p.cursor+1)
	case "pgup":
		p.cursor = max(0, p.cursor-rows)
	case "pgdown":
		p.cursor = min(len(p.items)-1, p.cursor+rows)
	case "a":
		p.draft.DisableAllTools = !p.draft.DisableAllTools
		p.allChanged = !p.allChanged
	case " ", "enter", "d":
		item := p.items[p.cursor]
		current := p.draft.ConfiguredToolPermission(item.id)
		var next config.ToolPermission
		if msg.String() == "d" || item.alwaysSafe {
			next = config.ToolDisabled
			if current == config.ToolDisabled {
				next = config.ToolDefault
			}
		} else if current == config.ToolSafe {
			next = config.ToolDefault
		} else {
			next = config.ToolSafe
		}
		p.draft.SetToolPermission(item.id, next)
		p.changed[item.id] = next
	case "ctrl+s":
		return m.saveToolPicker()
	}
	if p.cursor < p.offset {
		p.offset = p.cursor
	} else if p.cursor >= p.offset+rows {
		p.offset = p.cursor - rows + 1
	}
	return nil
}

func (m *Model) saveToolPicker() tea.Cmd {
	p := m.toolPicker
	p.saving = true
	orch := m.orch
	return func() tea.Msg {
		agent, ok := orch.Agents.GetAgent(p.agent)
		if !ok || p.team != orch.Paths.TeamDir() {
			return toolPickerSavedMsg{picker: p, err: fmt.Errorf("agent or team changed. Reopen /tools")}
		}
		if p.allChanged {
			agent.DisableAllTools = p.draft.DisableAllTools
		}
		for name, permission := range p.changed {
			agent.SetToolPermission(name, permission)
		}
		var err error
		if len(p.changed) > 0 || p.allChanged {
			err = orch.Agents.SaveAgent(agent)
		}
		return toolPickerSavedMsg{picker: p, err: err}
	}
}

func (m *Model) finishToolPickerSave(msg toolPickerSavedMsg) tea.Cmd {
	if m.toolPicker != msg.picker {
		return nil
	}
	if msg.err != nil {
		m.toolPicker.saving = false
		return m.showToast(toastError, uiText("could_not_save_tools")+msg.err.Error())
	}
	m.toolPicker, m.overlay = nil, overlayNone
	m.refreshPromptAndSuggestions()
	m.syncLayout()
	return m.showToast(toastSuccess, uiText("tool_permissions_saved_for")+msg.picker.agent)
}

func (m *Model) renderToolPicker(w, h int) string {
	p := m.toolPicker
	global := "Disable all tools [A]: off"
	if p.draft.DisableAllTools {
		global = m.sty.ToolError.Render(uiText("disable_all_tools_a_on"))
	}
	rows := max(1, h-7)
	start := min(p.offset, p.cursor)
	if p.cursor >= start+rows {
		start = p.cursor - rows + 1
	}
	lines := []string{"Tools · " + cleanMCPText(p.agent), global, ""}
	for index, item := range p.items[start:min(len(p.items), start+rows)] {
		pointer := "  "
		if index+start == p.cursor {
			pointer = "> "
		}
		permission := p.draft.ToolPermission(item.id)
		mark := m.sty.DialogHint.Render("·")
		if permission == config.ToolDisabled {
			mark = m.sty.ToolError.Bold(true).Render("✗")
		} else if item.alwaysSafe || permission == config.ToolSafe {
			mark = m.sty.ToolSuccess.Bold(true).Render("✓")
		}
		prefix := pointer + mark + " "
		label := item.label
		if index+start == p.cursor {
			label = m.rollLine("tools.selected", label, w-lipgloss.Width(prefix), false)
		}
		lines = append(lines, prefix+label)
	}
	saveHint := "Ctrl+S Save   Esc Cancel"
	if p.saving {
		saveHint = "Saving…"
	}
	lines = append(lines, "", "✓ Safe   · Armed modes   ✗ Disabled",
		m.rollLine("tools.shortcuts", uiText("move_space_safe_d_disable"), w, false), saveHint)
	for i, line := range lines {
		lines[i] = TruncateANSI(line, w, "…")
	}
	return strings.Join(lines, "\n")
}

package tui

import (
	"errors"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/mesh"
)

type manageableTool struct {
	id, label  string
	alwaysSafe bool
}

var externalBuiltinTools = []manageableTool{
	{id: "dispatch_subagent", label: "dispatch_subagent", alwaysSafe: true},
	{id: "read", label: "read"},
	{id: "search_web", label: "search_web", alwaysSafe: true},
	{id: "fetch_url", label: "fetch_url"},
	{id: "save_file", label: "save_file"},
	{id: "edit_file", label: "edit_file"},
	{id: "renderpdf", label: "renderpdf"},
	{id: "run_terminal_command", label: "run_terminal_command"},
	{id: "resume_terminal_command", label: "resume_terminal_command"},
	{id: "background_terminal_job", label: "background_terminal_job"},
	{id: "resume_background_terminal", label: "resume_background_terminal"},
}

func (m *Model) manageableTools() []manageableTool {
	items := append(slices.Clone(externalBuiltinTools), manageableTool{
		id: "searchcommonsweskills", label: uiText("common_swe_skills_label"), alwaysSafe: true,
	})
	if len(mesh.PeerTeamNames(m.orch.Paths, "")) > 0 {
		items = append(items, manageableTool{id: "send_team_dispatch", label: "send_team_dispatch", alwaysSafe: true})
	}
	for _, tool := range m.orch.MCP.AllTools() {
		items = append(items, manageableTool{
			id: tool.Name, label: cleanMCPText(tool.ServerName + " / " + tool.RemoteName),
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
			return toolPickerSavedMsg{picker: p, err: errors.New(uiText("agent_or_team_changed_reopen_tools"))}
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
	global := uiText("disable_all_tools_a_off")
	if p.draft.DisableAllTools {
		global = m.sty.ToolError.Render(uiText("disable_all_tools_a_on"))
	}
	rows := max(1, h-7)
	start := min(p.offset, p.cursor)
	if p.cursor >= start+rows {
		start = p.cursor - rows + 1
	}
	lines := []string{uiText("tool_picker_title") + cleanMCPText(p.agent), global, ""}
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
	saveHint := uiText("ctrl_s_save_esc_cancel")
	if p.saving {
		saveHint = uiText("saving")
	}
	lines = append(lines, "", uiText("tool_picker_legend"),
		m.rollLine("tools.shortcuts", uiText("move_space_safe_d_disable"), w, false), saveHint)
	for i, line := range lines {
		lines[i] = TruncateANSI(line, w, "…")
	}
	return strings.Join(lines, "\n")
}

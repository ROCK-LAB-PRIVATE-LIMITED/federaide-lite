package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/rock-lab/fedlite/internal/config"
)

func TestMCPEditorSelectPasteHistoryAndScroll(t *testing.T) {
	raw := strings.Repeat("long original line ", 4) + strings.Repeat("\nrow", 20)
	editor := &ideScreen{ctx: context.Background()}
	panel := &mcpPanel{editor: editor, results: viewport.New(25, 8)}
	m := &Model{mcpPanel: panel, width: 25, height: 14, sty: LoadTheme("kitt")}
	m.finishMCPLoad(mcpPanelLoadedMsg{panel: panel, raw: raw})
	m.handleMCPMouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown, Ctrl: true})
	if editor.buffer.left == 0 {
		t.Fatal("Ctrl+wheel did not scroll the editor horizontally")
	}
	m.handleMCPMouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
	if editor.buffer.top.line == 0 {
		t.Fatal("wheel did not scroll the editor vertically")
	}
	m.handleMCPPanelKey(tea.KeyMsg{Type: tea.KeyCtrlA})
	if sel := editor.buffer.selection(); sel == nil || editor.buffer.textRange(sel.start, sel.end) != raw {
		t.Fatal("Ctrl+A did not select the config")
	}
	m.finishIDEClipboard(ideClipboardMsg{screen: editor, paste: true, text: "{}"})
	if got := editor.buffer.fileText(); got != "{}" {
		t.Fatalf("paste did not replace selection: %q", got)
	}
	m.handleMCPPanelKey(tea.KeyMsg{Type: tea.KeyCtrlZ})
	if editor.buffer.fileText() != raw {
		t.Fatal("Undo did not restore the config")
	}
	m.handleMCPPanelKey(tea.KeyMsg{Type: tea.KeyCtrlY})
	if editor.buffer.fileText() != "{}" {
		t.Fatal("Redo did not restore the paste")
	}
}

func TestMCPToolPickerExpandsAndTogglesOneServer(t *testing.T) {
	one, two, other := "mcp_test_one", "mcp_test_two", "mcp_other_tool"
	p := &toolPicker{items: []manageableTool{
		{label: "server", group: []manageableTool{{id: one}, {id: two}}},
		{label: "other", group: []manageableTool{{id: other}}},
	}, changed: make(map[string]config.ToolPermission)}
	m := &Model{toolPicker: p, height: 16}
	p.setPermission(other, config.ToolSafe)
	m.handleToolPickerKey(tea.KeyMsg{Type: tea.KeyEnter})
	if len(p.items) != 4 || p.items[1].id != one {
		t.Fatal("server did not expand")
	}
	m.handleToolPickerKey(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")})
	if p.draft.ToolPermission(one) != config.ToolDefault || p.draft.ToolPermission(two) != config.ToolDefault {
		t.Fatal("server toggle did not enable its tools")
	}
	m.handleToolPickerKey(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")})
	if p.draft.ToolPermission(one) != config.ToolDisabled || p.draft.ToolPermission(two) != config.ToolDisabled ||
		p.draft.ToolPermission(other) != config.ToolSafe {
		t.Fatal("toggle affected the wrong server")
	}
	m.handleToolPickerKey(tea.KeyMsg{Type: tea.KeyLeft})
	if len(p.items) != 2 {
		t.Fatal("server did not collapse")
	}
}

func TestIPhoneToolReportsStayAheadOfTheCurrentReply(t *testing.T) {
	old := iphoneMode.Load()
	iphoneMode.Store(true)
	t.Cleanup(func() { iphoneMode.Store(old) })
	m := &Model{agentTurns: map[string]*agentTurnState{"Rita": {}}}
	previous, current, other := &AIMsgItem{}, &AIMsgItem{}, &AIMsgItem{}
	report, second := &ToolCallItem{}, &ToolCallItem{}
	m.items = append(m.items, previous)
	m.appendAIItem("Rita", current)
	m.appendAIItem("Gary", other)
	m.appendToolItem("Rita", report)
	m.appendToolItem("Rita", second)
	want := []ChatItem{previous, report, second, current, other}
	for index, item := range want {
		if m.items[index] != item {
			t.Fatalf("unexpected report order at position %d", index)
		}
	}
}

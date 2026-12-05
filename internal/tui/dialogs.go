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
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/rock-lab/fedlite/internal/config"
)

// --- Overlay Pickers (Themes, Agents, Sessions) ---

type overlayKind int

const (
	overlayNone overlayKind = iota
	overlayTheme
	overlayAgents
	overlaySessions
	overlayInnerLife
	overlayAgentForm
	overlaySettingsForm
	overlayHighlight
	overlayMCP
	overlayTools
	overlayIDE
)

type SessionEntry struct {
	SessionID string
	Title     string
	Agent     string
	FilePath  string
	ModTime   string
	IsNoMem   bool
}

func LoadSessionEntries(paths *config.Paths) []SessionEntry {
	nameMap := map[string]string{}
	if raw, err := os.ReadFile(filepath.Join(paths.TeamDir(), "session_names.json")); err == nil {
		_ = json.Unmarshal(raw, &nameMap)
	}

	var entries []SessionEntry
	type rawStat struct {
		entry SessionEntry
		unix  int64
	}
	var all []rawStat

	for _, pair := range []struct {
		dir   string
		noMem bool
	}{
		{paths.SessionsDir(), false},
		{paths.NoMemSessionsDir(), true},
	} {
		files, err := os.ReadDir(pair.dir)
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") {
				continue
			}
			info, err := f.Info()
			if err != nil {
				continue
			}
			base := strings.TrimSuffix(f.Name(), ".json")
			parts := strings.Split(base, "_")
			if len(parts) < 3 {
				continue
			}
			var sid, ag string
			if len(parts) >= 4 && parts[1] == "nomem" {
				sid = strings.Join(parts[:3], "_")
				ag = strings.Join(parts[3:], " ")
			} else {
				sid = strings.Join(parts[:2], "_")
				ag = strings.Join(parts[2:], " ")
			}
			title := nameMap[sid]
			if title == "" {
				title = sid
			}
			if pair.noMem {
				title += " [nomem]"
			}
			all = append(all, rawStat{
				entry: SessionEntry{
					SessionID: sid,
					Title:     title,
					Agent:     ag,
					FilePath:  filepath.Join(pair.dir, f.Name()),
					ModTime:   info.ModTime().Format("Jan 02 15:04"),
					IsNoMem:   pair.noMem,
				},
				unix: info.ModTime().Unix(),
			})
		}
	}

	sort.Slice(all, func(i, j int) bool {
		return all[i].unix > all[j].unix
	})
	for _, a := range all {
		entries = append(entries, a.entry)
	}
	return entries
}

func (m *Model) renderOverlayModal(title, subtitle string, rows []string, cursor int, footer string, maxW, maxH int) string {
	sty := m.sty
	w := minInt(maxInt(8, maxW-2), 78)
	if maxW >= 54 {
		w = minInt(maxW-8, 78)
	}
	innerW := maxInt(1, w-6)
	hdr := TruncateANSI(
		RenderGradient(title, sty.Palette.Primary, sty.Palette.Secondary)+" "+
			RenderGradient("╱╱╱", sty.Palette.Secondary, sty.Palette.Accent),
		innerW, "…",
	)
	var parts []string
	parts = append(parts, hdr)
	subH := 0
	if subtitle != "" {
		sub := sty.DialogHint.Width(innerW).Render(subtitle)
		subH = len(strings.Split(sub, "\n"))
		parts = append(parts, sub)
	}
	parts = append(parts, sty.Divider.Render(strings.Repeat("─", innerW)))

	footerRendered := sty.DialogHint.Render(m.rollLine("modal.shortcuts", footer, innerW, false))
	footerH := len(strings.Split(footerRendered, "\n"))
	maxRows := maxInt(3, maxH-(7+subH+footerH))
	start := 0
	if cursor >= maxRows {
		start = cursor - maxRows + 1
	}
	end := minInt(len(rows), start+maxRows)
	for i := start; i < end; i++ {
		if i == cursor {
			line := m.rollLine("modal.selected", rows[i], innerW-2, false)
			parts = append(parts, sty.PopupSelected.Width(innerW).Render("› "+line))
		} else {
			line := TruncateANSI(rows[i], innerW-2, "…")
			parts = append(parts, sty.PopupNormal.Width(innerW).Render("  "+line))
		}
	}
	if len(rows) == 0 {
		parts = append(parts, sty.DialogHint.Render("  (no items found)"))
	}
	parts = append(parts, sty.Divider.Render(strings.Repeat("─", innerW)))
	parts = append(parts, footerRendered)
	return sty.DialogBox.Width(w).Render(strings.Join(parts, "\n"))
}

// --- Inline Interactive Cards (Confirm, Clarify, Dispatch, Unlock, Setup, Settings) ---

func renderConfirmCard(sty Styles, req confirmReqMsg, width int) string {
	w := minInt(maxInt(24, width-4), 106)
	hdr := sty.ToastWarn.Render("APPROVAL REQUIRED") + " " +
		sty.ToolName.Render(req.agent+" → "+PrettyToolName(req.toolName))

	var preview string
	switch req.toolName {
	case "edit_file":
		fp, _ := req.args["filepath"].(string)
		s, _ := req.args["search"].(string)
		r, _ := req.args["replace"].(string)
		preview = sty.DialogHint.Render("File: "+fp) + "\n" + RenderDiff(sty, s, r, w-6, false)
	case "save_file":
		fp, _ := req.args["filepath"].(string)
		c, _ := req.args["content"].(string)
		preview = sty.DialogHint.Render("File: "+fp) + "\n" + RenderCodePreview(sty, fp, c, w-6, 8, false)
	case "read":
		p, _ := req.args["path"].(string)
		if p == "" {
			p = "."
		}
		preview = sty.DialogHint.Render("Path: " + p)
	case "renderpdf":
		outP, _ := req.args["output_path"].(string)
		mdP, _ := req.args["markdown_path"].(string)
		mdTxt, _ := req.args["markdown"].(string)
		if outP == "" {
			outP = "(default in workspace)"
		}
		if mdP != "" {
			preview = sty.DialogHint.Render("Output: " + outP + "  •  Source: " + mdP)
		} else {
			preview = sty.DialogHint.Render("Output: "+outP) + "\n" + RenderCodePreview(sty, "doc.md", mdTxt, w-6, 8, false)
		}
	case "run_terminal_command":
		cmd, _ := req.args["command"].(string)
		preview = RenderCodePreview(sty, "cmd.sh", cmd, w-6, 6, false)
	default:
		b, _ := json.MarshalIndent(req.args, "", "  ")
		preview = RenderCodePreview(sty, "args.json", string(b), w-6, 8, false)
	}

	hint := sty.DialogHint.Render("Type 'y' to allow, 'n' to deny, or enter feedback to instruct the agent.")
	return sty.DialogBox.
		BorderForeground(lipgloss.Color(sty.Palette.Warning)).
		Width(w).
		Render(hdr + "\n\n" + preview + "\n\n" + hint)
}

func (m *Model) renderClarifyCard(req clarifyReqMsg, selectedIdx int, typed string, width int) string {
	sty := m.sty
	w := minInt(maxInt(24, width-4), 96)
	hdr := sty.ToastInfo.Render("CLARIFICATION") + " " + sty.DialogTitle.Render(req.agent+" asks:")

	var body []string
	body = append(body, hdr)
	if len(req.options) > 0 {
		body = append(body, "")
		for i, opt := range req.options {
			mark := lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgMostSubtle)).Render("○")
			txtStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgSubtle))
			if typed == "" && i == selectedIdx {
				mark = lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.Secondary)).Bold(true).Render("◉")
				txtStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgBase)).Bold(true)
			}
			prefix := fmt.Sprintf("  %s %d) ", mark, i+1)
			opt = oneLine(opt)
			available := max(1, w-4-lipgloss.Width(prefix))
			if typed == "" && i == selectedIdx {
				opt = m.rollLine("clarify.selected", opt, available, false)
			} else {
				opt = TruncateANSI(opt, available, "…")
			}
			body = append(body, prefix+txtStyle.Render(opt))
		}
		body = append(body, "", sty.DialogHint.Render("Use ↑/↓ + Enter to pick an option, or type a custom response."))
	} else {
		body = append(body, "", sty.DialogHint.Render("Type your response and press Enter."))
	}
	return sty.DialogBox.
		BorderForeground(lipgloss.Color(sty.Palette.Info)).
		Width(w).
		Render(strings.Join(body, "\n"))
}

func renderDispatchCard(sty Styles, req dispatchReqMsg, width int) string {
	w := minInt(maxInt(24, width-4), 96)
	hdr := sty.ToastInfo.Render("INCOMING TEAM DISPATCH") + " " + sty.DialogTitle.Render("from Team "+req.sender)
	att := "No attachments"
	if len(req.attachments) > 0 {
		att = fmt.Sprintf("Attachments (%d): %s", len(req.attachments), strings.Join(req.attachments, ", "))
	}
	hint := sty.DialogHint.Render("Press Enter or 'y' to accept & run, 'n' to dismiss (files preserved in .inbox_artifacts).")
	return sty.DialogBox.
		BorderForeground(lipgloss.Color(sty.Palette.Accent)).
		Width(w).
		Render(hdr + "\n\n" + RenderMarkdown(sty, req.instruction, w-6) + "\n\n" + sty.DialogHint.Render(att) + "\n" + hint)
}

func renderTerminalInputCard(sty Styles, req termInputReqMsg, width int) string {
	w := minInt(maxInt(24, width-4), 100)
	badge := sty.ToastInfo.Render("TERMINAL INPUT")
	borderCol := sty.Palette.Info
	hint := "Enter: send to terminal (empty Enter sends newline)  •  Tab: defer to agent  •  Esc: cancel"
	if req.isSecret {
		badge = sty.ToastWarn.Render("TERMINAL PASSWORD")
		borderCol = sty.Palette.Warning
		hint = "Hidden entry — sent directly to PTY, NEVER shared with agent  •  Tab: defer to agent  •  Esc: cancel"
	}
	hdr := badge + "  " + sty.ToolName.Render(req.agent+" → "+req.command) + " " + sty.DialogHint.Render("["+req.sessionID+"]")
	preview := RenderCodePreview(sty, "pty.txt", req.prompt, w-6, 8, false)
	return sty.DialogBox.
		BorderForeground(lipgloss.Color(borderCol)).
		Width(w).
		Render(hdr + "\n\n" + preview + "\n\n" + sty.DialogHint.Render(hint))
}

func renderUnlockCard(sty Styles, width int) string {
	w := minInt(maxInt(24, width-4), 84)
	innerW := maxInt(16, w-6)
	hdr := TruncateANSI(sty.ToastWarn.Render("KEYSTORE LOCKED")+" "+sty.DialogTitle.Render("Master Password Required"), innerW, "…")
	msg := "Enter your master password to unlock API keys & team secrets.\nOr type 'reset:<new_password>' to initialize a fresh encrypted keystore."
	return sty.DialogBox.
		BorderForeground(lipgloss.Color(sty.Palette.Warning)).
		Width(w).
		Render(hdr + "\n\n" + sty.DialogHint.Width(innerW).Render(msg))
}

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
	"strings"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/lipgloss"
)

type ToolStatus int

const (
	ToolStatusQueued ToolStatus = iota
	ToolStatusRunning
	ToolStatusAwaitingPermission
	ToolStatusSuccess
	ToolStatusError
	ToolStatusCanceled
)

type ChatItem interface {
	Render(sty Styles, width int, expanded bool) string
	IsSpinning() bool
	Advance() bool
	Restyle(sty Styles)
}

var (
	chatWidthPct     atomic.Int64
	chatAlignmentVal atomic.Value
)

func SetChatAlignment(mode string) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "user_right", "agents_right", "both_left", "both_right":
		chatAlignmentVal.Store(strings.ToLower(strings.TrimSpace(mode)))
	default:
		chatAlignmentVal.Store("user_right")
	}
}

func GetChatAlignment() string {
	if v, ok := chatAlignmentVal.Load().(string); ok && v != "" {
		return v
	}
	return "user_right"
}

func isUserRightAligned() bool {
	a := GetChatAlignment()
	return a == "user_right" || a == "both_right"
}

func isAgentRightAligned() bool {
	a := GetChatAlignment()
	return a == "agents_right" || a == "both_right"
}

func SetChatWidthPercent(pct int) {
	if pct <= 0 {
		pct = 80
	}
	if pct < 20 {
		pct = 20
	}
	if pct > 100 {
		pct = 100
	}
	chatWidthPct.Store(int64(pct))
}

func GetChatWidthPercent() int {
	p := int(chatWidthPct.Load())
	if p <= 0 {
		return 80
	}
	return p
}

func capChatWidth(totalWidth int) int {
	pct := GetChatWidthPercent()
	w := (totalWidth * pct) / 100
	if w > totalWidth {
		w = totalWidth
	}
	if w < 24 {
		w = minInt(24, totalWidth)
	}
	return w
}

func formatDur(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	m := int(d.Minutes())
	s := int(d.Seconds()) % 60
	return fmt.Sprintf("%dm%02ds", m, s)
}

func prefixBorderLines(rendered, bar string) string {
	lines := strings.Split(rendered, "\n")
	for i, l := range lines {
		lines[i] = bar + l
	}
	return strings.Join(lines, "\n")
}

func alignDivision(rendered, bar string, onRight bool, cw, totalWidth int) string {
	if !onRight {
		return prefixBorderLines(rendered, bar)
	}
	barW := lipgloss.Width(bar)
	divInnerW := maxInt(1, cw-barW)
	leftMargin := maxInt(0, totalWidth-cw)
	marginPad := strings.Repeat(" ", leftMargin)
	lines := strings.Split(rendered, "\n")
	for i, l := range lines {
		lw := lipgloss.Width(l)
		rightPad := maxInt(0, divInnerW-lw)
		lines[i] = marginPad + l + strings.Repeat(" ", rightPad) + bar
	}
	return strings.Join(lines, "\n")
}

func shiftBlockRight(rendered string, cw, totalWidth int) string {
	leftMargin := maxInt(0, totalWidth-cw)
	if leftMargin == 0 {
		return rendered
	}
	pad := strings.Repeat(" ", leftMargin)
	lines := strings.Split(rendered, "\n")
	for i, l := range lines {
		lines[i] = pad + l
	}
	return strings.Join(lines, "\n")
}

// --- User Message Item ---

type UserMsgItem struct {
	Author    string
	Color     string
	Text      string
	Timestamp time.Time

	cachedOut   string
	cachedWidth int
	cachedTheme string
	cachedAlign string
	cachedPct   int
}

func (u *UserMsgItem) IsSpinning() bool { return false }
func (u *UserMsgItem) Advance() bool    { return false }
func (u *UserMsgItem) Restyle(_ Styles) { u.cachedOut = "" }
func (u *UserMsgItem) Render(sty Styles, width int, _ bool) string {
	align := GetChatAlignment()
	pct := GetChatWidthPercent()
	if u.cachedOut != "" && u.cachedWidth == width && u.cachedTheme == sty.ThemeName && u.cachedAlign == align && u.cachedPct == pct {
		return u.cachedOut
	}
	cw := capChatWidth(width)
	onRight := isUserRightAligned()
	accent := u.Color
	if accent == "" {
		accent = sty.Palette.Primary
	}
	ink := ContrastInk(accent, sty.Palette.OnPrimary, sty.Palette.FgBase)

	pill := lipgloss.NewStyle().
		Background(lipgloss.Color(accent)).
		Foreground(lipgloss.Color(ink)).
		Padding(0, 1).
		Bold(true).
		Render(u.Author)
	tsPart := ""
	if !u.Timestamp.IsZero() {
		tsPart = " " + lipgloss.NewStyle().Foreground(lipgloss.Color(accent)).Render(u.Timestamp.Format("15:04:05"))
	}
	ruleLen := maxInt(4, cw-lipgloss.Width(pill)-lipgloss.Width(tsPart)-5)
	rule := lipgloss.NewStyle().Foreground(lipgloss.Color(accent)).Render(strings.Repeat("─", ruleLen))

	bodyW := maxInt(16, cw-4)
	body := lipgloss.NewStyle().
		Foreground(lipgloss.Color(sty.Palette.FgBase)).
		Bold(true).
		Width(bodyW).
		Render(u.Text)

	var out string
	if onRight {
		hdr := rule + tsPart + " " + pill
		bar := lipgloss.NewStyle().Foreground(lipgloss.Color(accent)).Bold(true).Render(" ┃")
		out = alignDivision(hdr+"\n"+body, bar, true, cw, width)
	} else {
		hdr := pill + tsPart + " " + rule
		bar := lipgloss.NewStyle().Foreground(lipgloss.Color(accent)).Bold(true).Render("┃ ")
		out = alignDivision(hdr+"\n"+body, bar, false, cw, width)
	}
	u.cachedOut = out
	u.cachedWidth = width
	u.cachedTheme = sty.ThemeName
	u.cachedAlign = align
	u.cachedPct = pct
	return out
}

// --- AI Message Item ---

type AIMsgItem struct {
	AgentName     string
	AgentColor    string
	ModelName     string
	Thinking      string
	Content       string
	Streaming     bool
	StartedAt     time.Time
	FinishedAt    time.Time
	TurnStartedAt time.Time
	WaitDuration  time.Duration
	ToolDuration  time.Duration
	ToolCount     int
	ThinkAnim     *Anim
	GenAnim       *Anim

	pendingContent string

	cachedThinkSrc   string
	cachedThinkOut   string
	cachedThinkW     int
	cachedThinkTheme string
	cachedThinkExp   bool

	cachedBodySrc   string
	cachedBodyOut   string
	cachedBodyW     int
	cachedBodyTheme string

	cachedFinalOut   string
	cachedFinalW     int
	cachedFinalTheme string
	cachedFinalExp   bool
	cachedFinalAlign string
	cachedFinalPct   int
}

func NewAIMsgItem(sty Styles, agentName, agentColor, modelName string) *AIMsgItem {
	item := &AIMsgItem{
		AgentName:  agentName,
		AgentColor: agentColor,
		ModelName:  modelName,
		Streaming:  true,
		StartedAt:  time.Now(),
	}
	timerFn := func() string {
		if !item.Streaming || item.StartedAt.IsZero() {
			return ""
		}
		return formatDur(time.Since(item.StartedAt))
	}
	item.ThinkAnim = NewAnim(AnimSettings{
		ID:          "think-" + agentName + "-" + fmt.Sprintf("%d", item.StartedAt.UnixNano()),
		Label:       "Thinking",
		LabelColor:  sty.Palette.FgMoreSubtle,
		GradColorA:  sty.Palette.Primary,
		GradColorB:  sty.Palette.Secondary,
		Suffix:      timerFn,
		SuffixColor: sty.Palette.FgMostSubtle,
	})
	item.GenAnim = NewAnim(AnimSettings{
		ID:          "gen-" + agentName + "-" + fmt.Sprintf("%d", item.StartedAt.UnixNano()),
		Label:       "Responding",
		LabelColor:  sty.Palette.FgSubtle,
		GradColorA:  sty.Palette.Primary,
		GradColorB:  sty.Palette.Accent,
		Suffix:      timerFn,
		SuffixColor: sty.Palette.FgMostSubtle,
	})
	return item
}

func (a *AIMsgItem) IsSpinning() bool {
	return a.Streaming
}

func (a *AIMsgItem) Advance() bool {
	if !a.Streaming {
		return false
	}
	c1 := a.ThinkAnim.Advance()
	c2 := a.GenAnim.Advance()
	return c1 || c2
}

func (a *AIMsgItem) Restyle(sty Styles) {
	a.cachedThinkOut = ""
	a.cachedBodyOut = ""
	a.cachedFinalOut = ""
	if a.ThinkAnim != nil {
		a.ThinkAnim.SetColors(sty.Palette.FgMoreSubtle, sty.Palette.Primary, sty.Palette.Secondary, sty.Palette.FgMostSubtle)
	}
	if a.GenAnim != nil {
		a.GenAnim.SetColors(sty.Palette.FgSubtle, sty.Palette.Primary, sty.Palette.Accent, sty.Palette.FgMostSubtle)
	}
}

func (a *AIMsgItem) Render(sty Styles, width int, expanded bool) string {
	align := GetChatAlignment()
	pct := GetChatWidthPercent()
	if !a.Streaming && a.cachedFinalOut != "" &&
		a.cachedFinalW == width && a.cachedFinalTheme == sty.ThemeName &&
		a.cachedFinalExp == expanded && a.cachedFinalAlign == align && a.cachedFinalPct == pct &&
		a.cachedThinkSrc == a.Thinking && a.cachedBodySrc == a.Content {
		return a.cachedFinalOut
	}
	cw := capChatWidth(width)
	c := safeColor(a.AgentColor)
	if c == "39" {
		c = sty.Palette.Success
	}
	onRight := isAgentRightAligned()
	ink := ContrastInk(c, sty.Palette.OnPrimary, sty.Palette.FgBase)
	agPill := lipgloss.NewStyle().Background(lipgloss.Color(c)).Foreground(lipgloss.Color(ink)).Padding(0, 1).Bold(true).Render(a.AgentName)
	ruleLen := maxInt(4, cw-lipgloss.Width(agPill)-5)
	rule := lipgloss.NewStyle().Foreground(lipgloss.Color(c)).Render(strings.Repeat("─", ruleLen))
	var bar, agBadge string
	if onRight {
		bar = lipgloss.NewStyle().Foreground(lipgloss.Color(c)).Bold(true).Render(" ┃")
		agBadge = rule + " " + agPill
	} else {
		bar = lipgloss.NewStyle().Foreground(lipgloss.Color(c)).Bold(true).Render("┃ ")
		agBadge = agPill + " " + rule
	}

	var parts []string
	parts = append(parts, agBadge)

	if strings.TrimSpace(a.Thinking) != "" {
		thinkW := maxInt(16, cw-6)
		if a.cachedThinkOut == "" || a.cachedThinkSrc != a.Thinking || a.cachedThinkW != thinkW || a.cachedThinkTheme != sty.ThemeName || a.cachedThinkExp != expanded {
			renderedThink := RenderQuietMarkdown(sty, strings.TrimSpace(a.Thinking), thinkW)
			tLines := strings.Split(renderedThink, "\n")
			if !expanded && len(tLines) > 8 {
				hidden := len(tLines) - 8
				tLines = append(tLines[len(tLines)-8:], sty.ThinkingLabel.Render(fmt.Sprintf("… (%d earlier thinking lines hidden — ctrl+e to expand)", hidden)))
			}
			thinkBar := lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgMostSubtle)).Render("┆ ")
			a.cachedThinkOut = prefixBorderLines(strings.Join(tLines, "\n"), thinkBar)
			a.cachedThinkSrc = a.Thinking
			a.cachedThinkW = thinkW
			a.cachedThinkTheme = sty.ThemeName
			a.cachedThinkExp = expanded
		}
		parts = append(parts, a.cachedThinkOut)
		if a.Streaming && strings.TrimSpace(a.Content) == "" {
			parts = append(parts, a.ThinkAnim.Render())
		}
	}

	if strings.TrimSpace(a.Content) != "" {
		bodyW := maxInt(16, cw-4)
		if a.cachedBodyOut == "" || a.cachedBodySrc != a.Content || a.cachedBodyW != bodyW || a.cachedBodyTheme != sty.ThemeName {
			a.cachedBodyOut = RenderMarkdown(sty, a.Content, bodyW)
			a.cachedBodySrc = a.Content
			a.cachedBodyW = bodyW
			a.cachedBodyTheme = sty.ThemeName
		}
		parts = append(parts, a.cachedBodyOut)
	} else if a.Streaming && strings.TrimSpace(a.Thinking) == "" {
		parts = append(parts, a.GenAnim.Render())
	}

	if !a.Streaming && !a.FinishedAt.IsZero() && strings.TrimSpace(a.Content) != "" {
		dur := a.FinishedAt.Sub(a.StartedAt)
		if !a.TurnStartedAt.IsZero() {
			dur = a.FinishedAt.Sub(a.TurnStartedAt) - a.WaitDuration
		}
		if dur < a.ToolDuration {
			dur = a.ToolDuration
		}
		if dur < 0 {
			dur = 0
		}
		footerText := fmt.Sprintf("◇ done in %s", formatDur(dur))
		if a.ToolCount > 0 {
			toolWord := "tools"
			if a.ToolCount == 1 {
				toolWord = "tool"
			}
			footerText += fmt.Sprintf("  ◇ %d %s in %s", a.ToolCount, toolWord, formatDur(a.ToolDuration))
		}
		footer := sty.AIFooter.Render(footerText)
		parts = append(parts, footer)
	}

	out := alignDivision(strings.Join(parts, "\n"), bar, onRight, cw, width)
	if !a.Streaming {
		a.cachedFinalOut = out
		a.cachedFinalW = width
		a.cachedFinalTheme = sty.ThemeName
		a.cachedFinalExp = expanded
		a.cachedFinalAlign = align
		a.cachedFinalPct = pct
	}
	return out
}

// --- Tool Call Item ---

type ToolCallItem struct {
	AgentName  string
	AgentColor string
	ToolName   string
	PrettyName string
	Args       map[string]any
	Summary    string
	Status     ToolStatus
	WaitLabel  string
	WaitUntil  time.Time
	StartedAt  time.Time
	FinishedAt time.Time
	Anim       *Anim

	fileChanges string
	checkingIDE bool

	cachedBodySummary string
	cachedBodyStatus  ToolStatus
	cachedBodyW       int
	cachedBodyTheme   string
	cachedBodyExp     bool
	cachedBodyOut     string

	cachedFinalOut   string
	cachedFinalW     int
	cachedFinalTheme string
	cachedFinalExp   bool
	cachedFinalAlign string
	cachedFinalPct   int
}

func NewToolCallItem(sty Styles, agentName, agentColor, toolName string, args map[string]any, queued bool) *ToolCallItem {
	st := ToolStatusRunning
	if queued {
		st = ToolStatusQueued
	}
	item := &ToolCallItem{
		AgentName:  agentName,
		AgentColor: agentColor,
		ToolName:   toolName,
		PrettyName: PrettyToolName(toolName),
		Args:       args,
		Status:     st,
		StartedAt:  time.Now(),
	}
	item.Anim = NewAnim(AnimSettings{
		ID:         "tool-" + agentName + "-" + toolName + "-" + fmt.Sprintf("%d", item.StartedAt.UnixNano()),
		GradColorA: sty.Palette.Primary,
		GradColorB: sty.Palette.Secondary,
		LabelColor: sty.Palette.FgSubtle,
		Suffix: func() string {
			if item.Status != ToolStatusRunning && item.Status != ToolStatusAwaitingPermission {
				return ""
			}
			if !item.WaitUntil.IsZero() {
				rem := time.Until(item.WaitUntil)
				if rem > 0 {
					return fmt.Sprintf("%ds remaining", int(rem.Seconds()+0.9))
				}
				return "0s"
			}
			return formatDur(time.Since(item.StartedAt))
		},
		SuffixColor: sty.Palette.Attention,
	})
	return item
}

func (t *ToolCallItem) IsSpinning() bool {
	return t.Status == ToolStatusRunning || t.Status == ToolStatusAwaitingPermission
}

func (t *ToolCallItem) Advance() bool {
	if !t.IsSpinning() {
		return false
	}
	if !t.WaitUntil.IsZero() && time.Until(t.WaitUntil) > 0 {
		if t.WaitLabel != "" {
			t.Anim.SetLabel(t.WaitLabel)
		} else {
			t.Anim.SetLabel("Rate-limit cooldown:")
		}
	} else if t.WaitLabel != "" {
		t.Anim.SetLabel(t.WaitLabel)
	} else {
		t.Anim.SetLabel("")
	}
	return t.Anim.Advance()
}

func (t *ToolCallItem) Restyle(sty Styles) {
	t.cachedBodyOut = ""
	t.cachedFinalOut = ""
	if t.Anim != nil {
		t.Anim.SetColors(sty.Palette.FgSubtle, sty.Palette.Primary, sty.Palette.Secondary, sty.Palette.Attention)
	}
}

func (t *ToolCallItem) formatParams(maxW int) string {
	if len(t.Args) == 0 {
		return ""
	}
	priorityKeys := []string{"filepath", "path", "command", "query", "url", "target_team", "skill_name", "section", "session_id"}
	var mainVal string
	used := map[string]bool{}
	for _, k := range priorityKeys {
		if v, ok := t.Args[k]; ok {
			s := fmt.Sprintf("%v", v)
			if s != "" {
				mainVal = strings.ReplaceAll(s, "\n", " ")
				used[k] = true
				break
			}
		}
	}
	var kvs []string
	var keys []string
	for k := range t.Args {
		if !used[k] && k != "content" && k != "search" && k != "replace" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := fmt.Sprintf("%v", t.Args[k])
		if len(v) > 36 {
			v = v[:33] + "..."
		}
		kvs = append(kvs, fmt.Sprintf("%s=%s", k, strings.ReplaceAll(v, "\n", " ")))
	}
	res := mainVal
	if len(kvs) > 0 {
		if res != "" {
			res += " (" + strings.Join(kvs, ", ") + ")"
		} else {
			res = "(" + strings.Join(kvs, ", ") + ")"
		}
	}
	return TruncateANSI(res, maxW, "…")
}

func (t *ToolCallItem) Render(sty Styles, width int, expanded bool) string {
	align := GetChatAlignment()
	pct := GetChatWidthPercent()
	finalized := t.Status == ToolStatusSuccess || t.Status == ToolStatusError || t.Status == ToolStatusCanceled
	if finalized && t.cachedFinalOut != "" &&
		t.cachedFinalW == width && t.cachedFinalTheme == sty.ThemeName &&
		t.cachedFinalExp == expanded && t.cachedFinalAlign == align && t.cachedFinalPct == pct &&
		t.cachedBodyStatus == t.Status && t.cachedBodySummary == t.Summary {
		return t.cachedFinalOut
	}
	cw := capChatWidth(width)

	var icon string
	switch t.Status {
	case ToolStatusSuccess:
		icon = sty.ToolSuccess.Render("✓")
	case ToolStatusError:
		icon = sty.ToolError.Render("×")
	case ToolStatusCanceled, ToolStatusQueued:
		icon = sty.ToolCanceled.Render("○")
	default:
		icon = sty.ToolPending.Render("●")
	}

	agTag := lipgloss.NewStyle().Foreground(lipgloss.Color(safeColor(t.AgentColor))).Render(t.AgentName)
	nameStr := sty.ToolName.Render(t.PrettyName)
	paramStr := ""
	if p := t.formatParams(maxInt(16, cw-lipgloss.Width(t.PrettyName)-lipgloss.Width(t.AgentName)-16)); p != "" {
		paramStr = " " + sty.ToolParam.Render(p)
	}

	durStr := ""
	if !t.FinishedAt.IsZero() {
		durStr = " " + sty.AIFooter.Render(formatDur(t.FinishedAt.Sub(t.StartedAt)))
	}

	header := fmt.Sprintf("%s %s %s %s%s%s", icon, agTag, sty.ToolTree.Render("→"), nameStr, paramStr, durStr)
	bodyW := maxInt(16, cw-4)

	var body string
	switch t.Status {
	case ToolStatusQueued:
		body = sty.ToolCanceled.Render("Queued (waiting for previous tool)…")
	case ToolStatusAwaitingPermission:
		if t.WaitLabel != "" {
			body = sty.ToolWarnTag.Render("INPUT") + " " + t.Anim.Render()
		} else {
			body = sty.ToolWarnTag.Render("PENDING") + " " + sty.DialogHint.Render("Awaiting approval…") + " " + t.Anim.Render()
		}
	case ToolStatusRunning:
		body = t.Anim.Render()
		if strings.TrimSpace(t.Summary) != "" {
			if t.cachedBodyOut == "" || t.cachedBodyStatus != t.Status || t.cachedBodySummary != t.Summary || t.cachedBodyW != bodyW || t.cachedBodyTheme != sty.ThemeName {
				t.cachedBodyOut = RenderToolOutput(sty, t.Summary, bodyW, false)
				t.cachedBodyStatus = t.Status
				t.cachedBodySummary = t.Summary
				t.cachedBodyW = bodyW
				t.cachedBodyTheme = sty.ThemeName
				t.cachedBodyExp = false
			}
			body += "\n" + t.cachedBodyOut
		}
	case ToolStatusCanceled:
		body = sty.ToolCanceled.Render("Canceled.")
	case ToolStatusError:
		if expanded && strings.Contains(strings.TrimSpace(t.Summary), "\n") {
			body = sty.ToolErrTag.Render("ERROR") + "\n" + RenderToolOutput(sty, t.Summary, bodyW, true)
		} else if expanded {
			body = sty.ToolErrTag.Render("ERROR") + " " + lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgSubtle)).Width(maxInt(10, bodyW-10)).Render(strings.TrimSpace(t.Summary))
		} else {
			errTxt := strings.ReplaceAll(strings.TrimSpace(t.Summary), "\n", " ")
			body = sty.ToolErrTag.Render("ERROR") + " " + lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.FgSubtle)).Render(TruncateANSI(errTxt, bodyW-10, "…"))
		}
	case ToolStatusSuccess:
		switch t.ToolName {
		case "edit_file":
			fp, _ := t.Args["filepath"].(string)
			s, _ := t.Args["search"].(string)
			r, _ := t.Args["replace"].(string)
			if s != "" || r != "" {
				body = RenderDiffWithPath(sty, fp, s, r, bodyW, expanded)
			} else if strings.TrimSpace(t.Summary) != "" {
				body = RenderToolOutput(sty, t.Summary, bodyW, expanded)
			}
		case "save_file":
			fp, _ := t.Args["filepath"].(string)
			c, _ := t.Args["content"].(string)
			if c != "" {
				body = FormatNewFileDiffHeader(sty, fp, c, bodyW) + "\n" + RenderCodePreview(sty, fp, c, bodyW, 8, expanded)
			} else if strings.TrimSpace(t.Summary) != "" {
				body = RenderToolOutput(sty, t.Summary, bodyW, expanded)
			}
		default:
			if strings.TrimSpace(t.Summary) != "" {
				body = RenderToolOutput(sty, t.Summary, bodyW, expanded)
			}
		}
	}

	if t.fileChanges != "" {
		if body != "" {
			body += "\n"
		}
		body += RenderToolOutput(sty, t.fileChanges, bodyW, expanded)
	}

	out := header
	if body != "" {
		bLines := strings.Split(body, "\n")
		for i, l := range bLines {
			conn := "  │ "
			if i == len(bLines)-1 {
				conn = "  ╰ "
			}
			bLines[i] = sty.ToolTree.Render(conn) + l
		}
		out += "\n" + strings.Join(bLines, "\n")
	}
	if isAgentRightAligned() {
		out = shiftBlockRight(out, cw, width)
	}
	if finalized {
		t.cachedBodyStatus = t.Status
		t.cachedBodySummary = t.Summary
		t.cachedFinalOut = out
		t.cachedFinalW = width
		t.cachedFinalTheme = sty.ThemeName
		t.cachedFinalExp = expanded
		t.cachedFinalAlign = align
		t.cachedFinalPct = pct
	}
	return out
}

// --- System / Log Item ---

type SystemLogItem struct {
	Source    string
	Text      string
	Timestamp time.Time

	cachedOut   string
	cachedWidth int
	cachedTheme string
	cachedPct   int
}

func (s *SystemLogItem) IsSpinning() bool { return false }
func (s *SystemLogItem) Advance() bool    { return false }
func (s *SystemLogItem) Restyle(_ Styles) { s.cachedOut = "" }
func (s *SystemLogItem) Render(sty Styles, width int, _ bool) string {
	pct := GetChatWidthPercent()
	if s.cachedOut != "" && s.cachedWidth == width && s.cachedTheme == sty.ThemeName && s.cachedPct == pct {
		return s.cachedOut
	}
	cw := capChatWidth(width)
	hdr := lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.Info)).Bold(true).Render(s.Source)
	if strings.EqualFold(s.Source, "SECURITY") {
		hdr = sty.ToastError.Render("SECURITY")
	}
	if strings.Contains(s.Text, "\n") {
		body := lipgloss.NewStyle().
			Foreground(lipgloss.Color(sty.Palette.FgSubtle)).
			Width(maxInt(16, cw-2)).
			Render(s.Text)
		return hdr + "\n" + linkifyRenderedText(sty, body)
	}
	txt := lipgloss.NewStyle().
		Foreground(lipgloss.Color(sty.Palette.FgMoreSubtle)).
		Width(maxInt(16, cw-lipgloss.Width(hdr)-2)).
		Render(s.Text)
	out := hdr + "  " + linkifyRenderedText(sty, txt)
	s.cachedOut = out
	s.cachedWidth = width
	s.cachedTheme = sty.ThemeName
	s.cachedPct = pct
	return out
}

// --- Banner Item ---

type BannerItem struct {
	cachedOut   string
	cachedWidth int
	cachedTheme string
}

func (b *BannerItem) IsSpinning() bool { return false }
func (b *BannerItem) Advance() bool    { return false }
func (b *BannerItem) Restyle(_ Styles) { b.cachedOut = "" }
func (b *BannerItem) Render(sty Styles, width int, _ bool) string {
	if b.cachedOut != "" && b.cachedWidth == width && b.cachedTheme == sty.ThemeName {
		return b.cachedOut
	}
	w := width
	if w < 16 {
		w = 16
	}
	const title = " FEDERaiDE-LITE "
	titleW := len(title)
	var out string
	if w <= titleW+2 {
		out = TruncateANSI(RenderGradient("FEDERaiDE-LITE", sty.Palette.Primary, sty.Palette.Secondary), w, "…")
	} else {
		slashes := w - titleW
		leftCount := slashes / 2
		rightCount := leftCount
		left := RenderGradient(strings.Repeat("╱", leftCount), sty.Palette.Primary, sty.Palette.Secondary)
		mid := lipgloss.NewStyle().Foreground(lipgloss.Color(sty.Palette.Accent)).Bold(true).Render(title)
		right := RenderGradient(strings.Repeat("╲", rightCount), sty.Palette.Secondary, sty.Palette.Primary)
		out = left + mid + right
	}
	b.cachedOut = out
	b.cachedWidth = width
	b.cachedTheme = sty.ThemeName
	return out
}

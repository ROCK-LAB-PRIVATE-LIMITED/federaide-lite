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
	"math"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/rock-lab/fedlight/internal/affect"
	"github.com/rock-lab/fedlight/internal/config"
)

func renderBar(val, lo, hi float64, width int) string {
	ratio := (val - lo) / math.Max(1e-6, hi-lo)
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	filled := int(math.Round(ratio * float64(width)))
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

func (m *Model) ilEntitiesFor(agent config.AgentConfig, st affect.InnerState) []string {
	ents := []string{"User"}
	seen := map[string]bool{"User": true}
	for _, a := range m.orch.Agents.AllAgents() {
		if a.Name != agent.Name && !seen[a.Name] {
			seen[a.Name] = true
			ents = append(ents, a.Name)
		}
	}
	var extraEnts []string
	for k := range st.Relations {
		if k != agent.Name && !seen[k] {
			seen[k] = true
			extraEnts = append(extraEnts, k)
		}
	}
	sort.Strings(extraEnts)
	ents = append(ents, extraEnts...)
	return ents
}

func (m *Model) renderInnerLifeOverlay(w, h int) string {
	agents := m.orch.Agents.AllAgents()
	if len(agents) == 0 {
		return ""
	}
	if m.ilAgentIdx < 0 || m.ilAgentIdx >= len(agents) {
		m.ilAgentIdx = 0
	}
	ag := agents[m.ilAgentIdx]
	isNoMem := m.orch.Sessions.IsNoMemory()
	sid := m.orch.Sessions.CurrentSessionID()
	info := affect.GetInspectorSummary(m.orch.Paths, ag, isNoMem, sid, agents)

	visAxes := affect.GetVisibleAxes(info.Schema, ag, isNoMem)
	if len(visAxes) == 0 {
		visAxes = info.Schema.Axes
	}
	if m.ilAxisIdx < 0 || m.ilAxisIdx >= len(visAxes) {
		m.ilAxisIdx = 0
	}
	selAxis := visAxes[m.ilAxisIdx]

	ents := m.ilEntitiesFor(ag, info.State)
	if m.ilEntityIdx < 0 || m.ilEntityIdx >= len(ents) {
		m.ilEntityIdx = 0
	}
	selEntity := ents[m.ilEntityIdx]

	modalW := minInt(maxInt(28, w-2), 96)
	if w >= 60 {
		modalW = minInt(w-6, 96)
	}
	innerW := maxInt(20, modalW-6)
	barW := 18
	if innerW < 56 {
		barW = 10
	}
	if innerW < 42 {
		barW = 8
	}
	lblW := 14
	for _, ax := range info.Schema.Axes {
		if len(ax.Label) > lblW {
			lblW = len(ax.Label)
		}
	}

	var lines []string
	ctrlLine := fmt.Sprintf("Agent: %s  |  Axis: %s (%s)  |  Target: %s", ag.Name, selAxis.Label, selAxis.LayerGroup, selEntity)
	lines = append(lines, lipgloss.NewStyle().Foreground(lipgloss.Color(m.sty.Palette.Info)).Bold(true).Render(ctrlLine))

	if !info.Enabled {
		reason := "Emotionless Mode"
		if isNoMem {
			reason = "No-Memory Mode"
		}
		lines = append(lines, "")
		lines = append(lines, lipgloss.NewStyle().Foreground(lipgloss.Color(m.sty.Palette.Error)).Bold(true).Render(fmt.Sprintf("Status: DISABLED (%s)", reason)))
		lines = append(lines, m.sty.DialogHint.Render("Press 'e' to enable emotions on this agent (in persistent sessions)."))
	} else {
		effW := affect.GetAcuteEffectiveWeight(&info.Schema)
		modeTag := ""
		if isNoMem {
			modeTag = " [No-Memory Ephemeral]"
		}
		lines = append(lines, lipgloss.NewStyle().Foreground(lipgloss.Color(m.sty.Palette.Accent)).Bold(true).Render(
			fmt.Sprintf("Mood: %s%s  |  Salience: %.2f", info.MoodLabel, modeTag, info.Salience),
		))
		lines = append(lines, m.sty.DialogHint.Render(
			fmt.Sprintf("Expressiveness: %s  |  Sensitivity: %.2f  |  Resilience: %.2f  |  NSFW: %v",
				info.Expressiveness, info.Sensitivity, info.Resilience, info.NSFWEnabled),
		))
		if info.NSFWEnabled {
			if info.ReleaseStatus.Available {
				lines = append(lines, lipgloss.NewStyle().Foreground(lipgloss.Color(m.sty.Palette.Secondary)).Bold(true).Render(
					fmt.Sprintf("Release Trigger: ✦ AVAILABLE toward %s (desire=%.2f)", info.ReleaseStatus.Target, info.ReleaseStatus.Desire),
				))
			} else if info.ReleaseStatus.RecentActivation {
				ltgt := info.ReleaseStatus.LastReleaseTarget
				if ltgt == "" {
					ltgt = "partner"
				}
				lines = append(lines, lipgloss.NewStyle().Foreground(lipgloss.Color(m.sty.Palette.Secondary)).Render(
					fmt.Sprintf("Release Trigger: ✧ ACTIVATED (afterglow with %s)", ltgt),
				))
			}
		}
		if info.State.LastSessionEndingContext != "" {
			lines = append(lines, lipgloss.NewStyle().Foreground(lipgloss.Color(m.sty.Palette.Warning)).Italic(true).Render("Carryover: "+info.State.LastSessionEndingContext))
		}

		lines = append(lines, "")
		lines = append(lines, lipgloss.NewStyle().Foreground(lipgloss.Color(m.sty.Palette.Success)).Bold(true).Render("[Layers 1 & 2] Internal Weather (Self-Contained & Situational)"))
		type scItem struct {
			eff  float64
			ax   affect.AxisDef
			mVal float64
			aVal float64
		}
		var scActive []scItem
		var dormant []string
		for _, ax := range info.Schema.Axes {
			if ax.LayerGroup != "affect" && ax.LayerGroup != "self_contained" && ax.LayerGroup != "situational_predicate" {
				continue
			}
			mVal := ax.Baseline
			if v, ok := info.State.Mood[ax.ID]; ok {
				mVal = v
			}
			aVal := info.State.Acute[ax.ID]
			eff := mVal + effW*aVal
			if eff < ax.Min {
				eff = ax.Min
			}
			if eff > ax.Max {
				eff = ax.Max
			}
			if eff >= 0.05 || math.Abs(eff-ax.Baseline) >= 0.03 {
				scActive = append(scActive, scItem{eff: eff, ax: ax, mVal: mVal, aVal: aVal})
			} else {
				dormant = append(dormant, ax.Label)
			}
		}
		sort.SliceStable(scActive, func(i, j int) bool {
			if scActive[i].eff != scActive[j].eff {
				return scActive[i].eff > scActive[j].eff
			}
			return scActive[i].ax.ID < scActive[j].ax.ID
		})
		for _, it := range scActive {
			tag := ""
			if it.ax.LayerGroup == "situational_predicate" {
				tag = " (sit.)"
			}
			bar := renderBar(it.eff, it.ax.Min, it.ax.Max, barW)
			lines = append(lines, fmt.Sprintf("  %-*s [%s] eff=%+.2f (m=%+.2f a=%+.2f)", lblW+7, it.ax.Label+tag, bar, it.eff, it.mVal, it.aVal))
			lines = append(lines, m.sty.DialogHint.Render("      "+affect.PickAnchor(it.eff, it.ax.Anchors)))
		}
		if len(dormant) > 0 {
			lines = append(lines, m.sty.DialogHint.Render("  Dormant (~0.00): "+strings.Join(dormant, ", ")))
		}

		lines = append(lines, "")
		lines = append(lines, lipgloss.NewStyle().Foreground(lipgloss.Color(m.sty.Palette.Warning)).Bold(true).Render("[Layer 3] Homeostatic Drives & Needs"))
		for _, ax := range info.Schema.Axes {
			if ax.LayerGroup != "drive" {
				continue
			}
			dVal := ax.Baseline
			if v, ok := info.State.Drives[ax.ID]; ok {
				dVal = v
			}
			bar := renderBar(dVal, ax.Min, ax.Max, barW)
			lines = append(lines, fmt.Sprintf("  %-*s [%s] %.2f  (%s)", lblW, ax.Label, bar, dVal, affect.PickAnchor(dVal, ax.Anchors)))
		}

		relAxes := affect.GetVisibleRelationalAxes(info.Schema, ag, isNoMem)
		if len(relAxes) > 0 {
			lines = append(lines, "")
			lines = append(lines, lipgloss.NewStyle().Foreground(lipgloss.Color(m.sty.Palette.Info)).Bold(true).Render("[Relational Affect] Per-Entity Gradients"))
			for _, ent := range ents {
				rdata := info.State.Relations[ent]
				if rdata == nil {
					rdata = affect.MakeFreshRelation(info.Schema, 0)
				}
				lines = append(lines, lipgloss.NewStyle().Bold(true).Render("  Toward "+ent+":"))
				for _, ax := range relAxes {
					mVal := ax.Baseline
					if v, ok := rdata.Mood[ax.ID]; ok {
						mVal = v
					}
					aVal := rdata.Acute[ax.ID]
					eff := mVal + effW*aVal
					if eff < ax.Min {
						eff = ax.Min
					}
					if eff > ax.Max {
						eff = ax.Max
					}
					bar := renderBar(eff, ax.Min, ax.Max, barW)
					lines = append(lines, fmt.Sprintf("    %-*s [%s] eff=%+.2f (m=%+.2f a=%+.2f)", lblW, ax.Label, bar, eff, mVal, aVal))
				}
			}
		}

		lines = append(lines, "")
		lines = append(lines, lipgloss.NewStyle().Foreground(lipgloss.Color(m.sty.Palette.Secondary)).Bold(true).Render("[Layer 3b] Crystallized Desires"))
		if len(info.State.Desires) > 0 {
			for _, d := range info.State.Desires {
				st := d.Status
				if st == "" {
					st = "active"
				}
				lines = append(lines, fmt.Sprintf("  - [%s] (%s, urgency=%.2f, drive=%s): %s", d.ID, st, d.Urgency, d.LinkedDrive, d.Content))
			}
		} else {
			lines = append(lines, m.sty.DialogHint.Render("  (No personal desires recorded yet.)"))
		}

		lines = append(lines, "")
		lines = append(lines, lipgloss.NewStyle().Foreground(lipgloss.Color(m.sty.Palette.Primary)).Bold(true).Render("[Layer 4] Enduring Sentiments, Likes, Dislikes & Bonds"))
		if len(info.Sentiments) > 0 {
			for _, s := range info.Sentiments {
				cat := s.Category
				if cat == "" {
					cat = "like"
				}
				lines = append(lines, fmt.Sprintf("  - [%s] (%s -> %s | sal=%.2f, str=%.2f): %s", s.ID, cat, s.Target, s.Salience, s.Strength, s.Content))
			}
		} else {
			lines = append(lines, m.sty.DialogHint.Render("  (No enduring sentiments formed yet.)"))
		}
	}

	var wrapped []string
	wrapSt := lipgloss.NewStyle().Width(innerW)
	for _, ln := range lines {
		if ln == "" {
			wrapped = append(wrapped, "")
			continue
		}
		if lipgloss.Width(ln) <= innerW {
			wrapped = append(wrapped, ln)
			continue
		}
		for _, wl := range strings.Split(wrapSt.Render(ln), "\n") {
			wrapped = append(wrapped, strings.TrimRight(wl, " "))
		}
	}

	hdr := TruncateANSI(
		RenderGradient("Inner Life & Affect Inspector", m.sty.Palette.Primary, m.sty.Palette.Secondary)+" "+
			RenderGradient("╱╱╱", m.sty.Palette.Secondary, m.sty.Palette.Accent),
		innerW, "…",
	)
	footerText := "↑/↓ scroll • a/tab agent • ←/→ axis • t target • +/- nudge • s +6h • e emo • n nsfw • v voice • r reload • x reset • esc close"
	footer := m.sty.DialogHint.Width(innerW).Render(footerText)
	footerH := len(strings.Split(footer, "\n"))
	maxBodyLines := maxInt(4, h-(7+footerH))
	maxScroll := maxInt(0, len(wrapped)-maxBodyLines)
	if m.ilScroll > maxScroll {
		m.ilScroll = maxScroll
	}
	if m.ilScroll < 0 {
		m.ilScroll = 0
	}
	end := minInt(len(wrapped), m.ilScroll+maxBodyLines)
	visible := wrapped[m.ilScroll:end]

	topRule := m.sty.Divider.Render(strings.Repeat("─", innerW))
	botRule := topRule
	if len(wrapped) > maxBodyLines {
		scrollTag := fmt.Sprintf(" %d-%d/%d ", m.ilScroll+1, end, len(wrapped))
		rem := maxInt(2, innerW-len(scrollTag))
		botRule = m.sty.Divider.Render(strings.Repeat("─", rem)) + m.sty.DialogHint.Render(scrollTag)
	}

	content := hdr + "\n" + topRule + "\n" + strings.Join(visible, "\n") + "\n" + botRule + "\n" + footer
	modal := m.sty.DialogBox.Width(modalW).Render(content)
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, modal)
}

func (m *Model) handleInnerLifeKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	agents := m.orch.Agents.AllAgents()
	if len(agents) == 0 {
		m.overlay = overlayNone
		return m, nil
	}
	if m.ilAgentIdx < 0 || m.ilAgentIdx >= len(agents) {
		m.ilAgentIdx = 0
	}
	ag := agents[m.ilAgentIdx]
	isNoMem := m.orch.Sessions.IsNoMemory()
	sid := m.orch.Sessions.CurrentSessionID()
	schema := affect.LoadAffectSchema(false)
	visAxes := affect.GetVisibleAxes(schema, ag, isNoMem)
	if len(visAxes) == 0 {
		visAxes = schema.Axes
	}
	if m.ilAxisIdx < 0 || m.ilAxisIdx >= len(visAxes) {
		m.ilAxisIdx = 0
	}
	st := affect.LoadInnerState(m.orch.Paths, ag.Name, isNoMem, sid)
	ents := m.ilEntitiesFor(ag, st)
	if m.ilEntityIdx < 0 || m.ilEntityIdx >= len(ents) {
		m.ilEntityIdx = 0
	}

	saveAndRefreshAgent := func(updated config.AgentConfig) {
		_ = m.orch.Agents.SaveAgent(updated)
		if m.orch.ActiveAgent().Name == updated.Name {
			m.orch.SelectAgent(updated.Name)
		}
		m.syncLayout()
	}

	switch msg.String() {
	case "esc", "q", "enter", "ctrl+c":
		m.overlay = overlayNone
		m.syncLayout()
		return m, nil
	case "up", "k":
		if m.ilScroll > 0 {
			m.ilScroll--
		}
		return m, nil
	case "down", "j":
		m.ilScroll++
		return m, nil
	case "pgup", "ctrl+u":
		m.ilScroll = maxInt(0, m.ilScroll-8)
		return m, nil
	case "pgdown", "ctrl+d":
		m.ilScroll += 8
		return m, nil
	case "home", "g":
		m.ilScroll = 0
		return m, nil
	case "end", "G":
		m.ilScroll = 999999
		return m, nil
	case "tab", "a":
		m.ilAgentIdx = (m.ilAgentIdx + 1) % len(agents)
		m.ilAxisIdx = 0
		m.ilEntityIdx = 0
		m.ilScroll = 0
		return m, nil
	case "left", "h":
		if m.ilAxisIdx > 0 {
			m.ilAxisIdx--
		} else {
			m.ilAxisIdx = len(visAxes) - 1
		}
		return m, nil
	case "right", "l":
		m.ilAxisIdx = (m.ilAxisIdx + 1) % len(visAxes)
		return m, nil
	case "t":
		m.ilEntityIdx = (m.ilEntityIdx + 1) % len(ents)
		return m, nil
	case "+", "=", "]":
		ax := visAxes[m.ilAxisIdx]
		affect.ApplyManualAxisNudge(m.orch.Paths, ag, ax.ID, 0.2, isNoMem, sid, ents[m.ilEntityIdx], agents)
		m.syncLayout()
		return m, m.showToast(toastInfo, fmt.Sprintf("%s %s +0.2", ag.Name, ax.Label))
	case "-", "_", "[":
		ax := visAxes[m.ilAxisIdx]
		affect.ApplyManualAxisNudge(m.orch.Paths, ag, ax.ID, -0.2, isNoMem, sid, ents[m.ilEntityIdx], agents)
		m.syncLayout()
		return m, m.showToast(toastInfo, fmt.Sprintf("%s %s -0.2", ag.Name, ax.Label))
	case "s":
		affect.SimulateTimePassage(m.orch.Paths, ag, 6.0, isNoMem, sid)
		m.syncLayout()
		return m, m.showToast(toastInfo, "Simulated +6h offline evolution for "+ag.Name)
	case "r":
		affect.LoadAffectSchema(true)
		m.syncLayout()
		return m, m.showToast(toastSuccess, "Reloaded affect_schema.json")
	case "x":
		affect.ResetTransientState(m.orch.Paths, ag.Name, isNoMem, sid)
		m.syncLayout()
		return m, m.showToast(toastWarn, "Reset transient Layers 1-3 & relations for "+ag.Name)
	case "e":
		ag.EnableEmotions = !ag.EnableEmotions
		saveAndRefreshAgent(ag)
		return m, m.showToast(toastSuccess, fmt.Sprintf("%s emotions: %v", ag.Name, ag.EnableEmotions))
	case "n":
		if strings.EqualFold(ag.Pronouns, "neither") || !ag.EnableEmotions {
			return m, m.showToast(toastWarn, "NSFW affect requires emotions enabled and gendered pronouns")
		}
		ag.EnableNSFWAffect = !ag.EnableNSFWAffect
		saveAndRefreshAgent(ag)
		return m, m.showToast(toastSuccess, fmt.Sprintf("%s NSFW affect: %v", ag.Name, ag.EnableNSFWAffect))
	case "v":
		switch ag.EmotionalExpressiveness {
		case "subtle":
			ag.EmotionalExpressiveness = "balanced"
		case "balanced":
			ag.EmotionalExpressiveness = "expressive"
		default:
			ag.EmotionalExpressiveness = "subtle"
		}
		saveAndRefreshAgent(ag)
		return m, m.showToast(toastSuccess, fmt.Sprintf("%s expressiveness: %s", ag.Name, ag.EmotionalExpressiveness))
	}
	return m, nil
}

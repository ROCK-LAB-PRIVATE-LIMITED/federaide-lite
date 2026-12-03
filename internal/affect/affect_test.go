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

package affect

import (
	"strings"
	"testing"

	"github.com/rock-lab/fedlight/internal/config"
)

func TestStreamFilterPartialAndComplete(t *testing.T) {
	f := NewAffectStreamFilter()
	chunks := []string{
		"Hello there! ",
		"<AFF",
		"ECT_UPDATE relief=\"+0.18\" satisfaction=\"+0.12\" ",
		"target=\"User\" admiration=\"+0.10\" thought=\"Nice fix\" />",
		" Trailing",
	}
	var out strings.Builder
	for _, c := range chunks {
		out.WriteString(f.Feed(c))
	}
	rem, upds := f.FinalizeSegment()
	out.WriteString(rem)

	if got := out.String(); got != "Hello there!  Trailing" {
		t.Fatalf("unexpected visible stream output: %q", got)
	}
	if len(upds) != 1 {
		t.Fatalf("expected 1 affect update, got %d", len(upds))
	}
	if upds[0].Target != "User" || upds[0].Thought != "Nice fix" || upds[0].Deltas["relief"] != 0.18 {
		t.Fatalf("unexpected parsed update: %+v", upds[0])
	}
}

func TestTurnsGradientAndTimeEvolution(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	paths := config.NewPaths(tmp)
	paths.SetTeamDir(tmp + "/team")

	ag := config.DefaultAgentConfig("Rita")
	ag.EnableNSFWAffect = true
	ag.Pronouns = "she/her"
	all := []config.AgentConfig{ag}

	OnTurnStart(paths, ag, "Hello Rita!", false, "sess_1", all)
	upds := []AffectUpdate{{
		Deltas:  map[string]float64{"joy": 0.25, "excitement": 0.40, "romance": 0.50, "sexual_desire": 0.85},
		Target:  "User",
		Thought: "Energized",
	}}
	OnTurnComplete(paths, ag, upds, false, true, "User", false, "sess_1", all)

	lbl := GetMoodLabel(paths, ag, false, "sess_1")
	if lbl == "" || lbl == "steady" {
		t.Fatalf("expected active mood label, got %q", lbl)
	}
	st := SimulateTimePassage(paths, ag, 12.0, false, "sess_1")
	if st == nil || st.Drives["connection_hunger"] <= 0.10 {
		t.Fatalf("expected offline time simulation to evolve drives: %+v", st)
	}
	snap := GetAffectSnapshot(paths, ag, "", false, "sess_1", "User", all)
	if snap == nil || ComputeAffectSimilarity(snap, snap) < 0.99 {
		t.Fatalf("expected self-similarity ~1.0, got %+v", snap)
	}

	sOut := ManageSentiment(paths, ag, false, "sess_1", "add", "bond", "User", "Trust", "We debugged cleanly together.", "", all)
	if !strings.Contains(sOut, "Saved bond sentiment") {
		t.Fatalf("unexpected sentiment output: %s", sOut)
	}
	dOut := ManageDesire(paths, ag, false, "sess_1", "add", "Explore Go tests", "curiosity", 0.7, "", all)
	if !strings.Contains(dOut, "formed") {
		t.Fatalf("unexpected desire output: %s", dOut)
	}

	block := BuildTurnInnerStateBlock(paths, ag, []string{"User"}, "hi", false, "sess_1", all)
	if !strings.Contains(block, "<INNER_STATE") || !strings.Contains(block, "Enduring Sentiments") {
		t.Fatalf("unexpected inner state block:\n%s", block)
	}
	tag := FormatIntercomTag("Rita", ag, "Hi", snap, false)
	if !strings.Contains(tag, `mood="`) {
		t.Fatalf("expected mood attribute on intercom tag: %s", tag)
	}
}

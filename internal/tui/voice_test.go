package tui

import (
	"fmt"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/rock-lab/fedlite/internal/config"
)

type voiceTestCSI string

func (s voiceTestCSI) String() string { return fmt.Sprintf("?CSI%v?", []byte(s)) }

func TestSpokenTextSpacesDashes(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"One-two—three", "One - two — three"},
		{"One —two- three", "One — two - three"},
		{"One - two — three", "One - two — three"},
		{"এক—দুই-তিন", "এক — দুই - তিন"},
		{"**One-two** [three—four](https://example.org/a-b)", "One - two three — four"},
	} {
		if got := spokenText(test.input); got != test.want {
			t.Errorf("spokenText(%q) = %q, want %q", test.input, got, test.want)
		}
	}
}

func TestMicrophoneKeyRelease(t *testing.T) {
	for _, test := range []struct {
		sequence string
		want     tea.KeyType
	}{
		{"24;1:3~", tea.KeyF12},
		{"57375;1:3u", tea.KeyF12},
		{"114;5:3u", tea.KeyCtrlR},
	} {
		if got := normalizeTerminalKey(voiceTestCSI(test.sequence), false); got != microphoneReleaseKey(test.want) {
			t.Errorf("%q = %v, want microphone release %v", test.sequence, got, test.want)
		}
	}
	for _, test := range []struct {
		sequence string
		want     microphonePressKey
	}{
		{"24;1:2~", microphonePressKey{key: tea.KeyF12, repeat: true}},
		{"57375;1:1u", microphonePressKey{key: tea.KeyF12}},
		{"114;5:2u", microphonePressKey{key: tea.KeyCtrlR, repeat: true}},
	} {
		if got := normalizeTerminalKey(voiceTestCSI(test.sequence), false); got != test.want {
			t.Errorf("%q = %v, want %v", test.sequence, got, test.want)
		}
	}
}

func TestAgentVoiceOverrideAndTriggerCleanup(t *testing.T) {
	legacy := config.GlobalSettings{FedVoiceEnabled: true}
	disabled, enabled := false, true
	if agentVoiceEnabled(config.AgentConfig{FedVoiceTTS: &disabled}, legacy) ||
		!agentVoiceEnabled(config.AgentConfig{FedVoiceTTS: &enabled}, config.GlobalSettings{}) ||
		!agentVoiceEnabled(config.AgentConfig{}, legacy) {
		t.Fatal("per-agent choice did not override the legacy default")
	}
	if text := trimVoiceTrigger(config.GlobalSettings{}, "Computer, check the build. Send it!"); text != "check the build." {
		t.Fatalf("control phrases leaked into dictation: %q", text)
	}
}

func TestVoiceGuidanceUsesOnlyInstructions(t *testing.T) {
	if got := parseVoiceVocalisation(`{"speech":"Altered reply","instructions":"Steady and reassuring."}`); got != "Steady and reassuring." {
		t.Fatalf("unexpected direction: %q", got)
	}
	if got := parseVoiceVocalisation(`{"speech":"Altered reply"}`); got != "" {
		t.Fatalf("model-supplied speech became a direction: %q", got)
	}
}

func TestMicMeterTracksActualSoundPower(t *testing.T) {
	var meter micMeter
	updateMicLevel(&meter, 0)
	silent := meter.glyphs(time.Now())
	updateMicLevel(&meter, 0.015)
	quiet := meter.glyphs(time.Now())
	updateMicLevel(&meter, 0.11)
	loud := meter.glyphs(time.Now())
	if silent != "·····" || silent == quiet || quiet == loud || lipgloss.Width(loud) != 5 {
		t.Fatalf("expected different heights at each RMS level, got %q / %q / %q", silent, quiet, loud)
	}
	if stale := meter.glyphs(time.Now().Add(time.Second)); stale != silent {
		t.Fatal("stale microphone samples did not clear")
	}
}

func TestSTTSpinnerPreservesResponseHeadingWidth(t *testing.T) {
	for _, width := range []int{14, 48} {
		for _, right := range []bool{false, true} {
			plain, _ := responseHeading(Styles{}, "Agent", "#5ceabc", "", right, width)
			spin, _ := responseHeading(Styles{}, "Agent", "#5ceabc", brailleFrames[0], right, width)
			if lipgloss.Width(plain) != lipgloss.Width(spin) {
				t.Errorf("spinner changed heading width: %d → %d", lipgloss.Width(plain), lipgloss.Width(spin))
			}
		}
	}
}

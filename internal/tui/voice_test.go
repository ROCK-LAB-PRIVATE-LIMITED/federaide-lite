package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/fedvoice"
)

type voiceTestCSI string

func (s voiceTestCSI) String() string { return fmt.Sprintf("?CSI%v?", []byte(s)) }

func TestSpokenTextSpacesEmDashes(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"One-two—three", "One-two — three"},
		{"One —two- three", "One — two- three"},
		{"One - two — three", "One - two — three"},
		{"এক—দুই-তিন", "এক — দুই-তিন"},
		{"**One-two** [three—four](https://example.org/a-b)", "One-two three — four"},
		{"-5 and pre-release", "-5 and pre-release"},
	} {
		if got := fedvoice.SpokenText(test.input); got != test.want {
			t.Errorf("fedvoice.SpokenText(%q) = %q, want %q", test.input, got, test.want)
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
	if got := fedvoice.ParseVocalisation(`{"speech":"Altered reply","instructions":"Steady and reassuring."}`); got != "Steady and reassuring." {
		t.Fatalf("unexpected direction: %q", got)
	}
	if got := fedvoice.ParseVocalisation(`{"speech":"Altered reply"}`); got != "" {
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

func TestMicMeterRescalesWhenExtremesLeaveWindow(t *testing.T) {
	for _, test := range []struct {
		extreme, low, high, sample float64
		before, after              string
	}{
		{1, 0.01, 0.1, 0.1, "▄", "█"},
		{0.01, 0.1, 1, 0.1, "▄", "·"},
	} {
		var meter micMeter
		updateMicLevel(&meter, test.extreme)
		for i := 0; i < micLevelWindow-2; i++ {
			if i%2 == 0 {
				updateMicLevel(&meter, test.low)
			} else {
				updateMicLevel(&meter, test.high)
			}
		}
		updateMicLevel(&meter, test.sample)
		if got := meter.glyphs(time.Now()); !strings.HasSuffix(got, test.before) {
			t.Fatalf("meter with previous extreme: %q, want it to end with %q", got, test.before)
		}
		updateMicLevel(&meter, test.sample)
		if got := meter.glyphs(time.Now()); !strings.HasSuffix(got, test.after) {
			t.Fatalf("meter after previous extreme expired: %q, want it to end with %q", got, test.after)
		}
	}
}

func TestTTSSpinnerPreservesResponseHeadingWidth(t *testing.T) {
	for _, width := range []int{14, 48} {
		for _, right := range []bool{false, true} {
			plain, _ := responseHeading(Styles{}, "Agent", "#5ceabc", "", right, width)
			frame := brailleFrames[0]
			spin, _ := responseHeading(Styles{}, "Agent", "#5ceabc", frame, right, width)
			if lipgloss.Width(plain) != lipgloss.Width(spin) {
				t.Errorf("spinner changed heading width: %d → %d", lipgloss.Width(plain), lipgloss.Width(spin))
			}
			want := "Agent  " + frame + " ─"
			if right {
				want = "─ " + frame + "  Agent"
			}
			if got := ansi.Strip(spin); !strings.Contains(got, want) {
				t.Errorf("heading %q should contain %q", got, want)
			}
		}
	}
}

func TestMicrophoneStatusShowsDictationColorAndIndependentSTTSpinner(t *testing.T) {
	profile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(profile) })
	m := Model{sty: LoadTheme("kitt"), mic: micCapture{phase: "hotword", level: new(micMeter)}}
	standby := m.microphoneStatus()
	m.mic.dictating = true
	dictating := m.microphoneStatus()
	if standby == dictating || ansi.Strip(standby) != ansi.Strip(dictating) {
		t.Fatalf("starting dictation should change only the mic color, got %q / %q", standby, dictating)
	}

	m.mic.dictating, m.mic.transcribing = false, true
	m.sttSpinner, m.voiceWaitSpinner = 2, 5
	frame := brailleFrames[m.sttSpinner]
	if got := ansi.Strip(m.microphoneStatus()); got != ansi.Strip(standby)+" "+frame {
		t.Fatalf("expected an STT spinner next to the hotword meter, got %q", got)
	}
	m.mic.phase = "transcribing"
	if got := ansi.Strip(m.microphoneStatus()); got != " 🎤 "+frame {
		t.Fatalf("expected the STT spinner to replace the hold-to-talk meter, got %q", got)
	}
}

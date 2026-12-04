package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/rock-lab/fedlite/internal/config"
)

type ideRunSetup struct {
	step     int
	language string
	draft    ideRunConfig
	pending  bool
}

type ideRunSetupMsg struct {
	setup *ideRunSetup
	draft ideRunConfig
	saved bool
	err   error
}

func (m *Model) startIDERunSetup(args []string) tea.Cmd {
	if len(args) > 1 {
		m.appendLog("Run settings", "Usage: /runsettings [language]")
		return nil
	}
	m.ideRunSetup = &ideRunSetup{}
	if len(args) == 1 {
		return m.advanceIDERunSetup(args[0])
	}
	m.appendLog("Run settings", "1/3  Language: "+strings.Join(ideRunLanguages(), ", ")+". Enter a language, or Esc to cancel.")
	m.setActiveInputValue("python")
	return nil
}

func (m *Model) handleIDERunSetupKey(key tea.KeyMsg) tea.Cmd {
	setup := m.ideRunSetup
	if setup.pending {
		return nil
	}
	switch key.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.ideRunSetup = nil
		m.resetActiveInput()
		m.appendLog("Run settings", "Cancelled.")
		m.syncLayout()
		return nil
	case tea.KeyEnter:
		value := m.activeInputValue()
		m.resetActiveInput()
		cmd := m.advanceIDERunSetup(value)
		m.syncLayout()
		return cmd
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(key)
	m.updateComposerHeight()
	m.syncLayout()
	return cmd
}

func (m *Model) advanceIDERunSetup(input string) tea.Cmd {
	setup := m.ideRunSetup
	if setup.pending {
		return nil
	}
	value := strings.TrimSpace(input)
	if strings.ContainsFunc(value, unicode.IsControl) {
		m.appendLog("Run settings", "Use a single line for this setting.")
		return nil
	}
	switch setup.step {
	case 0:
		language := strings.ToLower(value)
		languages := ideRunLanguages()
		if !slices.Contains(languages, language) {
			m.appendLog("Run settings", "Choose one of: "+strings.Join(languages, ", "))
			return nil
		}
		setup.language, setup.pending = language, true
		team := m.orch.Paths.TeamDir()
		return func() tea.Msg {
			configs, err := loadIDERunConfigs()
			draft, ok := configs[language]
			if !ok && err == nil {
				draft = effectiveDefaultIDERunConfig(language, team)
			}
			return ideRunSetupMsg{setup: setup, draft: draft, err: err}
		}
	case 1:
		if value == "" {
			m.appendLog("Run settings", "Enter an executable name or path.")
			return nil
		}
		setup.draft.Executable, setup.step = value, 2
		m.appendLog("Run settings", "3/3  Flags for "+setup.language+". Use {file}, {file_no_ext}, or {output}. Enter saves.")
		m.setActiveInputValue(setup.draft.Flags)
	case 2:
		setup.pending = true
		language, draft := setup.language, setup.draft
		draft.Flags = value
		setup.draft.Flags = value
		return func() tea.Msg {
			err := saveIDERunConfig(language, draft)
			return ideRunSetupMsg{setup: setup, saved: true, err: err}
		}
	}
	return nil
}

func saveIDERunConfig(language string, cfg ideRunConfig) error {
	configs, err := loadIDERunConfigs()
	if err != nil {
		return err
	}
	configs[language] = cfg
	data, err := json.MarshalIndent(configs, "", "  ")
	if err != nil {
		return err
	}
	path := ideRunSettingsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return config.AtomicWriteFile(path, append(data, '\n'), 0o600)
}

func (m *Model) finishIDERunSetup(msg ideRunSetupMsg) {
	setup := m.ideRunSetup
	setup.pending = false
	switch {
	case msg.err != nil:
		m.appendLog("Run settings", msg.err.Error())
		if msg.saved {
			m.setActiveInputValue(setup.draft.Flags)
		}
	case msg.saved:
		m.ideRunSetup = nil
		m.appendLog("Run settings", fmt.Sprintf("Saved %s execution settings.", setup.language))
	default:
		setup.draft = msg.draft
		setup.step = 1
		m.appendLog("Run settings", "2/3  Executable for "+setup.language+". Enter continues.")
		m.setActiveInputValue(setup.draft.Executable)
	}
	m.syncLayout()
}

package tui

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/elevenlabs"
	"github.com/rock-lab/fedlite/internal/fedvoice"
)

type agentVoiceDraft struct {
	agent, id, sample string
	audio             []byte
	request           uint64
}

type agentVoiceDraftMsg struct {
	draft agentVoiceDraft
	err   error
}

type agentVoiceAcceptMsg struct {
	agentVoiceDraft
	err error
}

func agentVoiceEnabled(agent config.AgentConfig, settings config.GlobalSettings) bool {
	if agent.FedVoiceTTS != nil {
		return *agent.FedVoiceTTS
	}
	return settings.FedVoiceEnabled
}

func agentVoiceNode() cmdNode {
	return cmdNode{Name: "voice", Desc: uiText("agent_voice_settings"), NeedsArg: true, Children: append(
		settingBoolOptions(uiText("agent_voice_yes"), uiText("agent_voice_no")),
		cmdNode{Name: "use", Desc: uiText("agent_voice_use"), NeedsArg: true},
		cmdNode{Name: "provider", Desc: uiText("agent_voice_provider"), NeedsArg: true, Children: voiceProviderOptions()},
		cmdNode{Name: "model", Desc: uiText("elevenlabs_speech_model"), NeedsArg: true},
		cmdNode{Name: "list", Desc: uiText("voice_voices_description"), AutoGo: true},
		cmdNode{Name: "preview", Desc: uiText("voice_preview_description"), AutoGo: true},
		cmdNode{Name: "reference", Desc: uiText("agent_voice_reference"), NeedsArg: true},
		cmdNode{Name: "design", Desc: uiText("agent_voice_design"), NeedsArg: true},
		cmdNode{Name: "accept", Desc: uiText("agent_voice_accept"), AutoGo: true},
		cmdNode{Name: "discard", Desc: uiText("agent_voice_discard"), AutoGo: true},
	)}
}

func voiceProviderOptions() []cmdNode {
	return []cmdNode{{Name: "fedvoice", Desc: uiText("voice_provider_fedvoice")},
		{Name: elevenlabs.Provider, Desc: uiText("voice_provider_elevenlabs")}}
}

func (m *Model) editAgentVoice(args []string) (tea.Cmd, bool) {
	target := m.orch.ActiveAgent()
	if len(args) == 1 {
		if _, ok := m.orch.Agents.GetAgent(args[0]); ok {
			return nil, false
		}
	}
	for i, word := range args {
		if !strings.EqualFold(word, "voice") {
			continue
		}
		if i > 0 {
			var ok bool
			target, ok = m.orch.Agents.GetAgent(strings.Trim(strings.Join(args[:i], " "), "\"'"))
			if !ok {
				continue
			}
		}
		return m.agentVoiceAction(target, args[i+1:]), true
	}
	return nil, false
}

func (m *Model) agentVoiceAction(agent config.AgentConfig, args []string) tea.Cmd {
	if agent.Name == "" {
		return m.showToast(toastWarn, uiText("agent_not_found_052"))
	}
	if len(args) == 0 {
		m.appendLog(uiText("voice"), fmt.Sprintf(uiText("agent_voice_usage"), agent.Name))
		m.syncLayout()
		return nil
	}
	settings, keys := config.LoadGlobalSettings(), m.orch.Keystore
	value := strings.TrimSpace(strings.Join(args[1:], " "))
	localDraft := m.voiceDraft
	if !strings.EqualFold(localDraft.agent, agent.Name) {
		localDraft = agentVoiceDraft{}
	}
	operation := strings.ToLower(args[0])
	switch operation {
	case "provider":
		if value == "fedvoice" || value == elevenlabs.Provider {
			agent.VoiceProvider = value
			return m.saveAgentVoice(agent)
		}
	case "model":
		if agent.VoiceProvider == elevenlabs.Provider && len(value) <= 200 {
			agent.ElevenLabsSpeechModel = value
			return m.saveAgentVoice(agent)
		}
	case "yes", "no":
		enabled := operation == "yes"
		agent.FedVoiceTTS = &enabled
		if !enabled {
			m.voice.queue = slices.DeleteFunc(m.voice.queue, func(item voiceItem) bool {
				return strings.EqualFold(item.agent, agent.Name)
			})
			if m.voice.cancel != nil && strings.EqualFold(m.voice.agent, agent.Name) {
				m.voice.cancel()
			}
		}
		return m.saveAgentVoice(agent)
	case "use":
		if agent.VoiceProvider == elevenlabs.Provider {
			if value != "default" && !elevenlabs.ValidVoiceID(value) {
				break
			}
			if value == "default" {
				value = ""
			}
			agent.ElevenLabsVoice = value
			return m.saveAgentVoice(agent)
		}
		if voiceID.MatchString(value) {
			agent.FedVoice = value
			return m.saveAgentVoice(agent)
		}
	case "list":
		return m.listVoiceOptions(settings, true)
	case "preview":
		if agent.VoiceProvider == elevenlabs.Provider {
			if value == "default" {
				agent.ElevenLabsVoice = ""
			} else if value != "" {
				if !elevenlabs.ValidVoiceID(value) {
					break
				}
				agent.ElevenLabsVoice = value
			}
			return m.enqueueVoice("preview", agent.Name, uiText("voice_sample"), &agent, nil)
		}
		if len(localDraft.audio) != 0 {
			m.stopVoice()
			m.stopMic()
			m.voicePreview = true
			return m.voiceCommand(func(ctx context.Context) voiceOutputMsg {
				return voiceOutputMsg{text: uiText("agent_voice_draft_ready"), preview: true, err: fedvoice.Play(ctx, bytes.NewReader(localDraft.audio))}
			})
		}
		if value == "" {
			value = agent.FedVoice
		}
		return m.queueVoice(value, agent.Name, uiText("voice_sample"))
	case "discard":
		m.voiceDraftRequests++
		if localDraft.agent != "" {
			m.voiceDraft = agentVoiceDraft{}
		}
		return m.showToast(toastInfo, uiText("agent_voice_discarded"))
	case "accept":
		if len(localDraft.audio) != 0 {
			return m.scopedVoiceTask(func(ctx context.Context) tea.Msg {
				client, err := openVoiceClient(ctx, settings, keys)
				if err == nil {
					defer client.Close()
					err = client.SaveVoice(ctx, localDraft.id, localDraft.audio, localDraft.sample)
				}
				return agentVoiceAcceptMsg{localDraft, err}
			})
		}
	case "reference", "design":
		id, content, found := strings.Cut(value, " ")
		if !found || !voiceID.MatchString(id) || strings.Contains(id, "/") {
			break
		}
		draft := agentVoiceDraft{agent: agent.Name, id: id}
		m.voiceDraftRequests++
		draft.request = m.voiceDraftRequests
		workspace := m.orch.Paths.WorkspaceDir()
		return m.scopedVoiceTask(func(ctx context.Context) tea.Msg {
			var err error
			if operation == "reference" {
				path := strings.Trim(strings.TrimSpace(content), "\"'")
				if !filepath.IsAbs(path) && !strings.HasPrefix(path, "~") {
					path = filepath.Join(workspace, path)
				}
				path = config.ExpandPath(path)
				var info os.FileInfo
				info, err = os.Stat(path)
				if err == nil && !info.Mode().IsRegular() {
					err = fmt.Errorf("%s", uiText("voice_reference_format"))
				}
				if err == nil {
					var file *os.File
					file, err = os.Open(path)
					if err == nil {
						defer file.Close()
						draft.audio, err = fedvoice.ReadVoiceSample(file)
					}
				}
			} else {
				var client *fedvoice.Client
				client, err = openVoiceClient(ctx, settings, keys)
				if err == nil {
					defer client.Close()
					draft.sample = uiText("voice_sample")
					draft.audio, err = client.Design(ctx, draft.sample, strings.TrimSpace(content))
				}
			}
			return agentVoiceDraftMsg{draft, err}
		})
	}
	return m.showToast(toastInfo, fmt.Sprintf(uiText("agent_voice_usage"), agent.Name))
}

func (m *Model) saveAgentVoice(agent config.AgentConfig) tea.Cmd {
	if err := m.orch.Agents.SaveAgent(agent); err != nil {
		return m.showToast(toastError, fmt.Sprintf(uiText("voice_operation_failed"), err))
	}
	if strings.EqualFold(m.orch.ActiveAgent().Name, agent.Name) {
		m.orch.SelectAgent(agent.Name)
	}
	m.refreshPromptAndSuggestions()
	m.syncLayout()
	return m.showToast(toastSuccess, uiText("voice_settings_saved"))
}

func (m *Model) finishAgentVoiceAccept(msg agentVoiceAcceptMsg) tea.Cmd {
	if msg.err != nil {
		return m.finishVoiceOutput(voiceOutputMsg{err: msg.err})
	}
	agent, ok := m.orch.Agents.GetAgent(msg.agent)
	if !ok {
		return m.showToast(toastWarn, uiText("agent_not_found_052")+msg.agent)
	}
	if m.voiceDraft.agent == msg.agent && m.voiceDraft.id == msg.id && bytes.Equal(m.voiceDraft.audio, msg.audio) {
		m.voiceDraft = agentVoiceDraft{}
	}
	agent.FedVoice = msg.id
	if m.onb != nil && m.onb.step == onbStepVoice && strings.EqualFold(m.onb.draft.Name, msg.agent) {
		m.onb.draft.FedVoice = msg.id
		m.showOnboardingStep(onbStepVoice)
		return m.showToast(toastSuccess, uiText("agent_voice_accepted"))
	}
	return m.saveAgentVoice(agent)
}

package tools

import (
	"bytes"
	"context"
	"strings"
	"time"

	"github.com/rock-lab/fedlite/internal/i18n"
)

const backgroundLogLimit = 32 << 10

type BackgroundJobEvent struct {
	ID         string
	NeedsInput bool
	Failed     bool
}

func StartBackgroundJob(ctx context.Context, workspace, team, command string, notify func(BackgroundJobEvent)) (string, error) {
	s, err := startTerminalSession(ctx, workspace, team, command, nil, true)
	if err != nil {
		return "", err
	}
	go s.watchBackgroundJob(notify)
	return s.id, nil
}

func (s *terminalSession) backgroundOutput() (string, uint64, time.Time, bool, bool) {
	s.mu.Lock()
	raw := bytes.Clone(s.rawBuf.Bytes())
	version, last, exited, stopped := s.outputVersion, s.lastOutputAt, s.exited, s.closed
	s.mu.Unlock()
	return s.scrubSecrets(cleanTerminalBytes(raw)), version, last, exited, stopped
}

// Silence alone is not a request for input. PTY applications have no generic
// prompt protocol, so notify only on recognizable prompts after output settles.
func backgroundPrompt(text string) bool {
	last := lastNonEmptyLine(text)
	return isPasswordPromptText(text) || choicePromptRe.MatchString(last) ||
		(promptKeywordRe.MatchString(last) && (strings.HasSuffix(last, "?") || strings.HasSuffix(last, ":") || strings.HasSuffix(last, ">")))
}

func (s *terminalSession) watchBackgroundJob(notify func(BackgroundJobEvent)) {
	ticker := time.NewTicker(600 * time.Millisecond)
	defer ticker.Stop()
	var notifiedVersion uint64
	for {
		select {
		case <-s.procDone:
			s.mu.Lock()
			failed := s.exitErr != nil
			s.mu.Unlock()
			if notify != nil {
				notify(BackgroundJobEvent{ID: s.id, Failed: failed})
			}
			return
		case <-ticker.C:
			s.mu.Lock()
			newOutput := s.outputVersion != notifiedVersion && !s.closed && !s.exited && time.Since(s.lastOutputAt) >= 500*time.Millisecond
			s.mu.Unlock()
			if !newOutput {
				continue
			}
			out, version, last, exited, stopped := s.backgroundOutput()
			if !exited && !stopped && time.Since(last) >= 500*time.Millisecond {
				notifiedVersion = version
				if notify != nil && backgroundPrompt(out) {
					notify(BackgroundJobEvent{ID: s.id, NeedsInput: true})
				}
			}
		}
	}
}

func ControlBackgroundJob(ctx context.Context, id, action, input string, onPrompt TerminalPromptCallback) string {
	termMgr.mu.Lock()
	s := termMgr.sessions[id]
	termMgr.mu.Unlock()
	if s == nil || !s.background || !s.backgroundOwnerMatches(TerminalOwnerFrom(ctx)) {
		return i18n.T("background_job_not_found", "Error: Background job not found.")
	}
	if !s.actionMu.TryLock() {
		return i18n.T("background_job_busy", "Error: Another operation is already using this background job.")
	}
	defer s.actionMu.Unlock()
	out, _, _, exited, stopped := s.backgroundOutput()
	status := i18n.T("background_job_running", "running")
	if stopped {
		status = i18n.T("background_job_stopped", "stopped")
	} else if exited {
		<-s.procDone
		s.mu.Lock()
		exitErr := s.exitErr
		s.mu.Unlock()
		status = i18n.T("background_job_exited", "exited successfully")
		if exitErr != nil {
			status = i18n.Tf("background_job_failed", "exited: %v", exitErr)
		}
		out, _, _, _, _ = s.backgroundOutput()
	}
	if action == "logs" {
		return i18n.Tf("background_job_log_tail", "Background job %s (%s), recent output:\n%s", id, status, out)
	}
	if action == "status" {
		return i18n.Tf("background_job_status", "Background job %s: %s", id, status)
	}
	if exited || stopped {
		return i18n.Tf("background_job_status", "Background job %s: %s", id, status)
	}
	if !terminalAuthorized(ctx) {
		return i18n.T("terminal_permission_changed", "Error: Terminal permission changed or the action was cancelled.")
	}
	if action == "stop" {
		s.stopProcess()
		return i18n.Tf("background_job_status", "Background job %s: %s", id, i18n.T("background_job_stopped", "stopped"))
	}
	prompt := tailLines(out, 8)
	secret := isPasswordPromptText(prompt)
	if action == "ask_user" {
		if onPrompt == nil {
			return i18n.T("background_job_no_ui", "Error: No interactive UI is available.")
		}
		var answer string
		var choice string
		choice, answer = onPrompt(id, s.command, prompt, secret)
		if choice != "send" {
			return i18n.T("background_job_no_input", "No input was sent to the background job.")
		}
		input = answer
	} else if secret {
		return i18n.T("background_job_secret", "Error: Use ask_user for a secret prompt.")
	}
	if !terminalAuthorized(ctx) {
		return i18n.T("terminal_permission_changed", "Error: Terminal permission changed or the action was cancelled.")
	}
	if secret {
		s.addSecret(input)
	}
	if !strings.HasSuffix(input, "\n") && !strings.HasSuffix(input, "\r") {
		input += terminalInputNewline()
	}
	if err := s.writeInput([]byte(input)); err != nil {
		return i18n.Tf("background_job_write_failed", "Error writing to background job: %v", err)
	}
	return i18n.Tf("background_job_input_sent", "Input sent to background job %s.", id)
}

// A finished worker cannot receive follow-up turns. Its dispatching agent
// receives the event and has access to its jobs, but not its foreground PTY.
func (s *terminalSession) backgroundOwnerMatches(caller TerminalOwner) bool {
	if caller == s.owner {
		return true
	}
	owner := s.owner
	owner.Worker = ""
	return caller == owner
}

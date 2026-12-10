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

package tools

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	gopty "github.com/aymanbagabas/go-pty"
	"github.com/rock-lab/fedlite/internal/debuglog"
	"github.com/rock-lab/fedlite/internal/i18n"
)

// TerminalPromptCallback handles a prompt explicitly deferred to the user by the agent via ask_user=true.
// action must be "send" (write input to PTY), "delegate" (user handed prompt back to agent), or "abort".
type TerminalPromptCallback func(sessionID, command, promptTail string, isSecret bool) (action string, input string)

var (
	ansiOSCRe     = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	ansiCSIRe     = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
	ansiEscRe     = regexp.MustCompile(`\x1b[@-Z\\-_]`)
	ansiCharsetRe = regexp.MustCompile(`\x1b[()*+./][0-9A-Za-z]`)

	passPromptRe     = regexp.MustCompile(`(?i)(?:password|passphrase|pin\s*:|verification code|one-time|otp\b|sudo\]|\[sudo\])`)
	promptKeywordRe  = regexp.MustCompile(`(?i)(?:enter|input|select|choose|confirm|proceed|continue|overwrite|replace|delete|install|username|login|token|secret|key|y/n|yes/no|press enter|press return|hit enter|any key)`)
	choicePromptRe   = regexp.MustCompile(`(?i)(?:\[[yn]/[yn]\]|\([yn]/[yn]\)|\[yes/no\]|\(yes/no\))\s*:?\s*$`)
	replTailPromptRe = regexp.MustCompile(`(?:>>>|\.{3}|[?$#%])\s*$`)

	termMgr = &terminalManager{
		sessions:   map[string]*terminalSession{},
		foreground: map[TerminalOwner]*terminalSession{},
	}
)

type terminalManager struct {
	mu         sync.Mutex
	seq        atomic.Int64
	sessions   map[string]*terminalSession
	foreground map[TerminalOwner]*terminalSession
}

type terminalSession struct {
	owner           TerminalOwner
	background      bool
	outputVersion   uint64
	actionMu        sync.Mutex
	gitBefore       *terminalGitState
	gitReportOnce   sync.Once
	id              string
	command         string
	pty             gopty.Pty
	cmd             *gopty.Cmd
	mu              sync.Mutex
	rawBuf          bytes.Buffer
	readOffset      int
	lastOutputAt    time.Time
	secrets         []string
	exited          bool
	exitErr         error
	closed          bool
	lastWasPassword bool
	closeOnce       sync.Once
	notifyCh        chan struct{}
	procDone        chan struct{}
	readerDone      chan struct{}
}

// TerminalOwner is supplied by the harness, never by tool arguments.
type TerminalOwner struct{ Team, Conversation, Agent, Worker string }
type terminalOwnerKey struct{}
type terminalAuthorizeKey struct{}

func WithTerminalAuthorization(ctx context.Context, authorize func() bool) context.Context {
	return context.WithValue(ctx, terminalAuthorizeKey{}, authorize)
}

func terminalAuthorized(ctx context.Context) bool {
	authorize, _ := ctx.Value(terminalAuthorizeKey{}).(func() bool)
	return ctx.Err() == nil && (authorize == nil || authorize())
}

func WithTerminalOwner(ctx context.Context, owner TerminalOwner) context.Context {
	return context.WithValue(ctx, terminalOwnerKey{}, owner)
}

func TerminalOwnerFrom(ctx context.Context) TerminalOwner {
	owner, _ := ctx.Value(terminalOwnerKey{}).(TerminalOwner)
	return owner
}

// HasActiveTerminalSessions excludes completed background jobs whose log
// tails are retained. A foreground slot still needs attention until released.
func HasActiveTerminalSessions() bool {
	termMgr.mu.Lock()
	defer termMgr.mu.Unlock()
	for _, s := range termMgr.sessions {
		if !s.background {
			return true
		}
		s.mu.Lock()
		active := !s.exited && !s.closed
		s.mu.Unlock()
		if active {
			return true
		}
	}
	return false
}

func CloseAllTerminalSessions() { closeTerminalSessions(func(*terminalSession) bool { return true }) }
func CloseForegroundTerminalSessions() {
	closeTerminalSessions(func(s *terminalSession) bool { return !s.background })
}
func CloseWorkerTerminals(owner TerminalOwner) {
	closeTerminalSessions(func(s *terminalSession) bool { return !s.background && s.owner == owner })
}

func closeTerminalSessions(match func(*terminalSession) bool) {
	termMgr.mu.Lock()
	var list []*terminalSession
	for _, s := range termMgr.sessions {
		if match(s) {
			list = append(list, s)
		}
	}
	termMgr.mu.Unlock()
	for _, s := range list {
		s.terminate()
	}
}

func (s *terminalSession) unregister() {
	termMgr.mu.Lock()
	defer termMgr.mu.Unlock()
	delete(termMgr.sessions, s.id)
	if termMgr.foreground[s.owner] == s {
		delete(termMgr.foreground, s.owner)
	}
}

func cleanTerminalBytes(raw []byte) string {
	s := string(raw)
	s = ansiOSCRe.ReplaceAllString(s, "")
	s = ansiCSIRe.ReplaceAllString(s, "")
	s = ansiCharsetRe.ReplaceAllString(s, "")
	s = ansiEscRe.ReplaceAllString(s, "")
	s = strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\n' && r != '\r' && r != '\t') || r == 0x7f {
			return -1
		}
		return r
	}, s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		if idx := strings.LastIndex(ln, "\r"); idx != -1 {
			lines[i] = ln[idx+1:]
		}
	}
	return strings.Join(lines, "\n")
}

func tailLines(s string, maxLines int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func lastNonEmptyLine(s string) string {
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		if t != "" {
			return t
		}
	}
	return ""
}

func isPasswordPromptText(cleaned string) bool {
	last := lastNonEmptyLine(cleaned)
	if last == "" {
		return false
	}
	return passPromptRe.MatchString(last) && (strings.HasSuffix(last, ":") || strings.HasSuffix(last, "?") || strings.Contains(strings.ToLower(last), "password") || strings.Contains(strings.ToLower(last), "passphrase"))
}

func classifyPromptWait(cleaned string, silentFallback time.Duration) (kind string, isSecret bool, neededIdle time.Duration) {
	last := lastNonEmptyLine(cleaned)
	if last == "" {
		return "long-running / silent", false, silentFallback
	}
	if isPasswordPromptText(cleaned) {
		return "password/secret prompt (use ask_user=true, is_secret=true)", true, 350 * time.Millisecond
	}
	if choicePromptRe.MatchString(last) || strings.HasSuffix(last, "?") {
		return "interactive prompt", false, 550 * time.Millisecond
	}
	if promptKeywordRe.MatchString(last) && (strings.HasSuffix(last, ":") || strings.HasSuffix(last, "]") || strings.HasSuffix(last, ">") || strings.Contains(strings.ToLower(last), "enter")) {
		return "interactive prompt", false, 600 * time.Millisecond
	}
	if strings.HasSuffix(last, ":") || replTailPromptRe.MatchString(last) {
		return "interactive prompt", false, 900 * time.Millisecond
	}
	if !strings.HasSuffix(cleaned, "\n") || promptKeywordRe.MatchString(last) {
		return "interactive prompt", false, 1100 * time.Millisecond
	}
	return "long-running / silent", false, silentFallback
}

func startTerminalSession(ctx context.Context, workspaceDir, teamDir, command string, before *terminalGitState, background bool) (*terminalSession, error) {
	owner := TerminalOwnerFrom(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !terminalAuthorized(ctx) {
		return nil, fmt.Errorf("%s", i18n.T("terminal_permission_changed", "Error: Terminal permission changed or the action was cancelled."))
	}
	termMgr.mu.Lock()
	defer termMgr.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !background {
		if previous := termMgr.foreground[owner]; previous != nil {
			return nil, fmt.Errorf("%s", i18n.Tf("terminal_slot_busy", "Foreground terminal %s is occupied by %q. Resume it to collect the result, answer a prompt, or stop it before starting another command.", previous.id, previous.command))
		}
	}
	p, err := gopty.New()
	if err != nil {
		return nil, err
	}
	_ = p.Resize(120, 36)
	cmd, err := startTerminalShell(p, command, workspaceDir, buildTerminalEnv(teamDir))
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	if unix, ok := p.(gopty.UnixPty); ok {
		_ = unix.Slave().Close()
	}
	id := fmt.Sprintf("term_%d", termMgr.seq.Add(1))
	sess := &terminalSession{
		id: id, owner: owner, background: background, gitBefore: before, command: command,
		pty: p, cmd: cmd, lastOutputAt: time.Now(),
		notifyCh: make(chan struct{}, 1), procDone: make(chan struct{}), readerDone: make(chan struct{}),
	}
	termMgr.sessions[id] = sess
	if !background {
		termMgr.foreground[owner] = sess
	}
	if !background {
		sess.actionMu.Lock()
	}
	go sess.readLoop()
	go sess.waitLoop()
	return sess, nil
}

func (s *terminalSession) signalOutput() {
	select {
	case s.notifyCh <- struct{}{}:
	default:
	}
}

func (s *terminalSession) readLoop() {
	defer close(s.readerDone)
	defer debuglog.RecoverWorker("pty.readLoop:" + s.id)
	buf := make([]byte, 4096)
	for {
		n, err := s.pty.Read(buf)
		if n > 0 {
			s.mu.Lock()
			s.rawBuf.Write(buf[:n])
			s.outputVersion++
			if s.background && s.rawBuf.Len() > backgroundLogLimit {
				s.rawBuf.Next(s.rawBuf.Len() - backgroundLogLimit)
			}
			s.lastOutputAt = time.Now()
			s.mu.Unlock()
			s.signalOutput()
		}
		if err != nil {
			return
		}
	}
}

func (s *terminalSession) closePtyOnce() {
	s.closeOnce.Do(func() {
		_ = s.pty.Close()
	})
}

func (s *terminalSession) waitLoop() {
	defer close(s.procDone)
	defer s.closePtyOnce()
	defer debuglog.RecoverWorker("pty.waitLoop:" + s.id)
	err := s.cmd.Wait()
	s.mu.Lock()
	s.exited = true
	s.exitErr = err
	s.mu.Unlock()

	select {
	case <-s.readerDone:
	case <-time.After(250 * time.Millisecond):
		go s.closePtyOnce()
		select {
		case <-s.readerDone:
		case <-time.After(150 * time.Millisecond):
		}
	}
	s.signalOutput()
}

func (s *terminalSession) addSecret(secret string) {
	if secret == "" {
		return
	}
	s.mu.Lock()
	s.secrets = append(s.secrets, secret)
	s.mu.Unlock()
}

func (s *terminalSession) scrubSecrets(text string) string {
	s.mu.Lock()
	secrets := append([]string(nil), s.secrets...)
	s.mu.Unlock()
	out := text
	for _, sec := range secrets {
		if sec != "" {
			out = strings.ReplaceAll(out, sec, "[REDACTED]")
		}
	}
	return out
}

func (s *terminalSession) unreadCleaned() (cleaned string, snapshotLen int, lastOut time.Time, exited bool, exitErr error) {
	s.mu.Lock()
	rawAll := s.rawBuf.Bytes()
	start := s.readOffset
	if start > len(rawAll) {
		start = len(rawAll)
	}
	slice := append([]byte(nil), rawAll[start:]...)
	snapshotLen = len(rawAll)
	lastOut = s.lastOutputAt
	exited = s.exited
	exitErr = s.exitErr
	s.mu.Unlock()

	cleaned = s.scrubSecrets(cleanTerminalBytes(slice))
	return cleaned, snapshotLen, lastOut, exited, exitErr
}

func (s *terminalSession) markRead(offset int) {
	s.mu.Lock()
	if offset > s.readOffset {
		s.readOffset = offset
	}
	s.mu.Unlock()
}

func (s *terminalSession) writeInput(data []byte) error {
	s.mu.Lock()
	if s.closed || s.exited {
		s.mu.Unlock()
		return io.ErrClosedPipe
	}
	s.lastOutputAt = time.Now()
	s.mu.Unlock()
	_, err := s.pty.Write(data)
	return err
}

func (s *terminalSession) terminate() {
	s.stopProcess()
	s.unregister()
}

func (s *terminalSession) stopProcess() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		<-s.procDone
		return
	}
	s.closed = true
	if !s.exited && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	s.mu.Unlock()
	go s.closePtyOnce()
	<-s.procDone
}

func (s *terminalSession) finish() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	go s.closePtyOnce()
	s.unregister()
}

const DefaultTerminalTimeoutSeconds = 600

// runUntilPausedOrExit runs until the process exits or stalls/prompts, ALWAYS returning control to the agent (no user popup).
func (s *terminalSession) runUntilPausedOrExit(ctx context.Context, logFn func(string), silentFallback time.Duration) string {
	if silentFallback <= 0 {
		silentFallback = DefaultTerminalTimeoutSeconds * time.Second
	}
	startWait := time.Now()
	lastLoggedOffset := s.readOffset
	lastWaitEmit := time.Time{}
	emitWaitCountdown := func(d time.Duration) {
		if logFn == nil {
			return
		}
		if !lastWaitEmit.IsZero() && time.Since(lastWaitEmit) < 900*time.Millisecond {
			return
		}
		secs := int(d.Seconds() + 0.5)
		if secs < 1 {
			secs = 1
		}
		lastWaitEmit = time.Now()
		logFn(fmt.Sprintf("[TERM_WAIT] %d", secs))
	}
	emitWaitCountdown(silentFallback)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	flushLogs := func() {
		if logFn == nil {
			return
		}
		s.mu.Lock()
		rawAll := s.rawBuf.Bytes()
		if lastLoggedOffset > len(rawAll) {
			lastLoggedOffset = len(rawAll)
		}
		delta := append([]byte(nil), rawAll[lastLoggedOffset:]...)
		newEnd := len(rawAll)
		s.mu.Unlock()

		if len(delta) == 0 {
			return
		}
		lastNL := bytes.LastIndexByte(delta, '\n')
		if lastNL == -1 {
			return
		}
		chunk := s.scrubSecrets(cleanTerminalBytes(delta[:lastNL+1]))
		s.mu.Lock()
		if lastLoggedOffset+lastNL+1 <= newEnd {
			lastLoggedOffset += lastNL + 1
		}
		s.mu.Unlock()
		for _, ln := range strings.Split(strings.TrimRight(chunk, "\n"), "\n") {
			clean := b64JunkRe.ReplaceAllString(strings.TrimRight(ln, "\r\n"), "<base64_chunk_omitted>")
			if clean != "" {
				logFn(clean)
			}
		}
	}

	for {
		select {
		case <-ctx.Done():
			s.terminate()
			return "Error: Command aborted by user."

		case <-s.procDone:
			flushLogs()
			out, snapLen, _, _, exitErr := s.unreadCleaned()
			s.markRead(snapLen)
			if logFn != nil {
				if tail := tailLines(out, 2); tail != "" && !strings.HasSuffix(out, "\n") {
					logFn(tail)
				}
			}
			s.finish()
			res := fmt.Sprintf("OUTPUT:\n%s", strings.TrimRight(out, "\n"))
			if exitErr != nil {
				res += fmt.Sprintf("\nEXIT_ERROR: %v", exitErr)
			}
			return res

		case <-s.notifyCh:
			flushLogs()
			emitWaitCountdown(silentFallback)

		case <-ticker.C:
			flushLogs()
			out, snapLen, lastOut, exited, _ := s.unreadCleaned()
			if exited {
				continue
			}
			refTime := lastOut
			if startWait.After(refTime) {
				refTime = startWait
			}
			idle := time.Since(refTime)

			kind, isSecret, neededIdle := classifyPromptWait(out, silentFallback)
			if idle < neededIdle {
				continue
			}

			s.mu.Lock()
			s.lastWasPassword = isSecret
			s.mu.Unlock()
			s.markRead(snapLen)
			secNote := ""
			if isSecret {
				secNote = "\nSECURITY: This looks like a password/secret prompt. Defer directly to the user with resume_terminal_command(session_id=%q, ask_user=true, is_secret=true) so the secret never passes through your context."
				secNote = fmt.Sprintf(secNote, s.id)
			}
			return fmt.Sprintf(
				"[TERMINAL PAUSED — WAITING FOR INPUT OR CONTINUATION]\nSession ID: %s\nCommand: %s\nDetected State: %s\nIntermediate Output:\n%s%s\n\nAvailable Actions:\n- Respond yourself: resume_terminal_command(session_id=%q, input=...)\n- Keep waiting (long-running command): resume_terminal_command(session_id=%q, wait_only=true)\n- Defer to the user (e.g. passwords/secrets/personal choice): resume_terminal_command(session_id=%q, ask_user=true, prompt=..., is_secret=...)\n- Send Ctrl+D: resume_terminal_command(session_id=%q, send_eof=true)\n- Stop process: resume_terminal_command(session_id=%q, terminate=true)",
				s.id, s.command, kind, strings.TrimRight(out, "\n"), secNote, s.id, s.id, s.id, s.id, s.id,
			)
		}
	}
}

func RunTerminalCommand(ctx context.Context, workspaceDir, teamDir, command string, logFn func(string)) string {
	return RunTerminalCommandWithTimeout(ctx, workspaceDir, teamDir, command, DefaultTerminalTimeoutSeconds*time.Second, logFn)
}

func RunTerminalCommandWithTimeout(ctx context.Context, workspaceDir, teamDir, command string, timeout time.Duration, logFn func(string), report ...func(string)) string {
	if timeout <= 0 {
		timeout = DefaultTerminalTimeoutSeconds * time.Second
	}
	if logFn != nil {
		logFn("Running command: " + command)
	}
	var before *terminalGitState
	if len(report) > 0 && report[0] != nil {
		before = terminalGitBefore(ctx, workspaceDir)
	}
	sess, err := startTerminalSession(ctx, workspaceDir, teamDir, command, before, false)
	if err != nil {
		return fmt.Sprintf("Error: %v", err)
	}
	defer sess.actionMu.Unlock()
	defer sess.reportGitChanges(ctx, report)
	return sess.runUntilPausedOrExit(ctx, logFn, timeout)
}

func ResumeTerminalCommand(
	ctx context.Context,
	sessionID string,
	input string,
	appendNewline bool,
	sendEOF bool,
	waitOnly bool,
	askUser bool,
	userPrompt string,
	isSecret bool,
	terminate bool,
	timeout time.Duration,
	logFn func(string),
	onPrompt TerminalPromptCallback,
	report ...func(string),
) string {
	sid := strings.TrimSpace(sessionID)
	termMgr.mu.Lock()
	sess, ok := termMgr.sessions[sid]
	termMgr.mu.Unlock()
	if !ok || sess == nil || sess.background || sess.owner != TerminalOwnerFrom(ctx) {
		return fmt.Sprintf("Error: Terminal session '%s' not found or already exited.", sid)
	}

	if !sess.actionMu.TryLock() {
		return i18n.T("terminal_resume_busy", "Error: Another operation is already using this terminal.")
	}
	defer sess.actionMu.Unlock()
	if !terminalAuthorized(ctx) {
		return i18n.T("terminal_permission_changed", "Error: Terminal permission changed or the action was cancelled.")
	}
	sess.mu.Lock()
	closed := sess.closed
	sess.mu.Unlock()
	if closed {
		return fmt.Sprintf("Error: Terminal session '%s' not found or already exited.", sid)
	}

	defer sess.reportGitChanges(ctx, report)

	if terminate {
		sess.stopProcess()
		out, snapLen, _, _, _ := sess.unreadCleaned()
		sess.markRead(snapLen)
		sess.unregister()
		if strings.TrimSpace(out) != "" {
			return fmt.Sprintf("Terminal session '%s' terminated.\nRemaining Output:\n%s", sid, strings.TrimRight(out, "\n"))
		}
		return fmt.Sprintf("Terminal session '%s' terminated.", sid)
	}

	checkAlreadyExited := func() (string, bool) {
		out, snapLen, _, exited, exitErr := sess.unreadCleaned()
		if exited {
			<-sess.procDone
			out, snapLen, _, _, exitErr = sess.unreadCleaned()
			sess.markRead(snapLen)
			sess.finish()
			res := fmt.Sprintf("OUTPUT:\n%s", strings.TrimRight(out, "\n"))
			if exitErr != nil {
				res += fmt.Sprintf("\nEXIT_ERROR: %v", exitErr)
			}
			return res, true
		}
		return "", false
	}
	if res, done := checkAlreadyExited(); done {
		return res
	}

	if askUser {
		if onPrompt == nil {
			return fmt.Sprintf("Error: Interactive user UI is unavailable to handle ask_user=true for session '%s'.", sid)
		}
		out, snapLen, _, _, _ := sess.unreadCleaned()
		sess.markRead(snapLen)
		promptTail := strings.TrimSpace(userPrompt)
		if promptTail == "" {
			promptTail = tailLines(out, 8)
		}
		if promptTail == "" {
			sess.mu.Lock()
			raw := bytes.Clone(sess.rawBuf.Bytes())
			sess.mu.Unlock()
			promptTail = tailLines(sess.scrubSecrets(cleanTerminalBytes(raw)), 8)
		}
		if promptTail == "" {
			promptTail = "(Command is waiting for user input)"
		}
		effSecret := isSecret || isPasswordPromptText(promptTail) || isPasswordPromptText(out)
		action, userInput := onPrompt(sess.id, sess.command, promptTail, effSecret)
		if ctx.Err() != nil {
			sess.terminate()
			return "Error: Command aborted by user."
		}
		if !terminalAuthorized(ctx) {
			return i18n.T("terminal_permission_changed", "Error: Terminal permission changed or the action was cancelled.")
		}
		if action == "abort" {
			sess.terminate()
			return "Error: Command canceled by user."
		}
		if action == "delegate" {
			return fmt.Sprintf("[USER DEFERRED PROMPT BACK TO AGENT]\nSession ID: %s\nCommand: %s\nThe user pressed Tab to hand this prompt back to you. Respond with resume_terminal_command(session_id=%q, input=...) or terminate=true.", sess.id, sess.command, sess.id)
		}
		sess.mu.Lock()
		sess.lastWasPassword = false
		sess.mu.Unlock()
		if effSecret && userInput != "" {
			sess.addSecret(userInput)
		}
		payload := userInput
		if !strings.HasSuffix(payload, "\n") && !strings.HasSuffix(payload, "\r") {
			payload += terminalInputNewline()
		}
		if err := sess.writeInput([]byte(payload)); err != nil {
			sess.terminate()
			return fmt.Sprintf("Error writing to terminal session %s: %v", sid, err)
		}
		return sess.runUntilPausedOrExit(ctx, logFn, timeout)
	}

	if timeout <= 0 {
		timeout = DefaultTerminalTimeoutSeconds * time.Second
	}
	switch {
	case sendEOF:
		if logFn != nil {
			logFn(fmt.Sprintf("Sending EOF (Ctrl+D) to %s", sid))
		}
		if err := sess.writeInput([]byte{4}); err != nil {
			sess.terminate()
			return fmt.Sprintf("Error sending EOF to %s: %v", sid, err)
		}
	case !waitOnly:
		if input == "" {
			return "Error: Specify 'input', 'wait_only=true', 'send_eof=true', 'ask_user=true', or 'terminate=true'."
		}
		payload := input
		if appendNewline && payload != "\x03" && !strings.HasSuffix(payload, "\n") && !strings.HasSuffix(payload, "\r") {
			payload += terminalInputNewline()
		}
		if logFn != nil {
			logFn(fmt.Sprintf("Resuming %s with agent input", sid))
		}
		if err := sess.writeInput([]byte(payload)); err != nil {
			sess.terminate()
			return fmt.Sprintf("Error writing input to %s: %v", sid, err)
		}
	default:
		if logFn != nil {
			logFn(fmt.Sprintf("Waiting on %s (%ds)...", sid, int(timeout.Seconds())))
		}
	}

	return sess.runUntilPausedOrExit(ctx, logFn, timeout)
}

func terminalInputNewline() string {
	if runtime.GOOS == "windows" {
		return "\r"
	}
	return "\n"
}

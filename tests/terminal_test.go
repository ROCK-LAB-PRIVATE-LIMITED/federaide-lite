package tests

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/rock-lab/fedlite/internal/tools"
)

func TestTerminalPasswordEchoIsRedacted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell")
	}
	t.Setenv("SHELL", "/bin/sh")
	t.Cleanup(tools.CloseAllTerminalSessions)
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()

	const password = "test-fixture-password"
	var logs []string
	logLine := func(line string) {
		logs = append(logs, line)
	}
	out := tools.RunTerminalCommandWithTimeout(ctx, dir, dir,
		`printf 'Password: '; IFS= read -r value; printf 'echoed %s\n' "$value"`, 3*time.Second, logLine)
	_, sessionPart, found := strings.Cut(out, "\nSession ID: ")
	if !found || !strings.Contains(out, "This looks like a password/secret prompt") {
		t.Fatalf("terminal did not pause for a password: %s", out)
	}
	sessionID, _, _ := strings.Cut(sessionPart, "\n")
	var secretPrompt bool
	out = tools.ResumeTerminalCommand(ctx, sessionID, "", false, false, false, true, "Password:", false, false,
		3*time.Second, logLine, func(_, _, _ string, isSecret bool) (string, string) {
			secretPrompt = isSecret
			return "send", password
		})

	if !secretPrompt {
		t.Fatal("password was requested as visible input")
	}
	streamed := strings.Join(logs, "\n")
	if strings.Contains(out, password) || strings.Contains(streamed, password) {
		t.Fatal("password was exposed in terminal output")
	}
	if !strings.Contains(out, "echoed [REDACTED]") || !strings.Contains(streamed, "echoed [REDACTED]") {
		t.Fatalf("expected redaction in terminal result and streamed output: %q, %q", out, streamed)
	}
}

//go:build !windows

package tools

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestParallelForegroundTerminalsHaveScopedSessionIDs(t *testing.T) {
	t.Cleanup(CloseAllTerminalSessions)
	dir := t.TempDir()
	owner := TerminalOwner{Team: dir, Conversation: "chat", Agent: "agent"}
	ctx := WithTerminalOwner(context.Background(), owner)
	commands := []string{
		`printf 'Enter first value: '; read value; printf 'first:%s\n' "$value"`,
		`printf 'Enter second value: '; read value; printf 'second:%s\n' "$value"`,
	}
	results := make([]chan string, len(commands))
	for i, command := range commands {
		results[i] = make(chan string, 1)
		go func() {
			results[i] <- RunTerminalCommandWithTimeout(ctx, dir, dir, command, 3*time.Second, nil)
		}()
	}
	ids := make([]string, len(results))
	sessionID := regexp.MustCompile(`term_\d+`)
	for i, result := range results {
		paused := <-result
		ids[i] = sessionID.FindString(paused)
		if ids[i] == "" || !strings.Contains(paused, "PAUSED") {
			t.Errorf("terminal %d should pause: %s", i, paused)
		}
	}
	if t.Failed() || ids[0] == ids[1] {
		t.Fatalf("expected two distinct sessions, got %v", ids)
	}
	resume := func(ctx context.Context, id, input string) string {
		return ResumeTerminalCommand(ctx, id, input, true, false, false, false, "", false, false, 3*time.Second, nil, nil)
	}
	for _, other := range []TerminalOwner{
		{Team: dir, Conversation: "chat", Agent: "other"},
		{Team: dir, Conversation: "chat", Agent: "agent", Worker: "worker"},
	} {
		otherCtx := WithTerminalOwner(context.Background(), other)
		if got := resume(otherCtx, ids[0], "wrong"); !strings.Contains(got, "not found") {
			t.Fatalf("%+v resumed another owner's terminal: %s", other, got)
		}
	}
	if got := resume(ctx, ids[1], "two"); !strings.Contains(got, "second:two") {
		t.Fatalf("second session output: %s", got)
	}
	if got := resume(ctx, ids[0], "one"); !strings.Contains(got, "first:one") {
		t.Fatalf("first session output: %s", got)
	}
}

func TestBackgroundJobSurvivesTurnAndNotifies(t *testing.T) {
	t.Cleanup(CloseAllTerminalSessions)
	dir := t.TempDir()
	ownerCtx := WithTerminalOwner(context.Background(), TerminalOwner{Team: dir, Conversation: "chat", Agent: "agent"})
	turn, cancel := context.WithCancel(ownerCtx)
	events := make(chan BackgroundJobEvent, 4)
	id, err := StartBackgroundJob(turn, dir, dir, `printf 'Enter value: '; read value; printf 'job-done:%s\n' "$value"`, func(e BackgroundJobEvent) { events <- e })
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	next := func() BackgroundJobEvent {
		t.Helper()
		select {
		case e := <-events:
			return e
		case <-time.After(5 * time.Second):
			t.Fatal("no job event")
			return BackgroundJobEvent{}
		}
	}
	if e := next(); e.ID != id || !e.NeedsInput {
		t.Fatalf("expected prompt: %+v", e)
	}
	if got := ControlBackgroundJob(context.Background(), id, "status", "", nil); !strings.Contains(got, "not found") {
		t.Fatalf("unexpected job access: %s", got)
	}
	if got := ControlBackgroundJob(ownerCtx, id, "input", "answer", nil); !strings.Contains(got, "Input sent") {
		t.Fatal(got)
	}
	if e := next(); e.ID != id || e.NeedsInput || e.Failed {
		t.Fatalf("expected successful exit: %+v", e)
	}
	if got := ControlBackgroundJob(ownerCtx, id, "logs", "", nil); !strings.Contains(got, "job-done:answer") {
		t.Fatal(got)
	}
}

func TestTerminalExitedWhilePausedRetainsOutput(t *testing.T) {
	t.Cleanup(CloseAllTerminalSessions)
	ctx := WithTerminalOwner(context.Background(), TerminalOwner{Agent: "retains-output"})
	dir := t.TempDir()
	s, err := startTerminalSession(ctx, dir, dir, `printf 'final result\n'`, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	s.actionMu.Unlock()
	select {
	case <-s.procDone:
	case <-time.After(5 * time.Second):
		t.Fatal("process did not exit")
	}
	if got := RunTerminalCommand(ctx, dir, dir, "printf next", nil); !strings.Contains(got, "next") {
		t.Fatal(got)
	}
	got := ResumeTerminalCommand(ctx, s.id, "", true, false, true, false, "", false, false, time.Second, nil, nil)
	if !strings.Contains(got, "final result") {
		t.Fatal(got)
	}
}

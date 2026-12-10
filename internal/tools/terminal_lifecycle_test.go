//go:build !windows

package tools

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestTerminalForegroundSlotAndOwner(t *testing.T) {
	t.Cleanup(CloseAllTerminalSessions)
	dir := t.TempDir()
	owner := TerminalOwner{Team: dir, Conversation: "chat", Agent: "agent"}
	ctx := WithTerminalOwner(context.Background(), owner)
	paused := RunTerminalCommandWithTimeout(ctx, dir, dir, `printf 'Enter value: '; read value; printf 'final:%s\n' "$value"`, 3*time.Second, nil)
	id := regexp.MustCompile(`term_\d+`).FindString(paused)
	if id == "" || !strings.Contains(paused, "PAUSED") {
		t.Fatalf("expected pause: %s", paused)
	}
	if got := RunTerminalCommand(ctx, dir, dir, "printf wrong", nil); !strings.Contains(got, "occupied") {
		t.Fatalf("expected occupied slot: %s", got)
	}
	other := owner
	other.Worker = "worker"
	otherCtx := WithTerminalOwner(context.Background(), other)
	resume := func(ctx context.Context, input string, wait bool) string {
		return ResumeTerminalCommand(ctx, id, input, true, false, wait, false, "", false, false, 3*time.Second, nil, nil)
	}
	if got := resume(otherCtx, "wrong", false); !strings.Contains(got, "not found") {
		t.Fatalf("worker resumed another owner: %s", got)
	}
	if got := RunTerminalCommand(otherCtx, dir, dir, "printf worker-ok", nil); !strings.Contains(got, "worker-ok") {
		t.Fatalf("separate worker slot: %s", got)
	}
	if got := resume(ctx, "answer", false); !strings.Contains(got, "final:answer") {
		t.Fatalf("missing final output: %s", got)
	}
	if got := RunTerminalCommand(ctx, dir, dir, "printf new-command", nil); !strings.Contains(got, "new-command") {
		t.Fatalf("slot was not released: %s", got)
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

func TestTerminalExitedWhilePausedRetainsSlot(t *testing.T) {
	t.Cleanup(CloseAllTerminalSessions)
	ctx := WithTerminalOwner(context.Background(), TerminalOwner{Agent: "retains-slot"})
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
	if got := RunTerminalCommand(ctx, dir, dir, "printf wrong", nil); !strings.Contains(got, "occupied") {
		t.Fatal(got)
	}
	got := ResumeTerminalCommand(ctx, s.id, "", true, false, true, false, "", false, false, time.Second, nil, nil)
	if !strings.Contains(got, "final result") {
		t.Fatal(got)
	}
	if got := RunTerminalCommand(ctx, dir, dir, "printf next", nil); !strings.Contains(got, "next") {
		t.Fatal(got)
	}
}

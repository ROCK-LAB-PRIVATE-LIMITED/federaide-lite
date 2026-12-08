package tui

import (
	"testing"

	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/session"
)

func TestQueuedHooksExpireWhenSameChatIsReloaded(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	sm := session.NewSessionManager(config.NewPaths(t.TempDir()), nil, nil, nil)
	hooks := NewHooks()
	defer hooks.Close()

	old := hooks.ForSession(sm.Scope())
	old.OnAIMessageDelta("Rita", "old delta")
	old.OnTurnEnd("Rita")
	sm.SetCurrentSession(sm.CurrentSessionID(), nil)

	current := hooks.ForSession(sm.Scope())
	current.OnAIMessageDelta("Rita", "new delta")
	current.OnAIMessageDelta("Rita", "latest delta")
	old.OnLog("Rita", "old late log")
	if len(hooks.queue) != 3 {
		t.Fatalf("expected two old events and one coalesced new delta, got %d", len(hooks.queue))
	}

	var m Model
	for _, event := range hooks.queue[:2] {
		if _, cmd := m.Update(event); cmd != nil || len(m.items) != 0 {
			t.Fatal("stale callback reached the model")
		}
	}
	event := hooks.queue[2].(sessionHookMsg)
	if !event.session.IsCurrent() || event.msg.(aiDeltaMsg).fullText != "latest delta" {
		t.Fatal("current callback was lost or overwritten")
	}
}

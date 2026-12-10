package react

import (
	"github.com/rock-lab/fedlite/internal/config"
	"testing"
)

func TestTerminalResumePolicy(t *testing.T) {
	var agent config.AgentConfig
	if allowed, _ := terminalPolicy(agent, ModeSafe, "resume_terminal_command"); allowed {
		t.Fatal("resume allowed in PLAN without allowlisting")
	}
	agent.SetToolPermission("run_terminal_command", config.ToolSafe)
	if allowed, confirm := terminalPolicy(agent, ModeSafe, "resume_terminal_command"); !allowed || !confirm {
		t.Fatal("resume should require confirmation for state changes")
	}
	agent.SetToolPermission("resume_terminal_command", config.ToolDisabled)
	if allowed, _ := terminalPolicy(agent, ModeFullAuto, "resume_terminal_command"); allowed {
		t.Fatal("disabled tool allowed in EXECUTE")
	}
	if got := validateResumeTerminalArgs(map[string]any{"session_id": "term_5", "wait_only": true, "terminate": true}); got == "" {
		t.Fatal("conflicting actions accepted")
	}
}

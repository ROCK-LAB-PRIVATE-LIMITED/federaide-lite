package react

import (
	"context"
	"strings"

	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/i18n"
	"github.com/rock-lab/fedlite/internal/llm"
	"github.com/rock-lab/fedlite/internal/tools"
)

const backgroundJobTool = "background_terminal_job"

// TerminalRuntime lets the registry check live mode and enqueue job events
// without retaining the dispatching turn's context.
type TerminalRuntime struct {
	Mode   func() OperatingMode
	Notify func(tools.BackgroundJobEvent)
}

func terminalPolicy(agent config.AgentConfig, mode OperatingMode, tool string) (allowed, confirm bool) {
	permission := agent.ToolPermission(tool)
	if tool == "resume_terminal_command" {
		launch := agent.ToolPermission("run_terminal_command")
		if launch == config.ToolDisabled {
			return false, false
		}
		if launch == config.ToolSafe && permission != config.ToolDisabled {
			permission = config.ToolSafe
		}
	}
	if permission == config.ToolDisabled || (mode == ModeSafe && permission != config.ToolSafe) {
		return false, false
	}
	return true, mode != ModeFullAuto
}

func backgroundJobDefinition() llm.ToolDefinition {
	return llm.ToolDefinition{Type: "function", Function: llm.FunctionDefinition{Name: backgroundJobTool,
		Description: "Manage a terminal job that outlives this turn. Start returns a job ID. Use that ID to check status, read recent logs, answer a prompt, defer a prompt to the user, or stop. Exit and recognized prompts schedule a follow-up turn.",
		Parameters: map[string]any{"type": "object", "required": []string{"action"}, "additionalProperties": false, "properties": map[string]any{
			"action":  map[string]any{"type": "string", "enum": []string{"start", "status", "logs", "input", "ask_user", "stop"}},
			"command": map[string]any{"type": "string"}, "job_id": map[string]any{"type": "string"}, "input": map[string]any{"type": "string"},
		}}}}
}

func validateBackgroundJobArgs(args map[string]any) bool {
	action, _ := args["action"].(string)
	key := "job_id"
	switch action {
	case "start":
		key = "command"
	case "status", "logs", "input", "ask_user", "stop":
	default:
		return false
	}
	value, ok := args[key].(string)
	if !ok || strings.TrimSpace(value) == "" || (key == "job_id" && !validTermSessionIDRe.MatchString(value)) {
		return false
	}
	if action == "input" {
		if _, ok := args["input"].(string); !ok {
			return false
		}
	}
	for k := range args {
		if k != "action" && k != key && !(action == "input" && k == "input") {
			return false
		}
	}
	return true
}

func terminalPermissionError() string {
	return i18n.T("terminal_permission_changed", "Error: Terminal permission changed or the action was cancelled.")
}

func terminalContext(ctx context.Context, owner tools.TerminalOwner) context.Context {
	owner.Worker = tools.TerminalOwnerFrom(ctx).Worker
	return tools.WithTerminalOwner(ctx, owner)
}

package orchestrator

import (
	"context"
	"slices"
	"strings"

	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/react"
	"github.com/rock-lab/fedlite/internal/tools"
)

// turnInput is owned by turnLock and belongs to the current chat and batch.
type turnInput struct {
	started, handlingTool bool
	beforeTurn            []string
	toolRemarks           []string
	followUps             []string
}

func hasQueuedAgent(queue []config.AgentConfig, name string) bool {
	return slices.ContainsFunc(queue, func(agent config.AgentConfig) bool { return agent.Name == name })
}

func (o *Orchestrator) inputForLocked(name string) *turnInput {
	if o.turnInputs == nil {
		o.turnInputs = make(map[string]*turnInput)
	}
	if o.turnInputs[name] == nil {
		o.turnInputs[name] = &turnInput{}
	}
	return o.turnInputs[name]
}

func (o *Orchestrator) queuePromptLocked(destinations []string, text string) bool {
	if len(destinations) == 0 {
		return false
	}
	seen := make(map[string]bool, len(destinations))
	for _, name := range destinations {
		if !o.runningAgents[name] && !hasQueuedAgent(o.turnQueue, name) && !hasQueuedAgent(o.pausedQueue, name) {
			return false
		}
		seen[name] = true
	}
	for name := range seen {
		input := o.inputForLocked(name)
		switch {
		case !o.runningAgents[name] || !input.started:
			input.beforeTurn = append(input.beforeTurn, text)
		case input.handlingTool:
			input.toolRemarks = append(input.toolRemarks, text)
		default:
			input.followUps = append(input.followUps, text)
		}
	}
	return true
}

func (o *Orchestrator) expandTurnInput(ctx context.Context, hooks react.Hooks, text string) string {
	if !strings.Contains(text, "&") {
		return text
	}
	return tools.ExpandAmpersandRefsContext(ctx, o.Paths.WorkspaceDir(), text, func(msg string) {
		logTo(hooks, "Files", msg)
	})
}

func (o *Orchestrator) toolInput(ctx context.Context, batchID int64, name string, hooks react.Hooks) func(bool) []string {
	return func(active bool) []string {
		o.turnLock.Lock()
		if ctx.Err() != nil || batchID != o.currentBatchID || !o.runningAgents[name] {
			o.turnLock.Unlock()
			return nil
		}
		input := o.inputForLocked(name)
		input.handlingTool = active
		var remarks []string
		if !active {
			remarks, input.toolRemarks = input.toolRemarks, nil
		}
		o.turnLock.Unlock()
		for i, remark := range remarks {
			remarks[i] = o.expandTurnInput(ctx, hooks, remark)
		}
		return remarks
	}
}

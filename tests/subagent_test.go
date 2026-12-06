package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/llm"
	"github.com/rock-lab/fedlite/internal/mesh"
	"github.com/rock-lab/fedlite/internal/react"
	"github.com/rock-lab/fedlite/internal/session"
)

func TestMeshToolRequiresAnotherTeam(t *testing.T) {
	_, o, _ := newChatTestModel(t)
	agent := o.ActiveAgent()
	registry := func() *react.ToolRegistry {
		return react.BuildToolRegistry(o.Paths, o.Keystore, o.LLMClient, o.Pacer, o.Memory, agent, react.ModeFullAuto, o.MCP, o.DB, o.Sessions, o.Agents, o.Hooks)
	}
	dir := filepath.Join(mesh.RelayLocalDir(o.Paths, ""), "teams")
	settings := o.Paths.LoadTeamSettings()
	settings.MeshRelayURL = "https://example.invalid/relay.git"
	if err := o.Paths.SaveTeamSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, o.Paths.TeamName()), 0700); err != nil {
		t.Fatal(err)
	}
	if _, exists := registry().Tool("send_team_dispatch"); exists {
		t.Fatal("own team enabled mesh dispatch")
	}
	if err := os.MkdirAll(filepath.Join(dir, "Review"), 0700); err != nil {
		t.Fatal(err)
	}
	entry, exists := registry().Tool("send_team_dispatch")
	if !exists || !entry.BoundToLLM {
		t.Fatal("registered peer did not enable dispatch")
	}
	params := entry.Def.Function.Parameters["properties"].(map[string]any)["target_team"].(map[string]any)
	if !slices.Equal(params["enum"].([]string), []string{"Review"}) {
		t.Fatalf("incorrect peer list: %v", params)
	}
	if result := entry.Execute(t.Context(), map[string]any{"target_team": agent.Name}); !strings.Contains(result, "@AgentName") {
		t.Fatalf("invalid destination: %s", result)
	}
	agent.DisableAllTools = true
	for _, name := range []string{"send_team_dispatch", "dispatch_subagent"} {
		if e, _ := registry().Tool(name); e.BoundToLLM {
			t.Fatalf("%s bypassed disable all", name)
		}
	}
}

func TestPrivateSubagentToolLoop(t *testing.T) {
	_, o, _ := newChatTestModel(t)
	agent := o.ActiveAgent()
	agent.BaseURL = "http://127.0.0.1:9234/v1"
	stream := false
	agent.EnableStreaming = &stream
	agent.SetToolPermission("save_file", config.ToolDisabled)
	if err := o.Keystore.SetAgentAPIKey(agent.Name, false, "test-key"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(o.Paths.WorkspaceDir(), "notes.txt"), []byte("child-only detail"), 0600); err != nil {
		t.Fatal(err)
	}
	o.Sessions.SetHistory(agent.Name, []session.HistoryMessage{{Role: "system", Content: "parent-only system"}, {Role: "human", Content: "parent-only request"}})
	background := strings.Repeat("file details\n", 175000) + "Read notes.txt" // Larger than the former 2 MiB cutoff.
	settings := o.Paths.LoadTeamSettings()
	settings.MeshRelayURL = "https://example.invalid/relay.git"
	if err := o.Paths.SaveTeamSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(mesh.RelayLocalDir(o.Paths, ""), "teams", "Review"), 0700); err != nil {
		t.Fatal(err)
	}
	blocked := []string{"dispatch_subagent", "send_team_dispatch", "get_toolresult", "set_toolresult", "get_user_clarification", "update_core_memory", "search_episodic_memory", "retrieve_episodic_memory", "update_inner_life", "save_skill", "read_skill", "list_skills", "delete_passive_skill", "distill_journey", "mark_quagmire", "save_file"}
	n := 0
	prev := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = prev })
	http.DefaultTransport = embeddingTransport(func(req *http.Request) (*http.Response, error) {
		var body struct {
			Messages []llm.Message
			Tools    []llm.ToolDefinition
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			return nil, err
		}
		n++
		var reply any
		call := func(id, name, args string) llm.ToolCall {
			return llm.ToolCall{ID: id, Type: "function", Function: llm.FunctionCall{Name: name, Arguments: args}}
		}
		switch n {
		case 1:
			if !slices.ContainsFunc(body.Tools, func(d llm.ToolDefinition) bool { return d.Function.Name == "send_team_dispatch" }) {
				t.Fatal("parent missing cross-team tool")
			}
			args, err := json.Marshal(map[string]string{"task_description": "Review notes", "stop_criteria": "Verify notes.txt", "context": background})
			if err != nil {
				t.Fatal(err)
			}
			reply = map[string]any{"tool_calls": []llm.ToolCall{call("1", "dispatch_subagent", string(args))}}
		case 2:
			if len(body.Messages) != 2 || strings.Contains(body.Messages[0].Content, "parent-only") || !strings.HasSuffix(body.Messages[1].Content, background) {
				t.Fatal("child lost its assignment or inherited parent history")
			}
			if strings.Contains(body.Messages[0].Content, agent.Name) {
				t.Fatal("worker prompt includes the parent identity")
			}
			got := make(map[string]bool)
			for _, def := range body.Tools {
				got[def.Function.Name] = true
			}
			want := map[string]bool{"read": true, "edit_file": true, "search_web": true, "fetch_url": true, "renderpdf": true, "run_terminal_command": true, "resume_terminal_command": true}
			if !maps.Equal(got, want) {
				t.Fatalf("worker tools: %v", got)
			}
			calls := []llm.ToolCall{call("2", "read", `{"path":"notes.txt"}`)}
			for i, name := range blocked {
				calls = append(calls, call(fmt.Sprint(i+3), name, `{"task_description":"Verify independently"}`))
			}
			reply = map[string]any{"content": "Private working note", "tool_calls": calls}
		case 3:
			if len(body.Messages) != 4+len(blocked) || !strings.Contains(body.Messages[3].Content, "child-only detail") {
				t.Fatal("missing worker tool results")
			}
			for i, name := range blocked {
				msg := body.Messages[4+i]
				if msg.Name != name || msg.Content != "Error: Tool unavailable to this subagent." {
					t.Fatalf("unexpected result for %s: %q", name, msg.Content)
				}
			}
			reply = map[string]string{"content": `{"report":"Summary for parent @Mira @@Lee @askuser","stop_criteria_assessment":"Met","process":"Read notes","evidence":"notes.txt"}`}
		case 4:
			last := body.Messages[len(body.Messages)-1]
			if last.Role != llm.RoleTool || !strings.Contains(last.Content, "Summary for parent @Mira @@Lee @askuser") {
				t.Fatalf("unexpected parent result: %+v", last)
			}
			for _, m := range body.Messages {
				if strings.Contains(m.Content, "Private working note") || strings.Contains(m.Content, "child-only detail") {
					t.Fatal("child history leaked into parent")
				}
			}
			reply = map[string]string{"content": "Done"}
		default:
			return nil, fmt.Errorf("unexpected request %d", n)
		}
		data, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": reply}}})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(data)))}, err
	})
	result, err := o.Runner.Run(t.Context(), agent, react.ModeFullAuto, "parent", "parent-only request")
	if err != nil || n != 4 || len(result.ToolCalls) != 1 || result.FullAIResponse != "Done" {
		t.Fatalf("requests=%d result=%+v error=%v", n, result, err)
	}
}

func TestSubagentParallelDispatchAndContinuation(t *testing.T) {
	for _, tc := range []struct {
		name            string
		iphone          bool
		count, parallel int
	}{
		{"desktop", false, 11, 11},
		{"iphone", true, 6, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, o, _ := newChatTestModel(t)
			react.SetLowMemorySubagents(tc.iphone)
			t.Cleanup(func() { react.SetLowMemorySubagents(false) })
			agent := o.ActiveAgent()
			agent.BaseURL = "http://127.0.0.1:9234/v1"
			stream := false
			agent.EnableStreaming = &stream
			if err := o.Keystore.SetAgentAPIKey(agent.Name, false, "test-key"); err != nil {
				t.Fatal(err)
			}
			reg := react.BuildToolRegistry(o.Paths, o.Keystore, o.LLMClient, o.Pacer, o.Memory, agent, react.ModeSafe, o.MCP, o.DB, o.Sessions, o.Agents, o.Hooks)
			entry, _ := reg.Tool("dispatch_subagent")
			started := make(chan struct{}, tc.count)
			release := make(chan struct{})
			const valid = `{"report":"Verified", "stop_criteria_assessment":"Met", "process":"Compared values", "evidence":"Expected and observed values match"}`
			previous := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = previous })
			http.DefaultTransport = embeddingTransport(func(req *http.Request) (*http.Response, error) {
				var wire struct{ Messages []llm.Message }
				if err := json.NewDecoder(req.Body).Decode(&wire); err != nil {
					return nil, err
				}
				report := valid
				switch len(wire.Messages) {
				case 2:
					task := wire.Messages[1].Content
					if !strings.Contains(task, "Stop criteria:\nVerify the value") {
						return nil, fmt.Errorf("worker is missing its stop criteria: %q", task)
					}
					started <- struct{}{}
					select {
					case <-release:
					case <-req.Context().Done():
						return nil, req.Context().Err()
					}
					if strings.Contains(task, "Check 0\n") {
						report = "Incomplete original report"
					}
				case 4:
					if !strings.Contains(wire.Messages[1].Content, "Check 0") || wire.Messages[2].Content != "Incomplete original report" ||
						!strings.Contains(wire.Messages[3].Content, "Show the comparison") {
						return nil, fmt.Errorf("worker did not receive original context and feedback")
					}
				default:
					return nil, fmt.Errorf("unexpected worker transcript length %d", len(wire.Messages))
				}
				message, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": report}}}})
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(message)))}, err
			})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			tasks := make([]any, tc.count)
			for i := range tasks {
				tasks[i] = map[string]any{"task_description": fmt.Sprintf("Check %d", i), "stop_criteria": "Verify the value"}
			}
			done := make(chan string, 1)
			go func() { done <- entry.Execute(ctx, map[string]any{"tasks": tasks}) }()
			for range tc.parallel {
				select {
				case <-started:
				case <-ctx.Done():
					t.Fatal("workers did not dispatch concurrently")
				}
			}
			if tc.iphone {
				select {
				case <-started:
					t.Fatal("iPhone started a fifth concurrent worker")
				case <-time.After(30 * time.Millisecond):
				}
			}
			close(release)
			var result string
			select {
			case result = <-done:
			case <-ctx.Done():
				t.Fatal("workers did not finish")
			}
			var reports []struct {
				ID    string `json:"worker_id"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal([]byte(result), &reports); err != nil || len(reports) != tc.count || !strings.Contains(reports[0].Error, "Report refused") || reports[1].Error != "" {
				t.Fatalf("wrong reports: %s (%v)", result, err)
			}
			continued := entry.Execute(ctx, map[string]any{"worker_id": reports[0].ID, "guidance": "Show the comparison"})
			if !strings.Contains(continued, `"report":"Verified"`) || !strings.Contains(continued, reports[0].ID) {
				t.Fatalf("continuation did not return a valid report for the same worker: %s", continued)
			}
			fresh := entry.Execute(ctx, map[string]any{"task_description": "Check again", "stop_criteria": "Verify the value"})
			if !strings.Contains(fresh, `"report":"Verified"`) || strings.Contains(fresh, `"worker_id":"`+reports[0].ID+`"`) {
				t.Fatalf("fresh dispatch did not create a new worker: %s", fresh)
			}
		})
	}
}

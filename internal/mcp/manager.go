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

package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rock-lab/fedlight/internal/config"
	"github.com/rock-lab/fedlight/internal/llm"
)

type ServerConfig struct {
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Type    string            `json:"type,omitempty"`
}

type ServersFile struct {
	MCPServers map[string]ServerConfig `json:"mcpServers"`
}

type BoundTool struct {
	ServerName  string
	Name        string
	Description string
	Parameters  map[string]any
	Session     *sdkmcp.ClientSession
}

type Manager struct {
	mu       sync.RWMutex
	paths    *config.Paths
	keystore *config.Keystore
	sessions map[string]*sdkmcp.ClientSession
	tools    map[string]BoundTool
	order    []string
}

func NewManager(paths *config.Paths, ks *config.Keystore) *Manager {
	return &Manager{
		paths:    paths,
		keystore: ks,
		sessions: map[string]*sdkmcp.ClientSession{},
		tools:    map[string]BoundTool{},
	}
}

func (m *Manager) loadConfigRaw() string {
	tag := m.paths.TeamTag()
	if raw, err := m.keystore.GetChunked("mcp_chunk_count_"+tag, "mcp_chunk_"+tag+"_", "mcp_token_"+tag); err == nil && strings.TrimSpace(raw) != "" {
		return raw
	}
	diskPath := filepath.Join(m.paths.TeamDir(), "mcp_servers.json")
	if b, err := os.ReadFile(diskPath); err == nil && strings.TrimSpace(string(b)) != "" {
		return string(b)
	}
	return `{"mcpServers":{}}`
}

func (m *Manager) SaveConfigRaw(rawJSON string) error {
	var check ServersFile
	if err := json.Unmarshal([]byte(rawJSON), &check); err != nil {
		return err
	}
	tag := m.paths.TeamTag()
	return m.keystore.SetChunked("mcp_chunk_count_"+tag, "mcp_chunk_"+tag+"_", "mcp_token_"+tag, rawJSON)
}

func (m *Manager) CloseAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, sess := range m.sessions {
		_ = sess.Close()
		delete(m.sessions, name)
	}
	m.tools = map[string]BoundTool{}
	m.order = nil
}

func (m *Manager) LoadTools(ctx context.Context, forceReload bool, onAgentReload func()) ([]BoundTool, error) {
	m.mu.RLock()
	if !forceReload && len(m.order) > 0 {
		out := make([]BoundTool, 0, len(m.order))
		for _, n := range m.order {
			out = append(out, m.tools[n])
		}
		m.mu.RUnlock()
		return out, nil
	}
	m.mu.RUnlock()

	if forceReload {
		m.CloseAll()
	}

	raw := m.loadConfigRaw()
	var cfg ServersFile
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return nil, fmt.Errorf("invalid MCP config JSON: %w", err)
	}

	client := sdkmcp.NewClient(&sdkmcp.Implementation{
		Name:    "fed-lite",
		Version: "1.0.0",
	}, nil)

	newTools := map[string]BoundTool{}
	var newOrder []string

	m.mu.Lock()
	for serverName, srv := range cfg.MCPServers {
		sess, exists := m.sessions[serverName]
		if !exists {
			transport, err := m.buildTransport(srv)
			if err != nil {
				continue
			}
			connCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
			s, err := client.Connect(connCtx, transport, nil)
			cancel()
			if err != nil {
				continue
			}
			sess = s
			m.sessions[serverName] = sess
		}

		var cursor string
		for {
			res, err := sess.ListTools(ctx, &sdkmcp.ListToolsParams{Cursor: cursor})
			if err != nil {
				break
			}
			for _, t := range res.Tools {
				schemaMap := map[string]any{"type": "object", "properties": map[string]any{}}
				if t.InputSchema != nil {
					if rawSchema, err := json.Marshal(t.InputSchema); err == nil {
						_ = json.Unmarshal(rawSchema, &schemaMap)
					}
				}
				desc := t.Description
				if desc == "" {
					desc = t.Name
				}
				enhanced := formatToolDescription(serverName, desc, schemaMap)
				bt := BoundTool{
					ServerName:  serverName,
					Name:        t.Name,
					Description: enhanced,
					Parameters:  schemaMap,
					Session:     sess,
				}
				if _, dup := newTools[t.Name]; !dup {
					newOrder = append(newOrder, t.Name)
				}
				newTools[t.Name] = bt
			}
			if res.NextCursor == "" {
				break
			}
			cursor = res.NextCursor
		}
	}
	m.tools = newTools
	m.order = newOrder
	m.mu.Unlock()

	if m.disableNewMCPTools(newOrder) && onAgentReload != nil {
		onAgentReload()
	}

	out := make([]BoundTool, 0, len(newOrder))
	for _, n := range newOrder {
		out = append(out, newTools[n])
	}
	return out, nil
}

func (m *Manager) buildTransport(srv ServerConfig) (sdkmcp.Transport, error) {
	if strings.TrimSpace(srv.URL) != "" {
		httpClient := &http.Client{Timeout: 120 * time.Second}
		if len(srv.Headers) > 0 {
			httpClient.Transport = &headerRoundTripper{
				base:    http.DefaultTransport,
				headers: srv.Headers,
			}
		}
		if strings.EqualFold(srv.Type, "sse") {
			return &sdkmcp.SSEClientTransport{
				Endpoint:   srv.URL,
				HTTPClient: httpClient,
			}, nil
		}
		return &sdkmcp.StreamableClientTransport{
			Endpoint:   srv.URL,
			HTTPClient: httpClient,
		}, nil
	}

	cmdName := srv.Command
	if runtime.GOOS == "windows" {
		switch cmdName {
		case "npx":
			cmdName = "npx.cmd"
		case "uvx":
			cmdName = "uvx.exe"
		case "npm":
			cmdName = "npm.cmd"
		}
	}
	cmd := exec.Command(cmdName, srv.Args...)
	env := os.Environ()
	for k, v := range srv.Env {
		env = append(env, fmt.Sprintf("%s=%s", k, m.keystore.SubstituteSecrets(v)))
	}
	cmd.Env = env
	return &sdkmcp.CommandTransport{Command: cmd}, nil
}

type headerRoundTripper struct {
	base    http.RoundTripper
	headers map[string]string
}

func (h *headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	for k, v := range h.headers {
		clone.Header.Set(k, v)
	}
	return h.base.RoundTrip(clone)
}

func formatToolDescription(serverName, toolDesc string, schema map[string]any) string {
	props, _ := schema["properties"].(map[string]any)
	reqList, _ := schema["required"].([]any)
	reqSet := map[string]bool{}
	for _, r := range reqList {
		if s, ok := r.(string); ok {
			reqSet[s] = true
		}
	}
	var docLines []string
	for propName, rawDetails := range props {
		details, _ := rawDetails.(map[string]any)
		rawType, _ := details["type"].(string)
		if rawType == "" {
			rawType = "any"
		}
		desc, _ := details["description"].(string)
		if desc == "" {
			desc, _ = details["title"].(string)
		}
		reqMarker := "optional"
		if reqSet[propName] {
			reqMarker = "required"
		}
		docLines = append(docLines, fmt.Sprintf("  - `%s` (%s, %s): %s", propName, rawType, reqMarker, desc))
	}
	if len(docLines) > 0 {
		return fmt.Sprintf("[%s MCP] %s\n\nParameters:\n%s\n(Note: Omit optional parameters completely if not needed. Do not pass null.)",
			serverName, toolDesc, strings.Join(docLines, "\n"))
	}
	return fmt.Sprintf("[%s MCP] %s", serverName, toolDesc)
}

// disableNewMCPTools mirrors mcp_handler._disable_new_mcp_tools verbatim.
func (m *Manager) disableNewMCPTools(discovered []string) bool {
	if len(discovered) == 0 {
		return false
	}
	knownPath := filepath.Join(m.paths.TeamDir(), "known_mcp_tools.json")
	knownSet := map[string]bool{}
	var knownList []string
	if b, err := os.ReadFile(knownPath); err == nil {
		if err := json.Unmarshal(b, &knownList); err == nil {
			for _, name := range knownList {
				knownSet[name] = true
			}
		}
	}

	var newTools []string
	for _, name := range discovered {
		if !knownSet[name] {
			knownSet[name] = true
			knownList = append(knownList, name)
			newTools = append(newTools, name)
		}
	}
	if len(newTools) == 0 {
		return false
	}

	if b, err := json.MarshalIndent(knownList, "", "  "); err == nil {
		_ = config.AtomicWriteFile(knownPath, b, 0o644)
	}

	agentsDir := m.paths.AgentsDir()
	entries, err := os.ReadDir(agentsDir)
	if err != nil {
		return false
	}
	changedAny := false
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		if name == "settings.json" || name == "translated_backstories.json" || name == "schedules.json" {
			continue
		}
		fp := filepath.Join(agentsDir, name)
		raw, err := os.ReadFile(fp)
		if err != nil {
			continue
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			continue
		}
		dtSet := map[string]bool{}
		var dtList []string
		if rawDT, exists := doc["disabled_tools"]; exists {
			if arr, ok := rawDT.([]any); ok {
				for _, item := range arr {
					if s, ok := item.(string); ok {
						dtSet[s] = true
						dtList = append(dtList, s)
					}
				}
			}
		} else {
			dtList = []string{"visual_computer_operation", "send_file_to_telegram"}
			for _, s := range dtList {
				dtSet[s] = true
			}
		}
		changed := false
		for _, nt := range newTools {
			if !dtSet[nt] {
				dtSet[nt] = true
				dtList = append(dtList, nt)
				changed = true
			}
		}
		if changed {
			doc["disabled_tools"] = dtList
			if b, err := json.MarshalIndent(doc, "", "    "); err == nil {
				_ = config.AtomicWriteFile(fp, b, 0o644)
				changedAny = true
			}
		}
	}
	return changedAny
}

func (m *Manager) GetTool(name string) (BoundTool, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.tools[name]
	return t, ok
}

func (m *Manager) AllTools() []BoundTool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]BoundTool, 0, len(m.order))
	for _, n := range m.order {
		out = append(out, m.tools[n])
	}
	return out
}

func (bt BoundTool) ToLLMDefinition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Type: "function",
		Function: llm.FunctionDefinition{
			Name:        bt.Name,
			Description: bt.Description,
			Parameters:  bt.Parameters,
		},
	}
}

func (m *Manager) CallTool(ctx context.Context, name string, args map[string]any) string {
	bt, ok := m.GetTool(name)
	if !ok || bt.Session == nil {
		return fmt.Sprintf("MCP Tool Execution Failed: unknown MCP tool '%s'", name)
	}
	// Strip nil values so Zod/MCP servers never receive unexpected nulls.
	cleanArgs := map[string]any{}
	for k, v := range args {
		if v != nil {
			cleanArgs[k] = v
		}
	}
	res, err := bt.Session.CallTool(ctx, &sdkmcp.CallToolParams{
		Name:      name,
		Arguments: cleanArgs,
	})
	if err != nil {
		return fmt.Sprintf("MCP Tool Execution Failed: %v", err)
	}
	if len(res.Content) == 0 {
		msg := "Tool executed successfully."
		if res.StructuredContent != nil {
			if b, err := json.Marshal(res.StructuredContent); err == nil {
				msg = string(b)
			}
		}
		if res.IsError {
			return "MCP Error: " + msg
		}
		return msg
	}

	var outputs []string
	for _, c := range res.Content {
		switch v := c.(type) {
		case *sdkmcp.TextContent:
			outputs = append(outputs, v.Text)
		case *sdkmcp.ImageContent:
			mimeType := v.MIMEType
			if mimeType == "" {
				mimeType = "image/png"
			}
			b64 := base64.StdEncoding.EncodeToString(v.Data)
			outputs = append(outputs, fmt.Sprintf("[ImageBase64: data:%s;base64,%s]", mimeType, b64))
		case *sdkmcp.EmbeddedResource:
			if v.Resource != nil {
				if v.Resource.Text != "" {
					outputs = append(outputs, v.Resource.Text)
				} else if len(v.Resource.Blob) > 0 {
					mimeType := v.Resource.MIMEType
					if mimeType == "" {
						mimeType = "application/octet-stream"
					}
					if strings.HasPrefix(mimeType, "image/") {
						b64 := base64.StdEncoding.EncodeToString(v.Resource.Blob)
						outputs = append(outputs, fmt.Sprintf("[ImageBase64: data:%s;base64,%s]", mimeType, b64))
					} else {
						outputs = append(outputs, fmt.Sprintf("[Attached Resource: %s]", v.Resource.URI))
					}
				}
			}
		default:
			if b, err := json.Marshal(c); err == nil {
				outputs = append(outputs, string(b))
			}
		}
	}
	finalMsg := "Tool executed successfully."
	if len(outputs) > 0 {
		finalMsg = strings.Join(outputs, "\n")
	}
	if res.IsError {
		return "MCP Error: " + finalMsg
	}
	return finalMsg
}

package tests

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/mcp"
)

func TestMCPConfigAndRefresh(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	paths := config.NewPaths(home)
	ks := config.NewKeystore(paths, false)
	if err := ks.Unlock("test password"); err != nil {
		t.Fatal(err)
	}
	manager := mcp.NewManager(paths, ks)
	t.Cleanup(manager.CloseAll)

	legacyPath := filepath.Join(paths.TeamDir(), "mcp_servers.json")
	if err := os.WriteFile(legacyPath, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if raw, err := manager.LoadConfigRaw(); err != nil || raw != "{}" {
		t.Fatalf("legacy config: %q, %v", raw, err)
	}

	marker := filepath.Join(home, "started")
	release := filepath.Join(home, "release")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{
		"notes": strings.Repeat("日本語", 70),
		"mcpServers": map[string]mcp.ServerConfig{
			"working": {
				Command: exe,
				Args:    []string{"-test.run=^TestMCPStdioHelper$"},
				Env:     map[string]string{"FEDLITE_MCP_TEST_MARKER": marker, "FEDLITE_MCP_TEST_RELEASE": release},
			},
			"broken": {Command: filepath.Join(home, "missing-server")},
		},
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.SaveConfigRaw(string(raw)); err != nil {
		t.Fatal(err)
	}
	if err := manager.SaveConfigRaw("{"); err == nil {
		t.Fatal("invalid JSON was accepted")
	}
	reopened := config.NewKeystore(paths, false)
	if err := reopened.Unlock("test password"); err != nil {
		t.Fatal(err)
	}
	if got, err := mcp.NewManager(paths, reopened).LoadConfigRaw(); err != nil || got != string(raw) {
		t.Fatalf("saved JSON did not round-trip: %v", err)
	}
	if disk, err := os.ReadFile(legacyPath); err != nil || string(disk) != "{}" {
		t.Fatalf("unexpected modification of legacy config: %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := manager.LoadTools(ctx, true, nil)
		result <- err
	}()
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		select {
		case err := <-result:
			t.Fatalf("server did not start: %v", err)
		case <-ctx.Done():
			t.Fatal("timed out waiting for server to start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	read := make(chan struct{})
	go func() {
		manager.AllTools()
		close(read)
	}()
	select {
	case <-read:
	case <-ctx.Done():
		t.Fatal("reading tools blocked on a server connection")
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err == nil || !strings.Contains(err.Error(), "broken") {
		t.Fatalf("expected the failed server to be reported, got %v", err)
	}
	tools := manager.AllTools()
	if len(tools) != 1 || tools[0].Name != "test_mcp_echo" || tools[0].ServerName != "working" {
		t.Fatalf("unexpected tools: %v", tools)
	}
}

func TestMCPStdioHelper(t *testing.T) {
	marker := os.Getenv("FEDLITE_MCP_TEST_MARKER")
	if marker == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	release := os.Getenv("FEDLITE_MCP_TEST_RELEASE")
	for {
		if _, err := os.Stat(release); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("parent did not release the server")
		case <-time.After(10 * time.Millisecond):
		}
	}
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "test-server", Version: "1.0"}, nil)
	sdkmcp.AddTool(server, &sdkmcp.Tool{Name: "test_mcp_echo", Description: "Test echo tool"},
		func(context.Context, *sdkmcp.CallToolRequest, struct{}) (*sdkmcp.CallToolResult, struct{}, error) {
			return nil, struct{}{}, nil
		})
	if err := server.Run(ctx, &sdkmcp.StdioTransport{}); err != nil {
		t.Fatal(err)
	}
}

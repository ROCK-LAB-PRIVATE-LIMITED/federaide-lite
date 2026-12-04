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

package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/rock-lab/fedlite/internal/config"
)

var (
	attachedImageRe = regexp.MustCompile(`\[Attached Image:\s*(.*?)\]`)
	imageBase64Re   = regexp.MustCompile(`\[ImageBase64:\s*(data:image/[a-zA-Z]+;base64,[^\]]+)\]`)
)

type Client struct {
	httpClient *http.Client
	keystore   *config.Keystore
	oauthStore *OAuthTokenStore
}

func NewClient(ks *config.Keystore, oauth *OAuthTokenStore) *Client {
	return &Client{
		httpClient: &http.Client{Timeout: 150 * time.Second},
		keystore:   ks,
		oauthStore: oauth,
	}
}

func (c *Client) ResolveEndpoint(agent config.AgentConfig) (model, baseURL, apiKey string) {
	if agent.UseBackup && strings.TrimSpace(agent.BackupModel) != "" {
		model = strings.TrimSpace(agent.BackupModel)
		baseURL = strings.TrimSpace(agent.BackupBaseURL)
		if baseURL == "" {
			baseURL = strings.TrimSpace(agent.BaseURL)
		}
		apiKey = c.keystore.GetAgentAPIKey(agent.Name, true)
		if apiKey == "" {
			apiKey = c.keystore.GetAgentAPIKey(agent.Name, false)
		}
	} else {
		model = strings.TrimSpace(agent.Model)
		baseURL = strings.TrimSpace(agent.BaseURL)
		apiKey = c.keystore.GetAgentAPIKey(agent.Name, false)
	}
	if baseURL == "" {
		baseURL = "https://openrouter.ai/api/v1"
	}
	return model, baseURL, apiKey
}

// PreprocessMessages mirrors agent_core.py preprocess_messages & screenshot deduplication.
func (c *Client) PreprocessMessages(msgs []Message, isVisionCapable bool, workspaceDir string) []Message {
	var processed []Message
	for _, m := range msgs {
		copied := m
		if c.keystore != nil {
			copied.Content = c.keystore.MaskSecrets(copied.Content)
			for i := range copied.ToolCalls {
				copied.ToolCalls[i].Function.Arguments = c.keystore.MaskSecrets(copied.ToolCalls[i].Function.Arguments)
			}
		}
		if !isVisionCapable {
			copied.Content = stripBase64Data(copied.Content)
		}
		processed = append(processed, copied)

		if copied.Role == RoleTool {
			switch copied.Name {
			case "edit_file", "save_file", "list_files", "search_web", "fetch_url", "perform_research", "manage_agenda":
				continue
			}
			for _, match := range attachedImageRe.FindAllStringSubmatch(copied.Content, -1) {
				fp := strings.TrimSpace(match[1])
				if isVisionCapable {
					if part := loadLocalImagePart(fp, workspaceDir); part != nil {
						processed = append(processed, Message{
							Role: RoleUser,
							Parts: []ContentPart{
								{Type: "text", Text: fmt.Sprintf("[Attached Image: %s]", fp)},
								*part,
							},
						})
					}
				}
			}
			for _, match := range imageBase64Re.FindAllStringSubmatch(copied.Content, -1) {
				u := strings.NewReplacer("\n", "", "\r", "", " ", "").Replace(strings.TrimSpace(match[1]))
				if strings.ContainsAny(u, "{}<>") || strings.Contains(u, "b64_str") || strings.Contains(u, "base64data") {
					continue
				}
				b64Parts := strings.SplitN(u, ";base64,", 2)
				if len(b64Parts) != 2 {
					continue
				}
				if dec, err := base64.StdEncoding.DecodeString(b64Parts[1]); err != nil || len(dec) == 0 {
					continue
				}
				copied.Content = strings.ReplaceAll(copied.Content, match[0], "[ImageBase64: <data_transmitted>]")
				processed[len(processed)-1] = copied
				if isVisionCapable {
					processed = append(processed, Message{
						Role: RoleUser,
						Parts: []ContentPart{
							{Type: "text", Text: "[Dynamic Visual Output]:"},
							{Type: "image_url", ImageURL: &ImageURL{URL: u}},
						},
					})
				}
			}
		} else if copied.Role == RoleUser && isVisionCapable && (strings.Contains(copied.Content, "[Attached Image:") || strings.Contains(copied.Content, "[ImageBase64:")) {
			parts := buildVisionParts(copied.Content, workspaceDir)
			if len(parts) > 0 {
				processed[len(processed)-1].Parts = parts
			}
		}
	}

	// Optimization Pass: strip older automated screenshots, keeping only the latest one.
	lastScreenIdx := -1
	for i, m := range processed {
		if m.Role == RoleUser && len(m.Parts) > 0 && strings.Contains(m.Content, "screenshots/screen_") {
			for _, p := range m.Parts {
				if p.Type == "image_url" {
					lastScreenIdx = i
					break
				}
			}
		}
	}
	if lastScreenIdx != -1 {
		for i := 0; i < lastScreenIdx; i++ {
			if processed[i].Role == RoleUser && len(processed[i].Parts) > 0 && strings.Contains(processed[i].Content, "screenshots/screen_") {
				for j := range processed[i].Parts {
					if processed[i].Parts[j].Type == "image_url" {
						processed[i].Parts[j] = ContentPart{
							Type: "text",
							Text: "[Historical screen state omitted to ensure focus on the latest state]",
						}
					}
				}
			}
		}
	}
	return processed
}

var base64StripRe = regexp.MustCompile(`data:(?:image|application/pdf);base64,[A-Za-z0-9+/=]+`)

func stripBase64Data(s string) string {
	return base64StripRe.ReplaceAllString(s, "[Attachment stripped: Agent not vision capable]")
}

func loadLocalImagePart(fp string, workspaceDir string) *ContentPart {
	target := fp
	if !filepath.IsAbs(target) && workspaceDir != "" {
		target = filepath.Join(workspaceDir, fp)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return nil
	}
	m := mime.TypeByExtension(strings.ToLower(filepath.Ext(target)))
	if m == "" {
		m = "image/png"
	}
	return &ContentPart{
		Type:     "image_url",
		ImageURL: &ImageURL{URL: fmt.Sprintf("data:%s;base64,%s", m, base64.StdEncoding.EncodeToString(data))},
	}
}

var userMediaTagRe = regexp.MustCompile(`\[Attached Image:\s*(.*?)\]|\[ImageBase64:\s*(data:image/[a-zA-Z0-9+.-]+;base64,[^\]]+)\]`)

func buildVisionParts(text, workspaceDir string) []ContentPart {
	matches := userMediaTagRe.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return nil
	}
	var parts []ContentPart
	cursor := 0
	for _, loc := range matches {
		before := strings.TrimSpace(text[cursor:loc[0]])
		if before != "" {
			parts = append(parts, ContentPart{Type: "text", Text: before})
		}
		if loc[2] >= 0 {
			fp := strings.TrimSpace(text[loc[2]:loc[3]])
			if imgPart := loadLocalImagePart(fp, workspaceDir); imgPart != nil {
				parts = append(parts, *imgPart)
			} else {
				parts = append(parts, ContentPart{Type: "text", Text: fmt.Sprintf("[Failed to load attached image: %s]", fp)})
			}
		} else if loc[4] >= 0 {
			u := strings.NewReplacer("\n", "", "\r", "", " ", "").Replace(strings.TrimSpace(text[loc[4]:loc[5]]))
			if b64Parts := strings.SplitN(u, ";base64,", 2); len(b64Parts) == 2 {
				if dec, err := base64.StdEncoding.DecodeString(b64Parts[1]); err == nil && len(dec) > 0 {
					parts = append(parts, ContentPart{Type: "image_url", ImageURL: &ImageURL{URL: u}})
				}
			}
		}
		cursor = loc[1]
	}
	if tail := strings.TrimSpace(text[cursor:]); tail != "" {
		parts = append(parts, ContentPart{Type: "text", Text: tail})
	}
	return parts
}

func (c *Client) buildRequestPayload(req ChatRequest) ([]byte, string, bool, error) {
	var maskFn func(string) string
	if c.keystore != nil {
		maskFn = c.keystore.MaskSecrets
	}
	wireMsgs := make([]map[string]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		wireMsgs = append(wireMsgs, m.MarshalWire(maskFn))
	}
	body := map[string]any{
		"model":       req.Model,
		"messages":    wireMsgs,
		"temperature": req.Temperature,
		"stream":      req.Stream,
	}
	if len(req.Tools) > 0 {
		body["tools"] = req.Tools
	}
	if req.ReasoningEffort != "" && req.ReasoningEffort != "none" {
		body["reasoning_effort"] = req.ReasoningEffort
	}

	b, err := json.Marshal(body)
	if err != nil {
		return nil, "", false, err
	}
	baseURL := strings.TrimRight(req.BaseURL, "/")
	if baseURL == "" {
		baseURL = "https://openrouter.ai/api/v1"
	}
	isCodexOAuth := strings.Contains(strings.ToLower(baseURL), "chatgpt.com") ||
		strings.Contains(strings.ToLower(baseURL), "oauth") ||
		req.APIKey == ChatGPTOAuthMarkerKey
	return b, baseURL + "/chat/completions", isCodexOAuth, nil
}

func (c *Client) doHTTP(ctx context.Context, req ChatRequest) (*http.Response, error) {
	payload, endpoint, isCodexOAuth, err := c.buildRequestPayload(req)
	if err != nil {
		return nil, err
	}
	if isCodexOAuth && c.oauthStore != nil {
		return executeCodexRoundTrip(ctx, c.oauthStore, payload, req.Stream)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if req.Stream {
		httpReq.Header.Set("Accept", "text/event-stream")
	} else {
		httpReq.Header.Set("Accept", "application/json")
	}
	if req.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+req.APIKey)
	}
	return c.httpClient.Do(httpReq)
}

type providerError struct {
	Message string          `json:"message"`
	Code    json.RawMessage `json:"code"`
}

func (e *providerError) Error() string {
	var status int
	if _, err := fmt.Sscanf(strings.Trim(string(e.Code), "\""), "%d", &status); err == nil && status >= 400 && status <= 599 {
		return fmt.Sprintf("HTTP %d: %s", status, e.Message)
	}
	return "API error: " + e.Message
}

func (c *Client) Invoke(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	if IsGeminiOfficialURL(req.BaseURL) {
		return c.invokeGemini(ctx, req)
	}
	req.Stream = false
	resp, err := c.doHTTP(ctx, req)
	if err != nil {
		return ChatResponse{}, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return ChatResponse{}, err
	}
	if resp.StatusCode >= 400 {
		return ChatResponse{}, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content          string     `json:"content"`
				ReasoningContent string     `json:"reasoning_content"`
				ToolCalls        []ToolCall `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Error *providerError `json:"error"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return ChatResponse{}, fmt.Errorf("failed to parse LLM JSON response: %w", err)
	}
	if parsed.Error != nil {
		return ChatResponse{}, parsed.Error
	}
	if len(parsed.Choices) == 0 {
		return ChatResponse{}, fmt.Errorf("API returned zero choices")
	}
	msg := parsed.Choices[0].Message
	content := msg.Content
	if c.keystore != nil {
		content = c.keystore.MaskSecrets(content)
	}
	return ChatResponse{
		Content:   content,
		Thought:   msg.ReasoningContent,
		ToolCalls: msg.ToolCalls,
	}, nil
}

func (c *Client) Stream(ctx context.Context, req ChatRequest, onText func(delta string), onThought func(thought string)) (ChatResponse, error) {
	if IsGeminiOfficialURL(req.BaseURL) {
		return c.streamGemini(ctx, req, onText, onThought)
	}
	req.Stream = true
	resp, err := c.doHTTP(ctx, req)
	if err != nil {
		return ChatResponse{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(resp.Body)
		return ChatResponse{}, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)

	var contentBuf strings.Builder
	var thoughtBuf strings.Builder
	tcMap := map[int]*ToolCall{}
	tcOrder := []int{}

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ChatResponse{}, ctx.Err()
		default:
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content          string     `json:"content"`
					ReasoningContent string     `json:"reasoning_content"`
					Thought          string     `json:"thought"`
					ToolCalls        []ToolCall `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Error *providerError `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Error != nil {
			return ChatResponse{}, chunk.Error
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		delta := chunk.Choices[0].Delta
		if t := delta.ReasoningContent; t != "" {
			thoughtBuf.WriteString(t)
			if onThought != nil {
				onThought(t)
			}
		}
		if t := delta.Thought; t != "" {
			thoughtBuf.WriteString(t)
			if onThought != nil {
				onThought(t)
			}
		}
		if delta.Content != "" {
			txt := delta.Content
			if c.keystore != nil {
				txt = c.keystore.MaskSecrets(txt)
			}
			contentBuf.WriteString(txt)
			if onText != nil {
				onText(txt)
			}
		}
		for _, dtc := range delta.ToolCalls {
			idx := 0
			if dtc.Index != nil {
				idx = *dtc.Index
			}
			acc, exists := tcMap[idx]
			if !exists {
				acc = &ToolCall{Type: "function"}
				tcMap[idx] = acc
				tcOrder = append(tcOrder, idx)
			}
			if dtc.ID != "" {
				acc.ID = dtc.ID
			}
			if dtc.Type != "" {
				acc.Type = dtc.Type
			}
			if dtc.Function.Name != "" {
				acc.Function.Name += dtc.Function.Name
			}
			if dtc.Function.Arguments != "" {
				acc.Function.Arguments += dtc.Function.Arguments
			}
			if dtc.ExtraContent != nil {
				acc.ExtraContent = dtc.ExtraContent
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return ChatResponse{}, err
	}

	toolCalls := make([]ToolCall, 0, len(tcOrder))
	for _, idx := range tcOrder {
		tc := *tcMap[idx]
		if tc.ID == "" {
			tc.ID = fmt.Sprintf("call_%s_%d", tc.Function.Name, idx)
		}
		if tc.Type == "" {
			tc.Type = "function"
		}
		toolCalls = append(toolCalls, tc)
	}
	return ChatResponse{
		Content:   contentBuf.String(),
		Thought:   thoughtBuf.String(),
		ToolCalls: toolCalls,
	}, nil
}

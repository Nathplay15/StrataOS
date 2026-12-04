package api

// Anthropic's Claude through its native Messages API (0.16): Anthropic's API
// is not OpenAI-compatible, so a provider whose address is api.anthropic.com
// is spoken to with POST /v1/messages (x-api-key, anthropic-version) and its
// models are read with GET /v1/models. The conversation keeps the OpenAI
// shape everywhere else (assistantMessage): it is translated here, and the
// assistant's content blocks (thinking included, which must go back
// unchanged with the tool results) are kept on the message (Native) for the
// next request of the turn.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"strataos/internal/store"
)

// anthropicVersion is the API version sent in the anthropic-version header.
const anthropicVersion = "2026-10-21"

// anthropicFallbackModels accept the server-side fallback on a refusal
// ("fallbacks": "default", beta server-side-fallback-2026-07-01).
var anthropicFallbackModels = []string{"claude-opus-5-5", "claude-opus-5", "claude-sonnet-5-5", "claude-fable-5-1", "claude-fable-5-2"}

// isAnthropicEndpoint tells whether the assistant URL is Anthropic's API.
func isAnthropicEndpoint(u string) bool {
	h, err := url.Parse(strings.TrimSpace(u))
	if err != nil {
		return false
	}
	return strings.EqualFold(h.Hostname(), "api.anthropic.com")
}

// anthropicBase returns https://api.anthropic.com/v1 from the configured URL
// (a pasted /messages or trailing slash is tolerated).
func anthropicBase(u string) string {
	u = strings.TrimSuffix(strings.TrimSpace(u), "/")
	u = strings.TrimSuffix(u, "/messages")
	if !strings.HasSuffix(u, "/v1") {
		u += "/v1"
	}
	return u
}

func anthropicHeaders(h http.Header, key string) {
	h.Set("x-api-key", key)
	h.Set("anthropic-version", anthropicVersion)
	h.Set("Content-Type", "application/json")
}

// anthropicBody translates the conversation into a Messages request: the
// system prompt goes to "system", tool calls become tool_use blocks and the
// tool answers tool_result blocks of one user message.
func anthropicBody(set store.Settings, messages []assistantMessage, stream bool) map[string]any {
	ob := llmBody(set, messages, stream) // same prompt and tool choice as the other providers
	conv, _ := ob["messages"].([]assistantMessage)
	tools, _ := ob["tools"].([]llmTool)
	var system []string
	var out []map[string]any
	add := func(role string, block map[string]any) {
		if n := len(out); n > 0 && out[n-1]["role"] == role {
			out[n-1]["content"] = append(out[n-1]["content"].([]any), block)
			return
		}
		out = append(out, map[string]any{"role": role, "content": []any{block}})
	}
	for _, m := range conv {
		switch m.Role {
		case "system":
			system = append(system, m.Content)
		case "tool":
			content := m.Content
			if content == "" {
				content = "(empty)"
			}
			add("user", map[string]any{"type": "tool_result", "tool_use_id": m.ToolCallID, "content": content})
		case "assistant":
			if len(m.Native) > 0 {
				var blocks []any
				if json.Unmarshal(m.Native, &blocks) == nil && len(blocks) > 0 {
					out = append(out, map[string]any{"role": "assistant", "content": blocks})
					continue
				}
			}
			var blocks []any
			if strings.TrimSpace(m.Content) != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
			}
			for _, tc := range m.ToolCalls {
				input := map[string]any{}
				_ = json.Unmarshal([]byte(tc.Function.Arguments), &input)
				blocks = append(blocks, map[string]any{"type": "tool_use", "id": tc.ID, "name": tc.Function.Name, "input": input})
			}
			if len(blocks) > 0 {
				out = append(out, map[string]any{"role": "assistant", "content": blocks})
			}
		default:
			if strings.TrimSpace(m.Content) != "" {
				add("user", map[string]any{"type": "text", "text": m.Content})
			}
		}
	}
	defs := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		schema := t.Function.Parameters
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		defs = append(defs, map[string]any{"name": t.Function.Name, "description": t.Function.Description, "input_schema": schema})
	}
	maxTokens := 16000
	if stream {
		maxTokens = 32000
	}
	body := map[string]any{"model": set.AssistantModel, "max_tokens": maxTokens, "messages": out}
	if len(system) > 0 {
		body["system"] = strings.Join(system, "\n\n")
	}
	if len(defs) > 0 {
		body["tools"] = defs
	}
	if stream {
		body["stream"] = true
	}
	if slices.Contains(anthropicFallbackModels, set.AssistantModel) {
		body["fallbacks"] = "default"
	}
	return body
}

func anthropicRequest(ctx context.Context, set store.Settings, body map[string]any) (*http.Request, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, anthropicBase(set.AssistantURL)+"/messages", bytes.NewReader(raw))
	if err != nil {
		return nil, badRequest("invalid assistant URL")
	}
	anthropicHeaders(req.Header, set.AssistantKey)
	if _, ok := body["fallbacks"]; ok {
		req.Header.Set("anthropic-beta", "server-side-fallback-2026-07-01")
	}
	return req, nil
}

// anthropicMessage is a Messages answer, reduced to what the chat reads.
type anthropicMessage struct {
	Content    []json.RawMessage `json:"content"`
	StopReason string            `json:"stop_reason"`
	Error      *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// anthropicToMessage turns the content blocks of an answer into the chat's
// message (text, tool calls) and keeps the blocks for the next request.
func anthropicToMessage(blocks []json.RawMessage, stop string) (*assistantMessage, error) {
	msg := &assistantMessage{Role: "assistant"}
	for _, b := range blocks {
		var blk struct {
			Type     string          `json:"type"`
			Text     string          `json:"text"`
			ID       string          `json:"id"`
			Name     string          `json:"name"`
			Input    json.RawMessage `json:"input"`
			Thinking string          `json:"thinking"`
		}
		if json.Unmarshal(b, &blk) != nil {
			continue
		}
		switch blk.Type {
		case "text":
			msg.Content += blk.Text
		case "thinking":
			msg.Reasoning += blk.Thinking
		case "tool_use":
			tc := llmToolCall{ID: blk.ID, Type: "function", Index: len(msg.ToolCalls)}
			tc.Function.Name = blk.Name
			tc.Function.Arguments = string(blk.Input)
			if tc.Function.Arguments == "" {
				tc.Function.Arguments = "{}"
			}
			msg.ToolCalls = append(msg.ToolCalls, tc)
		}
	}
	if len(blocks) > 0 {
		msg.Native, _ = json.Marshal(blocks)
	}
	if stop == "refusal" && msg.Content == "" && len(msg.ToolCalls) == 0 {
		return nil, badRequest("the assistant endpoint declined to answer this request")
	}
	return msg, nil
}

// anthropicChat is llmChat for Anthropic's API.
func (s *Server) anthropicChat(ctx context.Context, set store.Settings, messages []assistantMessage) (*llmResponse, error) {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := anthropicRequest(cctx, set, anthropicBody(set, messages, false))
	if err != nil {
		return nil, err
	}
	resp, err := llmClient.Do(req)
	if err != nil {
		return nil, llmDoError(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, badRequest("the assistant endpoint stream failed")
	}
	if resp.StatusCode/100 != 2 {
		if detail := providerMessage(raw); detail != "" {
			return nil, badRequest(fmt.Sprintf("the assistant endpoint %s answered %d: %s", req.URL, resp.StatusCode, detail))
		}
		return nil, badRequest(fmt.Sprintf("the assistant endpoint %s answered %d", req.URL, resp.StatusCode))
	}
	var out anthropicMessage
	if json.Unmarshal(raw, &out) != nil {
		return nil, badRequest(fmt.Sprintf("the assistant endpoint %s answered %d with an invalid body", req.URL, resp.StatusCode))
	}
	msg, err := anthropicToMessage(out.Content, out.StopReason)
	if err != nil {
		return nil, err
	}
	r := &llmResponse{}
	r.Choices = append(r.Choices, struct {
		Message assistantMessage `json:"message"`
	}{*msg})
	return r, nil
}

// anthropicStream is llmStream for Anthropic's API: the server-sent events
// rebuild the content blocks (text, thinking with its signature, tool_use
// with its JSON input sent in pieces).
func (s *Server) anthropicStream(ctx context.Context, set store.Settings, messages []assistantMessage, onDelta func(string), onReasoning func(string)) (*assistantMessage, error) {
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := anthropicRequest(cctx, set, anthropicBody(set, messages, true))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := llmClient.Do(req)
	if err != nil {
		return nil, llmDoError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if detail := providerMessage(raw); detail != "" {
			return nil, badRequest(fmt.Sprintf("the assistant endpoint %s answered %d: %s", req.URL, resp.StatusCode, detail))
		}
		return nil, badRequest(fmt.Sprintf("the assistant endpoint %s answered %d", req.URL, resp.StatusCode))
	}
	return anthropicReadStream(resp.Body, onDelta, onReasoning)
}

// anthropicReadStream reads the events of a streamed Messages answer.
func anthropicReadStream(r io.Reader, onDelta func(string), onReasoning func(string)) (*assistantMessage, error) {
	type block struct {
		v       map[string]any
		partial strings.Builder // tool_use input JSON
	}
	var blocks []*block
	stop := ""
	sc := bufio.NewScanner(io.LimitReader(r, 8<<20))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		var ev struct {
			Type         string         `json:"type"`
			Index        int            `json:"index"`
			ContentBlock map[string]any `json:"content_block"`
			Delta        struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				Thinking    string `json:"thinking"`
				Signature   string `json:"signature"`
				PartialJSON string `json:"partial_json"`
				StopReason  string `json:"stop_reason"`
			} `json:"delta"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(data), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "error":
			if ev.Error != nil {
				return nil, badRequest(fmt.Sprintf("the assistant endpoint answered: %s", ev.Error.Message))
			}
		case "content_block_start":
			for len(blocks) <= ev.Index && ev.Index < 256 {
				blocks = append(blocks, nil)
			}
			if ev.Index < len(blocks) && ev.ContentBlock != nil {
				blocks[ev.Index] = &block{v: ev.ContentBlock}
			}
		case "content_block_delta":
			if ev.Index >= len(blocks) || blocks[ev.Index] == nil {
				continue
			}
			b := blocks[ev.Index]
			switch ev.Delta.Type {
			case "text_delta":
				cur, _ := b.v["text"].(string)
				b.v["text"] = cur + ev.Delta.Text
				onDelta(ev.Delta.Text)
			case "thinking_delta":
				cur, _ := b.v["thinking"].(string)
				b.v["thinking"] = cur + ev.Delta.Thinking
				onReasoning(ev.Delta.Thinking)
			case "signature_delta":
				cur, _ := b.v["signature"].(string)
				b.v["signature"] = cur + ev.Delta.Signature
			case "input_json_delta":
				b.partial.WriteString(ev.Delta.PartialJSON)
			}
		case "message_delta":
			if ev.Delta.StopReason != "" {
				stop = ev.Delta.StopReason
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, badRequest("the assistant endpoint stream failed")
	}
	var raws []json.RawMessage
	for _, b := range blocks {
		if b == nil {
			continue
		}
		if b.v["type"] == "tool_use" {
			input := map[string]any{}
			if s := b.partial.String(); s != "" {
				if json.Unmarshal([]byte(s), &input) != nil {
					input = map[string]any{}
				}
			}
			b.v["input"] = input
		}
		raw, err := json.Marshal(b.v)
		if err == nil {
			raws = append(raws, raw)
		}
	}
	return anthropicToMessage(raws, stop)
}

// anthropicModels reads GET /v1/models of Anthropic's API (newest first, as
// the API lists them).
func anthropicModels(ctx context.Context, set store.Settings) ([]providerModel, error) {
	h := http.Header{}
	anthropicHeaders(h, set.AssistantKey)
	h.Del("Content-Type")
	var out struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"data"`
	}
	if err := getJSON(ctx, anthropicBase(set.AssistantURL)+"/models?limit=100", h, &out); err != nil {
		return nil, err
	}
	var models []providerModel
	for _, m := range out.Data {
		if modelNameRe.MatchString(m.ID) {
			models = append(models, providerModel{ID: m.ID, Name: m.DisplayName})
		}
	}
	return models, nil
}

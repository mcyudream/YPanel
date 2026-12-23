package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/tmc/langchaingo/llms"
	"github.com/ypanel/core/internal/model"
)

const aiAnthropicVersion = "2023-06-01"

func aiAnthropicBase(p *model.AIProvider) string {
	base := strings.TrimSuffix(aiEndpoint(p), "/messages")
	if !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	return base
}

type aiAnthropicModel struct {
	provider model.AIProvider
	http     *aiHTTPDoer
}

func (m *aiAnthropicModel) Call(ctx context.Context, prompt string, opts ...llms.CallOption) (string, error) {
	return llms.GenerateFromSinglePrompt(ctx, m, prompt, opts...)
}

type aiAnthropicInputMessage struct {
	Role    string           `json:"role"`
	Content []map[string]any `json:"content"`
}

func aiAnthropicInput(messages []llms.MessageContent) ([]aiAnthropicInputMessage, string, error) {
	var out []aiAnthropicInputMessage
	var system []string
	for _, msg := range messages {
		role := "user"
		switch msg.Role {
		case llms.ChatMessageTypeSystem:
			for _, part := range msg.Parts {
				if p, ok := part.(llms.TextContent); ok && p.Text != "" {
					system = append(system, p.Text)
				}
			}
			continue
		case llms.ChatMessageTypeAI:
			role = "assistant"
		case llms.ChatMessageTypeHuman, llms.ChatMessageTypeTool:
		default:
			return nil, "", fmt.Errorf("Anthropic 不支持消息角色 %q", msg.Role)
		}
		var content []map[string]any
		for _, part := range msg.Parts {
			switch p := part.(type) {
			case llms.TextContent:
				if strings.TrimSpace(p.Text) != "" {
					content = append(content, map[string]any{"type": "text", "text": p.Text})
				}
			case llms.BinaryContent:
				content = append(content, map[string]any{"type": "image", "source": map[string]string{
					"type": "base64", "media_type": p.MIMEType, "data": base64.StdEncoding.EncodeToString(p.Data),
				}})
			case llms.ThinkingContent:
				content = append(content, map[string]any{"type": "thinking", "thinking": p.Thinking, "signature": p.Signature})
			case llms.RedactedThinkingContent:
				content = append(content, map[string]any{"type": "redacted_thinking", "data": p.Data})
			case llms.ToolCall:
				if p.FunctionCall == nil || p.ID == "" || p.FunctionCall.Name == "" || !aiToolArguments([]byte(p.FunctionCall.Arguments)) {
					return nil, "", errWrapAI("Anthropic 历史工具调用不完整")
				}
				content = append(content, map[string]any{"type": "tool_use", "id": p.ID, "name": p.FunctionCall.Name, "input": json.RawMessage(p.FunctionCall.Arguments)})
			case llms.ToolCallResponse:
				content = append(content, map[string]any{"type": "tool_result", "tool_use_id": p.ToolCallID, "content": p.Content})
			default:
				return nil, "", fmt.Errorf("Anthropic 不支持消息内容 %T", part)
			}
		}
		if len(content) == 0 {
			continue
		}
		// All results for one assistant turn belong to the immediately following
		// user message. RunAgentChat produces one internal Tool message per result.
		if n := len(out); n > 0 && out[n-1].Role == role {
			out[n-1].Content = append(out[n-1].Content, content...)
		} else {
			out = append(out, aiAnthropicInputMessage{Role: role, Content: content})
		}
	}
	if len(out) == 0 {
		return nil, "", errWrapAI("Anthropic 没有可发送的对话内容")
	}
	return out, strings.Join(system, "\n\n"), nil
}

type aiAnthropicBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Signature string          `json:"signature"`
	Data      string          `json:"data"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
}

type aiAnthropicUsage struct {
	Input         *int `json:"input_tokens"`
	Output        *int `json:"output_tokens"`
	CacheCreation *int `json:"cache_creation_input_tokens"`
	CacheRead     *int `json:"cache_read_input_tokens"`
}

func (u *aiAnthropicUsage) merge(delta aiAnthropicUsage) {
	if delta.Input != nil {
		u.Input = delta.Input
	}
	if delta.Output != nil {
		u.Output = delta.Output
	}
	if delta.CacheCreation != nil {
		u.CacheCreation = delta.CacheCreation
	}
	if delta.CacheRead != nil {
		u.CacheRead = delta.CacheRead
	}
}

type aiAnthropicResult struct {
	StopReason string             `json:"stop_reason"`
	Content    []aiAnthropicBlock `json:"content"`
	Usage      aiAnthropicUsage   `json:"usage"`
	Error      *aiProviderError   `json:"error"`
}

func anthropicChoice(result aiAnthropicResult) (*llms.ContentResponse, error) {
	if result.Error != nil {
		return nil, result.Error.failure("Anthropic 生成失败")
	}
	tokens := func(v *int) int {
		if v != nil {
			return *v
		}
		return 0
	}
	cacheRead, cacheCreated := tokens(result.Usage.CacheRead), tokens(result.Usage.CacheCreation)
	choice := &llms.ContentChoice{StopReason: result.StopReason, GenerationInfo: map[string]any{
		"InputTokens": tokens(result.Usage.Input) + cacheRead + cacheCreated, "OutputTokens": tokens(result.Usage.Output),
		"CacheReadInputTokens": cacheRead, "CacheCreationInputTokens": cacheCreated,
	}}
	var text, reasoning strings.Builder
	seen := make(map[string]bool)
	for _, b := range result.Content {
		switch b.Type {
		case "text":
			text.WriteString(b.Text)
			if strings.TrimSpace(b.Text) != "" {
				choice.Parts = append(choice.Parts, llms.TextPart(b.Text))
			}
		case "thinking":
			reasoning.WriteString(b.Thinking)
			if result.StopReason == "tool_use" && b.Signature == "" {
				return nil, errWrapAI("Anthropic 思考块未完整返回，未执行工具")
			}
			choice.Parts = append(choice.Parts, llms.ThinkingContent{Thinking: b.Thinking, Signature: b.Signature})
		case "redacted_thinking":
			if result.StopReason == "tool_use" && b.Data == "" {
				return nil, errWrapAI("Anthropic 思考块未完整返回，未执行工具")
			}
			choice.Parts = append(choice.Parts, llms.RedactedThinkingContent{Data: b.Data})
		case "tool_use":
			if result.StopReason != "tool_use" {
				continue
			}
			if b.ID == "" || b.Name == "" || seen[b.ID] || !aiToolArguments(b.Input) {
				return nil, errWrapAI("Anthropic 返回了不完整或重复的工具调用，未执行")
			}
			seen[b.ID] = true
			call := llms.ToolCall{ID: b.ID, Type: "function", FunctionCall: &llms.FunctionCall{Name: b.Name, Arguments: string(b.Input)}}
			choice.ToolCalls = append(choice.ToolCalls, call)
			choice.Parts = append(choice.Parts, call)
		}
	}
	choice.Content, choice.ReasoningContent = text.String(), reasoning.String()
	out := &llms.ContentResponse{Choices: []*llms.ContentChoice{choice}}
	switch result.StopReason {
	case "end_turn", "stop_sequence":
		if strings.TrimSpace(choice.Content) == "" {
			return out, errWrapAI("Anthropic 已结束但没有返回正文")
		}
		return out, nil
	case "tool_use":
		if len(choice.ToolCalls) > 0 {
			return out, nil
		}
		return out, errWrapAI("Anthropic 未返回完整的工具调用")
	case "max_tokens":
		return out, errWrapAI("Anthropic 达到输出上限，已保留部分回答；可调整输出上限后重试")
	case "model_context_window_exceeded":
		return out, errWrapAI("Anthropic 达到模型上下文上限")
	case "refusal":
		return out, errWrapAI("Anthropic 拒绝生成该回答")
	default:
		return out, errWrapAI("Anthropic 未返回可完成的消息状态，已保留生成内容")
	}
}

type aiAnthropicStreamBlock struct {
	aiAnthropicBlock
	text, reasoning, signature, input strings.Builder
	closed                            bool
	incomplete                        bool
}

type aiAnthropicDelta struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	Thinking    string `json:"thinking"`
	Signature   string `json:"signature"`
	PartialJSON string `json:"partial_json"`
	StopReason  string `json:"stop_reason"`
}

func readAnthropicStream(ctx context.Context, r io.Reader, cfg llms.CallOptions) (*llms.ContentResponse, error) {
	var message *aiAnthropicResult
	var blocks []*aiAnthropicStreamBlock
	err := consumeAIEvents(r, func(event string, raw []byte) (bool, error) {
		var ev struct {
			Type         string             `json:"type"`
			Index        *int               `json:"index"`
			Message      *aiAnthropicResult `json:"message"`
			ContentBlock *aiAnthropicBlock  `json:"content_block"`
			Usage        aiAnthropicUsage   `json:"usage"`
			Error        *aiProviderError   `json:"error"`
			Incomplete   bool               `json:"incomplete"`
			Delta        json.RawMessage    `json:"delta"`
		}
		if err := json.Unmarshal(raw, &ev); err != nil {
			return false, fmt.Errorf("Anthropic 事件无法解析：%w", err)
		}
		if ev.Type == "" {
			ev.Type = event
		}
		var delta aiAnthropicDelta
		if ev.Type == "message_delta" || ev.Type == "content_block_delta" {
			if err := json.Unmarshal(ev.Delta, &delta); err != nil {
				return false, fmt.Errorf("Anthropic 内容增量无效：%w", err)
			}
		}
		switch ev.Type {
		case "message_start":
			if message != nil || ev.Message == nil || len(ev.Message.Content) != 0 {
				return false, errWrapAI("Anthropic 消息起点无效")
			}
			message = ev.Message
		case "content_block_start":
			if message == nil || ev.Index == nil || *ev.Index != len(blocks) || ev.ContentBlock == nil {
				return false, errWrapAI("Anthropic 内容块起点无效")
			}
			b := &aiAnthropicStreamBlock{aiAnthropicBlock: *ev.ContentBlock}
			b.text.WriteString(b.Text)
			b.reasoning.WriteString(b.Thinking)
			b.signature.WriteString(b.Signature)
			blocks = append(blocks, b)
			switch b.Type {
			case "text":
				return false, emitAIChunk(ctx, cfg, "", b.Text)
			case "thinking":
				return false, emitAIChunk(ctx, cfg, b.Thinking, "")
			}
		case "content_block_delta", "content_block_stop":
			if ev.Index == nil || *ev.Index < 0 || *ev.Index >= len(blocks) || blocks[*ev.Index].closed {
				return false, errWrapAI("Anthropic 内容块顺序无效")
			}
			b := blocks[*ev.Index]
			if ev.Type == "content_block_stop" {
				b.closed, b.incomplete = true, ev.Incomplete
				break
			}
			switch delta.Type {
			case "text_delta":
				if b.Type == "text" {
					b.text.WriteString(delta.Text)
					return false, emitAIChunk(ctx, cfg, "", delta.Text)
				}
			case "thinking_delta":
				if b.Type == "thinking" {
					b.reasoning.WriteString(delta.Thinking)
					return false, emitAIChunk(ctx, cfg, delta.Thinking, "")
				}
			case "signature_delta":
				if b.Type == "thinking" {
					b.signature.WriteString(delta.Signature)
				}
			case "input_json_delta":
				if b.Type == "tool_use" {
					b.input.WriteString(delta.PartialJSON)
				}
			}
		case "message_delta":
			if message == nil {
				return false, errWrapAI("Anthropic 缺少消息起点")
			}
			if delta.StopReason != "" {
				message.StopReason = delta.StopReason
			}
			message.Usage.merge(ev.Usage)
		case "message_stop":
			if message == nil {
				return true, errWrapAI("Anthropic 缺少消息起点")
			}
			for _, b := range blocks {
				if !b.closed || b.incomplete {
					// A provider can cut a block short when running out of tokens,
					// but never execute any tool from an unfinished assistant turn.
					if message.StopReason == "tool_use" || message.StopReason == "end_turn" || message.StopReason == "stop_sequence" {
						return true, errWrapAI("Anthropic 存在未结束的内容块")
					}
					continue
				}
				b.Text, b.Thinking, b.Signature = b.text.String(), b.reasoning.String(), b.signature.String()
				if b.input.Len() > 0 {
					b.Input = json.RawMessage(b.input.String())
				}
				message.Content = append(message.Content, b.aiAnthropicBlock)
			}
			return true, nil
		case "error":
			return true, ev.Error.failure("Anthropic 流错误")
		}
		return false, nil
	})
	if err != nil {
		return nil, fmt.Errorf("Anthropic 流未正常结束，已保留生成内容：%w", err)
	}
	return anthropicChoice(*message)
}

func (m *aiAnthropicModel) GenerateContent(ctx context.Context, messages []llms.MessageContent, options ...llms.CallOption) (*llms.ContentResponse, error) {
	cfg := llms.CallOptions{}
	for _, option := range options {
		option(&cfg)
	}
	input, system, err := aiAnthropicInput(messages)
	if err != nil {
		return nil, err
	}
	stream := cfg.StreamingFunc != nil || cfg.StreamingReasoningFunc != nil
	maxOutput := cfg.MaxTokens
	if maxOutput <= 0 {
		maxOutput = 2048
	}
	payload := map[string]any{"model": m.provider.Model, "messages": input, "stream": stream, "max_tokens": maxOutput}
	if system != "" {
		payload["system"] = system
	}
	if len(cfg.StopWords) > 0 {
		payload["stop_sequences"] = cfg.StopWords
	}
	var tools []map[string]any
	for _, tool := range cfg.Tools {
		if f := tool.Function; f != nil {
			tools = append(tools, map[string]any{"name": f.Name, "description": f.Description, "input_schema": f.Parameters})
		}
	}
	if len(tools) > 0 {
		payload["tools"] = tools
	}
	resp, err := m.http.postModel(ctx, aiAnthropicBase(&m.provider)+"/messages", payload, stream,
		map[string]string{"x-api-key": m.provider.APIKey, "anthropic-version": aiAnthropicVersion})
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if aiEventStream(resp) {
		return readAnthropicStream(ctx, resp.Body, cfg)
	}
	var result aiAnthropicResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("Anthropic 返回的内容不是可用的 SSE 或 JSON：%w", err)
	}
	out, err := anthropicChoice(result)
	if out != nil {
		choice := out.Choices[0]
		if emitErr := emitAIChunk(ctx, cfg, choice.ReasoningContent, choice.Content); emitErr != nil {
			return nil, emitErr
		}
	}
	return out, err
}

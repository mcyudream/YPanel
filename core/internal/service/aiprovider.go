package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/llms/openai"
	"github.com/ypanel/core/internal/model"
)

type aiHTTPDoer struct {
	client         *http.Client
	origin         *url.URL
	allowPrivate   bool
	model          string
	protocol       string
	temperature    *float64
	maxTokensField string
}

type aiCheckedTransport struct {
	owner *aiHTTPDoer
	next  http.RoundTripper
	idle  time.Duration
}

func (t aiCheckedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.owner.validate(req); err != nil {
		return nil, err
	}
	if err := t.owner.normalizeModelRequest(req); err != nil {
		return nil, err
	}
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Body = newAITimedBody(resp.Body, 32<<20, t.idle)
	return resp, nil
}

// SDK defaults cannot express an omitted temperature for every compatible model.
// Normalize only model requests; MCP and model-list HTTP bodies are untouched.
func (d *aiHTTPDoer) normalizeModelRequest(req *http.Request) error {
	if d.model == "" || req.Method != "POST" || req.Body == nil {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(req.Body, (128<<20)+1))
	_ = req.Body.Close()
	if err != nil {
		return err
	}
	if len(raw) > 128<<20 {
		return errWrapAI("模型请求超过 128MB，请减少图片数量")
	}
	var payload map[string]json.RawMessage
	if err = json.Unmarshal(raw, &payload); err != nil {
		return err
	}
	delete(payload, "temperature")
	if d.temperature != nil {
		payload["temperature"], err = json.Marshal(*d.temperature)
		if err != nil {
			return err
		}
	}
	if d.protocol == "openai" || d.protocol == "" {
		field := d.maxTokensField
		if field == "" {
			field = "max_tokens"
			if strings.EqualFold(d.origin.Hostname(), "api.openai.com") {
				field = "max_completion_tokens"
			}
		}
		value := payload["max_completion_tokens"]
		if len(value) == 0 || bytes.Equal(value, []byte("null")) {
			value = payload["max_tokens"]
		}
		delete(payload, "max_tokens")
		delete(payload, "max_completion_tokens")
		if len(value) != 0 && !bytes.Equal(value, []byte("null")) {
			payload[field] = value
		}
	}
	raw, err = json.Marshal(payload)
	if err != nil {
		return err
	}
	req.Body = io.NopCloser(bytes.NewReader(raw))
	req.ContentLength = int64(len(raw))
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(raw)), nil }
	return nil
}

func aiPublicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
		return false
	}
	for _, cidr := range []string{"100.64.0.0/10", "198.18.0.0/15", "192.0.0.0/24", "192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32", "64:ff9b::/96"} {
		if netip.MustParsePrefix(cidr).Contains(ip) {
			return false
		}
	}
	return true
}
func aiEndpoint(p *model.AIProvider) string {
	if p.BaseURL != "" {
		return strings.TrimRight(p.BaseURL, "/")
	}
	if p.APIType == "anthropic" {
		return "https://api.anthropic.com"
	}
	return "https://api.openai.com/v1"
}
func newAIHTTP(p *model.AIProvider) (*aiHTTPDoer, error) {
	return newAIHTTPWithTimeouts(p, 45*time.Second, 120*time.Second)
}

func newAIHTTPWithTimeouts(p *model.AIProvider, firstHeader, idle time.Duration) (*aiHTTPDoer, error) {
	origin, err := url.Parse(aiEndpoint(p))
	if err != nil || origin.Hostname() == "" || origin.User != nil || origin.Fragment != "" || origin.RawQuery != "" || (origin.Scheme != "https" && origin.Scheme != "http") {
		return nil, errWrapAI("AI 端点需为有效的 HTTP(S) 地址，不能含凭据、查询串或片段")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = firstHeader
	transport.TLSHandshakeTimeout = 15 * time.Second
	transport.IdleConnTimeout = 60 * time.Second
	transport.MaxIdleConnsPerHost = 4
	dialer := net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		// 环境代理由部署者配置，目标 URL 仍在 Do 中逐跳复核；直连时固定本次解析的 IP。
		if !strings.EqualFold(host, origin.Hostname()) {
			return dialer.DialContext(ctx, network, address)
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			if !p.AllowPrivate && !aiPublicIP(ip) {
				return nil, errWrapAI("端点解析到非公网地址，请由管理员显式启用该端点的私网访问")
			}
		}
		var last error
		for _, ip := range ips {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
			last = err
		}
		return nil, last
	}
	doer := &aiHTTPDoer{origin: origin, allowPrivate: p.AllowPrivate}
	doer.client = &http.Client{Transport: aiCheckedTransport{owner: doer, next: transport, idle: idle}, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 {
			return errWrapAI("AI 端点重定向过多")
		}
		return doer.validate(req)
	}}
	return doer, nil
}
func (d *aiHTTPDoer) validate(req *http.Request) error {
	if req.URL.User != nil || req.URL.Scheme != d.origin.Scheme || !strings.EqualFold(req.URL.Host, d.origin.Host) {
		return errWrapAI("拒绝 AI 凭据跨端点重定向")
	}
	if d.allowPrivate {
		return nil
	}
	ctx, cancel := context.WithTimeout(req.Context(), 10*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", req.URL.Hostname())
	if err != nil {
		return err
	}
	if len(ips) == 0 {
		return errWrapAI("AI 端点未解析到地址")
	}
	for _, ip := range ips {
		if !aiPublicIP(ip) {
			return errWrapAI("AI 端点不允许访问非公网地址；请由管理员显式配置私网许可")
		}
	}
	return nil
}
func (d *aiHTTPDoer) Do(req *http.Request) (*http.Response, error) {
	return d.client.Do(req)
}

type aiTimedBody struct {
	body      io.ReadCloser
	remaining int // only Read mutates the byte budget
	idle      time.Duration
	mu        sync.Mutex
	timer     *time.Timer
	deadline  time.Time
	closed    bool
	timedOut  bool
}

func newAITimedBody(body io.ReadCloser, remaining int, idle time.Duration) *aiTimedBody {
	r := &aiTimedBody{body: body, remaining: remaining, idle: idle, deadline: time.Now().Add(idle)}
	r.mu.Lock()
	r.timer = time.AfterFunc(idle, r.onIdle)
	r.mu.Unlock()
	return r
}

func (r *aiTimedBody) onIdle() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	// Reset can race an already queued callback. Recheck actual last activity.
	if wait := time.Until(r.deadline); wait > 0 {
		r.timer.Reset(wait)
		r.mu.Unlock()
		return
	}
	r.closed, r.timedOut = true, true
	r.mu.Unlock()
	_ = r.body.Close()
}

func (r *aiTimedBody) Read(p []byte) (int, error) {
	if r.remaining < 0 {
		return 0, fmt.Errorf("AI 响应超过 32MB 上限")
	}
	// One extra byte distinguishes an exact fit at EOF from an oversized body.
	n, err := r.body.Read(p[:min(len(p), r.remaining+1)])
	allowed := min(n, r.remaining)
	r.remaining -= n
	if r.remaining < 0 {
		return allowed, fmt.Errorf("AI 响应超过 32MB 上限")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.timedOut {
		return n, fmt.Errorf("上游连接空闲超时（%s 未收到数据）", r.idle)
	}
	if !r.closed && err == nil && n > 0 {
		r.deadline = time.Now().Add(r.idle)
		r.timer.Reset(r.idle)
	}
	return n, err
}

func (r *aiTimedBody) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	r.timer.Stop()
	r.mu.Unlock()
	return r.body.Close()
}

func buildLLM(p *model.AIProvider, settings ...AIChatSettings) (llms.Model, error) {
	if strings.TrimSpace(p.Model) == "" {
		return nil, errWrapAI("尚未配置模型")
	}
	// Long-context prefill and reasoning can be quiet before the first headers
	// or between events. This is still bounded and cancelable; do not retry POSTs.
	client, err := newAIHTTPWithTimeouts(p, 120*time.Second, 180*time.Second)
	if err != nil {
		return nil, err
	}
	client.model = p.Model
	client.protocol = p.APIType
	client.maxTokensField = modelCapabilities(p).MaxTokensField
	if len(settings) > 0 {
		client.temperature = settings[0].Temperature
	}
	switch p.APIType {
	case "anthropic":
		return &aiAnthropicModel{provider: *p, http: client}, nil
	case "response", "responses":
		return &aiResponsesModel{provider: *p, http: client}, nil
	case "openai", "":
		return openai.New(openai.WithToken(p.APIKey), openai.WithModel(p.Model), openai.WithBaseURL(aiEndpoint(p)), openai.WithHTTPClient(client))
	default:
		return nil, errWrapAI("不支持的 AI 协议类型")
	}
}

// Responses 适配复用项目 llms.Model 接口，保留完整 output Items 供工具轮次原样回传。
type aiResponsesModel struct {
	provider        model.AIProvider
	http            *aiHTTPDoer
	summaryRejected atomic.Bool
}

func (m *aiResponsesModel) Call(ctx context.Context, prompt string, opts ...llms.CallOption) (string, error) {
	return llms.GenerateFromSinglePrompt(ctx, m, prompt, opts...)
}

const responsesItemPrefix = "responses-items:"

func responsesInput(messages []llms.MessageContent) ([]any, string, error) {
	input := []any{}
	system := []string{}
	for _, msg := range messages {
		text := []any{}
		flush := func() {
			if len(text) > 0 {
				role := "user"
				if msg.Role == llms.ChatMessageTypeAI {
					role = "assistant"
				}
				input = append(input, map[string]any{"role": role, "content": text})
				text = nil
			}
		}
		for _, part := range msg.Parts {
			switch p := part.(type) {
			case llms.TextContent:
				if msg.Role == llms.ChatMessageTypeSystem {
					system = append(system, p.Text)
					continue
				}
				typ := "input_text"
				if msg.Role == llms.ChatMessageTypeAI {
					typ = "output_text"
				}
				text = append(text, map[string]any{"type": typ, "text": p.Text})
			case llms.BinaryContent:
				text = append(text, map[string]any{"type": "input_image", "image_url": p.String()})
			case llms.ImageURLContent:
				text = append(text, map[string]any{"type": "input_image", "image_url": p.URL})
			case llms.ToolCall:
				flush()
				if p.FunctionCall != nil {
					input = append(input, map[string]any{"type": "function_call", "call_id": p.ID, "name": p.FunctionCall.Name, "arguments": p.FunctionCall.Arguments})
				}
			case llms.ToolCallResponse:
				flush()
				input = append(input, map[string]any{"type": "function_call_output", "call_id": p.ToolCallID, "output": p.Content})
			case llms.ThinkingContent:
				if strings.HasPrefix(p.Signature, responsesItemPrefix) {
					flush()
					raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(p.Signature, responsesItemPrefix))
					if err != nil {
						return nil, "", err
					}
					var items []json.RawMessage
					if err := json.Unmarshal(raw, &items); err != nil {
						return nil, "", err
					}
					for _, item := range items {
						input = append(input, item)
					}
				}
			}
		}
		flush()
	}
	return input, strings.Join(system, "\n\n"), nil
}

type aiResponseItem struct {
	Summary   []responseSummaryPart `json:"summary"`
	Type      string                `json:"type"`
	Status    string                `json:"status"`
	CallID    string                `json:"call_id"`
	Name      string                `json:"name"`
	Arguments string                `json:"arguments"`
	Content   []struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Refusal string `json:"refusal"`
	} `json:"content"`
}
type aiResponseResult struct {
	Status            string           `json:"status"`
	Output            json.RawMessage  `json:"output"`
	Error             *aiProviderError `json:"error"`
	IncompleteDetails struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
	Usage struct {
		Input  int `json:"input_tokens"`
		Output int `json:"output_tokens"`
	} `json:"usage"`
}

func responseChoice(result aiResponseResult) (*llms.ContentResponse, error) {
	choice := &llms.ContentChoice{StopReason: result.Status, GenerationInfo: map[string]any{"InputTokens": result.Usage.Input, "OutputTokens": result.Usage.Output}}
	out := &llms.ContentResponse{Choices: []*llms.ContentChoice{choice}}
	var terminalErr error
	switch {
	case result.Error != nil || result.Status == "failed":
		terminalErr = result.Error.failure("Responses 生成失败")
	case result.Status == "incomplete":
		switch reason := result.IncompleteDetails.Reason; reason {
		case "max_output_tokens":
			terminalErr = errWrapAI("Responses 达到输出上限，已保留部分回答；可调整输出上限后重试")
		case "content_filter":
			terminalErr = errWrapAI("Responses 因供应商内容过滤未完成")
		default:
			terminalErr = errWrapAI("Responses 未完成，已保留部分回答")
		}
	case result.Status != "completed":
		terminalErr = errWrapAI("Responses 未返回完成状态")
	}
	var items []aiResponseItem
	if len(result.Output) != 0 {
		if err := json.Unmarshal(result.Output, &items); err != nil {
			if terminalErr != nil {
				return nil, terminalErr
			}
			return nil, fmt.Errorf("Responses 结束事件的 output 无法解析：%w", err)
		}
	} else if terminalErr == nil {
		return nil, errWrapAI("Responses 完成事件缺少 output")
	}
	if items == nil && terminalErr == nil {
		return nil, errWrapAI("Responses 完成事件的 output 不是列表")
	}
	var answer strings.Builder
	var refusal bool
	for _, item := range items {
		if item.Type != "message" {
			continue
		}
		for _, part := range item.Content {
			switch part.Type {
			case "output_text":
				answer.WriteString(part.Text)
			case "refusal":
				answer.WriteString(part.Refusal)
				refusal = true
			}
		}
	}
	choice.Content = answer.String()
	if terminalErr != nil {
		return out, terminalErr // partial output is display-only, never a tool turn
	}
	if refusal {
		return out, errWrapAI("Responses 拒绝生成该回答")
	}
	seen := make(map[string]bool)
	for _, item := range items {
		if item.Type != "function_call" {
			continue
		}
		if item.CallID == "" || item.Name == "" || seen[item.CallID] ||
			(item.Status != "" && item.Status != "completed") || !aiToolArguments([]byte(item.Arguments)) {
			return nil, errWrapAI("Responses 返回了不完整或重复的工具调用，未执行")
		}
		seen[item.CallID] = true
		choice.ToolCalls = append(choice.ToolCalls, llms.ToolCall{ID: item.CallID, Type: "function", FunctionCall: &llms.FunctionCall{Name: item.Name, Arguments: item.Arguments}})
	}
	choice.Parts = []llms.ContentPart{llms.ThinkingContent{Thinking: choice.Content, Signature: responsesItemPrefix + base64.StdEncoding.EncodeToString(result.Output)}}
	return out, nil
}

func readResponsesStream(ctx context.Context, r io.Reader, cfg llms.CallOptions) (*llms.ContentResponse, error) {
	var streamed strings.Builder
	display := newResponseDisplay(ctx, cfg)
	var result *llms.ContentResponse
	var terminalErr error
	doneItems := make(map[int]json.RawMessage)
	err := consumeAIEvents(r, func(event string, raw []byte) (bool, error) {
		if bytes.Equal(bytes.TrimSpace(raw), []byte("[DONE]")) {
			return true, io.ErrUnexpectedEOF
		}
		var ev struct {
			Type         string              `json:"type"`
			Delta        json.RawMessage     `json:"delta"`
			Message      string              `json:"message"`
			Code         string              `json:"code"`
			Error        *aiProviderError    `json:"error"`
			Response     aiResponseResult    `json:"response"`
			Item         json.RawMessage     `json:"item"`
			Index        *int                `json:"output_index"`
			SummaryIndex int                 `json:"summary_index"`
			Text         string              `json:"text"`
			Part         responseSummaryPart `json:"part"`
		}
		if err := json.Unmarshal(raw, &ev); err != nil {
			return false, fmt.Errorf("Responses 事件无法解析：%w", err)
		}
		if ev.Type == "" {
			ev.Type = event
		}
		index := 0
		if ev.Index != nil {
			index = *ev.Index
		}
		switch ev.Type {
		case "response.output_text.delta", "response.refusal.delta", "response.reasoning_summary_text.delta":
			var delta string
			if err := json.Unmarshal(ev.Delta, &delta); err != nil {
				return false, fmt.Errorf("Responses 文本增量无效：%w", err)
			}
			if ev.Type == "response.reasoning_summary_text.delta" {
				return false, display.summary(index, ev.SummaryIndex, delta, true)
			}
			streamed.WriteString(delta)
			return false, emitAIChunk(ctx, cfg, "", delta)
		case "response.reasoning_summary_text.done":
			return false, display.summary(index, ev.SummaryIndex, ev.Text, false)
		case "response.reasoning_summary_part.done":
			if ev.Part.Type == "summary_text" {
				return false, display.summary(index, ev.SummaryIndex, ev.Part.Text, false)
			}
		case "response.output_item.done":
			if ev.Index != nil && *ev.Index >= 0 && len(ev.Item) > 0 {
				doneItems[*ev.Index] = ev.Item
			}
			var item aiResponseItem
			if json.Unmarshal(ev.Item, &item) == nil {
				return false, display.item(index, item)
			}
		case "response.completed", "response.incomplete", "response.failed":
			status := strings.TrimPrefix(ev.Type, "response.")
			// Incomplete/failed events are authoritative even for imperfect gateways.
			if ev.Response.Status == "" || status != "completed" {
				ev.Response.Status = status
			}
			if ev.Response.Status == "completed" && len(doneItems) > 0 {
				var canonical []json.RawMessage
				if (len(ev.Response.Output) == 0 || json.Unmarshal(ev.Response.Output, &canonical) == nil) && len(canonical) == 0 {
					// Some gateways send complete output items only in item.done.
					// Require a contiguous ordered sequence; do not invent the missing items.
					for i := range len(doneItems) {
						item, ok := doneItems[i]
						if !ok {
							return true, errWrapAI("Responses 完成事件缺失部分输出块")
						}
						canonical = append(canonical, item)
					}
					ev.Response.Output, _ = json.Marshal(canonical)
				}
			}
			result, terminalErr = responseChoice(ev.Response)
			if result != nil {
				if err := display.complete(ev.Response, streamed.String()); err != nil {
					return true, err
				}
			}
			return true, nil
		case "error":
			if ev.Error == nil {
				ev.Error = &aiProviderError{Message: ev.Message, Code: ev.Code}
			}
			return true, ev.Error.failure("Responses 流错误")
		}
		return false, nil
	})
	if err != nil {
		return nil, fmt.Errorf("Responses 流未正常结束，已保留生成内容：%w", err)
	}
	return result, terminalErr
}

func (m *aiResponsesModel) GenerateContent(ctx context.Context, messages []llms.MessageContent, options ...llms.CallOption) (*llms.ContentResponse, error) {
	cfg := llms.CallOptions{}
	for _, option := range options {
		option(&cfg)
	}
	input, instructions, err := responsesInput(messages)
	if err != nil {
		return nil, err
	}
	stream := cfg.StreamingFunc != nil || cfg.StreamingReasoningFunc != nil
	payload := map[string]any{"model": m.provider.Model, "input": input, "store": false, "stream": stream, "include": []string{"reasoning.encrypted_content"}}
	summary := modelCapabilities(&m.provider).ReasoningSummary
	if cfg.StreamingReasoningFunc != nil && !m.summaryRejected.Load() && (summary == nil || *summary) {
		payload["reasoning"] = map[string]string{"summary": "auto"}
	}
	if instructions != "" {
		payload["instructions"] = instructions
	}
	if cfg.MaxTokens > 0 {
		payload["max_output_tokens"] = cfg.MaxTokens
	}
	if cfg.Temperature != 0 {
		payload["temperature"] = cfg.Temperature
	}
	if len(cfg.Tools) > 0 {
		tools := []any{}
		for _, tool := range cfg.Tools {
			if tool.Function != nil {
				f := tool.Function
				tools = append(tools, map[string]any{"type": "function", "name": f.Name, "description": f.Description, "parameters": f.Parameters, "strict": false})
			}
		}
		payload["tools"] = tools
	}
	endpoint := strings.TrimSuffix(aiEndpoint(&m.provider), "/responses") + "/responses"
	headers := map[string]string{"Authorization": "Bearer " + m.provider.APIKey}
	resp, err := m.http.postModel(ctx, endpoint, payload, stream, headers)
	if _, rejected := err.(aiSummaryRejected); rejected && payload["reasoning"] != nil && summary == nil {
		m.summaryRejected.Store(true)
		delete(payload, "reasoning")
		resp, err = m.http.postModel(ctx, endpoint, payload, stream, headers)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if aiEventStream(resp) {
		return readResponsesStream(ctx, resp.Body, cfg)
	}
	var result aiResponseResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("Responses 返回的内容不是可用的 SSE 或 JSON：%w", err)
	}
	out, err := responseChoice(result)
	if out != nil {
		if emitErr := newResponseDisplay(ctx, cfg).complete(result, ""); emitErr != nil {
			return nil, emitErr
		}
	}
	return out, err
}
func mcpSafeToolName(server, tool string) string {
	sum := sha256.Sum256([]byte(server + "\x00" + tool))
	return "mcp_" + hex.EncodeToString(sum[:12])
}

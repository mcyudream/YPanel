package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tmc/langchaingo/llms"
	"github.com/ypanel/core/internal/model"
)

func aiStreamFixture(w http.ResponseWriter, frames ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, frame := range frames {
		_, _ = fmt.Fprintf(w, "data: %s\n\n", frame)
	}
	w.(http.Flusher).Flush()
}

func TestAIResponsesCompletedDoesNotWaitForEOF(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		aiStreamFixture(w, `{"type":"response.output_text.delta","delta":"answer"}`,
			`{"type":"response.completed","response":{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"answer"}]}]}}`)
		// A gateway can leave the connection open even after sending a terminal event.
		<-r.Context().Done()
	}))
	defer server.Close()
	llm, err := buildLLM(&model.AIProvider{APIType: "responses", BaseURL: server.URL, Model: "fixture", AllowPrivate: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var text strings.Builder
	result, err := llm.GenerateContent(ctx, []llms.MessageContent{llms.TextParts(llms.ChatMessageTypeHuman, "hi")},
		llms.WithStreamingFunc(func(_ context.Context, b []byte) error { _, _ = text.Write(b); return nil }))
	if err != nil || result == nil || text.String() != "answer" {
		t.Fatalf("complete response depends on connection close: %q, %v", text.String(), err)
	}
}

func TestAIAnthropicStreamAggregatesTextAndTools(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		aiStreamFixture(w,
			`{"type":"message_start","message":{"id":"msg_1","role":"assistant","content":[],"usage":{"input_tokens":12,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Let me check."}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"inspect","input":{}}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"index\":"}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"1}"}}`,
			`{"type":"content_block_stop","index":1}`,
			`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":8}}`,
			`{"type":"message_stop"}`)
	}))
	defer server.Close()
	llm, err := buildLLM(&model.AIProvider{APIType: "anthropic", BaseURL: server.URL, APIKey: "fixture-only", Model: "fixture", AllowPrivate: true})
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	result, err := llm.GenerateContent(t.Context(), []llms.MessageContent{llms.TextParts(llms.ChatMessageTypeHuman, "hi")},
		llms.WithStreamingReasoningFunc(func(_ context.Context, _, chunk []byte) error { _, _ = text.Write(chunk); return nil }))
	if err != nil {
		t.Fatal(err)
	}
	if text.String() != "Let me check." || len(result.Choices) != 1 || len(result.Choices[0].ToolCalls) != 1 {
		t.Fatalf("want one turn with streamed text and a tool: streamed=%q, choices=%+v", text.String(), result.Choices)
	}
}

func TestAIAnthropicNativeFollowupKeepsBlocksAndToolPairs(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/gateway/v1/messages" || r.Header.Get("X-API-Key") != "fixture-only" ||
			r.Header.Get("Anthropic-Version") != aiAnthropicVersion || r.Header.Get("Authorization") != "" {
			t.Errorf("invalid Messages request: path %s", r.URL.Path)
		}
		var payload struct {
			Messages  []aiAnthropicInputMessage `json:"messages"`
			MaxTokens int                       `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.MaxTokens != 512 {
			t.Errorf("bad Anthropic request or output budget: %d, %v", payload.MaxTokens, err)
		}
		if calls.Add(1) == 1 {
			aiStreamFixture(w,
				`{"type":"message_start","message":{"content":[],"usage":{"input_tokens":12,"cache_read_input_tokens":4,"output_tokens":2}}}`,
				`{"type":"ping"}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"plan"}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"opaque-fixture"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"content_block_start","index":1,"content_block":{"type":"redacted_thinking","data":"redacted-fixture"}}`,
				`{"type":"content_block_stop","index":1}`,
				`{"type":"content_block_start","index":2,"content_block":{"type":"text","text":"first "}}`,
				fmt.Sprintf(`{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"%s"}}`, strings.Repeat("x", 70<<10)),
				`{"type":"content_block_stop","index":2}`,
				`{"type":"content_block_start","index":3,"content_block":{"type":"tool_use","id":"toolu_1","name":"inspect","input":{"n":1}}}`,
				`{"type":"content_block_stop","index":3}`,
				`{"type":"content_block_start","index":4,"content_block":{"type":"tool_use","id":"toolu_2","name":"inspect","input":{}}}`,
				`{"type":"content_block_delta","index":4,"delta":{"type":"input_json_delta","partial_json":"{\"n\":2}"}}`,
				`{"type":"content_block_stop","index":4}`,
				`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":32}}`,
				`{"type":"message_stop"}`)
			<-r.Context().Done() // stop reading immediately after message_stop
			return
		}
		if len(payload.Messages) != 3 {
			t.Errorf("parallel tool results must be a single user turn, got %d messages", len(payload.Messages))
		} else {
			assistant, user := payload.Messages[1], payload.Messages[2]
			got := make([]any, 0, len(assistant.Content))
			for _, block := range assistant.Content {
				got = append(got, block["type"])
			}
			if !reflect.DeepEqual(got, []any{"thinking", "redacted_thinking", "text", "tool_use", "tool_use"}) ||
				assistant.Role != "assistant" || assistant.Content[0]["signature"] != "opaque-fixture" || assistant.Content[1]["data"] != "redacted-fixture" {
				t.Errorf("assistant replay lost order or opaque content: %v", got)
			}
			if user.Role != "user" || len(user.Content) != 2 || user.Content[0]["tool_use_id"] != "toolu_1" || user.Content[1]["tool_use_id"] != "toolu_2" {
				t.Errorf("tool result pairing failed: %+v", user)
			}
		}
		// Some gateways reply with a complete JSON response even for stream=true.
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"follow-up"}],"stop_reason":"end_turn"}`)
	}))
	defer server.Close()
	llm, err := buildLLM(&model.AIProvider{APIType: "anthropic", BaseURL: server.URL + "/gateway/v1/messages", APIKey: "fixture-only", Model: "fixture", AllowPrivate: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var text, thinking strings.Builder
	msgs := []llms.MessageContent{llms.TextParts(llms.ChatMessageTypeHuman, "hi")}
	opts := []llms.CallOption{llms.WithMaxTokens(512), llms.WithStreamingReasoningFunc(func(_ context.Context, reasoning, chunk []byte) error {
		thinking.Write(reasoning)
		text.Write(chunk)
		return nil
	})}
	first, err := llm.GenerateContent(ctx, msgs, opts...)
	if err != nil {
		t.Fatal(err)
	}
	choice := first.Choices[0]
	if len(choice.ToolCalls) != 2 || choice.ToolCalls[0].FunctionCall.Arguments != `{"n":1}` || choice.ToolCalls[1].FunctionCall.Arguments != `{"n":2}` ||
		choice.GenerationInfo["InputTokens"] != 16 || choice.GenerationInfo["OutputTokens"] != 32 || thinking.String() != "plan" ||
		text.String() != "first "+strings.Repeat("x", 70<<10) {
		t.Fatalf("native Anthropic turn lost tool arguments, usage or streamed data")
	}
	msgs = append(msgs, first.AssistantMessage())
	for _, tc := range choice.ToolCalls {
		msgs = append(msgs, llms.MessageContent{Role: llms.ChatMessageTypeTool, Parts: []llms.ContentPart{
			llms.ToolCallResponse{ToolCallID: tc.ID, Name: tc.FunctionCall.Name, Content: "fixture only"},
		}})
	}
	text.Reset()
	out, err := llm.GenerateContent(ctx, msgs, opts...)
	if err != nil || out.Choices[0].Content != "follow-up" || text.String() != "follow-up" || calls.Load() != 2 {
		t.Fatalf("invalid second turn: %v, %q, requests=%d", err, text.String(), calls.Load())
	}
}

func TestAIResponsesStreamUsesCompleteItemsAndExplicitTerminal(t *testing.T) {
	stream := "\ufeff: hello\r\n\r\n" +
		"event: extension\r\ndata: {\"delta\":{\"future\":true}}\r\n\r\n" +
		"event: response.output_item.done\r\ndata: {\"output_index\":1,\r\ndata: \"item\":{\"type\":\"function_call\",\"name\":\"inspect\",\"call_id\":\"call-fixture\",\"arguments\":\"{}\"}}\r\n\r\n" +
		"data: {\"type\":\"response.output_item.done\",\"output_index\":0,\"item\":{\"type\":\"reasoning\",\"encrypted_content\":\"opaque-fixture\",\"extra\":9007199254740993}}\r\n\r\n" +
		"event: response.completed\r\ndata: {\"response\":{\"output\":[],\"usage\":{\"input_tokens\":320}}}" // lacks final blank line
	out, err := readResponsesStream(t.Context(), strings.NewReader(stream), llms.CallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Choices[0].ToolCalls) != 1 || out.Choices[0].ToolCalls[0].ID != "call-fixture" {
		t.Fatal("lost complete function call")
	}
	input, _, err := responsesInput([]llms.MessageContent{out.AssistantMessage()})
	if err != nil || len(input) != 2 {
		t.Fatalf("bad Responses replay: %v", err)
	}
	content, _ := json.Marshal(input)
	if !strings.Contains(string(content), `"extra":9007199254740993`) || !strings.Contains(string(content), `"encrypted_content":"opaque-fixture"`) {
		t.Fatalf("opaque output item was modified or lost: %s", content)
	}
}

func TestAIResponsesStopsWithoutRunningToolsOnNonCompletion(t *testing.T) {
	for _, tc := range []struct {
		name, terminal, want string
	}{
		{"bare EOF", "", "流未正常结束"},
		{"done marker only", "data: [DONE]\n\n", "流未正常结束"},
		{"text part done only", "data: {\"type\":\"response.output_text.done\"}\n\n", "流未正常结束"},
		{"incomplete tool", `data: {"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"function_call","name":"inspect","call_id":"call-fixture","arguments":"{}"}]}}` + "\n\n", "输出上限"},
		{"explicit failure", `data: {"type":"response.failed","response":{"status":"failed","error":{"message":"fixture failure"}}}` + "\n\n", "fixture failure"},
		{"nested error", `event: error
data: {"error":{"message":"fixture overload"}}

`, "fixture overload"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"half\"}\n\n" + tc.terminal
			var shown strings.Builder
			result, err := readResponsesStream(t.Context(), strings.NewReader(stream), llms.CallOptions{
				StreamingFunc: func(_ context.Context, text []byte) error { shown.Write(text); return nil },
			})
			if shown.String() != "half" || err == nil || !strings.Contains(err.Error(), tc.want) || (result != nil && len(result.Choices[0].ToolCalls) > 0) {
				t.Fatalf("failure lost partial output or returned a tool: %q, %+v, %v", shown.String(), result, err)
			}
		})
	}
}

func TestAIAnthropicDoesNotReturnToolOnTruncatedStream(t *testing.T) {
	prefix := `data: {"type":"message_start","message":{"content":[]}}

data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"inspect","input":{}}}

data: {"type":"message_delta","delta":{"stop_reason":"tool_use"}}

`
	for _, tail := range []string{"", "data: {\"type\":\"message_stop\"}\n\n", "event: error\ndata: {\"error\":{\"type\":\"overloaded_error\"}}\n\n"} {
		out, err := readAnthropicStream(t.Context(), strings.NewReader(prefix+tail), llms.CallOptions{})
		if err == nil || out != nil {
			t.Fatalf("truncated tool should never enter the loop: %v", err)
		}
	}
}

func TestAIUpstreamDisconnectPersistsPartialWithoutRetry(t *testing.T) {
	s := newAIChatTest(t)
	var hits atomic.Int32
	p := aiTestProvider(t, s, func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		aiStreamFixture(w,
			`{"type":"response.output_text.delta","delta":"partial fixture response"}`,
			`{"type":"response.output_item.done","output_index":1,"item":{"type":"function_call","call_id":"fixture","name":"load_tools","arguments":"{}"}}`)
		// Even a complete tool item does not authorize execution without a terminal turn.
	})
	p.APIType = "responses"
	if err := s.SaveProvider(&p); err != nil {
		t.Fatal(err)
	}
	user := aiTestUser(1)
	cfg := defaultAISettings()
	cfg.ProviderID = p.ID
	in := AIChatStart{RequestID: "disconnect-fixture", Content: "test", Settings: cfg}
	snap, err := s.StartChat(user, in)
	if err != nil {
		t.Fatal(err)
	}
	final := awaitAI(t, s, snap.ConversationID)
	s.runs.Delete(final.ConversationID) // force a reload from the actual db checkpoint
	reopened, err := s.StartChat(user, in)
	if err != nil {
		t.Fatal(err)
	}
	m := reopened.Messages[len(reopened.Messages)-1]
	if reopened.Status != aiRunStatusError || !m.Error || m.Pending || !strings.Contains(m.Content, "partial fixture response") ||
		!strings.Contains(m.Content, "流未正常结束") || hits.Load() != 1 {
		t.Fatalf("partial answer was not restored or upstream was retried: %+v (hits %d)", reopened, hits.Load())
	}
	for _, segment := range m.Segments {
		if segment.Type == "tool" {
			t.Fatal("unfinished turn executed a tool")
		}
	}
}

func TestAIModelBodyReportsIdleAndChecksExactByteLimit(t *testing.T) {
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	body := newAITimedBody(pr, 128, 30*time.Millisecond)
	defer func() { _ = body.Close() }()
	if _, err := io.ReadAll(body); err == nil || !strings.Contains(err.Error(), "空闲超时") {
		t.Fatalf("idle stream should fail distinctly: %v", err)
	}
	for _, input := range []string{"abc", "abcd"} {
		body := newAITimedBody(io.NopCloser(strings.NewReader(input)), 3, time.Second)
		got, err := io.ReadAll(body)
		_ = body.Close()
		if string(got) != "abc" || (err == nil) != (len(input) == 3) {
			t.Fatalf("incorrect body boundary: %q, %v", got, err)
		}
	}
}

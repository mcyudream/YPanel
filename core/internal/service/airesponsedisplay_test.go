package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tmc/langchaingo/llms"
	"github.com/ypanel/core/internal/model"
)

func TestAIResponsesSummaryDoesNotRepeatDoneOrExposeOpaqueItems(t *testing.T) {
	var display []string
	cfg := llms.CallOptions{StreamingReasoningFunc: func(_ context.Context, r, body []byte) error {
		display = append(display, string(r)+string(body))
		return nil
	}}
	frames := []string{
		`{"type":"response.reasoning_summary_text.delta","output_index":0,"summary_index":0,"delta":"Compare "}`,
		`{"type":"response.reasoning_summary_text.done","output_index":0,"summary_index":0,"text":"Compare disks."}`,
		`{"type":"response.reasoning_summary_part.done","output_index":0,"summary_index":0,"part":{"type":"summary_text","text":"Compare disks."}}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"reasoning","summary":[{"type":"summary_text","text":"Compare disks."}],"encrypted_content":"opaque-fixture"}}`,
		`{"type":"response.output_text.delta","output_index":1,"delta":"Report"}`,
		`{"type":"response.completed","response":{"status":"completed","output":[{"type":"reasoning","summary":[{"type":"summary_text","text":"Compare disks."}],"encrypted_content":"opaque-fixture"},{"type":"message","content":[{"type":"output_text","text":"Report ready"}]}]}}`,
	}
	wire := "data: " + strings.Join(frames, "\n\ndata: ") + "\n\n"
	r, err := readResponsesStream(t.Context(), strings.NewReader(wire), cfg)
	if err != nil || !reflect.DeepEqual(display, []string{"Compare ", "disks.", "Report", " ready"}) {
		t.Fatalf("summary/body deltas = %v, error = %v", display, err)
	}
	items, _, err := responsesInput([]llms.MessageContent{r.AssistantMessage()})
	b, _ := json.Marshal(items)
	if err != nil || !strings.Contains(string(b), "opaque-fixture") {
		t.Fatal("opaque response item did not round-trip")
	}
}

func TestAIResponsesSummaryCapabilityFallback(t *testing.T) {
	for _, tc := range []struct {
		name, capabilities, reject string
		want                       []bool
		wantError                  bool
	}{
		{"default unsupported", "", `{"error":{"message":"Unknown parameter: reasoning.summary"}}`, []bool{true, false, false}, false},
		{"must support", `{"fixture":{"reasoningSummary":true}}`, `{"error":{"message":"Unknown parameter: reasoning.summary"}}`, []bool{true}, true},
		{"opt out", `{"fixture":{"reasoningSummary":false}}`, "", []bool{false, false}, false},
		{"unrelated rejection", "", `{"error":{"message":"Invalid function arguments"}}`, []bool{true}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var p struct {
					Reasoning map[string]string `json:"reasoning"`
				}
				if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
					t.Errorf("decode request: %v", err)
				}
				n := int(requests.Add(1)) - 1
				if n >= len(tc.want) || (p.Reasoning["summary"] == "auto") != tc.want[n] {
					t.Errorf("request %d: summary=%q", n, p.Reasoning["summary"])
				}
				if n == 0 && tc.reject != "" {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, tc.reject)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"status":"completed","output":[{"type":"reasoning","summary":[{"type":"summary_text","text":"公开摘要"}]},{"type":"message","content":[{"type":"output_text","text":"结果"}]}]}`)
			}))
			defer server.Close()
			llm, err := buildLLM(&model.AIProvider{APIType: "responses", BaseURL: server.URL, Model: "fixture", AllowPrivate: true, Capabilities: tc.capabilities})
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				var chunks []string
				_, err := llm.GenerateContent(t.Context(), []llms.MessageContent{llms.TextParts(llms.ChatMessageTypeHuman, "fixture")},
					llms.WithStreamingReasoningFunc(func(_ context.Context, r, c []byte) error {
						chunks = append(chunks, string(r)+string(c))
						return nil
					}))
				if tc.wantError && err != nil {
					break
				}
				if err != nil || !reflect.DeepEqual(chunks, []string{"公开摘要", "结果"}) {
					t.Fatalf("summary and body: %v, %v", chunks, err)
				}
			}
			if int(requests.Load()) != len(tc.want) {
				t.Fatalf("unexpected request count: %d", requests.Load())
			}
		})
	}
}

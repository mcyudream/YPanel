package service

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestAIContextWindowFollowsModelWithoutSavingEffectiveBudget(t *testing.T) {
	service := newAIChatTest(t)
	user := aiTestUser(1)
	cases := []struct {
		model  string
		size   int
		window int
		output int
	}{
		{"wide", 120_000, 262_144, 2048},      // exceeds the old 32K window
		{"largest", 800_000, 1_000_000, 4096}, // exceeds even the 256K budget
		{"unknown", 4000, aiFallbackContext, 4096},
	}
	provider := aiTestProvider(t, service, func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Model     string `json:"model"`
			MaxTokens int    `json:"max_tokens"`
			Messages  []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		var want int
		for _, tc := range cases {
			if tc.model == in.Model {
				want = tc.size
				if in.MaxTokens != tc.output {
					t.Errorf("%s: output request = %d, want %d", in.Model, in.MaxTokens, tc.output)
				}
			}
		}
		if want == 0 || len(in.Messages) == 0 || len(in.Messages[len(in.Messages)-1].Content) != want {
			t.Errorf("%s: full prompt did not reach the model", in.Model)
		}
		aiTestSSE(w, "ok")
	})
	provider.Model = "wide"
	provider.Capabilities = `{"wide":{"contextLimit":262144,"maxOutputTokens":2048},"largest":{"contextLimit":1000000,"maxOutputTokens":8192}}`
	if err := service.SaveProvider(&provider); err != nil {
		t.Fatal(err)
	}
	defaults := service.AIChatDefaults(user)
	if defaults.ContextLimit != 0 || defaults.ProviderID != provider.ID || defaults.Model != "wide" {
		t.Fatalf("new defaults should follow the selected model: %+v", defaults)
	}
	for _, tc := range cases {
		t.Run(tc.model, func(t *testing.T) {
			input := strings.Repeat("x", tc.size)
			cfg := defaults
			cfg.Model, cfg.MaxOutputTokens, cfg.Tools = tc.model, 4096, false
			snap, err := service.StartChat(user, AIChatStart{RequestID: "window-" + tc.model, Content: input, Settings: cfg})
			if err != nil {
				t.Fatal(err)
			}
			if snap.Settings.ContextLimit != 0 || snap.Context.Limit != tc.window || snap.Context.OutputReserve != tc.output {
				t.Fatalf("settings and actual budget differ from contract: %+v %+v", snap.Settings, snap.Context)
			}
			final := awaitAI(t, service, snap.ConversationID)
			if final.Status != aiRunStatusDone || final.Context.Limit != tc.window || final.Messages[0].Content != input {
				t.Fatalf("run failed or lost history: status=%s budget=%+v", final.Status, final.Context)
			}
			row, err := service.ownedConversation(user, snap.ConversationID)
			if err != nil {
				t.Fatal(err)
			}
			saved := decodeAISettings(row.Settings)
			if saved.ContextLimit != 0 || saved.MaxOutputTokens != 4096 {
				t.Fatalf("effective window or output was written back to preferences: %+v", saved)
			}
		})
	}

	legacy := defaults
	legacy.ContextLimit = 32768 // cannot infer whether the old default was deliberately saved
	if err := service.SaveAIChatDefaults(user, legacy); err != nil {
		t.Fatal(err)
	}
	if got := service.AIChatDefaults(user); got.ContextLimit != 32768 {
		t.Fatalf("legacy explicit window was changed: %+v", got)
	}
	above := defaults
	above.ContextLimit = 1_000_000
	if _, err := service.StartChat(user, AIChatStart{RequestID: "manual-above-model", Content: "hi", Settings: above}); err == nil || !strings.Contains(err.Error(), "模型上限") {
		t.Fatalf("manual window may not exceed the declared capability: %v", err)
	}
}

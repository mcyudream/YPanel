package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ypanel/agent/server"
	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/core/internal/rbac"
)

func TestAIChatDiskTimelineFromAgent(t *testing.T) {
	s := newAIChatTest(t)
	agent := server.New(server.Config{Token: "fixture-agent", ComposeDir: t.TempDir()})
	base, wait, err := agent.Start(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	go wait()
	if err := s.db.AutoMigrate(&model.Node{}); err != nil {
		t.Fatal(err)
	}
	node := model.Node{ID: 5, Name: "qa-edge", Addr: base, Token: "fixture-agent", LastSeenAt: time.Now()}
	if err := s.db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	s.nodes = &NodeService{db: s.db, local: &Node{ID: "local", Name: "qa-core"}}
	root := filepath.Join(t.TempDir(), "fixture & logs")
	const folders = 32
	for i := 1; i <= folders; i++ {
		dir := filepath.Join(root, fmt.Sprintf("archives-%02d", i))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "fixture.txt"), make([]byte, i), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			args, _ := json.Marshal(map[string]string{"node": "5", "path": root})
			aiStreamFixture(w,
				`{"type":"response.reasoning_summary_text.delta","output_index":0,"summary_index":0,"delta":"查看空间分布"}`,
				`{"type":"response.output_text.delta","output_index":1,"content_index":0,"delta":"先看目录。"}`,
				fmt.Sprintf(`{"type":"response.completed","response":{"status":"completed","output":[{"type":"reasoning","summary":[{"type":"summary_text","text":"查看空间分布"}],"encrypted_content":"opaque-fixture"},{"type":"message","content":[{"type":"output_text","text":"先看目录。"}]},{"type":"function_call","name":"get_disk_usage","call_id":"call-disk","arguments":%q}]}}`, args))
			return
		}
		aiStreamFixture(w, `{"type":"response.completed","response":{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"统计结束。"}]}]}}`)
	}))
	defer upstream.Close()
	p := model.AIProvider{APIType: "responses", BaseURL: upstream.URL, Name: "fixture", Model: "fixture", AllowPrivate: true, IsDefault: true}
	if err := s.SaveProvider(&p); err != nil {
		t.Fatal(err)
	}
	ctx := rbac.WithCaller(t.Context(), rbac.Caller{UserID: 17, PermSet: map[string]struct{}{"ai:use": {}, "dashboard:read": {}, "node:read": {}}, NodeSet: map[string]struct{}{"5": {}}})
	start, err := s.StartChat(ctx, AIChatStart{Content: "查看磁盘", RequestID: "tool-disk-1", Settings: defaultAISettings()})
	if err != nil {
		t.Fatal(err)
	}
	snap := awaitAI(t, s, start.ConversationID)
	if snap.Status != aiRunStatusDone || requests.Load() != 2 {
		t.Fatalf("run status: %s / %d requests", snap.Status, requests.Load())
	}
	msg := snap.Messages[len(snap.Messages)-1]
	var types []string
	for _, seg := range msg.Segments {
		types = append(types, seg.Type)
	}
	if !reflect.DeepEqual(types, []string{"reasoning", "text", "tool", "text"}) || msg.Reasoning != "查看空间分布" || msg.Content != "先看目录。统计结束。" {
		t.Fatalf("unexpected timeline: %v, %q, %q", types, msg.Reasoning, msg.Content)
	}
	call := msg.Segments[2]
	if call.ID != "call-disk" || call.NodeName != "qa-edge" || call.NodeID != "5" || call.Status != "完成" || !call.Done {
		t.Fatalf("unexpected call header: %+v", call)
	}
	if !reflect.DeepEqual(call.Phases, []string{"executing", "directory", "usage"}) || call.Progress == nil || call.Progress.Total != folders || call.Progress.Completed != folders {
		t.Fatalf("missing agent progress: %v, %+v", call.Phases, call.Progress)
	}
	view, ok := call.View.(map[string]any)
	if !ok || view["total"] != float64(folders*(folders+1)/2) || call.OutputID == "" || view["items"].([]any)[0].(map[string]any)["size"] != float64(folders) {
		t.Fatalf("missing disk projection or attachment: %v, %q", view, call.OutputID)
	}
	if _, _, err := s.AttachmentFile(aiTestUser(99), call.OutputID); err == nil {
		t.Fatal("another user accessed the raw result")
	}
	s.runs.Delete(start.ConversationID)
	saved, err := s.ConversationSnapshot(ctx, start.ConversationID, 0, 50)
	if err != nil || !reflect.DeepEqual(saved.Messages[len(saved.Messages)-1].Segments, msg.Segments) {
		t.Fatalf("durable snapshot lost timeline: %v", err)
	}
	disk, _ := findToolDef(s.aiToolsAll(ctx), "get_disk_usage")
	if err := checkChatTool(ctx, disk, `{"nodeId":"5"}`); err == nil {
		t.Fatal("conflicting argument name was accepted")
	}
	if err := checkChatTool(ctx, disk, `{"input":"{\"node\":\"5\"}"}`); err != nil {
		t.Fatalf("authorized wrapped node: %v", err)
	}
	if err := checkChatTool(ctx, disk, `{}`); err == nil {
		t.Fatal("local scope was bypassed")
	}
	list, _ := findToolDef(s.aiToolsAll(ctx), "list_nodes")
	out, err := list.Fn(ctx, `{}`)
	if err != nil || strings.Contains(out, "qa-core") || !strings.Contains(out, "qa-edge") {
		t.Fatalf("node listing must show the allowed remote only: %q / %v", out, err)
	}
}

func TestAIToolViewKeepsNumbersAndMasksSecrets(t *testing.T) {
	raw := `{"cpuPercent":0,"gpu":{"devices":[{"temperature":0,"name":"fixture","utilization":0}]},"rootPass":"fixture-secret","log":"` + strings.Repeat("x", 2200) + `"}`
	view := aiToolView("get_overview", maskSensitive(raw))
	b, err := json.Marshal(view)
	if err != nil || !strings.Contains(string(b), `"utilization":0`) || strings.Contains(string(b), "fixture-secret") {
		t.Fatalf("view lost true zeros or exposed a secret: %v", err)
	}
}

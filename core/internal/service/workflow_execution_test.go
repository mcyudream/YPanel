package service

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ypanel/core/internal/rbac"
	"github.com/ypanel/shared/dto"
	"github.com/ypanel/shared/errs"
)

func TestWorkflowCommandFeedsAIInstruction(t *testing.T) {
	const command = "printf '%s\\n' ready\nexit 0"
	var commandCalls atomic.Int32
	var overviewCalls atomic.Int32
	c, ownerCtx, _ := automationTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/agent/v1/sysinfo/overview" {
			overviewCalls.Add(1)
			_ = json.NewEncoder(w).Encode(errs.RespOK(dto.SystemOverview{}))
			return
		}
		commandCalls.Add(1)
		var in dto.ExecReq
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Command != command || in.TimeoutSecs != 12 || r.URL.Path != "/agent/v1/exec" {
			t.Errorf("agent request: %+v, %v", in, err)
		}
		_ = json.NewEncoder(w).Encode(errs.RespOK(dto.ExecResp{Output: "service ready\npassword=fixture-private"}))
	})
	c.AI = NewAIService(c.db, AIDeps{Settings: NewSettingService(c.db), Nodes: c.nodes, Cron: c})
	var modelCalls atomic.Int32
	provider := aiTestProvider(t, c.AI, func(w http.ResponseWriter, r *http.Request) {
		call := modelCalls.Add(1)
		raw, err := io.ReadAll(r.Body)
		body := string(raw)
		if err != nil || !strings.Contains(body, "service ready") || !strings.Contains(body, "summarize service state") || strings.Contains(body, "fixture-private") {
			t.Error("model request must contain the prompt and redacted prior output")
		}
		for _, forbidden := range []string{"ask_user", "cancel_workflow_run", "run_task"} {
			if strings.Contains(body, forbidden) {
				t.Errorf("interactive or write tool supplied to unattended step: %s", forbidden)
			}
		}
		if call == 1 {
			if !strings.Contains(body, "get_overview") {
				t.Error("the read-only overview tool should be available")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			raw, _ := json.Marshal(map[string]any{
				"index": 0, "delta": map[string]any{"tool_calls": []any{map[string]any{
					"id": "overview-fixture", "index": 0, "type": "function",
					"function": map[string]string{"name": "get_overview", "arguments": "{\"node\":\"local\"}"},
				}}},
			})
			fmt.Fprintf(w, "data: {\"id\":\"mock\",\"choices\":[%s]}\n\ndata: {\"id\":\"mock\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n", raw)
			return
		}
		if !strings.Contains(body, "cpuPercent") || overviewCalls.Load() != 1 {
			t.Error("the authorized tool result must reach the configured model")
		}
		aiTestSSE(w, "Service is ready.")
	})
	steps := []dto.WorkflowStep{
		{Type: workflowCommand, Command: command, TimeoutSecs: 12},
		{Type: workflowAI, ProviderID: provider.ID, Model: provider.Model, Prompt: "summarize service state", UsePreviousOutput: true},
		{Type: workflowNotify, Title: "检查完成"},
	}
	item, err := c.SaveWorkflow(ownerCtx, 0, dto.WorkflowSaveReq{Name: "混合工作流", Enabled: true, Steps: steps})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.RunWorkflow(ownerCtx, item.ID); err != nil {
		t.Fatal(err)
	}
	if run := awaitAutomation(t, c, item.ID, scheduleManual); run.Status != TaskSuccess {
		t.Fatalf("run: %+v", run)
	}
	data, err := c.WorkflowRuns(ownerCtx, item.ID, 1, 10)
	if err != nil || data.Total != 1 {
		t.Fatalf("run history: %+v %v", data, err)
	}
	results := data.Items[0].Steps
	if len(results) != 3 || results[0].ExitCode == nil || *results[0].ExitCode != 0 ||
		strings.Contains(results[0].Output, "fixture-private") || results[0].Step.Command != "" || results[1].Step.Prompt != "" ||
		results[1].Output != "Service is ready." || results[2].Status != TaskSuccess || commandCalls.Load() != 1 || modelCalls.Load() != 2 {
		t.Fatalf("unexpected workflow result: %+v", results)
	}
	if err := c.AI.DeleteProvider(provider.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RunWorkflow(ownerCtx, item.ID); err == nil || commandCalls.Load() != 1 {
		t.Fatal("a missing model must be reported before running an earlier command")
	}
}

func TestWorkflowCommandFailurePreservesOutputAndStops(t *testing.T) {
	c, ctx, _ := automationTest(t, func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(errs.RespOK(dto.ExecResp{Output: "command failed", ExitCode: 7}))
	})
	item, err := c.SaveWorkflow(ctx, 0, dto.WorkflowSaveReq{Name: "失败的命令", Enabled: true, Steps: []dto.WorkflowStep{
		{Type: workflowCommand, Command: "exit 7"}, {Type: workflowNotify, Title: "不执行"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.RunWorkflow(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	awaitAutomation(t, c, item.ID, scheduleManual)
	data, err := c.WorkflowRuns(ctx, item.ID, 1, 10)
	if err != nil || data.Total != 1 {
		t.Fatalf("run history: %+v %v", data, err)
	}
	run := data.Items[0]
	first := run.Steps[0]
	if run.Status != TaskFailed || first.Output != "command failed" || first.Error == "" || first.ExitCode == nil || *first.ExitCode != 7 ||
		run.Steps[1].Status != "skipped" || len(c.Notif.List(10)) != 0 {
		t.Fatalf("unexpected workflow failure: %+v", run)
	}
}

func TestWorkflowCommandRequiresTerminalPermissionAndHonorsDangerLock(t *testing.T) {
	var calls atomic.Int32
	c, ownerCtx, _ := automationTest(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(errs.RespOK(dto.ExecResp{}))
	})
	owner, _ := rbac.CallerFrom(ownerCtx)
	owner.PermSet = maps.Clone(owner.PermSet)
	delete(owner.PermSet, "terminal:access")
	req := dto.WorkflowSaveReq{Name: "权限与危险锁", Enabled: true, Steps: []dto.WorkflowStep{{Type: workflowCommand, Command: "true"}}}
	if _, err := c.SaveWorkflow(rbac.WithCaller(ownerCtx, owner), 0, req); err == nil || errs.From(err).Code != errs.CodeForbidden {
		t.Fatalf("terminal permission required: %v", err)
	}
	item, err := c.SaveWorkflow(ownerCtx, 0, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Security.SetDangerLock(true); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RunWorkflow(ownerCtx, item.ID); err != nil {
		t.Fatal(err)
	}
	if run := awaitAutomation(t, c, item.ID, scheduleManual); run.Status != TaskFailed || calls.Load() != 0 {
		t.Fatalf("danger lock must block the command: %+v", run)
	}
}

func TestWorkflowCancelSignalsAgentAndPreservesRunScope(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	c, ownerCtx, otherCtx := automationTest(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		select {
		case <-r.Context().Done():
			close(stopped)
		case <-time.After(5 * time.Second):
			t.Error("agent request was not canceled")
		}
	})
	owner, _ := rbac.CallerFrom(ownerCtx)
	owner.PermSet = maps.Clone(owner.PermSet)
	owner.PermSet["workflow:share"] = struct{}{}
	item, err := c.SaveWorkflow(rbac.WithCaller(ownerCtx, owner), 0, dto.WorkflowSaveReq{Name: "可取消命令", Enabled: true, Shared: true, Steps: []dto.WorkflowStep{
		{Type: workflowCommand, Command: "sleep 30"}, {Type: workflowNotify, Title: "不执行"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := c.RunWorkflow(ownerCtx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("command did not start")
	}
	other, err := c.WorkflowRuns(otherCtx, item.ID, 1, 10)
	if err != nil || other.Total != 1 || other.Items[0].CanCancel || other.Items[0].Steps[0].Step.Command != "" {
		t.Fatalf("shared viewer run access: %+v %v", other, err)
	}
	if err := c.CancelWorkflowRun(otherCtx, item.ID, run.ID); err == nil || errs.From(err).Code != errs.CodeNotFound {
		t.Fatalf("other actor must not cancel the run: %v", err)
	}
	if err := c.CancelWorkflowRun(ownerCtx, item.ID, run.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("command transport did not stop")
	}
	awaitAutomation(t, c, item.ID, scheduleManual)
	data, err := c.WorkflowRuns(ownerCtx, item.ID, 1, 10)
	if err != nil || data.Total != 1 || data.Items[0].Status != TaskCanceled || data.Items[0].CanCancel ||
		data.Items[0].Steps[0].Status != TaskCanceled || data.Items[0].Steps[1].Status != "skipped" || len(c.Notif.List(10)) != 0 {
		t.Fatalf("canceled run: %+v %v", data, err)
	}
	if err := c.CancelWorkflowRun(ownerCtx, item.ID, run.ID); err != nil {
		t.Fatalf("repeated cancellation: %v", err)
	}
}

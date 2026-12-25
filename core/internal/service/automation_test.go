package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ypanel/core/internal/db"
	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/core/internal/rbac"
	"github.com/ypanel/shared/dto"
	"github.com/ypanel/shared/errs"
)

func automationTest(t *testing.T, handler http.HandlerFunc) (*Cron, context.Context, context.Context) {
	t.Helper()
	gdb, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if handler == nil {
		handler = func(w http.ResponseWriter, r *http.Request) {
			var data any = dto.ExecResp{Output: "fixture"}
			if r.URL.Path == "/agent/v1/sysinfo/overview" {
				data = dto.SystemOverview{}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": data})
		}
	}
	agent := httptest.NewServer(handler)
	t.Cleanup(agent.Close)
	c := NewCron(gdb, &NodeService{db: gdb, local: &Node{ID: "local", Name: "fixture", BaseURL: agent.URL}})
	c.startedAt = time.Now().UTC()
	c.RBAC = rbac.New(gdb)
	c.Notif = NewNotificationService(gdb)
	c.Security = NewSecuritySettingsService(NewSettingService(gdb))
	owner := model.User{Username: "workflow-owner", Password: "fixture", Role: "user"}
	other := model.User{Username: "workflow-other", Password: "fixture", Role: "user"}
	if err := gdb.Create(&owner).Error; err != nil {
		t.Fatal(err)
	}
	if err := gdb.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	ownerScope, err := c.currentAutomationCaller(context.Background(), owner.ID)
	if err != nil || !rbac.Match(ownerScope.PermSet, "workflow:write") {
		t.Fatalf("owner scope: %v %v", ownerScope, err)
	}
	otherScope, err := c.currentAutomationCaller(context.Background(), other.ID)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := gdb.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return c, rbac.WithCaller(context.Background(), ownerScope), rbac.WithCaller(context.Background(), otherScope)
}

func awaitAutomation(t *testing.T, c *Cron, id uint, trigger string) model.CronTaskLog {
	t.Helper()
	for until := time.Now().Add(4 * time.Second); time.Now().Before(until); {
		var row model.CronTaskLog
		if err := c.db.Where("task_id = ? AND trigger = ? AND end_at IS NOT NULL", id, trigger).Order("id desc").Find(&row).Error; err != nil {
			t.Fatal(err)
		}
		if row.ID != 0 {
			if _, busy := c.running.Load(id); !busy {
				return row
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("任务 %d (%s) 未完成", id, trigger)
	return model.CronTaskLog{}
}

func TestAutomationOneTimeClaimAndMissed(t *testing.T) {
	c, ctx, _ := automationTest(t, nil)
	future := c.startedAt.Add(time.Hour)
	task, err := c.CreateTask(ctx, dto.CronTaskCreateReq{Name: "一次性任务", Command: "true", Schedule: &dto.ScheduleSpec{
		Kind: scheduleOnce, RunAt: future.Format(time.RFC3339Nano), TimeZone: "Asia/Shanghai",
	}})
	if err != nil || task.NextRunAt == nil || !task.NextRunAt.Equal(future) {
		t.Fatalf("task: %+v %v", task, err)
	}
	if _, err := c.RunTaskNow(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	awaitAutomation(t, c, task.ID, scheduleManual)
	for range 2 {
		if err := c.pollScheduled(future.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if run := awaitAutomation(t, c, task.ID, scheduleOnce); run.Status != TaskSuccess {
		t.Fatalf("scheduled run: %+v", run)
	}
	res, err := c.TaskLogs(ctx, task.ID, 1, 20)
	if err != nil || res.Total != 2 {
		t.Fatalf("one manual and one timed run: %+v %v", res, err)
	}

	missed, err := c.CreateTask(ctx, dto.CronTaskCreateReq{Name: "停机时错过", Command: "true", Schedule: &dto.ScheduleSpec{
		Kind: scheduleOnce, RunAt: future.Format(time.RFC3339Nano),
	}})
	if err != nil {
		t.Fatal(err)
	}
	c.startedAt = future.Add(time.Second)
	if err := c.pollScheduled(c.startedAt); err != nil {
		t.Fatal(err)
	}
	if run := awaitAutomation(t, c, missed.ID, scheduleOnce); run.Status != scheduleMissed {
		t.Fatalf("missed run: %+v", run)
	}
	if err := c.pollScheduled(c.startedAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	res, err = c.TaskLogs(ctx, missed.ID, 1, 20)
	if err != nil || res.Total != 1 {
		t.Fatalf("missed once: %+v %v", res, err)
	}
}

func TestAutomationIdleNeedsFreshContinuousSamplesAndRearms(t *testing.T) {
	c, ctx, _ := automationTest(t, nil)
	task, err := c.CreateTask(ctx, dto.CronTaskCreateReq{Name: "闲时任务", Command: "true", Schedule: &dto.ScheduleSpec{
		Kind: scheduleIdle, IdleCPU: 20, IdleMemory: 60, IdleMinutes: 2,
	}})
	if err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	// The first valid idle window crosses the end of daylight saving time.
	now := time.Date(2026, time.November, 1, 5, 58, 0, 0, time.UTC)
	sample := func(at time.Time, cpu float64) {
		t.Helper()
		if err := c.db.Create(&model.MetricRecord{NodeId: "local", At: at.In(loc), Cpu: cpu, Mem: 35}).Error; err != nil {
			t.Fatal(err)
		}
	}
	tick := func(at time.Time) {
		t.Helper()
		if err := c.pollScheduled(at); err != nil {
			t.Fatal(err)
		}
	}
	sample(now.Add(-3*time.Minute), 10)
	sample(now, 10)
	tick(now)
	logs, err := c.TaskLogs(ctx, task.ID, 1, 20)
	if err != nil || logs.Total != 0 {
		t.Fatalf("采样断档不能触发: %+v %v", logs, err)
	}
	sample(now.Add(time.Minute), 10)
	sample(now.Add(2*time.Minute), 10)
	tick(now.Add(2 * time.Minute))
	awaitAutomation(t, c, task.ID, scheduleIdle)
	tick(now.Add(2*time.Minute + time.Second))
	logs, err = c.TaskLogs(ctx, task.ID, 1, 20)
	if err != nil || logs.Total != 1 {
		t.Fatalf("同一段空闲只能执行一次: %+v %v", logs, err)
	}
	sample(now.Add(3*time.Minute), 90)
	tick(now.Add(3 * time.Minute))
	for i := 4; i <= 6; i++ {
		sample(now.Add(time.Duration(i)*time.Minute), 10)
	}
	tick(now.Add(6 * time.Minute))
	for until := time.Now().Add(4 * time.Second); time.Now().Before(until); {
		logs, err = c.TaskLogs(ctx, task.ID, 1, 20)
		if err == nil && logs.Total == 2 && logs.Items[0].EndAt != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("重新进入空闲后应执行第二次: %+v %v", logs, err)
}

func TestAutomationTimeZoneAndLegacyCron(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"2027-03-14T02:30", "2027-11-07T01:30"} {
		if _, err := parseScheduleTime(raw, loc); err == nil {
			t.Fatalf("should reject ambiguous or missing wall time: %s", raw)
		}
	}
	at, err := parseScheduleTime("2027-11-07T01:30:00-05:00", loc)
	if err != nil || at.UTC().Hour() != 6 {
		t.Fatalf("explicit time: %v %v", at, err)
	}
	c, ctx, _ := automationTest(t, nil)
	task, err := c.CreateTask(ctx, dto.CronTaskCreateReq{Name: "兼容旧版", Cron: "CRON_TZ=Asia/Shanghai 0 3 * * *", Command: "true"})
	if err != nil || task.Cron == "" || task.Schedule.Kind != scheduleCron {
		t.Fatalf("legacy cron: %+v %v", task, err)
	}
	if err := c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	items, err := c.ListTasks(ctx, "兼容", 1, 20)
	if err != nil || items.Total != 1 || items.Items[0].NextRunAt == nil {
		t.Fatalf("legacy next run: %+v %v", items, err)
	}
}

func TestWorkflowDraftSaveScopeAndStepResults(t *testing.T) {
	c, ownerCtx, otherCtx := automationTest(t, nil)
	owner, _ := rbac.CallerFrom(ownerCtx)
	req, err := c.DraftWorkflow(ownerCtx, dto.WorkflowSaveReq{Name: "例行检查", Enabled: true, Shared: true, Steps: []dto.WorkflowStep{
		{Type: workflowNodeCheck}, {Type: workflowNotify, Title: "检查完成", Message: "fixture"},
	}})
	if err != nil || req.Enabled || req.Shared || req.DraftID == "" {
		t.Fatalf("draft: %+v %v", req, err)
	}
	if out, err := c.ListWorkflows(ownerCtx, 1, 20); err != nil || out.Total != 0 {
		t.Fatalf("草稿不应落成已保存流程: %+v %v", out, err)
	}
	req.Enabled = true
	item, err := c.SaveWorkflow(ownerCtx, 0, req)
	if err != nil || !item.Enabled || item.OwnerID != owner.UserID {
		t.Fatalf("save: %+v %v", item, err)
	}
	again, err := c.SaveWorkflow(ownerCtx, 0, req)
	if err != nil || item.ID != again.ID {
		t.Fatalf("草稿重复提交: %+v %v", again, err)
	}
	for _, check := range []struct {
		ctx     context.Context
		visible bool
	}{{ownerCtx, true}, {otherCtx, false}} {
		saved, err := c.WorkflowForDraft(check.ctx, req.DraftID)
		if err != nil || (saved != nil) != check.visible || saved != nil && saved.ID != item.ID {
			t.Fatalf("草稿关联需按属主恢复: %+v %v", saved, err)
		}
	}
	if _, err := c.GetWorkflow(otherCtx, item.ID); err == nil || errs.From(err).Code != errs.CodeNotFound {
		t.Fatalf("其他用户不能查看私有流程: %v", err)
	}
	if _, err := c.RunTaskNow(ownerCtx, item.ID); err == nil || errs.From(err).Code != errs.CodeNotFound {
		t.Fatalf("计划任务接口必须排除工作流: %v", err)
	}
	if _, err := c.RunWorkflow(ownerCtx, item.ID); err != nil {
		t.Fatal(err)
	}
	if run := awaitAutomation(t, c, item.ID, scheduleManual); run.Status != TaskSuccess {
		t.Fatalf("run: %+v", run)
	}
	out, err := c.WorkflowRuns(ownerCtx, item.ID, 1, 20)
	if err != nil || out.Total != 1 || len(out.Items[0].Steps) != 2 || out.Items[0].Steps[1].Status != TaskSuccess {
		t.Fatalf("steps: %+v %v", out, err)
	}
	if len(c.Notif.List(20)) != 1 {
		t.Fatal("通知应在状态检查之后写入")
	}

	if err := c.Security.SetDangerLock(true); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RunWorkflow(ownerCtx, item.ID); err != nil && !errors.Is(err, errScheduleBusy) {
		t.Fatal(err)
	}
	for until := time.Now().Add(4 * time.Second); time.Now().Before(until); {
		out, err = c.WorkflowRuns(ownerCtx, item.ID, 1, 20)
		if err == nil && out.Total == 2 && out.Items[0].EndAt != nil {
			if out.Items[0].Steps[1].Status != TaskFailed || len(c.Notif.List(20)) != 1 {
				t.Fatalf("危险锁下的步骤执行有误: %+v", out.Items[0])
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("danger lock run not recorded: %+v %v", out, err)
}

func TestWorkflowSharedRunRequiresActorAndKeepsOwner(t *testing.T) {
	c, ownerCtx, otherCtx := automationTest(t, nil)
	owner, _ := rbac.CallerFrom(ownerCtx)
	ownerShareScope := owner
	ownerShareScope.PermSet = map[string]struct{}{
		"workflow:read": {}, "workflow:write": {}, "workflow:share": {}, "alert:read": {}, "alert:write": {},
	}
	req := dto.WorkflowSaveReq{Name: "共享通知", Enabled: true, Shared: true, Steps: []dto.WorkflowStep{
		{Type: workflowNotify, Title: "共享工作流通知"},
	}}
	if _, err := c.SaveWorkflow(ownerCtx, 0, req); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("缺少共享权限: %v", err)
	}
	row, err := c.SaveWorkflow(rbac.WithCaller(ownerCtx, ownerShareScope), 0, req)
	if err != nil || !row.Shared || row.OwnerID != owner.UserID {
		t.Fatalf("共享状态错误: %+v %v", row, err)
	}
	other, _ := rbac.CallerFrom(otherCtx)
	view, err := c.GetWorkflow(otherCtx, row.ID)
	if err != nil || view.CanEdit {
		t.Fatalf("共享流程可查看，属主才能编辑: %+v %v", view, err)
	}
	if _, err := c.RunWorkflow(otherCtx, row.ID); err != nil {
		t.Fatal(err)
	}
	if run := awaitAutomation(t, c, row.ID, scheduleManual); run.ActorID != other.UserID || run.Status != TaskSuccess {
		t.Fatalf("手动触发应按发起者执行: %+v", run)
	}
	if err := c.db.Model(&model.User{}).Where("id = ?", owner.UserID).
		UpdateColumn("role_id", c.RBAC.RoleKeyToID("viewer")).Error; err != nil {
		t.Fatal(err)
	}
	var scheduled model.CronTask
	if err := c.db.First(&scheduled, row.ID).Error; err != nil {
		t.Fatal(err)
	}
	scheduled.ScheduleKind = scheduleCron
	if err := c.db.Model(&scheduled).UpdateColumn("schedule_kind", scheduleCron).Error; err != nil {
		t.Fatal(err)
	}
	queued, err := c.queueRun(row.ID, scheduleCron, 0, scheduled.ScheduleVersion, time.Now())
	if err != nil || queued == nil {
		t.Fatalf("queue: %+v %v", queued, err)
	}
	if run := awaitAutomation(t, c, row.ID, scheduleCron); run.ActorID != owner.UserID || run.Status != TaskFailed {
		t.Fatalf("自动执行要拒绝已撤销权限的创建者: %+v", run)
	}
	if n := len(c.Notif.List(20)); n != 1 {
		t.Fatalf("未授权的自动运行不应发送通知: %d", n)
	}
}

func TestAutomationRecoveryPreservesCompletedWorkflowSteps(t *testing.T) {
	c, ctx, _ := automationTest(t, nil)
	row, err := c.SaveWorkflow(ctx, 0, dto.WorkflowSaveReq{Name: "中断测试", Steps: []dto.WorkflowStep{
		{Type: workflowNodeCheck}, {Type: workflowNodeCheck}, {Type: workflowNotify, Title: "不应触发"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-time.Minute)
	results := []dto.WorkflowStepRun{
		{Index: 0, Step: row.Steps[0], Status: TaskSuccess, StartAt: &start, EndAt: &start, Output: "saved"},
		{Index: 1, Step: row.Steps[1], Status: TaskRunning, StartAt: &start},
		{Index: 2, Step: row.Steps[2], Status: "pending"},
	}
	steps, err := json.Marshal(results)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.db.Create(&model.CronTaskLog{TaskID: row.ID, TaskName: row.Name, Workflow: true, NodeID: "local",
		Trigger: scheduleManual, StartAt: start, Status: TaskRunning, Steps: string(steps)}).Error; err != nil {
		t.Fatal(err)
	}
	if err := c.recoverAutomationRuns(time.Now()); err != nil {
		t.Fatal(err)
	}
	runs, err := c.WorkflowRuns(ctx, row.ID, 1, 10)
	if err != nil || runs.Total != 1 {
		t.Fatalf("run list: %+v %v", runs, err)
	}
	run := runs.Items[0]
	if run.Status != "interrupted" || run.Steps[0].Status != TaskSuccess || run.Steps[0].Output != "saved" ||
		run.Steps[1].Status != "interrupted" || run.Steps[2].Status != "skipped" {
		t.Fatalf("emitted run after restart: %+v", run)
	}
}

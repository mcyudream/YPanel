package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	"gorm.io/gorm"

	"github.com/ypanel/core/internal/agentclient"
	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/core/internal/rbac"
	"github.com/ypanel/core/internal/wsbus"
	"github.com/ypanel/shared/dto"
	"github.com/ypanel/shared/errs"
)

// URL 探活仅接受 HTTP(S) 地址，执行时另按参数转义。
var urlSafePattern = regexp.MustCompile(`^https?://[a-zA-Z0-9._~:/?#\[\]@!$&'()*+,;=%-]{1,500}$`)
var cronContainerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

// Cron 计划任务调度器：core 侧调度，执行经 agent 受控 exec。
type Cron struct {
	db        *gorm.DB
	nodes     *NodeService
	SiteBk    *SiteBackupService
	DBSvc     *DatabaseService
	BackupSrv *BackupService       // 目录/compose 备份（M34）
	Certs     *CertificateService  // 证书续期任务（M36）
	Notif     *NotificationService // 计划任务失败站内通知
	RBAC      *rbac.Service
	Security  *SecuritySettingsService
	AI        *AIService

	mu              sync.Mutex
	inner           *cron.Cron
	entries         map[uint]scheduledEntry
	running         sync.Map // task ID → struct{}
	workflowCancels sync.Map // workflow run ID → context.CancelFunc
	ctx             context.Context
	cancel          context.CancelFunc
	startedAt       time.Time
}

// logOutputCap 执行记录输出上限（64KB，尾部截取）。
const logOutputCap = 64 * 1024

type scheduledEntry struct {
	id         cron.EntryID
	expression string
}

var errScheduleBusy = errs.New(errs.CodeConflict, "error.taskRunning", "任务正在运行")

// NewCron 创建调度器。
func NewCron(db *gorm.DB, nodes *NodeService) *Cron {
	return &Cron{db: db, nodes: nodes, entries: map[uint]scheduledEntry{}, ctx: context.Background()}
}

// Start 恢复运行记录并启动计划任务与工作流的共用调度器。
func (c *Cron) Start(parent context.Context) error {
	c.startedAt = time.Now().UTC()
	c.ctx, c.cancel = context.WithCancel(parent)
	if err := c.recoverAutomationRuns(c.startedAt); err != nil {
		c.cancel()
		return err
	}
	c.inner = cron.New(cron.WithChain(cron.Recover(cron.DefaultLogger), cron.SkipIfStillRunning(cron.DefaultLogger)))
	if err := c.loadAll(); err != nil {
		c.cancel()
		return err
	}
	if _, err := c.inner.AddFunc("@every 5s", func() {
		if err := c.pollScheduled(time.Now()); err != nil {
			slog.Error("计划触发检查失败", "err", err)
		}
	}); err != nil {
		c.cancel()
		return err
	}
	if err := c.pollScheduled(c.startedAt); err != nil {
		slog.Warn("计划触发初始检查失败", "err", err)
	}
	c.inner.Start()
	slog.Info("计划任务调度器已启动")
	return nil
}

func (c *Cron) Stop() {
	if c.cancel != nil {
		c.cancel()
	}
	if c.inner != nil {
		c.inner.Stop()
	}
}

func (c *Cron) loadAll() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inner == nil {
		return nil
	}
	var tasks []model.CronTask
	if err := c.db.Select("id", "cron", "schedule_zone").
		Where("enabled = ? AND schedule_kind IN ?", true, []string{scheduleCron, ""}).Find(&tasks).Error; err != nil {
		return err
	}
	active := make(map[uint]bool, len(tasks))
	for _, t := range tasks {
		active[t.ID] = true
		expr := cronExpression(t.Cron, t.ScheduleZone)
		if current, ok := c.entries[t.ID]; ok {
			if current.expression == expr {
				continue
			}
			c.inner.Remove(current.id)
			delete(c.entries, t.ID)
		}
		// 校验旧数据库留下的表达式，避免内联时区缺少时间字段导致解析异常。
		if err := setSchedule(&t, dto.ScheduleSpec{Kind: scheduleCron, Cron: t.Cron, TimeZone: t.ScheduleZone}); err != nil {
			slog.Warn("Cron 表达式装载失败", "id", t.ID, "err", err)
			continue
		}
		entryID, err := c.inner.AddFunc(expr, func() { c.runCronEntry(t.ID, expr) })
		if err != nil {
			slog.Warn("Cron 表达式装载失败", "id", t.ID, "err", err)
			continue
		}
		c.entries[t.ID] = scheduledEntry{id: entryID, expression: expr}
	}
	for id, entry := range c.entries {
		if !active[id] {
			c.inner.Remove(entry.id)
			delete(c.entries, id)
		}
	}
	return nil
}

func (c *Cron) reload() {
	if err := c.loadAll(); err != nil {
		slog.Error("计划任务重载失败", "err", err)
	}
}

func (c *Cron) runCronEntry(id uint, expression string) {
	var t model.CronTask
	if err := c.db.First(&t, id).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			slog.Error("读取周期任务失败", "id", id, "err", err)
		}
		return
	}
	if cronExpression(t.Cron, t.ScheduleZone) != expression {
		return
	}
	if _, err := c.queueRun(id, scheduleCron, 0, t.ScheduleVersion, time.Now()); err != nil && !errors.Is(err, errScheduleBusy) {
		slog.Error("周期任务入队失败", "id", id, "err", err)
	}
}

func cronTargetNode(t model.CronTask) string {
	switch t.Type {
	case "", "shell", "script", workflowTask:
		return normalizeNodeID(t.NodeID)
	default:
		return "local"
	}
}

// queueRun 原子提交触发状态和运行记录，持有任务锁直至执行收尾。
func (c *Cron) queueRun(id uint, trigger string, actorID, version uint, now time.Time) (*model.CronTaskLog, error) {
	if err := c.ctx.Err(); err != nil {
		return nil, err
	}
	if _, running := c.running.LoadOrStore(id, struct{}{}); running {
		return nil, errScheduleBusy
	}
	var t model.CronTask
	var row *model.CronTaskLog
	err := c.db.Transaction(func(tx *gorm.DB) error {
		q := tx.Model(&model.CronTask{}).Where("id = ? AND schedule_version = ?", id, version)
		values := map[string]any{"schedule_version": gorm.Expr("schedule_version")}
		if trigger != scheduleManual {
			q = q.Where("enabled = ?", true)
			if trigger == scheduleCron {
				q = q.Where("schedule_kind IN ?", []string{scheduleCron, ""})
			} else {
				q = q.Where("schedule_kind = ?", trigger)
			}
		}
		switch trigger {
		case scheduleOnce:
			q = q.Where("schedule_status = ? AND run_at <= ?", scheduleWaiting, now.UTC())
			values["schedule_status"] = scheduleTriggered
		case scheduleIdle:
			q = q.Where("idle_fired_at IS NULL")
			values["idle_fired_at"], values["schedule_status"] = now.UTC(), scheduleTriggered
		}
		// SQLite 的首条语句直接领取写锁，避免读事务升级时与其他任务写入冲突。
		if res := q.UpdateColumns(values); res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		if err := tx.First(&t, id).Error; err != nil {
			return err
		}
		if trigger != scheduleManual {
			actorID = t.OwnerID
		}
		row = &model.CronTaskLog{
			TaskID: t.ID, TaskName: t.Name, Trigger: trigger, StartAt: now, Status: TaskRunning,
			NodeID: cronTargetNode(t), Workflow: t.Type == workflowTask, ActorID: actorID,
		}
		if row.Workflow {
			steps, err := workflowSteps(t)
			if err != nil {
				return err
			}
			row.Steps, err = workflowInitialSteps(steps)
			if err != nil {
				return err
			}
		}
		return tx.Create(row).Error
	})
	if err != nil || row == nil {
		c.running.Delete(id)
		return nil, err
	}
	if row.Workflow {
		ctx, cancel := context.WithTimeout(c.ctx, time.Hour)
		c.workflowCancels.Store(row.ID, cancel)
		go func() {
			defer cancel()
			defer c.workflowCancels.Delete(row.ID)
			c.executeRun(ctx, t, *row)
		}()
	} else {
		go c.executeRun(c.ctx, t, *row)
	}
	return row, nil
}

func (c *Cron) executeRun(ctx context.Context, t model.CronTask, row model.CronTaskLog) {
	defer c.running.Delete(t.ID)
	var output string
	var runErr error
	defer func() {
		if v := recover(); v != nil {
			slog.Error("计划任务执行异常", "id", t.ID, "runId", row.ID)
			runErr = fmt.Errorf("后台执行异常")
		}
		c.finishRun(t, row, output, runErr)
	}()
	if row.Workflow {
		output, runErr = c.executeWorkflow(ctx, t, row)
		return
	}
	if row.ActorID != 0 {
		caller, err := c.currentAutomationCaller(c.ctx, row.ActorID)
		if err != nil {
			runErr = err
			return
		}
		if runErr = c.authorizeCronTask(caller, t); runErr != nil {
			return
		}
	}
	output, runErr = c.executeCronTask(c.ctx, &t)
}

func (c *Cron) executeCronTask(ctx context.Context, t *model.CronTask) (string, error) {
	if c.Security != nil && c.Security.DangerLockEnabled() && cronTaskDangerous(t.Type) {
		return "", errs.New(errs.CodeForbidden, "error.dangerLock", "危险操作锁定已开启，任务未执行")
	}
	node, err := c.nodes.ByID(cronTargetNode(*t))
	if err != nil {
		return "", err
	}
	ac := agentclient.New(node.BaseURL, node.Token)

	// B4：任务类型分支（shell 为默认；其余类型由内部服务执行或按 payload 组装命令）
	var output string
	var timedOut, exitFail bool
	var execErr error
	switch t.Type {
	case "db_backup":
		var payload struct {
			DbId             uint `json:"dbId"`
			StorageAccountID uint `json:"storageAccountId"`
			Keep             int  `json:"keep"`
		}
		_ = json.Unmarshal([]byte(t.Payload), &payload)
		if c.DBSvc == nil {
			execErr = fmt.Errorf("数据库服务未就绪")
			break
		}
		var res map[string]any
		res, execErr = c.DBSvc.CreateBackup(ctx, payload.DbId,
			BackupUploadOpts{StorageAccountID: payload.StorageAccountID, Keep: payload.Keep})
		output = fmt.Sprintf("备份完成: %v", res["file"])
		if k, ok := res["remoteKey"]; ok {
			output += fmt.Sprintf("（远端: %v）", k)
		}
	case "site_backup":
		var payload struct {
			SiteName         string `json:"siteName"`
			StorageAccountID uint   `json:"storageAccountId"`
			Keep             int    `json:"keep"`
		}
		_ = json.Unmarshal([]byte(t.Payload), &payload)
		if c.SiteBk == nil {
			execErr = fmt.Errorf("站点备份服务未就绪")
			break
		}
		var res map[string]any
		res, execErr = c.SiteBk.Backup(ctx, payload.SiteName,
			BackupUploadOpts{StorageAccountID: payload.StorageAccountID, Keep: payload.Keep})
		output = fmt.Sprintf("站点备份完成: %v", res["file"])
		if k, ok := res["remoteKey"]; ok {
			output += fmt.Sprintf("（远端: %v）", k)
		}
	case "dir_backup":
		var payload struct {
			SrcDir           string `json:"srcDir"`
			Name             string `json:"name"`
			StorageAccountID uint   `json:"storageAccountId"`
			Keep             int    `json:"keep"`
		}
		_ = json.Unmarshal([]byte(t.Payload), &payload)
		if c.BackupSrv == nil {
			execErr = fmt.Errorf("目录备份服务未就绪")
			break
		}
		var res map[string]any
		res, execErr = c.BackupSrv.DirBackup(ctx, payload.SrcDir, payload.Name,
			BackupUploadOpts{StorageAccountID: payload.StorageAccountID, Keep: payload.Keep})
		output = fmt.Sprintf("目录备份完成: %v", res["file"])
		if k, ok := res["remoteKey"]; ok {
			output += fmt.Sprintf("（远端: %v）", k)
		}
	case "compose_backup":
		var payload struct {
			Project          string `json:"project"`
			StorageAccountID uint   `json:"storageAccountId"`
			Keep             int    `json:"keep"`
		}
		_ = json.Unmarshal([]byte(t.Payload), &payload)
		if c.BackupSrv == nil {
			execErr = fmt.Errorf("目录备份服务未就绪")
			break
		}
		var res map[string]any
		res, execErr = c.BackupSrv.ComposeBackup(ctx, payload.Project,
			BackupUploadOpts{StorageAccountID: payload.StorageAccountID, Keep: payload.Keep})
		output = fmt.Sprintf("编排备份完成: %v", res["file"])
		if k, ok := res["remoteKey"]; ok {
			output += fmt.Sprintf("（远端: %v）", k)
		}
	case "curl":
		// M36：URL 探活（agent exec curl，逐 URL 输出状态码）
		var payload struct {
			Urls []string `json:"urls"`
		}
		_ = json.Unmarshal([]byte(t.Payload), &payload)
		if len(payload.Urls) == 0 {
			execErr = fmt.Errorf("URL 列表为空")
			break
		}
		var parts []string
		for _, u := range payload.Urls {
			if !urlSafePattern.MatchString(u) {
				execErr = fmt.Errorf("URL 不合法: %s", u)
				break
			}
			quoted := shQuote(u)
			parts = append(parts, fmt.Sprintf(`printf '%%s %%s\n' "$(curl -g -sS -o /dev/null -m 10 -w '%%{http_code}' -- %s)" %s`, quoted, quoted))
		}
		if execErr == nil {
			var res *dto.ExecResp
			res, execErr = agentclient.DoJSON[dto.ExecReq, dto.ExecResp](ac, ctx,
				"POST", "/agent/v1/exec", &dto.ExecReq{Command: strings.Join(parts, "; "), TimeoutSecs: t.TimeoutSecs})
			if res != nil {
				output, timedOut, exitFail = res.Output, res.TimedOut, res.ExitCode != 0
			}
		}
	case "cut_website_log":
		// M36：网站日志切割（ypanel-nginx 容器内轮转 + reopen）
		var res *dto.ExecResp
		res, execErr = agentclient.DoJSON[dto.ExecReq, dto.ExecResp](ac, ctx,
			"POST", "/agent/v1/exec", &dto.ExecReq{Command: `docker exec ypanel-nginx sh -c 'cd /var/log/nginx 2>/dev/null || exit 0; d=$(date +%Y%m%d); for f in *.log; do [ -s "$f" ] && mv "$f" "$f.$d" && gzip -f "$f.$d"; done; nginx -s reopen 2>/dev/null || kill -USR1 1'`, TimeoutSecs: t.TimeoutSecs})
		if res != nil {
			output, timedOut, exitFail = "日志已轮转并 reopen", res.TimedOut, res.ExitCode != 0
		}
	case "clean":
		// M36：系统清理（docker 三类 prune + /tmp 旧文件）
		var res *dto.ExecResp
		res, execErr = agentclient.DoJSON[dto.ExecReq, dto.ExecResp](ac, ctx,
			"POST", "/agent/v1/exec", &dto.ExecReq{Command: `echo "== image prune"; docker image prune -f; echo "== container prune"; docker container prune -f; echo "== builder prune"; docker builder prune -f; echo "== /tmp"; find /tmp -type f -mtime +7 -delete 2>/dev/null; echo done`, TimeoutSecs: t.TimeoutSecs})
		if res != nil {
			output, timedOut, exitFail = res.Output, res.TimedOut, res.ExitCode != 0
		}
	case "cert_renew":
		// M36：证书续期（M65 起任务化：创建续期任务，过程日志进任务中心）
		var payload struct {
			CertId uint `json:"certId"`
		}
		_ = json.Unmarshal([]byte(t.Payload), &payload)
		if c.Certs == nil {
			execErr = fmt.Errorf("证书服务未就绪")
			break
		}
		out, err := c.Certs.RenewTask(ctx, payload.CertId)
		if err != nil {
			execErr = err
			break
		}
		output = fmt.Sprintf("续期任务已创建 #%v，进度见任务中心", out["taskId"])
	case "container_op":
		var payload struct {
			Container string `json:"container"`
			Action    string `json:"action"`
		}
		_ = json.Unmarshal([]byte(t.Payload), &payload)
		if payload.Action != "start" && payload.Action != "stop" && payload.Action != "restart" {
			execErr = fmt.Errorf("不支持的容器操作: %s", payload.Action)
			break
		}
		if !cronContainerName.MatchString(payload.Container) {
			execErr = fmt.Errorf("容器名称无效")
			break
		}
		var res *dto.ExecResp
		res, execErr = agentclient.DoJSON[dto.ExecReq, dto.ExecResp](ac, ctx,
			"POST", "/agent/v1/exec", &dto.ExecReq{Command: fmt.Sprintf("docker %s %s", payload.Action, payload.Container), TimeoutSecs: t.TimeoutSecs})
		if res != nil {
			output, timedOut, exitFail = res.Output, res.TimedOut, res.ExitCode != 0
		}
	case "script":
		content := t.Command
		var payload struct {
			ScriptId uint `json:"scriptId"`
		}
		_ = json.Unmarshal([]byte(t.Payload), &payload)
		if payload.ScriptId > 0 {
			var sc model.Script
			if err := c.db.First(&sc, payload.ScriptId).Error; err == nil {
				content = sc.Content
			} else {
				execErr = fmt.Errorf("脚本不存在: %d", payload.ScriptId)
			}
		}
		if execErr == nil {
			var res *dto.ExecResp
			res, execErr = agentclient.DoJSON[dto.ExecReq, dto.ExecResp](ac, ctx,
				"POST", "/agent/v1/exec", &dto.ExecReq{Command: content, TimeoutSecs: t.TimeoutSecs})
			if res != nil {
				output, timedOut, exitFail = res.Output, res.TimedOut, res.ExitCode != 0
			}
		}
	default:
		var res *dto.ExecResp
		res, execErr = agentclient.DoJSON[dto.ExecReq, dto.ExecResp](ac, ctx,
			"POST", "/agent/v1/exec", &dto.ExecReq{Command: t.Command, TimeoutSecs: t.TimeoutSecs})
		if res != nil {
			output, timedOut, exitFail = res.Output, res.TimedOut, res.ExitCode != 0
		}
	}

	if execErr != nil {
		return "", execErr
	}
	if timedOut {
		return output, fmt.Errorf("任务执行超时")
	}
	if exitFail {
		return output, fmt.Errorf("任务返回非零退出码")
	}
	return output, nil
}

func cronTaskDangerous(typ string) bool {
	switch typ {
	case "", "shell", "script", "clean", "container_op":
		return true
	default:
		return false
	}
}

func (c *Cron) finishRun(t model.CronTask, row model.CronTaskLog, output string, err error) {
	end := time.Now()
	status := TaskSuccess
	if err != nil {
		status = TaskFailed
		if c.ctx.Err() != nil {
			status = "interrupted"
		} else if row.Workflow && errors.Is(err, context.Canceled) {
			status = TaskCanceled
		}
		if output != "" {
			output += "\n"
		}
		output += err.Error()
	}
	output = tail(maskAIText(output), logOutputCap)
	if err := c.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&row).Updates(map[string]any{
			"end_at": end, "duration_ms": end.Sub(row.StartAt).Milliseconds(),
			"success": status == TaskSuccess, "output": output, "status": status,
		}).Error; err != nil {
			return err
		}
		return tx.Model(&model.CronTask{}).Where("id = ?", t.ID).
			UpdateColumns(map[string]any{"last_run_at": row.StartAt, "last_success": status == TaskSuccess}).Error
	}); err != nil {
		slog.Error("计划任务执行结果保存失败", "id", t.ID, "runId", row.ID, "err", err)
	}
	if row.Workflow {
		// 私有工作流只通过鉴权接口提供步骤日志。
		return
	}
	if status != TaskSuccess && c.Notif != nil {
		c.Notif.Push("error", "计划任务失败: "+t.Name, fmt.Sprintf("触发: %s\n原因: %s", row.Trigger, lastLine(output)))
	}
	title := "计划任务完成: " + t.Name
	event := "success"
	if status != TaskSuccess {
		title = "计划任务失败: " + t.Name
		event = "failed"
	}
	wsbus.Default.Publish("task", event, title, map[string]any{
		"taskId": t.ID, "name": t.Name, "trigger": row.Trigger, "success": status == TaskSuccess,
	})
}

func (c *Cron) recoverAutomationRuns(now time.Time) error {
	return c.db.Model(&model.CronTaskLog{}).Where("task_id > 0 AND end_at IS NULL AND status IN ?", []string{TaskRunning, ""}).
		UpdateColumns(map[string]any{
			"status": "interrupted", "end_at": now, "success": false, "output": "面板重启，运行已中断",
		}).Error
}

// tail 取字符串尾部（保留最新输出）。
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…[截断]\n" + s[len(s)-n:]
}

// firstLine 取首行（日志摘要）。
func firstLine(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			return s[:i]
		}
	}
	if len(s) > 200 {
		return s[:200]
	}
	return s
}

// lastLine 取最后一个非空行（错误摘要用：命令报错行通常在输出末尾，
// 且不会被 tail 的「…[截断]」前缀行污染——firstLine(tail()) 组合会取到该前缀字面量）。
func lastLine(s string) string {
	s = strings.TrimRight(s, " \t\r\n")
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		return s[i+1:]
	}
	return s
}

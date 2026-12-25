package service

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/core/internal/rbac"
	"github.com/ypanel/shared/dto"
	"github.com/ypanel/shared/errs"
)

const workflowTask = "workflow"

func automationCaller(ctx context.Context, permission string) (rbac.Caller, error) {
	caller, ok := rbac.CallerFrom(ctx)
	if !ok || caller.UserID == 0 || !rbac.Match(caller.PermSet, permission) {
		return rbac.Caller{}, errs.ErrForbidden
	}
	return caller, nil
}

func (c *Cron) currentAutomationCaller(ctx context.Context, userID uint) (rbac.Caller, error) {
	if c.RBAC == nil || userID == 0 {
		return rbac.Caller{}, errs.ErrForbidden
	}
	var user model.User
	if err := c.db.WithContext(ctx).Select("id", "role", "role_id", "status").First(&user, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return rbac.Caller{}, errs.ErrForbidden
		}
		return rbac.Caller{}, err
	}
	if user.Status != 1 {
		return rbac.Caller{}, errs.ErrForbidden
	}
	scope := c.RBAC.ScopeForUser(&user)
	return rbac.Caller{UserID: user.ID, PermSet: scope.Perms, AllNodes: scope.AllNodes, NodeSet: scope.Nodes, DataScope: scope.DataScope}, nil
}

func automationNodeAllowed(caller rbac.Caller, nodeID string) bool {
	_, ok := caller.NodeSet[normalizeNodeID(nodeID)]
	return caller.AllNodes || ok
}

func automationOwnerAllowed(caller rbac.Caller, ownerID uint) bool {
	return !caller.Assigned() || ownerID == 0 || ownerID == caller.UserID
}

func automationNotFound(workflow bool) error {
	if workflow {
		return errs.New(errs.CodeNotFound, "error.notFound", "工作流不存在")
	}
	return errs.New(errs.CodeNotFound, "error.taskNotFound", "任务不存在")
}

func (c *Cron) checkAutomationNode(caller rbac.Caller, node string) error {
	node = normalizeNodeID(node)
	if !automationNodeAllowed(caller, node) {
		return errs.New(errs.CodeForbidden, "error.nodeForbidden", "无该节点的操作权限")
	}
	if node == "local" {
		return nil
	}
	id, err := strconv.ParseUint(node, 10, 64)
	if err != nil || id == 0 || strconv.FormatUint(id, 10) != node {
		return scheduleBadRequest("节点 ID 无效")
	}
	_, err = c.nodes.ByID(node)
	return err
}

func (c *Cron) authorizeCronTask(caller rbac.Caller, t model.CronTask) error {
	if !rbac.Match(caller.PermSet, "cron:write") || !automationOwnerAllowed(caller, t.OwnerID) {
		return errs.ErrForbidden
	}
	if err := c.checkAutomationNode(caller, cronTargetNode(t)); err != nil {
		return err
	}
	perm := ""
	switch t.Type {
	case "", "shell":
		perm = "terminal:access"
	case "script":
		perm = "script:write"
		if !rbac.Match(caller.PermSet, "terminal:access") {
			return errs.ErrForbidden
		}
	case "db_backup":
		perm = "db:write"
	case "site_backup", "cut_website_log":
		perm = "site:write"
	case "dir_backup", "compose_backup":
		perm = "backup:manage"
	case "curl":
		perm = "monitor:write"
	case "clean":
		perm = "host:manage"
	case "cert_renew":
		perm = "cert:write"
	case "container_op":
		perm = "docker:write"
	}
	if perm == "" || !rbac.Match(caller.PermSet, perm) {
		return errs.ErrForbidden
	}
	return c.authorizeCronResource(caller, t)
}

func (c *Cron) authorizeCronTaskChange(caller rbac.Caller, t model.CronTask) error {
	if t.Enabled {
		return c.authorizeCronTask(caller, t)
	}
	return c.checkAutomationNode(caller, cronTargetNode(t))
}

func (c *Cron) authorizeCronResource(caller rbac.Caller, t model.CronTask) error {
	var payload struct {
		DBID             uint   `json:"dbId"`
		SiteName         string `json:"siteName"`
		StorageAccountID uint   `json:"storageAccountId"`
	}
	switch t.Type {
	case "db_backup", "site_backup", "dir_backup", "compose_backup":
		if err := json.Unmarshal([]byte(t.Payload), &payload); err != nil {
			return scheduleBadRequest("备份参数无效")
		}
	}
	if payload.StorageAccountID != 0 && !rbac.Match(caller.PermSet, "backup:manage") {
		return errs.ErrForbidden
	}
	if !caller.Assigned() {
		return nil
	}
	var ownerID uint
	var err error
	switch t.Type {
	case "db_backup":
		var item model.DatabaseInstance
		err = c.db.Select("owner_id").First(&item, "id = ?", payload.DBID).Error
		ownerID = item.OwnerID
	case "site_backup":
		var item model.Site
		err = c.db.Select("owner_id").First(&item, "name = ? AND node_id IN ?", payload.SiteName, []string{"", "local"}).Error
		ownerID = item.OwnerID
	}
	if errors.Is(err, gorm.ErrRecordNotFound) || !automationOwnerAllowed(caller, ownerID) {
		return errs.New(errs.CodeNotFound, "error.notFound", "备份目标不存在")
	}
	return err
}

func automationNodes(q *gorm.DB, caller rbac.Caller, nodeColumn string) *gorm.DB {
	if caller.AllNodes {
		return q
	}
	nodes := make([]string, 0, len(caller.NodeSet)+1)
	for node := range caller.NodeSet {
		nodes = append(nodes, node)
		if node == "local" {
			nodes = append(nodes, "")
		}
	}
	return q.Where(nodeColumn+" IN ?", nodes)
}

func (c *Cron) cronTasks(ctx context.Context, caller rbac.Caller) *gorm.DB {
	q := c.db.WithContext(ctx).Model(&model.CronTask{}).Where("type <> ?", workflowTask)
	if caller.Assigned() {
		q = q.Where("owner_id IN ?", []uint{0, caller.UserID})
	}
	// 备份等存量类型的执行通道固定在面板本机，旧记录中 NodeID 可能非空。
	return automationNodes(q, caller, "CASE WHEN type IN ('', 'shell', 'script') THEN node_id ELSE 'local' END")
}

func (c *Cron) ListTasks(ctx context.Context, search string, page, size int) (dto.PageResp[dto.CronTask], error) {
	caller, err := automationCaller(ctx, "cron:read")
	if err != nil {
		return dto.PageResp[dto.CronTask]{}, err
	}
	q := c.cronTasks(ctx, caller)
	if search = strings.TrimSpace(search); search != "" {
		q = q.Where("instr(lower(name), lower(?)) > 0 OR instr(lower(command), lower(?)) > 0", search, search)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return dto.PageResp[dto.CronTask]{}, err
	}
	var rows []model.CronTask
	if err := q.Order("id").Offset((page - 1) * size).Limit(size).Find(&rows).Error; err != nil {
		return dto.PageResp[dto.CronTask]{}, err
	}
	items := make([]dto.CronTask, 0, len(rows))
	for _, row := range rows {
		items = append(items, c.cronTaskDTO(row))
	}
	return dto.NewPageResp(total, items), nil
}

func (c *Cron) cronTaskDTO(t model.CronTask) dto.CronTask {
	status, next := c.scheduleView(t)
	return dto.CronTask{
		ID: t.ID, Name: t.Name, Cron: t.Cron, Command: t.Command, Type: t.Type, Payload: t.Payload,
		NodeID: cronTargetNode(t), Enabled: t.Enabled, TimeoutSecs: t.TimeoutSecs,
		Schedule: scheduleSpec(t), ScheduleStatus: status, NextRunAt: next,
		LastRunAt: t.LastRunAt, LastSuccess: t.LastSuccess, CreatedAt: t.CreatedAt,
	}
}

func (c *Cron) cronTaskByID(ctx context.Context, caller rbac.Caller, id uint) (model.CronTask, error) {
	var row model.CronTask
	err := c.cronTasks(ctx, caller).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = automationNotFound(false)
	}
	return row, err
}

func validateCronTask(t *model.CronTask) error {
	t.Name = strings.TrimSpace(t.Name)
	if t.Name == "" || utf8.RuneCountInString(t.Name) > 64 || len(t.Command) > 8192 || len(t.Payload) > 32768 {
		return scheduleBadRequest("任务名称、命令或参数长度不合法")
	}
	if t.TimeoutSecs < 1 || t.TimeoutSecs > 86400 {
		return scheduleBadRequest("超时需在 1 到 86400 秒之间")
	}
	switch t.Type {
	case "", "shell":
		if strings.TrimSpace(t.Command) == "" {
			return scheduleBadRequest("Shell 命令不能为空")
		}
	case "script":
		var params struct{ ScriptID uint }
		_ = json.Unmarshal([]byte(t.Payload), &params)
		if params.ScriptID == 0 && strings.TrimSpace(t.Command) == "" {
			return scheduleBadRequest("请选择脚本或填写命令")
		}
	case "db_backup", "site_backup", "dir_backup", "compose_backup", "curl", "cut_website_log", "clean", "cert_renew", "container_op":
	default:
		return scheduleBadRequest("任务类型不受支持")
	}
	if t.ScheduleKind == scheduleManual {
		return scheduleBadRequest("计划任务请选择周期、定时或闲时触发")
	}
	t.NodeID = cronTargetNode(*t)
	if t.Enabled {
		return validateRunAt(*t, time.Now())
	}
	return nil
}

func (c *Cron) CreateTask(ctx context.Context, req dto.CronTaskCreateReq) (dto.CronTask, error) {
	caller, err := automationCaller(ctx, "cron:write")
	if err != nil {
		return dto.CronTask{}, err
	}
	t := model.CronTask{
		Name: req.Name, Type: req.Type, Command: req.Command, Payload: req.Payload, NodeID: req.NodeID,
		OwnerID: caller.UserID, TimeoutSecs: req.TimeoutSecs, Enabled: req.Enabled == nil || *req.Enabled,
	}
	if t.Type == "" {
		t.Type = "shell"
	}
	if t.TimeoutSecs <= 0 {
		t.TimeoutSecs = 300
	}
	spec := dto.ScheduleSpec{Kind: scheduleCron, Cron: req.Cron}
	if req.Schedule != nil {
		spec = *req.Schedule
	}
	if err := setSchedule(&t, spec); err != nil {
		return dto.CronTask{}, err
	}
	if err := validateCronTask(&t); err != nil {
		return dto.CronTask{}, err
	}
	if err := c.authorizeCronTaskChange(caller, t); err != nil {
		return dto.CronTask{}, err
	}
	if err := c.createAutomation(ctx, &t); err != nil {
		return dto.CronTask{}, err
	}
	return c.cronTaskDTO(t), nil
}

func (c *Cron) UpdateTask(ctx context.Context, id uint, req dto.CronTaskUpdateReq) (dto.CronTask, error) {
	caller, err := automationCaller(ctx, "cron:write")
	if err != nil {
		return dto.CronTask{}, err
	}
	previous, err := c.cronTaskByID(ctx, caller, id)
	if err != nil {
		return dto.CronTask{}, err
	}
	t := previous
	if req.Name != nil {
		t.Name = *req.Name
	}
	if req.Command != nil {
		t.Command = *req.Command
	}
	if req.Type != nil {
		t.Type = *req.Type
	}
	if req.Payload != nil {
		t.Payload = *req.Payload
	}
	if req.NodeID != nil {
		t.NodeID = *req.NodeID
	}
	if req.TimeoutSecs != nil {
		t.TimeoutSecs = *req.TimeoutSecs
	}
	if req.Enabled != nil {
		t.Enabled = *req.Enabled
	}
	if req.Schedule != nil {
		if err := setSchedule(&t, *req.Schedule); err != nil {
			return dto.CronTask{}, err
		}
		if t.ScheduleKind == scheduleOnce && previous.ScheduleKind == scheduleOnce && sameScheduleTime(previous.RunAt, t.RunAt) {
			t.ScheduleStatus = previous.ScheduleStatus
		}
	} else if req.Cron != nil {
		if err := setSchedule(&t, dto.ScheduleSpec{Kind: scheduleCron, Cron: *req.Cron, TimeZone: t.ScheduleZone}); err != nil {
			return dto.CronTask{}, err
		}
	}
	if err := validateCronTask(&t); err != nil {
		// 可以停用历史上已保存但已经失效的任务。
		if req.Enabled == nil || *req.Enabled || req.Schedule != nil || req.Cron != nil || req.Type != nil || req.Command != nil || req.Payload != nil {
			return dto.CronTask{}, err
		}
	}
	if err := c.authorizeCronTaskChange(caller, t); err != nil {
		return dto.CronTask{}, err
	}
	// 修改执行定义后，以确认变更的账号作为后续调度的执行者。
	if req.Command != nil || req.Type != nil || req.Payload != nil || req.NodeID != nil || req.Schedule != nil || req.Cron != nil {
		t.OwnerID = caller.UserID
	}
	if err := c.updateAutomation(ctx, previous, &t); err != nil {
		return dto.CronTask{}, err
	}
	return c.cronTaskDTO(t), nil
}

func (c *Cron) createAutomation(ctx context.Context, t *model.CronTask) error {
	enabled := t.Enabled
	err := c.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(t).Error; err != nil {
			return err
		}
		if !enabled {
			t.Enabled = false
			return tx.Model(t).UpdateColumn("enabled", false).Error
		}
		return nil
	})
	if err == nil {
		c.reload()
	}
	return err
}

func (c *Cron) updateAutomation(ctx context.Context, previous model.CronTask, t *model.CronTask) error {
	t.ScheduleVersion++
	values := map[string]any{
		"name": t.Name, "type": t.Type, "command": t.Command, "payload": t.Payload, "node_id": t.NodeID,
		"owner_id": t.OwnerID, "shared": t.Shared, "enabled": t.Enabled, "timeout_secs": t.TimeoutSecs,
		"schedule_kind": t.ScheduleKind, "schedule_zone": t.ScheduleZone, "cron": t.Cron, "run_at": t.RunAt,
		"idle_cpu": t.IdleCPU, "idle_memory": t.IdleMemory, "idle_minutes": t.IdleMinutes, "schedule_version": t.ScheduleVersion,
	}
	changed := scheduleSpec(previous) != scheduleSpec(*t) || cronTargetNode(previous) != cronTargetNode(*t)
	if changed {
		if t.ScheduleKind == scheduleOnce && previous.ScheduleKind == scheduleOnce && sameScheduleTime(previous.RunAt, t.RunAt) {
			// 更换显示时区不重新领取已触发的一次性任务。
			t.ScheduleStatus = previous.ScheduleStatus
		} else {
			t.ScheduleStatus, t.IdleFiredAt = scheduleWaiting, nil
			values["schedule_status"], values["idle_fired_at"] = scheduleWaiting, nil
		}
	}
	res := scheduleRow(c.db.WithContext(ctx), previous).Updates(values)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errs.New(errs.CodeConflict, "error.taskChanged", "任务已更新，请刷新后再试")
	}
	if err := c.db.WithContext(ctx).First(t, t.ID).Error; err != nil {
		return err
	}
	c.reload()
	return nil
}

func (c *Cron) DeleteTask(ctx context.Context, id uint) error {
	caller, err := automationCaller(ctx, "cron:write")
	if err != nil {
		return err
	}
	t, err := c.cronTaskByID(ctx, caller, id)
	if err != nil {
		return err
	}
	return c.deleteAutomation(ctx, t)
}

func (c *Cron) deleteAutomation(ctx context.Context, t model.CronTask) error {
	if _, busy := c.running.LoadOrStore(t.ID, struct{}{}); busy {
		return errScheduleBusy
	}
	defer c.running.Delete(t.ID)
	if c.Security != nil && c.Security.DangerLockEnabled() {
		return errs.New(errs.CodeForbidden, "error.dangerLock", "危险操作锁定已开启，无法删除")
	}
	err := c.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := scheduleRow(tx, t).Delete(&model.CronTask{}, t.ID)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errs.New(errs.CodeConflict, "error.taskChanged", "任务已更新，请刷新后再试")
		}
		if t.Type == workflowTask {
			return tx.Where("task_id = ? AND workflow = ?", t.ID, true).Delete(&model.CronTaskLog{}).Error
		}
		return nil
	})
	if err == nil {
		c.reload()
	}
	return err
}

func (c *Cron) RunTaskNow(ctx context.Context, id uint) (*model.CronTaskLog, error) {
	caller, err := automationCaller(ctx, "cron:write")
	if err != nil {
		return nil, err
	}
	t, err := c.cronTaskByID(ctx, caller, id)
	if err != nil {
		return nil, err
	}
	if err := c.authorizeCronTask(caller, t); err != nil {
		return nil, err
	}
	return c.runAutomationNow(caller, t)
}

func (c *Cron) runAutomationNow(caller rbac.Caller, t model.CronTask) (*model.CronTaskLog, error) {
	row, err := c.queueRun(t.ID, scheduleManual, caller.UserID, t.ScheduleVersion, time.Now())
	if err == nil && row == nil {
		err = errs.New(errs.CodeConflict, "error.taskChanged", "任务已更新，请刷新后再试")
	}
	return row, err
}

func (c *Cron) TaskLogs(ctx context.Context, id uint, page, size int) (dto.PageResp[dto.CronTaskLogItem], error) {
	caller, err := automationCaller(ctx, "cron:read")
	if err != nil {
		return dto.PageResp[dto.CronTaskLogItem]{}, err
	}
	q := automationNodes(c.db.WithContext(ctx).Model(&model.CronTaskLog{}).Where("workflow = ?", false), caller, "node_id")
	if id > 0 {
		q = q.Where("task_id = ?", id)
	}
	if caller.Assigned() {
		q = q.Where("task_id = 0 OR task_id IN (?) OR actor_id = ?", c.cronTasks(ctx, caller).Select("id"), caller.UserID)
	}
	rows, total, err := automationRunRows(q, page, size)
	if err != nil {
		return dto.PageResp[dto.CronTaskLogItem]{}, err
	}
	items := make([]dto.CronTaskLogItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, automationLogItem(r))
	}
	return dto.NewPageResp(total, items), nil
}

func automationRunRows(q *gorm.DB, page, size int) ([]model.CronTaskLog, int64, error) {
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.CronTaskLog
	err := q.Order("id desc").Offset((page - 1) * size).Limit(size).Find(&rows).Error
	return rows, total, err
}

func automationLogItem(row model.CronTaskLog) dto.CronTaskLogItem {
	status := row.Status
	if status == "" {
		status = TaskRunning
		if row.EndAt != nil {
			status = TaskFailed
			if row.Success {
				status = TaskSuccess
			}
		}
	}
	return dto.CronTaskLogItem{
		ID: row.ID, TaskID: row.TaskID, TaskName: row.TaskName, Trigger: row.Trigger,
		StartAt: row.StartAt, EndAt: row.EndAt, DurationMs: row.DurationMs, Success: row.Success,
		Output: row.Output, Status: status, NodeID: normalizeNodeID(row.NodeID),
	}
}

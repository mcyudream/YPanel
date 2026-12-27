package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/ypanel/core/internal/agentclient"
	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/core/internal/rbac"
	"github.com/ypanel/shared/dto"
	"github.com/ypanel/shared/errs"
)

const (
	workflowNodeCheck  = "check_node"
	workflowDBBackup   = "db_backup"
	workflowSiteBackup = "site_backup"
	workflowNotify     = "notify"
	workflowCommand    = "command"
	workflowAI         = "ai_instruction"
	workflowStepLimit  = 12
)

var workflowDraftID = regexp.MustCompile(`^[A-Z2-7]{26,64}$`)

func workflowSteps(t model.CronTask) ([]dto.WorkflowStep, error) {
	var steps []dto.WorkflowStep
	if err := json.Unmarshal([]byte(t.Payload), &steps); err != nil {
		return nil, fmt.Errorf("工作流步骤配置无效: %w", err)
	}
	return steps, nil
}

func workflowCanEdit(caller rbac.Caller, t model.CronTask) bool {
	return rbac.Match(caller.PermSet, "workflow:write") &&
		(t.OwnerID == caller.UserID || rbac.Match(caller.PermSet, rbac.Wildcard))
}

func (c *Cron) workflowQuery(ctx context.Context, caller rbac.Caller) *gorm.DB {
	q := c.db.WithContext(ctx).Model(&model.CronTask{}).Where("type = ?", workflowTask)
	if !rbac.Match(caller.PermSet, rbac.Wildcard) {
		q = q.Where("owner_id = ? OR shared = ?", caller.UserID, true)
	}
	return automationNodes(q, caller, "node_id")
}

func (c *Cron) workflowByID(ctx context.Context, caller rbac.Caller, id uint) (model.CronTask, error) {
	var t model.CronTask
	err := c.workflowQuery(ctx, caller).Where("id = ?", id).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = automationNotFound(true)
	}
	return t, err
}

func (c *Cron) workflowView(ctx context.Context, caller rbac.Caller, t model.CronTask) (dto.Workflow, error) {
	steps, err := workflowSteps(t)
	if err != nil {
		return dto.Workflow{}, err
	}
	if t.OwnerID != caller.UserID && !rbac.Match(caller.PermSet, rbac.Wildcard) {
		for _, step := range steps {
			if err := c.authorizeWorkflowStep(ctx, caller, step, true); err != nil {
				return dto.Workflow{}, automationNotFound(true)
			}
		}
	}
	status, next := c.scheduleView(t)
	return dto.Workflow{
		ID: t.ID, OwnerID: t.OwnerID, CanEdit: workflowCanEdit(caller, t), ScheduleStatus: status, NextRunAt: next,
		LastRunAt: t.LastRunAt, LastSuccess: t.LastSuccess,
		WorkflowSaveReq: dto.WorkflowSaveReq{
			Name: t.Name, NodeID: cronTargetNode(t), Schedule: scheduleSpec(t), Steps: steps,
			Enabled: t.Enabled, Shared: t.Shared,
		},
	}, nil
}

func (c *Cron) ListWorkflows(ctx context.Context, page, size int) (dto.PageResp[dto.Workflow], error) {
	caller, err := automationCaller(ctx, "workflow:read")
	if err != nil {
		return dto.PageResp[dto.Workflow]{}, err
	}
	var rows []model.CronTask
	if err := c.workflowQuery(ctx, caller).Order("id desc").Find(&rows).Error; err != nil {
		return dto.PageResp[dto.Workflow]{}, err
	}
	var total int64
	items := make([]dto.Workflow, 0, size)
	for _, t := range rows {
		item, err := c.workflowView(ctx, caller, t)
		if err != nil {
			if errs.From(err).Code == errs.CodeNotFound {
				continue
			}
			return dto.PageResp[dto.Workflow]{}, err
		}
		if total >= int64((page-1)*size) && len(items) < size {
			items = append(items, item)
		}
		total++
	}
	return dto.NewPageResp(total, items), nil
}

func (c *Cron) GetWorkflow(ctx context.Context, id uint) (dto.Workflow, error) {
	caller, err := automationCaller(ctx, "workflow:read")
	if err != nil {
		return dto.Workflow{}, err
	}
	t, err := c.workflowByID(ctx, caller, id)
	if err != nil {
		return dto.Workflow{}, err
	}
	return c.workflowView(ctx, caller, t)
}

// WorkflowForDraft restores the management link for a saved chat card.
func (c *Cron) WorkflowForDraft(ctx context.Context, draftID string) (*dto.Workflow, error) {
	caller, err := automationCaller(ctx, "workflow:read")
	if err != nil {
		return nil, err
	}
	if !workflowDraftID.MatchString(draftID) {
		return nil, scheduleBadRequest("工作流草稿 ID 无效")
	}
	var row model.CronTask
	err = c.workflowQuery(ctx, caller).Where("owner_id = ? AND draft_id = ?", caller.UserID, draftID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	view, err := c.workflowView(ctx, caller, row)
	return &view, err
}

// DraftWorkflow 校验模型提出的步骤。保存由对话里的用户操作显式提交。
func (c *Cron) DraftWorkflow(ctx context.Context, req dto.WorkflowSaveReq) (dto.WorkflowSaveReq, error) {
	caller, err := automationCaller(ctx, "workflow:write")
	if err != nil {
		return dto.WorkflowSaveReq{}, err
	}
	if c.Security != nil && c.Security.DangerLockEnabled() {
		return dto.WorkflowSaveReq{}, errs.New(errs.CodeForbidden, "error.dangerLock", "危险操作锁定已开启，暂不能生成工作流草稿")
	}
	var t model.CronTask
	req.Enabled, req.Shared = false, false
	if err := c.prepareWorkflow(ctx, caller, &t, req); err != nil {
		return dto.WorkflowSaveReq{}, err
	}
	steps, err := workflowSteps(t)
	if err != nil {
		return dto.WorkflowSaveReq{}, err
	}
	return dto.WorkflowSaveReq{
		Name: t.Name, NodeID: t.NodeID, Schedule: scheduleSpec(t), Steps: steps, DraftID: rand.Text(),
	}, nil
}

func (c *Cron) SaveWorkflow(ctx context.Context, id uint, req dto.WorkflowSaveReq) (dto.Workflow, error) {
	caller, err := automationCaller(ctx, "workflow:write")
	if err != nil {
		return dto.Workflow{}, err
	}
	var previous model.CronTask
	if id != 0 {
		previous, err = c.workflowByID(ctx, caller, id)
		if err != nil {
			return dto.Workflow{}, err
		}
		if !workflowCanEdit(caller, previous) {
			return dto.Workflow{}, automationNotFound(true)
		}
	}
	if req.Shared != previous.Shared && !rbac.Match(caller.PermSet, "workflow:share") {
		return dto.Workflow{}, errs.ErrForbidden
	}
	t := previous
	if id == 0 && req.DraftID != "" {
		if !workflowDraftID.MatchString(req.DraftID) {
			return dto.Workflow{}, scheduleBadRequest("工作流草稿 ID 无效")
		}
		t.DraftID = &req.DraftID
		var saved model.CronTask
		err := c.workflowQuery(ctx, caller).Where("owner_id = ? AND draft_id = ?", caller.UserID, req.DraftID).First(&saved).Error
		if err == nil {
			return c.workflowView(ctx, caller, saved)
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return dto.Workflow{}, err
		}
	}
	if err := c.prepareWorkflow(ctx, caller, &t, req); err != nil {
		return dto.Workflow{}, err
	}
	if id == 0 {
		t.OwnerID = caller.UserID
		if t.DraftID == nil {
			err = c.createAutomation(ctx, &t)
		} else {
			err = c.createWorkflowDraft(ctx, &t)
		}
	} else {
		if t.Enabled && t.OwnerID != caller.UserID {
			owner, ownerErr := c.currentAutomationCaller(ctx, t.OwnerID)
			if ownerErr != nil {
				return dto.Workflow{}, ownerErr
			}
			if err := c.authorizeWorkflow(ctx, owner, t); err != nil {
				return dto.Workflow{}, err
			}
		}
		err = c.updateAutomation(ctx, previous, &t)
	}
	if err != nil {
		return dto.Workflow{}, err
	}
	return c.workflowView(ctx, caller, t)
}

func (c *Cron) createWorkflowDraft(ctx context.Context, t *model.CronTask) error {
	enabled := t.Enabled
	err := c.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "draft_id"}}, DoNothing: true}).Create(t)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return tx.Where("type = ? AND owner_id = ? AND draft_id = ?", workflowTask, t.OwnerID, t.DraftID).First(t).Error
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

func (c *Cron) prepareWorkflow(ctx context.Context, caller rbac.Caller, t *model.CronTask, req dto.WorkflowSaveReq) error {
	name := strings.TrimSpace(maskAIText(req.Name))
	if name == "" || utf8.RuneCountInString(name) > 64 || len(req.Steps) < 1 || len(req.Steps) > workflowStepLimit {
		return scheduleBadRequest("请输入工作流名称并配置 1 到 12 个步骤")
	}
	node := normalizeNodeID(req.NodeID)
	if err := c.checkAutomationNode(caller, node); err != nil {
		return err
	}
	spec := req.Schedule
	if spec.Kind == "" {
		spec.Kind = scheduleManual
	}
	previousAt, previousStatus := t.RunAt, t.ScheduleStatus
	if err := setSchedule(t, spec); err != nil {
		return err
	}
	if spec.Kind == scheduleOnce && previousAt != nil && sameScheduleTime(previousAt, t.RunAt) {
		t.ScheduleStatus = previousStatus
	}
	if err := validateRunAt(*t, time.Now()); err != nil {
		return err
	}
	steps := make([]dto.WorkflowStep, 0, len(req.Steps))
	for i, specStep := range req.Steps {
		step, err := normalizeWorkflowStep(specStep, node)
		if err == nil && i == 0 && step.UsePreviousOutput {
			err = scheduleBadRequest("第一步没有可引用的上一步输出")
		}
		if err == nil {
			err = c.authorizeWorkflowStep(ctx, caller, step, false)
		}
		if err != nil {
			return workflowStepError(i, err)
		}
		steps = append(steps, step)
	}
	payload, err := json.Marshal(steps)
	if err != nil {
		return err
	}
	t.Name, t.Type, t.NodeID, t.Payload = name, workflowTask, node, string(payload)
	t.Enabled, t.Shared = req.Enabled, req.Shared
	return nil
}

func normalizeWorkflowStep(input dto.WorkflowStep, defaultNode string) (dto.WorkflowStep, error) {
	step := dto.WorkflowStep{Type: input.Type}
	switch input.Type {
	case workflowNodeCheck:
		step.NodeID = input.NodeID
		if step.NodeID == "" {
			step.NodeID = defaultNode
		}
	case workflowDBBackup:
		if input.DatabaseID == 0 {
			return step, scheduleBadRequest("请选择数据库实例")
		}
		step.DatabaseID, step.NodeID = input.DatabaseID, "local"
	case workflowSiteBackup:
		step.SiteName = strings.TrimSpace(input.SiteName)
		if !validSiteBackupName(step.SiteName) {
			return step, scheduleBadRequest("请填写合法的站点名称")
		}
		step.NodeID = "local"
	case workflowNotify:
		step.Title, step.Message = strings.TrimSpace(maskAIText(input.Title)), strings.TrimSpace(maskAIText(input.Message))
		if step.Title == "" || utf8.RuneCountInString(step.Title) > 128 || utf8.RuneCountInString(step.Message) > 500 {
			return step, scheduleBadRequest("通知需要标题，正文最多 500 字")
		}
	case workflowCommand:
		step.NodeID = input.NodeID
		if step.NodeID == "" {
			step.NodeID = defaultNode
		}
		step.Command = input.Command
		if strings.TrimSpace(step.Command) == "" || len(step.Command) > 8192 || strings.ContainsRune(step.Command, 0) {
			return step, scheduleBadRequest("请填写有效命令或脚本（最多 8192 字节）")
		}
		step.TimeoutSecs = input.TimeoutSecs
		if step.TimeoutSecs == 0 {
			step.TimeoutSecs = 300
		}
		if step.TimeoutSecs < 1 || step.TimeoutSecs > 3600 {
			return step, scheduleBadRequest("命令超时需在 1 到 3600 秒之间")
		}
	case workflowAI:
		step.NodeID = input.NodeID
		if step.NodeID == "" {
			step.NodeID = defaultNode
		}
		step.ProviderID, step.Model = input.ProviderID, strings.TrimSpace(input.Model)
		step.Prompt = strings.TrimSpace(input.Prompt)
		step.UsePreviousOutput = input.UsePreviousOutput
		if step.ProviderID == 0 || step.Model == "" || len(step.Model) > 256 || step.Prompt == "" || len(step.Prompt) > 8192 {
			return step, scheduleBadRequest("请选择已配置的模型并填写 AI 指令（最多 8192 字节）")
		}
	default:
		return step, scheduleBadRequest("工作流步骤类型不受支持")
	}
	return step, nil
}

func (c *Cron) authorizeWorkflowStep(ctx context.Context, caller rbac.Caller, step dto.WorkflowStep, read bool) error {
	var perm string
	switch step.Type {
	case workflowNodeCheck:
		perm = "monitor:read"
	case workflowDBBackup:
		perm = "db:write"
		if read {
			perm = "db:read"
		}
	case workflowSiteBackup:
		perm = "site:write"
		if read {
			perm = "site:read"
		}
	case workflowNotify:
		perm = "alert:write"
		if read {
			perm = "alert:read"
		}
	case workflowCommand:
		perm = "terminal:access"
	case workflowAI:
		perm = "ai:use"
	default:
		return scheduleBadRequest("工作流步骤类型不受支持")
	}
	if !rbac.Match(caller.PermSet, perm) || step.NodeID != "" && !automationNodeAllowed(caller, step.NodeID) {
		return errs.ErrForbidden
	}
	switch step.Type {
	case workflowNodeCheck, workflowCommand:
		return c.checkAutomationNode(caller, step.NodeID)
	case workflowAI:
		if err := c.checkAutomationNode(caller, step.NodeID); err != nil {
			return err
		}
		if !read {
			_, err := c.workflowAIProvider(step)
			return err
		}
	case workflowDBBackup:
		var instance model.DatabaseInstance
		err := c.db.WithContext(ctx).Select("type", "owner_id").First(&instance, step.DatabaseID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && !automationOwnerAllowed(caller, instance.OwnerID) {
			return errs.New(errs.CodeNotFound, "error.notFound", "数据库实例不存在")
		}
		if err != nil {
			return err
		}
		switch instance.Type {
		case "mysql", "postgres", "redis", "mongo":
		default:
			return scheduleBadRequest("此数据库实例类型暂不支持备份")
		}
	case workflowSiteBackup:
		var site model.Site
		err := c.db.WithContext(ctx).Where("name = ? AND node_id IN ?", step.SiteName, []string{"local", ""}).
			Select("owner_id").First(&site).Error
		if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && !automationOwnerAllowed(caller, site.OwnerID) {
			return errs.New(errs.CodeNotFound, "error.notFound", "本机站点不存在")
		}
		return err
	}
	return nil
}

func workflowStepError(index int, err error) error {
	base := errs.From(err)
	return errs.New(base.Code, base.I18nKey, fmt.Sprintf("步骤 %d：%s", index+1, base.Message))
}

func (c *Cron) authorizeWorkflow(ctx context.Context, caller rbac.Caller, t model.CronTask) error {
	if !rbac.Match(caller.PermSet, "workflow:write") || !automationNodeAllowed(caller, t.NodeID) ||
		(t.OwnerID != caller.UserID && !t.Shared && !rbac.Match(caller.PermSet, rbac.Wildcard)) {
		return errs.ErrForbidden
	}
	steps, err := workflowSteps(t)
	if err != nil {
		return err
	}
	for i, step := range steps {
		if err := c.authorizeWorkflowStep(ctx, caller, step, false); err != nil {
			return workflowStepError(i, err)
		}
	}
	return nil
}

func (c *Cron) SetWorkflowEnabled(ctx context.Context, id uint, enabled bool) (dto.Workflow, error) {
	caller, err := automationCaller(ctx, "workflow:write")
	if err != nil {
		return dto.Workflow{}, err
	}
	previous, err := c.workflowByID(ctx, caller, id)
	if err != nil {
		return dto.Workflow{}, err
	}
	if !workflowCanEdit(caller, previous) {
		return dto.Workflow{}, automationNotFound(true)
	}
	if enabled {
		if err := validateRunAt(previous, time.Now()); err != nil {
			return dto.Workflow{}, err
		}
		owner, err := c.currentAutomationCaller(ctx, previous.OwnerID)
		if err != nil {
			return dto.Workflow{}, err
		}
		if err := c.authorizeWorkflow(ctx, owner, previous); err != nil {
			return dto.Workflow{}, err
		}
	}
	t := previous
	t.Enabled = enabled
	if err := c.updateAutomation(ctx, previous, &t); err != nil {
		return dto.Workflow{}, err
	}
	return c.workflowView(ctx, caller, t)
}

func (c *Cron) DeleteWorkflow(ctx context.Context, id uint) error {
	caller, err := automationCaller(ctx, "workflow:write")
	if err != nil {
		return err
	}
	t, err := c.workflowByID(ctx, caller, id)
	if err != nil {
		return err
	}
	if !workflowCanEdit(caller, t) {
		return automationNotFound(true)
	}
	return c.deleteAutomation(ctx, t)
}

func (c *Cron) RunWorkflow(ctx context.Context, id uint) (*model.CronTaskLog, error) {
	caller, err := automationCaller(ctx, "workflow:write")
	if err != nil {
		return nil, err
	}
	t, err := c.workflowByID(ctx, caller, id)
	if err != nil {
		return nil, err
	}
	if !t.Enabled {
		return nil, scheduleBadRequest("请先启用工作流")
	}
	if err := c.authorizeWorkflow(ctx, caller, t); err != nil {
		return nil, err
	}
	return c.runAutomationNow(caller, t)
}

func workflowInitialSteps(steps []dto.WorkflowStep) (string, error) {
	runs := make([]dto.WorkflowStepRun, len(steps))
	for i, step := range steps {
		step.Command, step.Prompt = "", ""
		runs[i] = dto.WorkflowStepRun{Index: i, Step: step, Status: "pending"}
	}
	b, err := json.Marshal(runs)
	return string(b), err
}

func (c *Cron) CancelWorkflowRun(ctx context.Context, workflowID, runID uint) error {
	caller, err := automationCaller(ctx, "workflow:write")
	if err != nil {
		return err
	}
	if _, err := c.workflowByID(ctx, caller, workflowID); err != nil {
		return err
	}
	var row model.CronTaskLog
	err = c.db.WithContext(ctx).Where("id = ? AND task_id = ? AND workflow = ?", runID, workflowID, true).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && !canManageWorkflowRun(caller, row) {
		return automationNotFound(true)
	}
	if err != nil {
		return err
	}
	if cancel, active := c.workflowCancels.Load(runID); active && row.EndAt == nil {
		cancel.(context.CancelFunc)()
	}
	return nil
}

func canManageWorkflowRun(caller rbac.Caller, row model.CronTaskLog) bool {
	return row.ActorID == caller.UserID || rbac.Match(caller.PermSet, rbac.Wildcard)
}

func (c *Cron) WorkflowRuns(ctx context.Context, id uint, page, size int) (dto.PageResp[dto.WorkflowRun], error) {
	caller, err := automationCaller(ctx, "workflow:read")
	if err != nil {
		return dto.PageResp[dto.WorkflowRun]{}, err
	}
	t, err := c.workflowByID(ctx, caller, id)
	if err != nil {
		return dto.PageResp[dto.WorkflowRun]{}, err
	}
	if _, err := c.workflowView(ctx, caller, t); err != nil {
		return dto.PageResp[dto.WorkflowRun]{}, err
	}
	q := automationNodes(c.db.WithContext(ctx).Model(&model.CronTaskLog{}).Where("task_id = ? AND workflow = ?", id, true), caller, "node_id")
	rows, total, err := automationRunRows(q, page, size)
	if err != nil {
		return dto.PageResp[dto.WorkflowRun]{}, err
	}
	items := make([]dto.WorkflowRun, 0, len(rows))
	for _, row := range rows {
		steps := make([]dto.WorkflowStepRun, 0)
		if row.Steps != "" {
			if err := json.Unmarshal([]byte(row.Steps), &steps); err != nil {
				return dto.PageResp[dto.WorkflowRun]{}, err
			}
		}
		entry := automationLogItem(row)
		for i := range steps {
			stepRun := &steps[i]
			if c.authorizeWorkflowStep(ctx, caller, stepRun.Step, true) != nil {
				stepRun.Step = dto.WorkflowStep{Type: stepRun.Step.Type}
				stepRun.Output, stepRun.Error, stepRun.ExitCode, entry.Output = "", "", nil, ""
			}
			if (stepRun.Step.Type == workflowCommand || stepRun.Step.Type == workflowAI) && !canManageWorkflowRun(caller, row) {
				stepRun.Output, stepRun.Error, stepRun.ExitCode = "", "", nil
			}
			if row.EndAt != nil {
				switch stepRun.Status {
				case "pending":
					stepRun.Status = "skipped"
				case TaskRunning:
					stepRun.Status = entry.Status
					stepRun.EndAt = row.EndAt
				}
			}
		}
		_, active := c.workflowCancels.Load(row.ID)
		canCancel := entry.Status == TaskRunning && active && canManageWorkflowRun(caller, row) && rbac.Match(caller.PermSet, "workflow:write")
		items = append(items, dto.WorkflowRun{CronTaskLogItem: entry, ActorID: row.ActorID, CanCancel: canCancel, Steps: steps})
	}
	return dto.NewPageResp(total, items), nil
}

func (c *Cron) executeWorkflow(ctx context.Context, t model.CronTask, row model.CronTaskLog) (string, error) {
	var steps []dto.WorkflowStepRun
	if err := json.Unmarshal([]byte(row.Steps), &steps); err != nil {
		return "", err
	}
	configured, err := workflowSteps(t)
	if err != nil || len(configured) != len(steps) {
		return "", fmt.Errorf("工作流快照与配置不一致")
	}
	for i, step := range configured {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		stepRun := &steps[i]
		start := time.Now()
		stepRun.StartAt, stepRun.Status = &start, TaskRunning
		if err := c.saveWorkflowSteps(row.ID, steps); err != nil {
			return "", err
		}
		var previous *dto.WorkflowStepRun
		if step.UsePreviousOutput && i > 0 {
			previous = &steps[i-1]
		}
		output, err := c.performWorkflowStep(ctx, t, row.ActorID, step, stepRun, previous)
		end := time.Now()
		stepRun.EndAt, stepRun.Status, stepRun.Output = &end, TaskSuccess, truncText(maskSensitive(output), 4096)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil {
			stepRun.Status, stepRun.Error = TaskFailed, truncText(maskSensitive(err.Error()), 4096)
			if c.ctx.Err() != nil {
				stepRun.Status = "interrupted"
			} else if errors.Is(err, context.Canceled) {
				stepRun.Status = TaskCanceled
			}
		}
		if saveErr := c.saveWorkflowSteps(row.ID, steps); saveErr != nil {
			return "", saveErr
		}
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", fmt.Errorf("步骤 %d 执行失败", i+1)
		}
	}
	return fmt.Sprintf("%d 个步骤执行完成", len(steps)), nil
}

func (c *Cron) saveWorkflowSteps(runID uint, steps []dto.WorkflowStepRun) error {
	b, err := json.Marshal(steps)
	if err != nil {
		return err
	}
	return c.db.Model(&model.CronTaskLog{}).Where("id = ? AND workflow = ?", runID, true).UpdateColumn("steps", string(b)).Error
}

func (c *Cron) performWorkflowStep(ctx context.Context, t model.CronTask, actorID uint, step dto.WorkflowStep, run *dto.WorkflowStepRun, previous *dto.WorkflowStepRun) (string, error) {
	caller, err := c.currentAutomationCaller(ctx, actorID)
	if err != nil {
		return "", err
	}
	if _, err := c.workflowByID(ctx, caller, t.ID); err != nil {
		return "", err
	}
	if !rbac.Match(caller.PermSet, "workflow:write") {
		return "", errs.ErrForbidden
	}
	if err := c.authorizeWorkflowStep(ctx, caller, step, false); err != nil {
		return "", err
	}
	if step.Type != workflowNodeCheck && step.Type != workflowAI && c.Security != nil && c.Security.DangerLockEnabled() {
		return "", errs.New(errs.CodeForbidden, "error.dangerLock", "危险操作锁定已开启，步骤未执行")
	}
	switch step.Type {
	case workflowNodeCheck:
		node, err := c.nodes.ByID(step.NodeID)
		if err != nil {
			return "", err
		}
		probe, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		metrics, err := agentclient.GetJSON[dto.SystemOverview](agentclient.New(node.BaseURL, node.Token), probe, "/agent/v1/sysinfo/overview")
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s 在线，CPU %.1f%%，内存 %.1f%%", node.Name, metrics.CPU.UsagePercent, metrics.Memory.UsagePercent), nil
	case workflowDBBackup:
		if c.DBSvc == nil {
			return "", fmt.Errorf("数据库服务未就绪")
		}
		backup, err := c.DBSvc.CreateBackup(ctx, step.DatabaseID)
		return workflowBackupResult(backup, err)
	case workflowSiteBackup:
		if c.SiteBk == nil {
			return "", fmt.Errorf("站点备份服务未就绪")
		}
		backup, err := c.SiteBk.Backup(ctx, step.SiteName)
		return workflowBackupResult(backup, err)
	case workflowNotify:
		if c.Notif == nil {
			return "", fmt.Errorf("通知服务未就绪")
		}
		if err := c.Notif.Send("info", step.Title, step.Message); err != nil {
			return "", err
		}
		return "站内通知已发送", nil
	case workflowCommand:
		result, err := c.executeWorkflowCommand(ctx, step)
		if err != nil {
			return "", err
		}
		run.ExitCode = &result.ExitCode
		if result.TimedOut {
			return result.Output, fmt.Errorf("命令执行超时")
		}
		if result.ExitCode != 0 {
			return result.Output, fmt.Errorf("命令返回非零退出码")
		}
		return result.Output, nil
	case workflowAI:
		var data string
		if previous != nil {
			if err := c.authorizeWorkflowStep(ctx, caller, previous.Step, true); err != nil {
				return "", err
			}
			data = previous.Output
		}
		provider, err := c.workflowAIProvider(step)
		if err != nil {
			return "", err
		}
		return c.AI.executeWorkflowAI(rbac.WithCaller(ctx, caller), step, provider, data)
	default:
		return "", scheduleBadRequest("工作流步骤类型不受支持")
	}
}

func workflowBackupResult(backup map[string]any, err error) (string, error) {
	if err != nil {
		return "", err
	}
	file, ok := backup["file"].(string)
	if !ok || file == "" {
		return "", fmt.Errorf("备份服务未返回备份文件")
	}
	return "备份完成：" + file, nil
}

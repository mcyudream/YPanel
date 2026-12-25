// TaskService 统一任务中心：耗时操作（商店安装/卸载、镜像拉取等）异步执行并记录日志，
// 前端任务中心页与调用方（安装向导）均可按任务 ID 轮询日志与状态。
//
// 日志行统一格式（YdLogViewer 解析）：
//
//	2006-01-02 15:04:05 [INFO] 消息
//	2006-01-02 15:04:05 [ERROR] 消息
package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/shared/errs"
)

// 任务状态 / 类型常量。
const (
	TaskRunning  = "running"
	TaskSuccess  = "success"
	TaskFailed   = "failed"
	TaskCanceled = "canceled"

	TaskStoreInstall   = "store-install"
	TaskStoreUninstall = "store-uninstall"
	TaskImagePull      = "image-pull"
	TaskDockerInstall  = "docker-install"
	TaskDockerMirror   = "docker-mirror"

	// M65 耗时操作任务化（证书/面板更新/数据库/镜像/工具安装等）。
	TaskCertIssue    = "cert-issue"
	TaskCertRenew    = "cert-renew"
	TaskAcmeRegister = "acme-register"
	TaskPanelUpgrade = "panel-upgrade"
	TaskDBBackup     = "db-backup"
	TaskDBRestore    = "db-restore"
	TaskDBExecPull   = "db-exec-pull"
	TaskImageBuild   = "image-build"
	TaskImageSave    = "image-save"
	TaskImageLoad    = "image-load"
	TaskFtpInstall   = "ftp-install"
	TaskF2bInstall   = "fail2ban-install"
	TaskDiskRestore  = "diskguard-restore"
	TaskStoreSync    = "store-sync"
)

// TaskService 任务服务。
type TaskService struct {
	db        *gorm.DB
	mu        sync.Mutex // 日志追加串行化（SQLite 单写）
	projectMu sync.Mutex // 应用部署和镜像更新共用任务创建锁
	runningMu sync.Mutex
	running   map[uint]context.CancelFunc
}

// StartProjectTask 同节点、同 Compose 项目的部署与镜像更新互斥。
func (s *TaskService) StartProjectTask(typ, title, node, project string, timeout time.Duration, run func(context.Context, TaskLogf) error) (*model.AppTask, error) {
	s.projectMu.Lock()
	defer s.projectMu.Unlock()
	ref := normalizeNodeID(node) + ":" + project
	var n int64
	if err := s.db.Model(&model.AppTask{}).
		Where("type IN ? AND status = ? AND (ref = ? OR ref = ?)", []string{TaskStoreInstall, TaskStoreUninstall, composeUpdateManual, composeUpdateAuto}, TaskRunning, ref, project).
		Count(&n).Error; err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, errs.Wrapc(errs.CodeConflict, "该项目正在部署或更新，请在任务日志中查看进度")
	}
	return s.StartTask(typ, title, ref, timeout, run)
}

// NewTaskService 创建。
func NewTaskService(db *gorm.DB) *TaskService {
	return &TaskService{db: db, running: make(map[uint]context.CancelFunc)}
}

// TaskLogf 任务日志写入器（并发安全，追加到任务的 log_text）。
type TaskLogf func(level, format string, args ...any)

// NewProgressLogger 节流进度写入器：距上次输出不足 minInterval、或内容与上次完全相同时静默。
// 用于下载/拉取类每秒可能多次触发的重复性进度（任务中心前端 2s 轮询日志，无需更密）；
// 里程碑类日志直接用 logf，不走节流。
func NewProgressLogger(logf TaskLogf, minInterval time.Duration) func(format string, args ...any) {
	var mu sync.Mutex
	var last time.Time
	var lastMsg string
	return func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		mu.Lock()
		defer mu.Unlock()
		if msg == lastMsg || time.Since(last) < minInterval {
			return
		}
		last, lastMsg = time.Now(), msg
		logf("info", "%s", msg)
	}
}

// HasRunning 防重查询：types 中任一类型存在 ref 相同的运行中任务（如同一实例的备份/恢复互斥、
// 同域名签发单飞）。低频路径，非原子——竞态窗口可接受（SQLite 单写，任务创建串行化）。
func (s *TaskService) HasRunning(types []string, ref string) bool {
	var n int64
	_ = s.db.Model(&model.AppTask{}).
		Where("type IN ? AND ref = ? AND status = ?", types, ref, TaskRunning).
		Count(&n).Error
	return n > 0
}

// StartTask 创建任务并异步执行（ctx 独立于请求：协程用 Background + 超时由任务自身控制）。
// 返回任务记录（running）。run 的返回值决定 success/failed。
func (s *TaskService) StartTask(typ, title, ref string, timeout time.Duration, run func(ctx context.Context, logf TaskLogf) error) (*model.AppTask, error) {
	row := &model.AppTask{Type: typ, Title: title, Ref: ref, Status: TaskRunning}
	if err := s.db.Create(row).Error; err != nil {
		return nil, err
	}
	taskID := row.ID
	ctx, cancel := context.WithCancel(context.Background())
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(context.Background(), timeout)
	}
	s.runningMu.Lock()
	s.running[taskID] = cancel
	s.runningMu.Unlock()
	go func() {
		defer func() {
			cancel()
			s.runningMu.Lock()
			delete(s.running, taskID)
			s.runningMu.Unlock()
		}()
		logf := s.logfFor(taskID)
		err := run(ctx, logf)
		updates := map[string]any{}
		if ctx.Err() == context.Canceled {
			updates["status"] = TaskCanceled
			updates["error"] = "任务已取消"
			_ = s.appendRaw(taskID, "\n"+taskTime()+" [INFO] 任务已取消\n")
		} else if err != nil {
			updates["status"] = TaskFailed
			updates["error"] = truncStr(err.Error(), 2000)
			_ = s.appendRaw(taskID, "\n"+taskTime()+" [ERROR] "+truncStr(err.Error(), 500)+"\n")
		} else {
			updates["status"] = TaskSuccess
		}
		_ = s.db.Model(&model.AppTask{}).Where("id = ?", taskID).Updates(updates).Error
	}()
	return row, nil
}

// Cancel 请求取消运行中的任务。具体操作是否能立即停止取决于任务内部是否响应 context。
func (s *TaskService) Cancel(id uint) error {
	var row model.AppTask
	if err := s.db.First(&row, id).Error; err != nil {
		return errs.New(errs.CodeNotFound, "error.taskNotFound", "任务不存在")
	}
	if row.Status != TaskRunning {
		return errs.Wrap(errs.ErrBadRequest, "任务已结束，无法取消")
	}
	s.runningMu.Lock()
	cancel, ok := s.running[id]
	s.runningMu.Unlock()
	if !ok {
		return errs.Wrapc(errs.CodeConflict, "任务正在结束，请稍后查看任务状态")
	}
	cancel()
	return nil
}

func (s *TaskService) logfFor(taskID uint) TaskLogf {
	return func(level, format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		_ = s.appendRaw(taskID, taskTime()+" ["+strings.ToUpper(level)+"] "+strings.TrimRight(msg, "\n")+"\n")
	}
}

func taskTime() string { return time.Now().Format("2006-01-02 15:04:05") }

// appendRaw 追加原始日志（|| 拼接避免读改写竞态）。
func (s *TaskService) appendRaw(taskID uint, chunk string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.Model(&model.AppTask{}).Where("id = ?", taskID).
		Update("log_text", gorm.Expr("COALESCE(log_text, '') || ?", chunk)).Error
}

// List 任务分页列表（不含日志正文）。
func (s *TaskService) List(typ, status string, page, pageSize int) (map[string]any, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 200 {
		pageSize = 20
	}
	q := s.db.Model(&model.AppTask{}).Omit("log_text", "error")
	if typ != "" {
		q = q.Where("type = ?", typ)
	}
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, err
	}
	rows := []model.AppTask{}
	if err := q.Order("id desc").Offset((page - 1) * pageSize).Limit(pageSize).Find(&rows).Error; err != nil {
		return nil, err
	}
	return map[string]any{"total": total, "page": page, "pageSize": pageSize, "items": rows}, nil
}

// Get 任务详情（含日志）。
func (s *TaskService) Get(id uint) (*model.AppTask, error) {
	var row model.AppTask
	if err := s.db.First(&row, id).Error; err != nil {
		return nil, errs.New(errs.CodeNotFound, "error.taskNotFound", "任务不存在")
	}
	return &row, nil
}

// Delete 删除任务记录（运行中拒绝）。
func (s *TaskService) Delete(id uint) error {
	var row model.AppTask
	if err := s.db.First(&row, id).Error; err != nil {
		return errs.New(errs.CodeNotFound, "error.taskNotFound", "任务不存在")
	}
	if row.Status == TaskRunning {
		return errs.Wrap(errs.ErrBadRequest, "任务运行中，不可删除")
	}
	return s.db.Delete(&model.AppTask{}, id).Error
}

// Clear 清理已结束任务。
func (s *TaskService) Clear() (int64, error) {
	res := s.db.Where("status <> ?", TaskRunning).Delete(&model.AppTask{})
	return res.RowsAffected, res.Error
}

// RunningCount 运行中任务数（供概览等处展示）。
func (s *TaskService) RunningCount() int64 {
	var n int64
	_ = s.db.Model(&model.AppTask{}).Where("status = ?", TaskRunning).Count(&n).Error
	return n
}

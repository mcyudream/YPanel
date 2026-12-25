package service

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	_ "time/tzdata" // 面板单二进制在缺少系统时区库的镜像中也能解析 IANA 时区。

	"github.com/robfig/cron/v3"
	"gorm.io/gorm"

	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/shared/dto"
	"github.com/ypanel/shared/errs"
)

const (
	scheduleManual = "manual"
	scheduleCron   = "cron"
	scheduleOnce   = "once"
	scheduleIdle   = "idle"

	scheduleWaiting   = "waiting"
	scheduleTriggered = "triggered"
	scheduleMissed    = "missed"
	scheduleBusy      = "busy"
	scheduleOffline   = "offline"
	scheduleNoSamples = "no_samples"
	scheduleObserving = "observing"
	scheduleDisabled  = "disabled"
	maxIdleMinutes    = 1440
	maxIdleSampleGap  = 90 * time.Second
)

func scheduleBadRequest(message string) error {
	return errs.New(errs.CodeBadRequest, "error.badRequest", message)
}

func scheduleSpec(t model.CronTask) dto.ScheduleSpec {
	spec := dto.ScheduleSpec{
		Kind: t.ScheduleKind, Cron: t.Cron, TimeZone: t.ScheduleZone,
		IdleCPU: t.IdleCPU, IdleMemory: t.IdleMemory, IdleMinutes: t.IdleMinutes,
	}
	if spec.Kind == "" {
		spec.Kind = scheduleCron
	}
	if t.RunAt != nil {
		at := *t.RunAt
		if loc, err := time.LoadLocation(t.ScheduleZone); t.ScheduleZone != "" && err == nil {
			at = at.In(loc)
		}
		spec.RunAt = at.Format(time.RFC3339Nano)
	}
	return spec
}

func scheduleLocation(zone string) (*time.Location, error) {
	if zone == "" {
		return time.Local, nil
	}
	loc, err := time.LoadLocation(zone)
	if err != nil || len(zone) > 64 {
		return nil, scheduleBadRequest("时区无效，请使用 IANA 时区，例如 Asia/Shanghai")
	}
	return loc, nil
}

func cronExpression(expression, zone string) string {
	if zone != "" {
		return "CRON_TZ=" + zone + " " + expression
	}
	return expression
}

func setSchedule(t *model.CronTask, spec dto.ScheduleSpec) error {
	kind := spec.Kind
	if kind == "" {
		kind = scheduleCron
	}
	zone := strings.TrimSpace(spec.TimeZone)
	var expression string
	var runAt *time.Time
	var cpu, mem float64
	var minutes int
	switch kind {
	case scheduleManual:
		zone = ""
	case scheduleCron:
		expression = strings.TrimSpace(spec.Cron)
		inlineZone := strings.HasPrefix(expression, "TZ=") || strings.HasPrefix(expression, "CRON_TZ=")
		if len(expression) > 256 || zone != "" && inlineZone {
			return scheduleBadRequest("Cron 表达式过长或重复指定时区")
		}
		if _, err := scheduleLocation(zone); err != nil {
			return err
		}
		// robfig/cron 解析内联时区时要求该字段之后至少有一个空格。
		if inlineZone && !strings.Contains(expression, " ") {
			return scheduleBadRequest("Cron 表达式缺少时间字段")
		}
		if _, err := cron.ParseStandard(cronExpression(expression, zone)); err != nil {
			return scheduleBadRequest("Cron 表达式无效：" + err.Error())
		}
	case scheduleOnce:
		loc, err := scheduleLocation(zone)
		if err != nil {
			return err
		}
		if zone == "" {
			zone = loc.String()
		}
		at, err := parseScheduleTime(strings.TrimSpace(spec.RunAt), loc)
		if err != nil {
			return err
		}
		utc := at.UTC()
		runAt = &utc
	case scheduleIdle:
		zone = ""
		cpu, mem, minutes = spec.IdleCPU, spec.IdleMemory, spec.IdleMinutes
		if !validIdleLimit(cpu) || !validIdleLimit(mem) || minutes < 1 || minutes > maxIdleMinutes {
			return scheduleBadRequest("闲时阈值需在 0 到 100 之间，持续时间需为 1 到 1440 分钟")
		}
	default:
		return scheduleBadRequest("未知触发方式")
	}
	changed := kind != t.ScheduleKind || expression != t.Cron || zone != t.ScheduleZone ||
		cpu != t.IdleCPU || mem != t.IdleMemory || minutes != t.IdleMinutes || !sameScheduleTime(runAt, t.RunAt)
	t.ScheduleKind, t.ScheduleZone, t.Cron, t.RunAt = kind, zone, expression, runAt
	t.IdleCPU, t.IdleMemory, t.IdleMinutes = cpu, mem, minutes
	if changed {
		t.ScheduleStatus, t.IdleFiredAt = scheduleWaiting, nil
	}
	return nil
}

func parseScheduleTime(value string, loc *time.Location) (time.Time, error) {
	if at, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return at, nil
	}
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02T15:04:05"} {
		at, err := time.ParseInLocation(layout, value, loc)
		if err == nil && at.Format(layout) == value {
			// 夏令时回拨的重复墙钟时间需要显式 UTC 偏移，避免选错那一小时。
			before, after := at.Add(-24*time.Hour), at.Add(24*time.Hour)
			_, offsetBefore := before.Zone()
			_, offsetAfter := after.Zone()
			shift := time.Duration(offsetBefore-offsetAfter) * time.Second
			if shift > 0 && (at.Add(shift).Format(layout) == value || at.Add(-shift).Format(layout) == value) {
				return time.Time{}, scheduleBadRequest("该本地时间因夏令时重复，请输入带 UTC 偏移的时间")
			}
			return at, nil
		}
	}
	return time.Time{}, scheduleBadRequest("执行时间无效，请检查日期、时间和时区")
}

func sameScheduleTime(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == right
	}
	return left.Equal(*right)
}

func validIdleLimit(value float64) bool {
	return !math.IsNaN(value) && value >= 0 && value <= 100
}

func validateRunAt(t model.CronTask, now time.Time) error {
	if t.ScheduleKind == scheduleOnce && t.ScheduleStatus == scheduleWaiting && (t.RunAt == nil || !t.RunAt.After(now)) {
		return scheduleBadRequest("一次性定时需要选择未来的执行时间")
	}
	return nil
}

// scheduleView 读取周期触发器的实际下次时间，手动触发不消费一次性计划。
func (c *Cron) scheduleView(t model.CronTask) (string, *time.Time) {
	if !t.Enabled {
		return scheduleDisabled, nil
	}
	status := t.ScheduleStatus
	if status == "" {
		status = scheduleWaiting
	}
	switch t.ScheduleKind {
	case scheduleManual:
		return scheduleManual, nil
	case scheduleOnce:
		if status == scheduleWaiting {
			return status, t.RunAt
		}
	case "", scheduleCron:
		c.mu.Lock()
		defer c.mu.Unlock()
		if entry, ok := c.entries[t.ID]; ok && c.inner != nil {
			if next := c.inner.Entry(entry.id).Next; !next.IsZero() {
				return scheduleWaiting, &next
			}
		}
	}
	return status, nil
}

func (c *Cron) pollScheduled(now time.Time) error {
	var tasks []model.CronTask
	if err := c.db.Where("enabled = ? AND (schedule_kind = ? OR (schedule_kind = ? AND schedule_status = ? AND run_at <= ?))",
		true, scheduleIdle, scheduleOnce, scheduleWaiting, now.UTC()).Find(&tasks).Error; err != nil {
		return err
	}
	// 同一个节点共享历史查询，窗口由该节点最长的闲时时长决定。
	windows := make(map[string]time.Duration)
	for _, t := range tasks {
		if t.ScheduleKind == scheduleIdle {
			node := cronTargetNode(t)
			minutes := min(max(t.IdleMinutes, 1), maxIdleMinutes)
			windows[node] = max(windows[node], time.Duration(minutes)*time.Minute)
		}
	}
	samples := make(map[string]idleSamples, len(windows))
	var failures []error
	for _, t := range tasks {
		if t.ScheduleKind == scheduleOnce {
			var err error
			if t.RunAt == nil {
				continue
			}
			if !t.RunAt.After(c.startedAt) {
				err = c.markScheduleMissed(t, now)
			} else {
				_, err = c.queueRun(t.ID, scheduleOnce, 0, t.ScheduleVersion, now)
			}
			if err != nil && !errors.Is(err, errScheduleBusy) {
				failures = append(failures, err)
			}
			continue
		}
		node := cronTargetNode(t)
		data, ok := samples[node]
		if !ok {
			data = c.readIdleSamples(node, windows[node], now)
			samples[node] = data
			if data.err != nil {
				failures = append(failures, data.err)
			}
		}
		if err := c.pollIdle(t, data, now); err != nil && !errors.Is(err, errScheduleBusy) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func scheduleRow(q *gorm.DB, t model.CronTask) *gorm.DB {
	return q.Model(&model.CronTask{}).Where("id = ? AND schedule_version = ?", t.ID, t.ScheduleVersion)
}

func (c *Cron) markScheduleMissed(t model.CronTask, now time.Time) error {
	return c.db.Transaction(func(tx *gorm.DB) error {
		res := scheduleRow(tx, t).Where("enabled = ? AND schedule_status = ?", true, scheduleWaiting).
			UpdateColumn("schedule_status", scheduleMissed)
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		return tx.Create(&model.CronTaskLog{
			TaskID: t.ID, TaskName: t.Name, NodeID: cronTargetNode(t), ActorID: t.OwnerID,
			Workflow: t.Type == workflowTask, Trigger: scheduleOnce, StartAt: *t.RunAt, EndAt: &now,
			Status: scheduleMissed, Output: "面板停机期间错过计划触发",
		}).Error
	})
}

type idleSamples struct {
	online bool
	rows   []model.MetricRecord // 最新采样在前。
	err    error
}

func (c *Cron) readIdleSamples(node string, window time.Duration, now time.Time) idleSamples {
	if node != "local" {
		var row model.Node
		err := c.db.Select("last_seen_at").First(&row, "id = ?", node).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return idleSamples{}
		}
		if err != nil {
			return idleSamples{err: err}
		}
		if now.Sub(row.LastSeenAt) >= onlineWindow {
			return idleSamples{}
		}
	}
	since, until := now.Add(-window-maxIdleSampleGap).UTC(), now.UTC()
	// 先用时间索引缩小范围，再按实际时刻比较带不同时区偏移的旧采样。
	query := c.db.Where("at > ? AND at < ?", since.Add(-24*time.Hour), until.Add(24*time.Hour)).
		Where("julianday(at) > julianday(?) AND julianday(at) <= julianday(?)", since, until)
	if node == "local" {
		query = query.Where("node_id IN ?", []string{"", "local"})
	} else {
		query = query.Where("node_id = ?", node)
	}
	data := idleSamples{online: true}
	data.err = query.Select("at", "cpu", "mem").Order("julianday(at) DESC, id DESC").
		Limit(int(window/time.Minute) + 4).Find(&data.rows).Error
	return data
}

func evaluateIdle(t model.CronTask, data idleSamples, now time.Time) (status string, ready, rearm bool) {
	if data.err != nil {
		return scheduleNoSamples, false, false
	}
	if !data.online {
		return scheduleOffline, false, false
	}
	if len(data.rows) == 0 || now.Sub(data.rows[0].At) > maxIdleSampleGap {
		return scheduleNoSamples, false, false
	}
	latest := data.rows[0].At
	previous := latest
	window := time.Duration(t.IdleMinutes) * time.Minute
	latched := t.IdleFiredAt != nil
	if latched {
		for _, row := range data.rows {
			if !row.At.After(*t.IdleFiredAt) {
				break
			}
			if validIdleLimit(row.Cpu) && validIdleLimit(row.Mem) && (row.Cpu > t.IdleCPU || row.Mem > t.IdleMemory) {
				rearm = true
				break
			}
		}
	}
	for _, r := range data.rows {
		if previous.Sub(r.At) > maxIdleSampleGap {
			break
		}
		if !validIdleLimit(r.Cpu) || !validIdleLimit(r.Mem) {
			return scheduleNoSamples, false, rearm
		}
		if r.Cpu > t.IdleCPU || r.Mem > t.IdleMemory {
			if r.At.Equal(latest) {
				return scheduleBusy, false, rearm
			}
			break
		}
		previous = r.At
	}
	if latched && !rearm {
		return scheduleTriggered, false, false
	}
	if latest.Sub(previous) < window {
		return scheduleObserving, false, rearm
	}
	return scheduleObserving, true, rearm
}

func (c *Cron) pollIdle(t model.CronTask, data idleSamples, now time.Time) error {
	status, ready, rearm := evaluateIdle(t, data, now)
	if rearm || t.ScheduleStatus != status {
		values := map[string]any{"schedule_status": status}
		if rearm {
			values["idle_fired_at"] = nil
		}
		q := scheduleRow(c.db, t)
		if t.IdleFiredAt == nil {
			q = q.Where("idle_fired_at IS NULL")
		} else {
			q = q.Where("idle_fired_at = ?", t.IdleFiredAt)
		}
		res := q.UpdateColumns(values)
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
	}
	if ready {
		_, err := c.queueRun(t.ID, scheduleIdle, 0, t.ScheduleVersion, now)
		if err != nil {
			return fmt.Errorf("闲时任务 %d: %w", t.ID, err)
		}
	}
	return nil
}

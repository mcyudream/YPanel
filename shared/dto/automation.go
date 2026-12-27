package dto

import "time"

// ScheduleSpec 计划任务与工作流共用的触发条件。
type ScheduleSpec struct {
	Kind        string  `json:"kind"` // manual / cron / once / idle
	Cron        string  `json:"cron,omitempty"`
	RunAt       string  `json:"runAt,omitempty"` // RFC3339 或指定时区的本地时间
	TimeZone    string  `json:"timeZone,omitempty"`
	IdleCPU     float64 `json:"idleCpu"`
	IdleMemory  float64 `json:"idleMemory"`
	IdleMinutes int     `json:"idleMinutes,omitempty"`
}

type WorkflowStep struct {
	Type              string `json:"type"`
	NodeID            string `json:"nodeId,omitempty"`
	DatabaseID        uint   `json:"databaseId,omitempty"`
	SiteName          string `json:"siteName,omitempty"`
	Title             string `json:"title,omitempty"`
	Message           string `json:"message,omitempty"`
	Command           string `json:"command,omitempty"`
	TimeoutSecs       int    `json:"timeoutSecs,omitempty"`
	ProviderID        uint   `json:"providerId,omitempty"`
	Model             string `json:"model,omitempty"`
	Prompt            string `json:"prompt,omitempty"`
	UsePreviousOutput bool   `json:"usePreviousOutput,omitempty"`
}

type WorkflowSaveReq struct {
	Name     string         `json:"name" binding:"required,max=64"`
	NodeID   string         `json:"nodeId"`
	Schedule ScheduleSpec   `json:"schedule"`
	Steps    []WorkflowStep `json:"steps"`
	Enabled  bool           `json:"enabled"`
	Shared   bool           `json:"shared"`
	DraftID  string         `json:"draftId,omitempty"`
}

type Workflow struct {
	WorkflowSaveReq
	ID             uint       `json:"id"`
	OwnerID        uint       `json:"ownerId"`
	CanEdit        bool       `json:"canEdit"`
	ScheduleStatus string     `json:"scheduleStatus"`
	NextRunAt      *time.Time `json:"nextRunAt,omitempty"`
	LastRunAt      *time.Time `json:"lastRunAt"`
	LastSuccess    *bool      `json:"lastSuccess"`
}

type WorkflowStepRun struct {
	Index    int          `json:"index"`
	Step     WorkflowStep `json:"step"`
	Status   string       `json:"status"`
	Output   string       `json:"output,omitempty"`
	Error    string       `json:"error,omitempty"`
	ExitCode *int         `json:"exitCode,omitempty"`
	StartAt  *time.Time   `json:"startAt,omitempty"`
	EndAt    *time.Time   `json:"endAt,omitempty"`
}

type WorkflowRun struct {
	CronTaskLogItem
	ActorID   uint              `json:"actorId"`
	CanCancel bool              `json:"canCancel"`
	Steps     []WorkflowStepRun `json:"steps"`
}

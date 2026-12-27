package service

import (
	"context"
	"fmt"

	"github.com/ypanel/shared/dto"
)

func automationScheduleSchema(workflow bool) map[string]any {
	kinds := []string{scheduleCron, scheduleOnce, scheduleIdle}
	if workflow {
		kinds = append(kinds, scheduleManual)
	}
	return schObj(map[string]any{
		"kind":        schEnum("周期、指定时间执行一次、闲时触发或仅手动", kinds...),
		"cron":        schStr("周期触发的五段 Cron 表达式"),
		"runAt":       schStr("一次性执行时间，优先使用含 UTC 偏移的 RFC3339"),
		"timeZone":    schStr("IANA 时区，如 Asia/Shanghai，省略时使用面板服务器时区"),
		"idleCpu":     map[string]any{"type": "number", "description": "闲时 CPU 使用率上限（0 到 100）"},
		"idleMemory":  map[string]any{"type": "number", "description": "闲时内存使用率上限（0 到 100）"},
		"idleMinutes": schInt("连续满足闲时阈值的分钟数"),
	}, "kind")
}

func (s *AIService) aiToolsWorkflows() []aiToolDef {
	return []aiToolDef{
		{
			Name: "draft_workflow", Module: aiModWorkflows, Risk: aiRiskRead,
			Desc: "把用户请求转换为可编辑的面板级工作流草稿。用户会在结果卡片核对步骤、目标和触发条件，再手动保存或启用。支持依次执行节点检查、数据库或本机站点备份、站内通知、命令和 AI 指令。使用已查询的资源 ID，时间有歧义时先确认。",
			Parameters: schObj(map[string]any{
				"name":     schStr("工作流名称"),
				"node":     schStr("调度节点 ID。闲时触发使用该节点的监控指标，默认 local"),
				"schedule": automationScheduleSchema(true),
				"steps": schArr("按执行顺序提供 1 到 12 个操作", schObj(map[string]any{
					"type":              schEnum("步骤类型", workflowNodeCheck, workflowDBBackup, workflowSiteBackup, workflowNotify, workflowCommand, workflowAI),
					"nodeId":            schStr("节点检查、命令或 AI 查询的目标节点 ID，省略时使用调度节点"),
					"databaseId":        schInt("数据库备份使用的纳管实例 ID"),
					"siteName":          schStr("站点备份使用的本机站点名称"),
					"title":             schStr("通知标题"),
					"message":           schStr("通知内容"),
					"command":           schStr("command 步骤执行的 Shell 命令或脚本"),
					"timeoutSecs":       schInt("命令超时秒数，默认 300"),
					"prompt":            schStr("ai_instruction 步骤执行的自然语言指令，可使用只读面板工具"),
					"usePreviousOutput": map[string]any{"type": "boolean", "description": "把紧邻前一步的输出作为 AI 的参考数据，第一步不可使用"},
				}, "type")),
			}, "name", "steps"),
			Fn: func(ctx context.Context, input string) (string, error) {
				ident, ok := ctx.Value(aiRunContextKey{}).(aiRunIdentity)
				if !ok || ident.UserID == 0 || ident.ConversationID == 0 || s.cron == nil {
					return "", fmt.Errorf("请在已登录的面板对话中创建工作流草稿")
				}
				p, err := parseToolArgs[struct {
					dto.WorkflowSaveReq
					Node string `json:"node"`
				}](input)
				if err != nil {
					return "", err
				}
				p.NodeID = p.Node
				var cfg AIChatSettings
				for i := range p.Steps {
					step := &p.Steps[i]
					if step.Type != workflowAI {
						continue
					}
					if cfg.ProviderID == 0 {
						cfg = s.AIChatDefaults(ctx)
						if run, ok := s.runs.Load(ident.ConversationID); ok {
							cfg = run.(*chatRun).settings
						}
						if cfg.ProviderID == 0 || cfg.Model == "" {
							provider, err := s.aiChatProvider(cfg)
							if err != nil {
								return "", err
							}
							cfg.ProviderID, cfg.Model = provider.ID, provider.Model
						}
					}
					step.ProviderID, step.Model = cfg.ProviderID, cfg.Model
				}
				draft, err := s.cron.DraftWorkflow(ctx, p.WorkflowSaveReq)
				if err != nil {
					return "", err
				}
				return toolOut(map[string]any{"workflowDraft": draft})
			},
		},
		{
			Name: "list_workflows", Module: aiModWorkflows, Risk: aiRiskRead,
			Desc:       "查询当前账号可见的全局工作流、触发条件和最近运行状态。可提供 page，默认第一页。",
			Parameters: schObj(map[string]any{"page": schInt("页码，从 1 开始")}),
			Fn: func(ctx context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					Page int `json:"page"`
				}](input)
				if err != nil {
					return "", err
				}
				out, err := s.cron.ListWorkflows(ctx, min(max(p.Page, 1), 10000), 25)
				if err != nil {
					return "", err
				}
				return toolOut(out)
			},
		},
		{
			Name: "cancel_workflow_run", Module: aiModWorkflows, Risk: aiRiskWrite,
			Desc:       "取消当前账号发起的工作流运行。使用 get_workflow_runs 返回的 run ID 和工作流 ID。已完成步骤保留。",
			Parameters: schObj(map[string]any{"id": schInt("工作流 ID"), "runId": schInt("运行记录 ID")}, "id", "runId"),
			Fn: func(ctx context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					ID    uint `json:"id"`
					RunID uint `json:"runId"`
				}](input)
				if err != nil {
					return "", err
				}
				if err := s.cron.CancelWorkflowRun(ctx, p.ID, p.RunID); err != nil {
					return "", err
				}
				return toolOut(map[string]any{"id": p.ID, "runId": p.RunID})
			},
		},
		{
			Name: "get_workflow_runs", Module: aiModWorkflows, Risk: aiRiskRead,
			Desc:       "查询指定工作流最近的运行记录、各步骤结果和失败原因。使用 list_workflows 返回的工作流 ID。",
			Parameters: schObj(map[string]any{"id": schInt("工作流 ID"), "page": schInt("页码，从 1 开始")}, "id"),
			Fn: func(ctx context.Context, input string) (string, error) {
				p, err := parseToolArgs[struct {
					ID   uint `json:"id"`
					Page int  `json:"page"`
				}](input)
				if err != nil {
					return "", err
				}
				out, err := s.cron.WorkflowRuns(ctx, p.ID, min(max(p.Page, 1), 10000), 10)
				if err != nil {
					return "", err
				}
				return toolOut(out)
			},
		},
	}
}

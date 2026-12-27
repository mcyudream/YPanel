package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/ypanel/core/internal/agentclient"
	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/core/internal/rbac"
	"github.com/ypanel/shared/dto"
	"github.com/ypanel/shared/errs"
)

func (c *Cron) executeWorkflowCommand(ctx context.Context, step dto.WorkflowStep) (*dto.ExecResp, error) {
	node, err := c.nodes.ByID(step.NodeID)
	if err != nil {
		return nil, err
	}
	// The agent returns an exit status after terminating the process group.
	ctx, cancel := context.WithTimeout(ctx, time.Duration(step.TimeoutSecs)*time.Second+10*time.Second)
	defer cancel()
	return agentclient.DoJSON[dto.ExecReq, dto.ExecResp](agentclient.New(node.BaseURL, node.Token), ctx,
		http.MethodPost, "/agent/v1/exec", &dto.ExecReq{Command: step.Command, TimeoutSecs: step.TimeoutSecs})
}

func (c *Cron) workflowAIProvider(step dto.WorkflowStep) (*model.AIProvider, error) {
	if c.AI == nil {
		return nil, fmt.Errorf("AI 服务未就绪")
	}
	provider, err := c.AI.ProviderByID(step.ProviderID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, scheduleBadRequest("供应商已不可用，请为工作流重新选择模型")
	}
	if err != nil {
		return nil, err
	}
	if step.Model != strings.TrimSpace(provider.Model) {
		found := false
		for model := range strings.SplitSeq(provider.Models, ",") {
			if strings.TrimSpace(model) == step.Model {
				found = true
				break
			}
		}
		if !found {
			return nil, scheduleBadRequest("模型已不可用，请为工作流重新选择模型")
		}
	}
	provider.Model = step.Model
	return provider, nil
}

type workflowAIContextKey struct{}

type workflowAIContext struct {
	nodeID         string
	previousOutput string
}

func (s *AIService) executeWorkflowAI(ctx context.Context, step dto.WorkflowStep, provider *model.AIProvider, previousOutput string) (string, error) {
	caller, err := automationCaller(ctx, "ai:use")
	if err != nil || !automationNodeAllowed(caller, step.NodeID) {
		return "", errs.ErrForbidden
	}
	caller.AllNodes = false
	caller.NodeSet = map[string]struct{}{step.NodeID: {}}
	ctx = rbac.WithCaller(ctx, caller)
	ctx = context.WithValue(ctx, workflowAIContextKey{}, workflowAIContext{nodeID: step.NodeID, previousOutput: previousOutput})
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cfg := defaultAISettings()
	cfg.Memory, cfg.Knowledge, cfg.AutoCompact = false, false, false
	var output string
	capture := func(event any) {
		if frame, ok := event.(map[string]string); ok && frame["content"] != "" {
			output = frame["content"]
		}
	}
	err = s.RunAgentChat(ctx, capture, func() {}, provider, []ChatMessage{{Role: "user", Content: step.Prompt}}, "", "", aiModeReadOnly, 10, cfg)
	return output, err
}

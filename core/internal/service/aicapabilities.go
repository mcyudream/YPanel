package service

import (
	"encoding/json"
	"fmt"

	"github.com/ypanel/core/internal/model"
)

const (
	aiMinContext      = 2048
	aiMaxContext      = 2_000_000
	aiFallbackContext = 32768 // capability unknown: do not assume a provider can accept a long context
)

func validateAIModelCapabilities(raw string) error {
	if raw == "" {
		return nil
	}
	if len(raw) > 256000 {
		return errWrapAI("模型能力配置过大")
	}
	var models map[string]AIModelCapabilities
	if err := json.Unmarshal([]byte(raw), &models); err != nil {
		return errWrapAI("模型能力需为以模型名称为键的 JSON 对象")
	}
	if models == nil {
		return errWrapAI("模型能力不能为空对象以外的值")
	}
	for name, c := range models {
		if c.MaxTokensField != "" && c.MaxTokensField != "max_tokens" && c.MaxTokensField != "max_completion_tokens" {
			return errWrapAI("maxTokensField 仅支持 max_tokens / max_completion_tokens")
		}
		if name == "" || c.ContextLimit < 0 || c.ContextLimit > aiMaxContext || (c.ContextLimit > 0 && c.ContextLimit < aiMinContext) ||
			c.MaxOutputTokens < 0 ||
			(c.ContextLimit > 0 && c.MaxOutputTokens >= c.ContextLimit) {
			return errWrapAI(fmt.Sprintf("模型 %s 的能力预算无效", name))
		}
	}
	return nil
}

// resolveAIChatBudget derives run-time values without changing stored preferences.
// Positive window values from old clients/records remain manual, even 32768.
func resolveAIChatBudget(cfg AIChatSettings, capability AIModelCapabilities) (AIChatSettings, error) {
	if cfg.ContextLimit == 0 {
		cfg.ContextLimit = aiFallbackContext
		if capability.ContextLimit >= aiMinContext && capability.ContextLimit <= aiMaxContext {
			cfg.ContextLimit = capability.ContextLimit
		}
		cfg.MaxOutputTokens = min(cfg.MaxOutputTokens, cfg.ContextLimit-128)
		if capability.MaxOutputTokens > 0 {
			cfg.MaxOutputTokens = min(cfg.MaxOutputTokens, capability.MaxOutputTokens)
		}
	} else {
		if capability.ContextLimit > 0 && cfg.ContextLimit > capability.ContextLimit {
			return AIChatSettings{}, errWrapAI("会话窗口超过已配置的模型上限，请调整会话设置")
		}
		if capability.MaxOutputTokens > 0 && cfg.MaxOutputTokens > capability.MaxOutputTokens {
			return AIChatSettings{}, errWrapAI("输出预算超过已配置的模型上限")
		}
	}
	return cfg, nil
}

func (s *AIService) aiChatProvider(cfg AIChatSettings) (*model.AIProvider, error) {
	var provider *model.AIProvider
	var err error
	if cfg.ProviderID > 0 {
		provider, err = s.ProviderByID(cfg.ProviderID)
	} else {
		provider, err = s.DefaultProvider()
	}
	if err != nil {
		return nil, err
	}
	if cfg.Model != "" {
		provider.Model = cfg.Model
	}
	return provider, nil
}
func filterAISettingsTools(defs []aiToolDef, c AIChatSettings, p *model.AIProvider) []aiToolDef {
	cap := modelCapabilities(p)
	if !c.Tools || (cap.Tools != nil && !*cap.Tools) {
		return nil
	}
	out := defs[:0]
	for _, d := range defs {
		if !c.Memory && d.Name == "save_memory" {
			continue
		}
		if !c.Knowledge && d.Name == "read_knowledge" {
			continue
		}
		out = append(out, d)
	}
	return out
}

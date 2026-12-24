import type { ChatSettings } from '@/api/modules/aiChat'
import { maxChatWindow, minChatWindow } from './aiContextWindow'

export function localChatDefaultsKey(userId: number) {
  return Number.isSafeInteger(userId) && userId > 0 ? `ypanel.ai-chat.defaults.v1.${userId}` : undefined
}

function integer(value: unknown, min: number, max: number): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= min && value <= max
}

// Browser storage is untrusted. Validate the known fields and do not carry
// credentials, provider configuration, or unrelated properties into a draft.
export function validateLocalChatDefaults(value: unknown): ChatSettings | undefined {
  if (!value || typeof value !== 'object') {
    return
  }
  const {
    providerId,
    model,
    mode,
    maxRounds,
    contextLimit,
    maxOutputTokens,
    autoCompact,
    compactThreshold,
    retainTurns,
    summaryProviderId,
    summaryModel,
    systemPrompt,
    temperature,
    skills,
    memory,
    knowledge,
    tools,
  } = value as Partial<Record<keyof ChatSettings, unknown>>
  if (
    !integer(providerId, 0, Number.MAX_SAFE_INTEGER) || typeof model !== 'string' || !!providerId !== !!model.trim()
    || !integer(summaryProviderId, 0, Number.MAX_SAFE_INTEGER) || typeof summaryModel !== 'string' || !!summaryProviderId !== !!summaryModel.trim()
    || (mode !== 'read_only' && mode !== 'confirm' && mode !== 'auto_edit' && mode !== 'full')
    || !integer(maxRounds, 10, 500) || (contextLimit !== 0 && !integer(contextLimit, minChatWindow, maxChatWindow))
    || !integer(maxOutputTokens, 128, maxChatWindow - 1) || (contextLimit > 0 && maxOutputTokens >= contextLimit)
    || typeof autoCompact !== 'boolean' || typeof compactThreshold !== 'number'
    || !Number.isFinite(compactThreshold) || compactThreshold < 0.5 || compactThreshold > 0.95
    || !integer(retainTurns, 1, 20) || typeof systemPrompt !== 'string' || new TextEncoder().encode(systemPrompt).length > 32000
    || (temperature !== undefined && (typeof temperature !== 'number' || !Number.isFinite(temperature) || temperature < 0 || temperature > 2))
    || !Array.isArray(skills) || skills.length > 30 || !skills.every(skill => typeof skill === 'string')
    || typeof memory !== 'boolean' || typeof knowledge !== 'boolean' || typeof tools !== 'boolean'
  ) {
    return
  }
  return {
    providerId,
    model: model.trim(),
    mode,
    maxRounds,
    contextLimit,
    maxOutputTokens,
    autoCompact,
    compactThreshold,
    retainTurns,
    summaryProviderId,
    summaryModel: summaryModel.trim(),
    systemPrompt,
    temperature,
    skills: [...skills],
    memory,
    knowledge,
    tools,
  }
}

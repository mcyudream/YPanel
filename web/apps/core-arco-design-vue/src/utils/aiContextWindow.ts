import type { AIProvider } from '@/api/modules/ai'
import type { ChatSettings } from '@/api/modules/aiChat'

export const minChatWindow = 2048
export const maxChatWindow = 2_000_000
export const fallbackChatWindow = 32768
export const chatWindowShortcuts = [
  { label: '256K', value: 262_144 },
  { label: '1M', value: 1_000_000 },
] as const

interface ChatModelCapabilities {
  vision?: boolean
  temperature?: boolean
  contextLimit?: number
  maxOutputTokens?: number
}

export function chatModelCapabilities(providers: AIProvider[], settings: Pick<ChatSettings, 'providerId' | 'model'>): ChatModelCapabilities {
  const provider = settings.providerId
    ? providers.find(p => p.id === settings.providerId)
    : providers.find(p => p.isDefault) ?? providers[0]
  try {
    const models: Record<string, ChatModelCapabilities> = JSON.parse(provider?.capabilities || '{}')
    return (provider && models?.[settings.model || provider.model]) || {}
  }
  catch {
    return {}
  }
}

// Preview only: the backend resolves and enforces the budget when starting a run.
export function chatWindowPreview(settings: Pick<ChatSettings, 'contextLimit' | 'maxOutputTokens'>, capabilities: ChatModelCapabilities) {
  const declared = capabilities.contextLimit ?? 0
  const modelLimit = Number.isInteger(declared) && declared >= minChatWindow && declared <= maxChatWindow ? declared : 0
  const outputCap = capabilities.maxOutputTokens ?? 0
  const modelOutput = Number.isInteger(outputCap) && outputCap > 0 ? outputCap : 0
  const automatic = settings.contextLimit === 0
  const limit = automatic ? modelLimit || fallbackChatWindow : settings.contextLimit
  const output = automatic ? Math.min(settings.maxOutputTokens, limit - 128, modelOutput || Infinity) : settings.maxOutputTokens
  return { limit, output, modelLimit, modelOutput, automatic }
}

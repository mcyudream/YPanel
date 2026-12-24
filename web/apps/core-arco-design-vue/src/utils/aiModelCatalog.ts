import type { AIProvider } from '@/api/modules/ai'
import type { ChatSettings } from '@/api/modules/aiChat'

export function providerModels(provider: AIProvider) {
  const models = (provider.models ?? '').split(',').map(model => model.trim()).filter(Boolean)
  const preferred = provider.model?.trim() ?? ''
  return [...new Set(preferred && !models.includes(preferred) ? [preferred, ...models] : models)]
}

export function hasChatModel(providers: AIProvider[], selection: Pick<ChatSettings, 'providerId' | 'model'>) {
  const provider = providers.find(p => p.id === selection.providerId)
  return !!provider && providerModels(provider).includes(selection.model)
}

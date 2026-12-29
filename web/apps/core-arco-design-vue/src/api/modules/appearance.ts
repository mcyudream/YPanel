import api, { rawApi } from '../index'

export type AppearanceTheme = 'default' | 'light' | 'dark' | 'system'
export type BackgroundKind = 'default' | 'color' | 'gradient' | 'preset' | 'upload' | 'url'

export interface AppearanceBackground {
  kind: BackgroundKind
  color?: string
  endColor?: string
  angle?: number
  value?: string
  fit?: 'cover' | 'contain'
}

export interface AppearanceSettings {
  theme: AppearanceTheme
  accent: string
  background: AppearanceBackground
  opacity: { bar: number, sidebar: number, panel: number, window: number }
  glass: boolean
  tabbar: boolean
  cssEnabled: boolean
  customCSS: string
}

export interface AppearanceProfile {
  settings: AppearanceSettings
  revision: number
  imageVersion: string
}

function options(token: string, signal: AbortSignal) {
  return { signal, headers: { Authorization: `Bearer ${token}` } }
}

export default {
  async get(token: string, signal: AbortSignal): Promise<AppearanceProfile> {
    const res = await api.get('api/v1/auth/appearance', { ...options(token, signal), silent: true })
    return res.data
  },
  async save(token: string, signal: AbortSignal, settings: AppearanceSettings, revision: number, image?: File): Promise<AppearanceProfile> {
    const form = new FormData()
    form.set('appearance', JSON.stringify({ settings, revision }))
    if (image) {
      form.set('image', image, 'background')
    }
    const res = await api.put('api/v1/auth/appearance', form, { ...options(token, signal), silent: true })
    return res.data
  },
  async image(token: string, signal: AbortSignal, version: string): Promise<Blob> {
    const res = await rawApi.get<Blob>(`api/v1/auth/appearance/image/${encodeURIComponent(version)}`, {
      ...options(token, signal),
      responseType: 'blob',
    })
    if (!['image/png', 'image/jpeg', 'image/webp'].includes(res.data.type)) {
      throw new Error('Unexpected appearance image response')
    }
    return res.data
  },
}

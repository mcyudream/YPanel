import type { AppearanceBackground, AppearanceSettings } from '@/api/modules/appearance'
import { hexToOklchChannels } from '@yudream/yudream-webos-core'
import { wallpapers } from '@/views/desktop/wallpapers'

export function defaultAppearance(): AppearanceSettings {
  return {
    theme: 'default',
    accent: '',
    background: { kind: 'default' },
    opacity: { bar: 100, sidebar: 100, panel: 100, window: 100 },
    glass: false,
    tabbar: false,
    cssEnabled: false,
    customCSS: '',
  }
}

export function copyAppearance(settings: AppearanceSettings): AppearanceSettings {
  return { ...settings, background: { ...settings.background }, opacity: { ...settings.opacity } }
}

export const appearanceColor = /^#[0-9a-f]{6}$/i
export const appearanceImageLimit = 8 * 1024 * 1024
export const appearanceCSSLimit = 32 * 1024

export function appearanceImageLink(value: string | undefined) {
  if (!value || value.length > 2048 || value.includes('\\')) {
    return ''
  }
  try {
    const url = new URL(value)
    if (['https:', 'http:'].includes(url.protocol) && !url.username && !url.password) {
      return url.href
    }
  }
  catch {
    return ''
  }
  return ''
}

export function appearanceBackdrop(background: AppearanceBackground, uploadedURL?: string) {
  let color: string | undefined
  let image: string | undefined
  if (background.kind === 'color' || background.kind === 'gradient') {
    if (background.color && appearanceColor.test(background.color)) {
      color = background.color
      if (background.kind === 'gradient' && background.endColor && appearanceColor.test(background.endColor)) {
        color = `linear-gradient(${background.angle ?? 0}deg, ${color}, ${background.endColor})`
      }
    }
  }
  else if (background.kind === 'preset') {
    image = wallpapers.find(item => item.id === background.value)?.src
  }
  else if (background.kind === 'url') {
    image = appearanceImageLink(background.value)
  }
  else if (background.kind === 'upload') {
    image = uploadedURL
  }
  return { color, image, fit: background.fit ?? 'cover' }
}

export function appearanceAccent(hex: string) {
  if (!appearanceColor.test(hex)) {
    return null
  }
  const linear = [1, 3, 5].map((offset) => {
    const channel = Number.parseInt(hex.slice(offset, offset + 2), 16) / 255
    return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4
  })
  const luminance = 0.2126 * linear[0] + 0.7152 * linear[1] + 0.0722 * linear[2]
  return { color: hexToOklchChannels(hex), foreground: luminance > 0.179 ? '0 0 0' : '1 0 0' }
}

export function appearanceRecoveryLink(enable: boolean) {
  const url = new URL(window.location.href)
  if (enable) {
    url.searchParams.set('appearance', 'default')
  }
  else {
    url.searchParams.delete('appearance')
  }
  return url.href
}

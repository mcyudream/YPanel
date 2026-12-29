import { useWebOS } from '@yudream/yudream-webos-vue'
import { useAppearanceStore } from '@/store/modules/appearance'
import { appearanceAccent } from '@/utils/appearance'
import '@/assets/styles/appearance.css'

export function useAppearanceRuntime() {
  const appearance = useAppearanceStore()
  const appSettings = useAppSettingsStore()
  const account = useAppAccountStore()
  const route = useRoute()
  const os = useWebOS()
  const root = document.documentElement

  watch([() => appearance.active.theme, () => route.name === 'desktop', () => account.isLogin], ([preference, desktop]) => {
    const theme = preference === 'default' ? (desktop ? 'system' : 'light') : preference
    os.settings.mode = theme
    appSettings.setColorScheme(theme === 'system' ? '' : theme)
  }, { immediate: true, flush: 'sync' })

  // WebOS also sets the inline color-scheme when it mounts. Keep it in sync on return to classic.
  watch(() => appSettings.currentColorScheme, (scheme) => {
    root.style.colorScheme = scheme ?? ''
  }, { immediate: true })

  watch(() => appearance.tabbar, (show) => {
    appSettings.settings.topbar.tabbar = show
  }, { immediate: true })

  watch(() => appearance.active, (settings) => {
    const accent = appearanceAccent(settings.accent)
    root.toggleAttribute('data-yd-accent', accent !== null)
    root.style.setProperty('--yd-accent-channels', accent?.color ?? '')
    root.style.setProperty('--yd-accent-foreground', accent?.foreground ?? '')
    root.toggleAttribute('data-yd-glass', settings.glass)
    for (const [surface, opacity] of Object.entries(settings.opacity)) {
      root.style.setProperty(`--yd-${surface}-level`, `${opacity}%`)
      root.toggleAttribute(`data-yd-${surface}-opacity`, opacity !== 100)
    }
  }, { immediate: true })

  let stylesheet: HTMLStyleElement | undefined
  watch(() => appearance.active.cssEnabled ? appearance.active.customCSS : '', (css) => {
    if (!css) {
      stylesheet?.remove()
      stylesheet = undefined
      return
    }
    if (!stylesheet) {
      stylesheet = document.createElement('style')
      stylesheet.setAttribute('data-yd-custom-css', '')
      document.head.append(stylesheet)
    }
    stylesheet.textContent = css
  }, { immediate: true })

  onScopeDispose(() => stylesheet?.remove())
}

import type { AppearanceSettings } from '@/api/modules/appearance'
import { useI18n } from 'vue-i18n'
import { useAppearanceStore } from '@/store/modules/appearance'

export function useAppearanceShortcuts() {
  const appearance = useAppearanceStore()
  const { t } = useI18n()

  async function update(changes: Partial<Pick<AppearanceSettings, 'tabbar' | 'theme'>>) {
    try {
      return await appearance.update(changes)
    }
    catch (err) {
      const conflict = (err as { code?: number }).code === 1003
      if (conflict) {
        await appearance.reload()
      }
      useFaToast().error(t(conflict ? 'appearance.conflict' : 'appearance.saveFailed'))
      return false
    }
  }

  return { update }
}

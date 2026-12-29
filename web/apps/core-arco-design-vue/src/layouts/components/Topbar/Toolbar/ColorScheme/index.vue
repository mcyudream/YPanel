<script setup lang="ts">
import { useAppearanceShortcuts } from '@/composables/useAppearanceShortcuts'
import { useAppearanceStore } from '@/store/modules/appearance'

defineOptions({
  name: 'ToolbarColorScheme',
})

const props = defineProps<{ local?: boolean }>()

const appSettingsStore = useAppSettingsStore()
const appearance = useAppearanceStore()
const { update } = useAppearanceShortcuts()

function toggleColorScheme(event: MouseEvent) {
  const theme = appSettingsStore.currentColorScheme === 'dark' ? 'light' : 'dark'
  if (props.local) {
    appSettingsStore.setColorScheme(theme)
    return
  }
  if (!document.startViewTransition || window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
    void update({ theme })
    return
  }
  const target = event.target as HTMLElement
  const { left, top, width, height } = target.getBoundingClientRect()
  const x = left + width / 2
  const y = top + height / 2
  const endRadius = Math.hypot(
    Math.max(x, innerWidth - x),
    Math.max(y, innerHeight - y),
  )
  const ratioX = (100 * x) / innerWidth
  const ratioY = (100 * y) / innerHeight
  const referR = Math.hypot(innerWidth, innerHeight) / Math.SQRT2
  const ratioR = (100 * endRadius) / referR
  const transition = document.startViewTransition(async () => {
    await update({ theme })
    await nextTick()
  })
  transition.ready.then(() => {
    const clipPath = [
      `circle(0% at ${ratioX}% ${ratioY}%)`,
      `circle(${ratioR}% at ${ratioX}% ${ratioY}%)`,
    ]
    document.documentElement.animate(
      {
        clipPath: appSettingsStore.currentColorScheme === 'light' ? clipPath : clipPath.toReversed(),
      },
      {
        duration: 500,
        easing: 'ease-in-out',
        fill: 'both',
        pseudoElement: appSettingsStore.currentColorScheme === 'light' ? '::view-transition-new(root)' : '::view-transition-old(root)',
      },
    )
  }).catch(() => {})
}
</script>

<template>
  <FaButton variant="ghost" size="icon-sm" :disabled="appearance.recovery || (!local && !appearance.ready)" :aria-label="$t('appearance.themeLabel')" @click="toggleColorScheme">
    <FaIcon
      :name="{
        light: 'i-ri:sun-line',
        dark: 'i-ri:moon-line',
      }[appSettingsStore.currentColorScheme!]" class="size-4"
    />
  </FaButton>
</template>

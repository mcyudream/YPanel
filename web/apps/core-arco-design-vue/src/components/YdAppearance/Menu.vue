<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useAppearanceShortcuts } from '@/composables/useAppearanceShortcuts'
import { useAppearanceStore } from '@/store/modules/appearance'

const props = defineProps<{ desktop?: boolean }>()
const emit = defineEmits<{ open: [] }>()
const { t } = useI18n()
const appearance = useAppearanceStore()
const appSettings = useAppSettingsStore()
const { update } = useAppearanceShortcuts()

const items = computed(() => {
  const disabled = !appearance.ready || appearance.recovery
  const dark = appSettings.currentColorScheme === 'dark'
  const toggle = props.desktop
    ? { label: t(dark ? 'appearance.theme.light' : 'appearance.theme.dark'), icon: dark ? 'i-lucide:sun' : 'i-lucide:moon', disabled, handle: () => update({ theme: dark ? 'light' : 'dark' }) }
    : { label: t(appearance.tabbar ? 'appearance.hideTabbar' : 'appearance.showTabbar'), icon: 'i-lucide:panels-top-left', disabled, handle: () => update({ tabbar: !appearance.tabbar }) }
  return [[{ label: t('appearance.title'), icon: 'i-lucide:palette', handle: () => emit('open') }, toggle]]
})
</script>

<template>
  <FaDropdown :items="items" align="end">
    <FaButton type="button" variant="ghost" size="icon-sm" :class="{ 'size-6!': desktop }" :aria-label="t('appearance.title')" :title="t('appearance.title')">
      <FaIcon name="i-lucide:palette" class="size-4" />
    </FaButton>
  </FaDropdown>
</template>

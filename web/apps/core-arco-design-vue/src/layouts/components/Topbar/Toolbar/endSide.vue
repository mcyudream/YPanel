<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useSlots } from '@/slots'
import { useFileEditorStore } from '@/store/modules/fileEditor'
import eventBus from '@/utils/eventBus'
import Tools from './tools.vue'

defineOptions({
  name: 'ToolbarRightSide',
})

const { auth } = useAppAuth()
const { t } = useI18n()
const shortcuts = computed(() => [[
  { label: t('components.ydAiChat.assistantTitle'), icon: 'i-ri:sparkling-2-line', handle: () => eventBus.emit('global-ai-open') },
  ...(auth(['file:read', 'terminal:access']) ? [{ label: t('components.ydQuickDock.label'), icon: 'i-lucide:folder-tree', handle: () => useFileEditorStore().openWorkspace() }] : []),
]])
</script>

<template>
  <div class="flex items-center">
    <Tools mode="right-side" />
    <FaDropdown :items="shortcuts" align="end">
      <FaButton class="yd-workspace-shortcuts" variant="ghost" size="icon-sm" :aria-label="t('layout.workspaceShortcuts')" :title="t('layout.workspaceShortcuts')">
        <FaIcon name="i-lucide:panel-right-open" />
      </FaButton>
    </FaDropdown>
    <Component :is="useSlots('toolbar-end')" />
  </div>
</template>

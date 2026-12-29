<script setup lang="ts">
import { YwSettingsApp } from '@yudream/yudream-webos-arco'
import AppearanceEditor from '@/components/YdAppearance/Editor.vue'

const active = ref<'appearance' | 'desktop'>('appearance')
const desktopSections = ['dock', 'about'] as const
</script>

<template>
  <div class="text-foreground flex flex-col h-full min-h-0 min-w-0">
    <div class="px-4 py-2 border-b bg-background flex flex-wrap gap-1">
      <FaButton type="button" size="sm" :variant="active === 'appearance' ? 'secondary' : 'ghost'" :aria-pressed="active === 'appearance'" @click="active = 'appearance'">
        <FaIcon name="i-lucide:palette" class="size-4" />{{ $t('appearance.title') }}
      </FaButton>
      <FaButton type="button" size="sm" :variant="active === 'desktop' ? 'secondary' : 'ghost'" :aria-pressed="active === 'desktop'" @click="active = 'desktop'">
        <FaIcon name="i-lucide:layout-grid" class="size-4" />{{ $t('appearance.desktopSettings') }}
      </FaButton>
    </div>
    <AppearanceEditor v-if="active === 'appearance'" in-window />
    <YwSettingsApp v-else :sections="[...desktopSections]" class="flex-1 min-h-0" />
  </div>
</template>

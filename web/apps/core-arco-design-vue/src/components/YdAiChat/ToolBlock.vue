<script setup lang="ts">
import type { ChatSegment } from '@/api/modules/aiChat'
import { useI18n } from 'vue-i18n'
import { describeTool } from './toolDisplay'
import ToolResult from './ToolResult.vue'

const props = defineProps<{ calls: ChatSegment[] }>()
const emit = defineEmits<{ inspect: [index: number] }>()
const { locale } = useI18n()
const zh = computed(() => locale.value.startsWith('zh'))
const grouped = computed(() => props.calls.length > 1)
const expanded = ref(false)
const visible = computed(() => props.calls.flatMap((seg, i) => {
  if (!expanded.value && props.calls.length > 3 && i > 0 && i < props.calls.length - 2) {
    return []
  }
  return [{ seg, i, meta: describeTool(seg, zh.value) }]
}))
</script>

<template>
  <section class="tool-block text-xs border border-border/75 rounded-xl bg-background min-w-0 w-full overflow-hidden">
    <div v-for="{ seg, i, meta } in visible" :key="i" class="px-3 py-2.5 border-b min-w-0 last:border-b-0">
      <button type="button" class="tool-head text-left flex gap-2 w-full cursor-pointer items-center" :title="$t('aiAssistant.toolDetails')" @click="emit('inspect', i)">
        <FaIcon :name="meta.icon" class="text-sm text-blue-500 shrink-0" />
        <span class="flex flex-1 flex-wrap gap-x-2 gap-y-0.5 min-w-0 items-center">
          <span v-if="(!i || !grouped) && !seg.source" class="text-[13px] font-medium">{{ meta.label }}<span v-if="grouped" class="text-muted-foreground ml-1">× {{ calls.length }}</span></span>
          <span v-if="meta.node" class="text-[11px] text-blue-600 px-1.5 py-0.5 rounded-md bg-blue-500/8 max-w-full truncate dark:text-blue-300" :title="seg.nodeId">{{ meta.node }}</span>
          <span v-if="seg.source" class="text-[13px] font-medium truncate" :title="seg.source">{{ seg.source }}</span>
          <span v-if="meta.target" class="text-[11px] text-muted-foreground font-mono truncate" :title="meta.target">{{ meta.target }}</span>
        </span>
        <span :data-tone="meta.tone" class="text-[11px] flex shrink-0 gap-1 items-center" role="status">
          <FaIcon :name="seg.done ? meta.tone === 'good' ? 'i-lucide:check' : 'i-lucide:circle-alert' : seg.status === 'waiting' ? 'i-lucide:clock' : 'i-lucide:loader-circle'" :class="!seg.done && seg.status !== 'waiting' ? 'animate-spin' : ''" />
          {{ meta.state }}
        </span>
        <span v-if="seg.durationMs" class="tool-time text-[11px] text-muted-foreground tabular-nums">{{ seg.durationMs < 1000 ? `${seg.durationMs}ms` : `${(seg.durationMs / 1000).toFixed(1)}s` }}</span>
        <FaIcon name="i-lucide:chevron-right" class="text-muted-foreground shrink-0" />
      </button>
      <ToolResult :seg="seg" class="mt-2" />
    </div>
    <div v-if="calls.length > 3" class="px-2 py-1 flex justify-between">
      <FaButton size="sm" variant="ghost" @click="expanded = !expanded">
        {{ expanded ? (zh ? '收起' : 'Less') : (zh ? `另有 ${calls.length - 3} 次调用` : `Show ${calls.length - 3} more`) }}
      </FaButton>
      <FaButton size="sm" variant="ghost" @click="emit('inspect', calls.length - 1)">
        {{ $t('aiAssistant.compare') }}
      </FaButton>
    </div>
  </section>
</template>

<style scoped>
.tool-block {
  container-type: inline-size;
}

.tool-head:hover {
  color: oklch(var(--primary));
}

@container (width < 400px) {
  .tool-time { display: none; }
}
</style>

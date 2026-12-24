<script setup lang="ts">
import type { Metric } from './toolResults'
import type { ChatSegment } from '@/api/modules/aiChat'
import { useI18n } from 'vue-i18n'
import Attachment from './Attachment.vue'
import ToolChart from './ToolChart.vue'
import { describeTool, phaseName } from './toolDisplay'
import ToolResult from './ToolResult.vue'
import { parse, success, toolData } from './toolResults'
import { useChatCopy } from './useChatCopy'

const props = defineProps<{ segments: ChatSegment[], index: number }>()
const emit = defineEmits<{ select: [i: number], drill: [path: string], close: [] }>()
const { locale } = useI18n()
const zh = computed(() => locale.value.startsWith('zh'))
const current = computed(() => props.segments[props.index])
const info = computed(() => describeTool(current.value, zh.value))
const phases = computed(() => {
  const { phases, progress } = current.value
  return (phases || (progress ? [progress.phase] : [])).map(p => phaseName(p, zh.value)).filter(Boolean)
})
const calls = computed(() => props.segments.flatMap((seg, i) => seg.type === 'tool' && seg.name !== 'ask_user' ? [{ i, seg, meta: describeTool(seg, zh.value) }] : []))
const comparison = computed(() => {
  const rows: Metric[] = []
  const spec = info.value
  if (!['disk', 'overview', 'trend'].includes(spec.kind)) {
    return undefined
  }
  const same = calls.value.filter(c => c.seg.name === current.value.name && success(c.seg))
  if (same.length < 2) {
    return undefined
  }
  for (const { seg, meta } of same.slice(-12)) {
    const result = toolData(seg, meta, zh.value)
    const label = [meta.node, meta.target].filter(Boolean).join(' · ') || meta.label
    if (spec.kind === 'disk') {
      const data = seg.view ?? parse(seg.output)
      if (data && typeof data === 'object' && 'total' in data && typeof data.total === 'number') {
        rows.push({ label, value: data.total, text: result.headline, tone: 'blue' })
      }
    }
    else if (spec.kind === 'overview') {
      for (const row of result.plot.rows.slice(0, 2)) {
        rows.push({ ...row, label: `${label} · ${row.label}` })
      }
    }
    else {
      const point = result.plot.trend?.at(-1)
      if (point) {
        for (const [key, i] of [['cpu', 0], ['mem', 1]] as const) {
          rows.push({ label: `${label} · ${result.badges[i].label}`, value: point[key], text: result.badges[i].value, tone: result.badges[i].tone })
        }
      }
    }
  }
  if (rows.length >= 2) {
    return { rows, max: spec.kind === 'disk' ? Math.max(1, ...rows.map(r => r.value ?? 0)) : 100 }
  }
  return undefined
})
const { copied, copy } = useChatCopy()
const rawParts = computed(() => [
  { key: 'output', label: 'components.ydAiChat.rawOutput', value: info.value.kind === 'private' ? undefined : current.value.output },
  { key: 'args', label: 'components.ydAiChat.args', value: current.value.args },
].flatMap(part => part.value ? [{ ...part, raw: part.value, pretty: JSON.stringify(parse(part.value), null, 2) || part.value }] : []))
</script>

<template>
  <div class="tool-inspector text-sm bg-background flex flex-col h-full min-h-0 min-w-0">
    <div class="px-4 py-2 border-b flex gap-2 items-center">
      <FaIcon :name="info.icon" class="text-blue-500" />
      <strong class="flex-1 truncate">{{ info.label }}</strong>
      <FaButton size="icon-sm" variant="ghost" :aria-label="$t('common.close')" @click="emit('close')">
        <FaIcon name="i-lucide:x" />
      </FaButton>
    </div>
    <div class="p-4 flex-1 min-h-0 overflow-auto space-y-4">
      <div v-if="calls.length > 1" class="flex flex-wrap gap-1 max-h-28 overflow-auto">
        <FaButton v-for="c in calls" :key="c.i" size="sm" class="text-xs max-w-full" :variant="c.i === index ? 'secondary' : 'ghost'" :aria-pressed="c.i === index" @click="emit('select', c.i)">
          <span class="rounded-full bg-current shrink-0 size-1.5" :data-tone="c.meta.tone" />
          <span class="truncate">{{ [c.seg.source || c.meta.label, c.meta.node, c.meta.target].filter(Boolean).join(' · ') }}</span>
        </FaButton>
      </div>
      <div v-if="comparison" class="space-y-1">
        <p class="text-xs font-medium">
          {{ $t('aiAssistant.compare') }}
        </p>
        <ToolChart :plot="comparison" />
      </div>
      <div :key="index" class="space-y-2">
        <div class="text-xs text-muted-foreground flex flex-wrap gap-2 break-all items-center">
          <span v-if="!phases.length || !current.done" :data-tone="info.tone">{{ info.state }}</span>
          <span v-if="current.durationMs">{{ current.durationMs }} ms</span>
          <span>{{ [info.node, current.source || current.module, current.name].filter(Boolean).join(' / ') }}</span>
          <span v-if="current.risk">{{ $t(`ai.tools.risk.${current.risk}`) }}</span>
          <span v-if="info.target" class="font-mono">{{ info.target }}</span>
        </div>
        <ol v-if="phases.length" class="text-xs text-muted-foreground flex flex-wrap gap-x-1.5 gap-y-1 items-center" :aria-label="$t('aiAssistant.toolDetails')">
          <li v-for="(phase, i) in phases" :key="i" class="flex gap-1.5 items-center" :data-tone="!current.done && i === phases.length - 1 ? 'blue' : undefined">
            <FaIcon v-if="i" name="i-lucide:chevron-right" class="text-muted-foreground" />
            {{ phase }}
          </li>
          <li v-if="current.done" class="flex gap-1.5 items-center" :data-tone="info.tone">
            <FaIcon name="i-lucide:chevron-right" class="text-muted-foreground" />
            {{ info.state }}
          </li>
        </ol>
        <ToolResult :seg="current" full @drill="emit('drill', $event)" />
      </div>
      <Attachment
        v-if="current.outputId && info.kind !== 'private'" :key="current.outputId"
        :attachment="{ id: current.outputId, name: `${current.name}.txt`, mime: 'text/plain', kind: 'document', size: 0 }"
        :label="zh ? '下载结果文件' : 'Download tool output'"
      />
      <details v-for="part in rawParts" :key="`${index}-${part.key}`" class="text-xs">
        <summary class="text-muted-foreground py-1 cursor-pointer">
          {{ $t(part.label) }}
        </summary>
        <div class="flex justify-end">
          <FaButton variant="ghost" size="icon-sm" :title="$t('common.copy')" @click="copy(part.raw, part.key)">
            <FaIcon :name="copied === part.key ? 'i-lucide:check' : 'i-lucide:copy'" />
          </FaButton>
        </div>
        <pre class="text-[11px] leading-relaxed p-2 rounded-lg bg-muted/40 max-h-72 whitespace-pre-wrap break-all overflow-auto">{{ part.pretty }}</pre>
      </details>
    </div>
  </div>
</template>

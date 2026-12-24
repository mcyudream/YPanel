<script setup lang="ts">
import type { ECharts } from 'echarts/core'
import type { Plot, Tone } from './toolResults'
import { useHtmlDark } from '@/composables/useHtmlDark'

const props = defineProps<{ plot: Plot }>()
const host = ref<HTMLElement>()
const painted = ref(false)
const dark = useHtmlDark()
let chart: ECharts | undefined
let resize: ResizeObserver | undefined
let visibility: IntersectionObserver | undefined
let visible = false
let version = 0
const height = computed(() => props.plot.trend ? 152 : props.plot.rows.length * 29)
const description = computed(() => props.plot.trend?.map(p => `${p.time}: CPU ${p.cpu ?? '—'}%, RAM ${p.mem ?? '—'}%`).join('; ') || props.plot.rows.map(r => `${r.label} ${r.text}`).join('; '))
function draw() {
  if (!chart || !host.value || !visible) {
    return
  }
  const { rows, trend, max } = props.plot
  const ink = dark.value ? '#cbd5e1' : '#475569'
  const grid = dark.value ? '#ffffff12' : '#64748b1a'
  const colors: Record<Tone, string> = { good: '#10b99a', warn: '#e89725', bad: '#ef5968', blue: '#4489ef', violet: '#9574e8', muted: '#94a3b8' }
  const width = host.value.clientWidth
  const left = Math.min(Math.floor(width * 0.29), 155)
  const right = Math.min(Math.max(52, ...rows.map(r => r.text.length * 6.4 + 10)), Math.floor(width * 0.43))
  chart.resize()
  chart.setOption({
    animation: false,
    textStyle: { fontFamily: 'inherit', fontSize: 11, color: ink },
    tooltip: { trigger: 'axis', renderMode: 'richText', confine: true, axisPointer: { type: 'line', lineStyle: { color: ink, opacity: 0.25 } },
    },
    ...(trend
      ? {
          grid: { left: 39, right: 10, top: 12, bottom: 26 },
          xAxis: { type: 'category', data: trend.map(p => p.time), boundaryGap: false, axisTick: { show: false }, axisLine: { show: false }, axisLabel: { color: ink, fontSize: 10, hideOverlap: true, formatter: (s: string) => s.match(/T(\d\d:\d\d)/)?.[1] ?? s },
          },
          yAxis: { min: 0, max: 100, interval: 25, type: 'value', axisLabel: { color: ink, fontSize: 10, formatter: '{value}%' }, splitLine: { lineStyle: { color: grid } },
          },
          series: (['cpu', 'mem'] as const).map((key, i) => ({
            type: 'line',
            name: i ? 'RAM' : 'CPU',
            showSymbol: trend.length < 4,
            symbolSize: 5,
            lineStyle: { width: 2 },
            color: i ? colors.violet : colors.blue,
            areaStyle: { opacity: 0.07 },
            data: trend.map(p => p[key]),
            tooltip: { valueFormatter: (v: unknown) => v == null ? '—' : `${Number(v).toFixed(1)}%` },
          })),
        }
      : {
          grid: { left, right, top: 0, bottom: 0 },
          xAxis: { type: 'value', min: 0, max, show: false },
          yAxis: { type: 'category', inverse: true, data: rows.map(r => r.label), axisLine: { show: false }, axisTick: { show: false }, axisLabel: { color: ink, width: left - 10, overflow: 'truncate', interval: 0, fontSize: 11 },
          },
          series: [{
            type: 'bar',
            barWidth: 8,
            showBackground: true,
            backgroundStyle: { color: grid, borderRadius: 6 },
            data: rows.map(r => ({ value: Math.min(max, Math.max(0, r.value ?? 0)), itemStyle: { color: r.value === null ? 'transparent' : colors[r.tone], borderRadius: 6 } })),
            tooltip: { valueFormatter: (_: unknown, i: number) => rows[i]?.text ?? '—' },
          }, {
            type: 'bar',
            barGap: '-100%',
            barWidth: 8,
            silent: true,
            tooltip: { show: false },
            data: rows.map(() => max),
            itemStyle: { color: 'transparent' },
            label: { show: true, position: 'right', distance: 7, width: right - 8, overflow: 'truncate', fontSize: 11, color: ink, formatter: ({ dataIndex }: { dataIndex: number }) => rows[dataIndex].text },
          }],
        }),
  }, true)
  painted.value = true
}
async function mountChart() {
  const current = ++version
  if (!visible || !host.value?.clientWidth) {
    return
  }
  if (!chart) {
    const { default: echarts } = await import('@/utils/echarts')
    if (current !== version || !visible || !host.value?.clientWidth) {
      return
    }
    chart = echarts.init(host.value)
  }
  draw()
}
watch([() => props.plot, dark], draw, { flush: 'post' })
onMounted(() => {
  if (!host.value) {
    return
  }
  resize = new ResizeObserver(() => {
    void mountChart()
  })
  resize.observe(host.value)
  visibility = new IntersectionObserver((entries) => {
    visible = entries[entries.length - 1].isIntersecting
    if (visible) {
      void mountChart()
    }
    else {
      chart?.dispose()
      chart = undefined
      painted.value = false
    }
  }, { rootMargin: '240px' })
  visibility.observe(host.value)
})
onBeforeUnmount(() => {
  version++
  visible = false
  resize?.disconnect()
  visibility?.disconnect()
  chart?.dispose()
})
</script>

<template>
  <div role="img" class="min-w-0 w-full relative" :aria-label="description" :style="{ height: `${height}px` }">
    <div ref="host" class="inset-0 absolute" aria-hidden="true" />
    <div v-if="!painted" class="text-muted-foreground inset-0 absolute" aria-hidden="true">
      <div v-for="(row, i) in plot.rows" :key="i" class="chart-fallback">
        <span class="truncate" :title="row.label">{{ row.label }}</span>
        <span class="rounded-full bg-muted h-2 overflow-hidden">
          <span v-if="row.value !== null" class="rounded-full bg-current h-full block" :data-tone="row.tone" :style="{ width: `${Math.min(100, Math.max(0, row.value / plot.max * 100))}%` }" />
        </span>
        <span class="text-right truncate tabular-nums">{{ row.text }}</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.chart-fallback {
  display: grid;
  grid-template-columns: minmax(0, 27%) 1fr minmax(0, 29%);
  column-gap: 0.5rem;
  align-items: center;
  height: 29px;
}
</style>

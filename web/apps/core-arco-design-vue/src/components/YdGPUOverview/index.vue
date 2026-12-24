<script setup lang="ts">
import type { GPUSnapshot } from '@/api/modules/system'
import { FaCard } from '@fantastic-admin/components'
import { fmtBytes } from '@/utils/format'

defineProps<{
  snapshot?: GPUSnapshot
  embedded?: boolean
}>()

function metric(value: number | undefined, unit: string) {
  return value == null || !Number.isFinite(value) ? '—' : `${Number(value.toFixed(1))}${unit}`
}

function memory(value: number | undefined) {
  return value == null || !Number.isFinite(value) ? '—' : fmtBytes(value)
}
</script>

<template>
  <component :is="embedded ? 'div' : FaCard" v-if="snapshot?.devices.length">
    <div class="mb-3 flex flex-wrap gap-2 items-baseline justify-between">
      <h2 v-if="!embedded" class="text-sm font-medium flex gap-2 items-center">
        <FaIcon name="i-lucide:cpu" />{{ $t('overview.gpu.title') }}
      </h2>
      <time :datetime="snapshot.collectedAt" class="text-xs text-muted-foreground">
        {{ $t('overview.gpu.sampledAt', { time: new Date(snapshot.collectedAt).toLocaleTimeString() }) }}
      </time>
    </div>
    <ul class="gap-3 grid" :class="embedded ? 'embedded-gpu-grid' : 'sm:grid-cols-2 xl:grid-cols-3'">
      <li v-for="gpu in snapshot.devices" :key="gpu.pciAddress" class="p-3 border rounded-lg min-w-0">
        <div class="text-sm font-medium break-words">
          {{ gpu.name }}
        </div>
        <div class="text-xs text-muted-foreground font-mono break-words">
          {{ gpu.pciAddress }} · {{ gpu.driver || $t('overview.gpu.driverUnknown') }}
        </div>
        <dl class="text-xs mt-3 gap-2 grid grid-cols-2">
          <div>
            <dt class="text-muted-foreground">
              {{ $t('overview.gpu.utilization') }}
            </dt>
            <dd class="font-mono tabular-nums">
              {{ metric(gpu.utilization, '%') }}
            </dd>
          </div>
          <div>
            <dt class="text-muted-foreground">
              {{ $t('overview.gpu.memory') }}
            </dt>
            <dd class="font-mono tabular-nums">
              {{ gpu.memoryUsed == null && gpu.memoryTotal == null ? '—' : `${memory(gpu.memoryUsed)} / ${memory(gpu.memoryTotal)}` }}
            </dd>
          </div>
          <div>
            <dt class="text-muted-foreground">
              {{ $t('overview.gpu.temperature') }}
            </dt>
            <dd class="font-mono tabular-nums">
              {{ metric(gpu.temperature, ' °C') }}
            </dd>
          </div>
          <div>
            <dt class="text-muted-foreground">
              {{ $t('overview.gpu.power') }}
            </dt>
            <dd class="font-mono tabular-nums">
              {{ metric(gpu.power, ' W') }}
            </dd>
          </div>
        </dl>
      </li>
    </ul>
  </component>
</template>

<style scoped>
.embedded-gpu-grid {
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 15rem), 1fr));
}
</style>

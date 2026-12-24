<script setup lang="ts">
import type { NodeItem } from '@/api/modules/node'
import type { GPUSnapshot } from '@/api/modules/system'
import apiNode, { nodeDisplayName } from '@/api/modules/node'
import apiSystem from '@/api/modules/system'
import YdGPUOverview from '@/components/YdGPUOverview/index.vue'

defineOptions({ name: 'GpuMonitorIndex' })

interface NodeReading { status: 'loading' | 'offline' | 'failed' | 'unreported' | 'empty' | 'ready', snapshot?: GPUSnapshot }
const refreshInterval = 10000
const maxConcurrent = 6
const nodes = ref<NodeItem[]>([])
const readings = ref<Record<string, NodeReading>>({})
const listFailed = ref(false)
const busy = ref(false)
const search = ref('')
const { authAll } = useAppAuth()
const allowed = computed(() => authAll(['node:read', 'dashboard:read']))
const visibleNodes = computed(() => {
  const q = search.value.trim().toLowerCase()
  return q ? nodes.value.filter(n => [nodeDisplayName(n), n.hostname, n.id].some(s => s?.toLowerCase().includes(q))) : nodes.value
})
const onlineCount = computed(() => nodes.value.filter(n => n.online).length)
const gpuCount = computed(() => Object.values(readings.value).reduce((sum, r) => sum + (r.snapshot?.devices.length ?? 0), 0))

let active = false
let pending: AbortController | undefined
let timer: ReturnType<typeof setTimeout> | undefined

function mayRefresh() {
  return active && !document.hidden && allowed.value
}

async function refresh() {
  if (!mayRefresh() || pending) {
    return
  }
  clearTimeout(timer)
  const request = new AbortController()
  pending = request
  busy.value = true
  try {
    const list = await apiNode.list({ signal: request.signal, timeout: 5000 })
    if (request.signal.aborted) {
      return
    }
    listFailed.value = false
    const previous = readings.value
    nodes.value = list
    readings.value = Object.fromEntries(list.map(n => [n.id, !n.online
      ? { status: 'offline' }
      : (previous[n.id]?.status !== 'offline' ? previous[n.id] : undefined) ?? { status: 'loading' }]))
    const targets = list.filter(n => n.online)
    let next = 0
    async function loadNodes() {
      while (next < targets.length && !request.signal.aborted) {
        const n = targets[next++]
        try {
          const { gpu } = await apiSystem.nodeOverview(n.id, request.signal)
          if (!request.signal.aborted) {
            readings.value[n.id] = !gpu
              ? { status: 'unreported' }
              : gpu.devices.length === 0 ? { status: 'empty' } : { status: 'ready', snapshot: gpu }
          }
        }
        catch {
          if (!request.signal.aborted) {
            readings.value[n.id] = { status: 'failed' }
          }
        }
      }
    }
    // 每个节点收到响应即渲染；这里只等到整轮结束再调度下一轮。
    await Promise.all(Array.from({ length: Math.min(maxConcurrent, targets.length) }, loadNodes))
  }
  catch {
    if (!request.signal.aborted) {
      listFailed.value = true
      nodes.value = []
      readings.value = {}
    }
  }
  finally {
    if (pending === request) {
      pending = undefined
      busy.value = false
      if (mayRefresh()) {
        timer = setTimeout(refresh, refreshInterval)
      }
    }
  }
}

function pause() {
  clearTimeout(timer)
  pending?.abort()
  pending = undefined
  busy.value = false
}

function activate() {
  active = true
  void refresh()
}

function deactivate() {
  active = false
  pause()
}

function visibilityChanged() {
  if (document.hidden) {
    pause()
  }
  else {
    void refresh()
  }
}

watch(allowed, (canRead) => {
  if (canRead) {
    void refresh()
  }
  else {
    pause()
    nodes.value = []
    readings.value = {}
  }
})
onMounted(() => {
  document.addEventListener('visibilitychange', visibilityChanged)
  activate()
})
onActivated(activate)
onDeactivated(deactivate)
onBeforeUnmount(() => {
  deactivate()
  document.removeEventListener('visibilitychange', visibilityChanged)
})
</script>

<template>
  <div>
    <FaPageHeader>
      <template #title>
        <div class="flex gap-2 items-center">
          <FaIcon name="i-lucide:gpu" />{{ $t('menu.gpuMonitor') }}
        </div>
      </template>
      <template #description>
        {{ $t('overview.gpu.monitorDescription') }}
      </template>
      <FaButton v-if="allowed" variant="outline" :loading="busy" @click="refresh">
        <FaIcon name="i-lucide:refresh-cw" class="mr-1" />{{ $t('overview.gpu.refresh') }}
      </FaButton>
    </FaPageHeader>

    <div class="px-4 pb-4 space-y-3">
      <FaCard v-if="!allowed" role="status">
        {{ $t('overview.gpu.forbidden') }}
      </FaCard>
      <template v-else>
        <div v-if="nodes.length" class="flex flex-wrap gap-3 items-center justify-between">
          <p class="text-sm text-muted-foreground">
            {{ $t('overview.gpu.summary', { online: onlineCount, total: nodes.length, gpus: gpuCount }) }}
          </p>
          <FaInput v-model="search" class="w-full sm:max-w-56" :placeholder="$t('overview.gpu.search')" :aria-label="$t('overview.gpu.search')" />
        </div>
        <FaCard v-if="listFailed" role="status">
          {{ $t('overview.gpu.listFailed') }}
        </FaCard>
        <FaCard v-else-if="!nodes.length" role="status">
          {{ busy ? $t('overview.gpu.loading') : $t('overview.gpu.noNodes') }}
        </FaCard>
        <FaCard v-else-if="!visibleNodes.length" role="status">
          {{ $t('overview.gpu.noMatch') }}
        </FaCard>

        <div v-else class="gpu-node-grid">
          <FaCard v-for="node in visibleNodes" :key="node.id" class="py-4 gap-3" header-class="px-4" content-class="px-4">
            <template #header>
              <div class="flex flex-wrap gap-2 items-start justify-between">
                <div class="min-w-0">
                  <div class="flex flex-wrap gap-2 items-center">
                    <h2 class="text-base font-medium break-words">
                      {{ nodeDisplayName(node) }}
                    </h2>
                    <span v-if="!node.remote" class="text-xs text-muted-foreground">{{ $t('nodes.local') }}</span>
                  </div>
                  <span v-if="node.hostname && node.hostname !== node.name" class="text-xs text-muted-foreground break-words">{{ node.hostname }}</span>
                </div>
                <span class="text-xs px-2 py-1 rounded-full" :class="node.online ? 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400' : 'bg-muted text-muted-foreground'">
                  {{ node.online ? $t('nodes.online') : $t('nodes.offline') }}
                </span>
              </div>
            </template>
            <YdGPUOverview v-if="readings[node.id]?.snapshot" :snapshot="readings[node.id].snapshot" embedded />
            <p v-else class="text-sm text-muted-foreground">
              {{ $t(`overview.gpu.${readings[node.id]?.status || 'loading'}`) }}
            </p>
          </FaCard>
        </div>
      </template>
    </div>
  </div>
</template>

<style scoped>
.gpu-node-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 25rem), 1fr));
  gap: 0.75rem;
  align-items: start;
}
</style>

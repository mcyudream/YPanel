<script setup lang="ts">
import type { AgentUpgradeChannel, AgentUpgradePlan, NodeItem } from '@/api/modules/node'
import type { NodeExecResult } from '@/api/modules/nodeexec'
import api from '@/api'
import apiNode, { nodeAssetApi, nodeDisplayName } from '@/api/modules/node'
import { nodeExecApi } from '@/api/modules/nodeexec'
import { i18n } from '@/locales'
import { useTaskCenterStore } from '@/store/modules/taskCenter'
import { useYwEmbed } from '@/views/desktop/embed'

defineOptions({
  name: 'NodesIndex',
})

const router = useRouter()
// 桌面承载时：详情/文件/进程下钻开新窗（router.push 会顶掉 /desktop 路由）；经典模式保持路由跳转
const ywEmbed = useYwEmbed()

interface MetricEntry {
  id: string
  online: boolean
  cpu?: number
  mem?: number
  rxSpeed?: number
  txSpeed?: number
  load1?: number
  uptime?: number
  error?: string
}

const nodes = ref<NodeItem[]>([])
const metrics = ref<MetricEntry[]>([])
const loading = ref(false)

// 基础信息 + 实时指标合并为单卡片数据
const cards = computed(() => {
  return nodes.value.map((n) => {
    const m = metrics.value.find(x => x.id === n.id)
    return { ...n, metric: m }
  })
})

async function loadMetrics() {
  try {
    const res = await api.get('api/v1/nodes/metrics', { silent: true })
    metrics.value = res.data as MetricEntry[]
  }
  catch {}
}

function fmtSpeed(n?: number) {
  if (!n) {
    return '0 B/s'
  }
  const u = ['B/s', 'KB/s', 'MB/s', 'GB/s']
  let i = 0
  let v = n
  while (v >= 1024 && i < u.length - 1) {
    v /= 1024
    i++
  }
  return `${v.toFixed(1)} ${u[i]}`
}

function fmtUptime(sec?: number) {
  if (!sec) {
    return '—'
  }
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  return d > 0 ? i18n.global.t('nodes.uptimeDh', { d, h }) : i18n.global.t('nodes.uptimeHm', { h, m: Math.floor((sec % 3600) / 60) })
}

const pairVisible = ref(false)
const pairCode = ref('')
const pairCommand = ref('')
let timer: ReturnType<typeof setInterval> | null = null

async function load() {
  loading.value = true
  try {
    nodes.value = await apiNode.list()
  }
  finally {
    loading.value = false
  }
}

// 节点的升级检查与面板的自更新权限和架构无关。
const { auth } = useAppAuth()
const tasks = useTaskCenterStore()
const agentUpgradeModal = ref(false)
const agentUpgradeNode = ref<NodeItem | null>(null)
const agentUpgradeSource = ref<'auto' | AgentUpgradeChannel>('auto')
const agentUpgradePlan = ref<AgentUpgradePlan>()
const agentChecking = ref(false)
const agentSubmitting = ref(false)
const agentCheckError = ref('')
const agentSubmitError = ref('')
let agentCheck: AbortController | undefined

const agentSourceNames: Record<AgentUpgradeChannel, string> = { gitee: 'Gitee', gitlab: 'GitLab', github: 'GitHub' }
const agentSourceOptions = computed(() => [
  { label: i18n.global.t('nodes.agentSourceAuto'), value: 'auto' },
  ...Object.entries(agentSourceNames).map(([value, label]) => {
    const version = agentUpgradePlan.value?.sources.find(s => s.source === value)?.version
    return { label: version ? `${label} · ${version}` : label, value }
  }),
])
const agentTarget = computed(() => {
  const plan = agentUpgradePlan.value
  if (!plan) {
    return undefined
  }
  return agentUpgradeSource.value === 'auto'
    ? { source: plan.source, version: plan.latest, updatable: plan.updatable, reason: plan.reason }
    : plan.sources.find(s => s.source === agentUpgradeSource.value)
})

function upgradeError(err: unknown, fallback: string) {
  return err && typeof err === 'object' && 'message' in err && typeof err.message === 'string' && err.message
    ? err.message
    : i18n.global.t(fallback)
}

async function checkAgentUpgrade() {
  const node = agentUpgradeNode.value
  if (!node || agentChecking.value || !agentUpgradeModal.value) {
    return
  }
  const check = new AbortController()
  agentCheck = check
  agentChecking.value = true
  agentUpgradePlan.value = undefined
  agentCheckError.value = ''
  agentSubmitError.value = ''
  try {
    const plan = await apiNode.checkAgentUpdate(node.id, check.signal)
    if (!check.signal.aborted) {
      agentUpgradePlan.value = plan
    }
  }
  catch (err) {
    if (!check.signal.aborted) {
      agentCheckError.value = upgradeError(err, 'nodes.agentCheckFailed')
    }
  }
  finally {
    if (agentCheck === check) {
      agentChecking.value = false
      agentCheck = undefined
    }
  }
}

function openAgentUpgrade(node: NodeItem) {
  agentUpgradeNode.value = node
  agentUpgradeSource.value = 'auto'
  agentUpgradeModal.value = true
  void checkAgentUpgrade()
}

function cancelAgentCheck() {
  agentCheck?.abort()
  agentCheck = undefined
  agentChecking.value = false
}

watch(agentUpgradeModal, (open) => {
  if (!open) {
    cancelAgentCheck()
  }
})
watch(agentUpgradeSource, () => {
  agentSubmitError.value = ''
})

async function submitAgentUpgrade() {
  const node = agentUpgradeNode.value
  if (!node || !agentTarget.value?.updatable || agentSubmitting.value) {
    return
  }
  const source = agentUpgradeSource.value === 'auto' ? '' : agentUpgradeSource.value
  agentSubmitting.value = true
  agentSubmitError.value = ''
  try {
    const { taskId } = await apiNode.upgradeAgent(node.id, source)
    if (!Number.isInteger(taskId) || taskId <= 0) {
      throw new Error(i18n.global.t('nodes.agentTaskMissing'))
    }
    agentUpgradeModal.value = false
    tasks.open(taskId)
    useFaToast().info(i18n.global.t('nodes.agentUpgradeStarted'))
  }
  catch (err) {
    agentSubmitError.value = upgradeError(err, 'nodes.agentSubmitFailed')
  }
  finally {
    agentSubmitting.value = false
  }
}

async function genCode() {
  try {
    const res = await apiNode.pairingCode()
    pairCode.value = res.code
    pairCommand.value = `ypagent -core ${location.origin} -code ${res.code}`
    pairVisible.value = true
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('nodes.genFailed'), { description: e?.message })
  }
}

// ---- 批量命令 ----
const execVisible = ref(false)
const execSelected = ref<string[]>(['local'])
const execCommand = ref('')
const execRunning = ref(false)
const execResults = ref<NodeExecResult[]>([])

function openExec() {
  execSelected.value = nodes.value.filter(n => n.online).map(n => n.id)
  execCommand.value = ''
  execResults.value = []
  execVisible.value = true
}

async function doExec() {
  if (!execSelected.value.length || !execCommand.value.trim()) {
    useFaToast().warning(i18n.global.t('nodes.selectAndCommand'))
    return
  }
  execRunning.value = true
  try {
    execResults.value = await nodeExecApi.exec(execSelected.value, execCommand.value)
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('nodes.execFailed'), { description: e?.message })
  }
  finally {
    execRunning.value = false
  }
}

function remove(n: NodeItem) {
  const modal = useFaModal()
  modal.confirm({
    title: i18n.global.t('nodes.deleteTitle'),
    content: i18n.global.t('nodes.deleteConfirm', { name: n.name }),
    onConfirm: async () => {
      try {
        await apiNode.remove(n.id)
        useFaToast().success(i18n.global.t('nodes.deleted'))
        await load()
      }
      catch (e: any) {
        useFaToast().error(i18n.global.t('nodes.deleteFailed'), { description: e?.message })
      }
    },
  })
}

function goDetail(id: string) {
  if (ywEmbed) {
    const name = nodes.value.find(n => n.id === id)?.name || id
    ywEmbed.openApp('nodes-detail', { title: name, launchOptions: { id, name } })
    return
  }
  router.push(`/nodes/detail/${id}`)
}
function goFiles(id: string) {
  if (ywEmbed) {
    ywEmbed.openApp('file', { title: i18n.global.t('desktop.apps.file'), launchOptions: id === 'local' ? {} : { node: id } })
    return
  }
  router.push(id === 'local' ? '/file_management' : `/file_management?node=${id}`)
}
function goProcs(id: string) {
  if (ywEmbed) {
    ywEmbed.openApp('processes', { title: i18n.global.t('desktop.apps.processes'), launchOptions: id === 'local' ? {} : { node: id } })
    return
  }
  router.push(id === 'local' ? '/processes' : `/processes?node=${id}`)
}

loadMetrics()
// ---- M43：服务器资产 ----
const assetVisible = ref(false)
const assetSaving = ref(false)
const assetTarget = ref<{ id: number | string, name: string } | null>(null)
const assetForm = ref({ expireDate: '', monthlyPrice: '', trafficQuotaGB: 0, assetRemark: '' })

function openAsset(n: { id: string, name: string }) {
  assetTarget.value = { id: n.id, name: n.name }
  const row = n.id !== 'local' ? (n as any) : null
  assetForm.value = {
    expireDate: row?.expireDate ? String(row.expireDate).slice(0, 10) : '',
    monthlyPrice: row?.monthlyPrice || '',
    trafficQuotaGB: row?.trafficQuotaGB || 0,
    assetRemark: row?.assetRemark || '',
  }
  assetVisible.value = true
}

async function saveAsset() {
  if (!assetTarget.value) {
    return
  }
  assetSaving.value = true
  try {
    await nodeAssetApi.update(assetTarget.value.id, {
      expireDate: assetForm.value.expireDate || null,
      monthlyPrice: assetForm.value.monthlyPrice,
      trafficQuotaGB: Number(assetForm.value.trafficQuotaGB) || 0,
      assetRemark: assetForm.value.assetRemark,
    })
    useFaToast().success(i18n.global.t('nodes.assetSaved'))
    assetVisible.value = false
    await load()
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('nodes.saveFailed'), { description: e?.message })
  }
  finally {
    assetSaving.value = false
  }
}

function remainingValueText(n: any) {
  if (n.remainingValue === '' || n.remainingValue === undefined) {
    return '—'
  }
  return `${i18n.global.t('nodes.remainingValue')} ${n.remainingValue}`
}

onMounted(() => {
  load()
  timer = setInterval(() => {
    load()
    loadMetrics()
  }, 10000)
})

onBeforeUnmount(() => {
  cancelAgentCheck()
  if (timer) {
    clearInterval(timer)
  }
})
</script>

<template>
  <div>
    <FaPageHeader>
      <template #title>
        <div class="flex gap-2 items-center">
          <YdMorphIcon name="network" :size="24" />
          <span>{{ $t('nodes.title') }}</span>
        </div>
      </template>
      <template #description>
        <span>{{ $t('nodes.description') }}</span>
      </template>
      <div class="flex gap-2 items-center">
        <FaButton variant="outline" size="sm" @click="openExec">
          <YdMorphIcon name="terminal-square" :size="14" class="mr-1" /> {{ $t('nodes.batchCmd') }}
        </FaButton>
        <FaButton size="sm" @click="genCode">
          <YdMorphIcon name="key-round" :size="14" class="mr-1" /> {{ $t('nodes.genPairCode') }}
        </FaButton>
      </div>
    </FaPageHeader>

    <FaPageMain>
      <div class="gap-4 grid md:grid-cols-2 xl:grid-cols-3">
        <div
          v-for="n in cards"
          :key="n.id"
          class="p-4 border rounded-lg bg-background cursor-pointer transition-shadow hover:shadow-md"
          @click="goDetail(n.id)"
        >
          <div class="flex items-start justify-between">
            <div class="flex gap-2 items-center">
              <YdMorphIcon name="server" :size="22" class="text-primary opacity-80" />
              <div>
                <div class="font-medium flex gap-2 items-center">
                  {{ n.name }}
                  <span v-if="!n.remote" class="text-xs text-primary px-2 py-0.5 rounded-full bg-primary/10">{{ $t('nodes.local') }}</span>
                </div>
                <div v-if="n.remote" class="text-xs text-muted-foreground font-mono">
                  {{ n.addr }}<span v-if="n.hostname && n.hostname !== n.name"> · {{ n.hostname }}</span>
                </div>
                <div v-else-if="n.hostname && n.hostname !== n.name" class="text-xs text-muted-foreground font-mono">
                  {{ n.hostname }}
                </div>
              </div>
            </div>
            <span class="text-xs px-2 py-0.5 rounded-full inline-flex gap-1.5 items-center" :class="n.online ? 'bg-emerald-500/10 text-emerald-600' : 'bg-red-500/10 text-red-600'">
              <span class="rounded-full size-1.5 inline-block" :class="n.online ? 'animate-pulse bg-current' : 'bg-current'" />
              {{ n.online ? $t('nodes.online') : $t('nodes.offline') }}
            </span>
          </div>

          <!-- 实时指标 -->
          <div v-if="n.online && n.metric" class="text-xs text-muted-foreground mt-3 gap-x-4 gap-y-1.5 grid grid-cols-3">
            <span>CPU <b class="text-foreground font-mono tabular-nums">{{ n.metric.cpu?.toFixed(1) ?? '—' }}%</b></span>
            <span>{{ $t('nodes.memory') }} <b class="text-foreground font-mono tabular-nums">{{ n.metric.mem?.toFixed(1) ?? '—' }}%</b></span>
            <span>{{ $t('nodes.load') }} <b class="text-foreground font-mono tabular-nums">{{ n.metric.load1?.toFixed(2) ?? '—' }}</b></span>
            <span>↓ {{ fmtSpeed(n.metric.rxSpeed) }}</span>
            <span>↑ {{ fmtSpeed(n.metric.txSpeed) }}</span>
            <span>{{ $t('nodes.uptimeLabel', { t: fmtUptime(n.metric.uptime) }) }}</span>
          </div>
          <div v-if="(n as any).monthlyPrice || (n as any).expireDate" class="text-xs text-muted-foreground mt-2 flex gap-2 items-center">
            <span>{{ (n as any).monthlyPrice }}</span>
            <span v-if="(n as any).expireDate">· {{ $t('nodes.expiryLeft', { date: String((n as any).expireDate).slice(0, 10), n: (n as any).daysLeft }) }}</span>
            <span class="text-amber-600">{{ remainingValueText(n) }}</span>
          </div>
          <div v-else-if="!n.online" class="text-xs text-red-500 mt-3">
            {{ n.metric?.error || $t('nodes.unreachable') }}
          </div>

          <!-- 系统信息 + 快捷入口 -->
          <div class="mt-3 pt-3 border-t flex items-center justify-between">
            <span class="text-xs text-muted-foreground flex gap-1.5 items-center">
              {{ [n.os, n.arch, n.version].filter(Boolean).join(' · ') || '—' }}
            </span>
            <div class="flex gap-1 items-center">
              <FaButton
                v-if="n.remote && auth('node:manage')" variant="ghost" size="icon-sm"
                :title="$t(n.online ? 'nodes.agentUpgradeBtn' : 'nodes.offline')"
                :aria-label="$t('nodes.agentUpgradeBtn')" :disabled="!n.online" @click.stop="openAgentUpgrade(n)"
              >
                <FaIcon name="i-lucide:arrow-up-circle" class="text-sm text-amber-600" />
              </FaButton>
              <FaButton variant="ghost" size="icon-sm" :title="$t('nodes.filesTitle')" @click.stop="goFiles(n.id)">
                <FaIcon name="i-lucide:folder-open" class="text-sm" />
              </FaButton>
              <FaButton variant="ghost" size="icon-sm" :title="$t('nodes.procsTitle')" @click.stop="goProcs(n.id)">
                <FaIcon name="i-lucide:cpu" class="text-sm" />
              </FaButton>
              <FaButton v-if="n.remote" variant="ghost" size="icon-sm" :title="$t('nodes.assetInfo')" @click.stop="openAsset(n)">
                <FaIcon name="i-lucide:wallet" class="text-sm" />
              </FaButton>
              <FaButton v-if="n.remote" variant="ghost" size="icon-sm" :title="$t('nodes.deleteNode')" @click.stop="remove(n)">
                <FaIcon name="i-lucide:trash-2" class="text-sm" />
              </FaButton>
            </div>
          </div>
        </div>
      </div>
    </FaPageMain>

    <!-- 批量命令 -->
    <FaModal v-model="execVisible" :title="$t('nodes.batchCmd')" class="max-w-3xl!" :destroy-on-close="true">
      <div class="flex flex-col gap-3">
        <div class="flex flex-wrap gap-1.5">
          <label
            v-for="n in nodes.filter(x => x.online)"
            :key="n.id"
            class="text-xs px-2 py-1 border rounded-md flex gap-1.5 cursor-pointer transition-colors items-center"
            :class="execSelected.includes(n.id) ? 'border-primary bg-primary/10' : 'border-border'"
          >
            <input v-model="execSelected" type="checkbox" :value="n.id" class="hidden">
            {{ n.name }}
            <span v-if="n.hostname && n.hostname !== n.name" class="text-muted-foreground">{{ n.hostname }}</span>
          </label>
        </div>
        <textarea
          v-model="execCommand"
          class="text-[13px] font-mono p-2 outline-none border border-input rounded-md bg-background h-20 w-full resize-y focus:ring-1 focus:ring-primary"
          :placeholder="$t('nodes.execPh')"
          spellcheck="false"
        />
        <FaButton :loading="execRunning" @click="doExec">
          {{ $t('nodes.execute') }}
        </FaButton>
        <div v-for="r in execResults" :key="r.nodeId" class="p-2 border rounded-md">
          <div class="text-xs mb-1 flex gap-2 items-center">
            <span class="px-2 py-0.5 rounded-full" :class="r.ok ? 'bg-emerald-500/10 text-emerald-600' : 'bg-red-500/10 text-red-600'">
              {{ r.name || r.nodeId }} · {{ r.ok ? $t('common.success') : $t('common.failed') }}
            </span>
            <span v-if="r.error" class="text-red-500">{{ r.error }}</span>
          </div>
          <pre v-if="r.output" class="text-xs font-mono p-2 bg-muted/50 max-h-40 whitespace-pre-wrap overflow-auto">{{ r.output }}</pre>
        </div>
      </div>
      <template #footer>
        <FaButton variant="outline" @click="execVisible = false">
          {{ $t('common.close') }}
        </FaButton>
      </template>
    </FaModal>

    <!-- 配对码 -->
    <FaModal v-model="pairVisible" :title="$t('nodes.pairTitle')" :destroy-on-close="true">
      <div class="flex flex-col gap-3">
        <div class="text-sm text-muted-foreground">
          {{ $t('nodes.pairDesc') }}
        </div>
        <div class="text-[13px] font-mono p-3 rounded-md bg-muted/60 select-all break-all">
          {{ pairCommand }}
        </div>
        <div class="text-xs text-muted-foreground">
          {{ $t('nodes.pairCode') }} <code class="px-1 rounded bg-muted">{{ pairCode }}</code> {{ $t('nodes.pairCodeNote') }}
        </div>
      </div>
      <template #footer>
        <FaButton variant="outline" @click="pairVisible = false">
          {{ $t('common.close') }}
        </FaButton>
      </template>
    </FaModal>

    <!-- M43：节点资产 -->
    <FaModal v-model="assetVisible" :title="$t('nodes.assetTitle', { name: assetTarget?.name || '' })" :destroy-on-close="true">
      <div class="flex flex-col gap-3">
        <div class="gap-3 grid grid-cols-2">
          <label class="block space-y-1">
            <span class="text-xs text-muted-foreground">{{ $t('nodes.expiry') }}</span>
            <input v-model="assetForm.expireDate" type="date" class="text-sm px-2 outline-none border border-input rounded-md bg-background h-9 w-full focus:border-primary">
          </label>
          <label class="block space-y-1">
            <span class="text-xs text-muted-foreground">{{ $t('nodes.priceHint') }}</span>
            <FaInput v-model="assetForm.monthlyPrice" class="w-full" />
          </label>
        </div>
        <div class="gap-3 grid grid-cols-2">
          <label class="block space-y-1">
            <span class="text-xs text-muted-foreground">{{ $t('nodes.quotaHint') }}</span>
            <FaInput v-model="assetForm.trafficQuotaGB" type="number" class="w-full" />
          </label>
          <label class="block space-y-1">
            <span class="text-xs text-muted-foreground">{{ $t('common.remark') }}</span>
            <FaInput v-model="assetForm.assetRemark" class="w-full" />
          </label>
        </div>
        <p class="text-xs text-muted-foreground">
          {{ $t('nodes.remainingFormula') }}
        </p>
      </div>
      <template #footer>
        <FaButton variant="outline" @click="assetVisible = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton :loading="assetSaving" @click="saveAsset">
          {{ $t('common.save') }}
        </FaButton>
      </template>
    </FaModal>

    <FaModal
      v-model="agentUpgradeModal"
      :title="$t('nodes.agentUpgradeTitle')"
      :closable="!agentSubmitting"
      :close-on-press-escape="!agentSubmitting"
      :close-on-click-overlay="!agentSubmitting"
      class="max-w-lg!"
    >
      <div class="text-sm flex flex-col gap-3">
        <p class="text-muted-foreground break-words">
          {{ $t('nodes.agentUpgradeNode', { name: nodeDisplayName(agentUpgradeNode), from: agentUpgradePlan?.agentVersion || agentUpgradeNode?.version || '—' }) }}
        </p>
        <p v-if="agentChecking" role="status" class="text-muted-foreground">
          {{ $t('nodes.agentChecking') }}
        </p>
        <div v-else-if="agentCheckError" class="flex flex-wrap gap-2 items-center">
          <p role="alert" class="text-destructive break-words">
            {{ agentCheckError }}
          </p>
          <FaButton variant="outline" size="sm" @click="checkAgentUpgrade">
            {{ $t('common.refresh') }}
          </FaButton>
        </div>
        <template v-else-if="agentUpgradePlan">
          <div class="flex flex-col gap-1">
            <span>{{ $t('nodes.agentUpgradeSource') }}</span>
            <YdSelect v-model="agentUpgradeSource" :options="agentSourceOptions" :disabled="agentSubmitting" button-class="w-full" />
          </div>
          <div v-if="agentTarget?.updatable && agentTarget.source" class="space-y-1">
            <p>{{ $t('nodes.agentUpgradeTarget', { version: agentTarget.version, arch: agentUpgradePlan.arch, source: agentSourceNames[agentTarget.source] }) }}</p>
            <p class="text-muted-foreground">
              {{ $t('nodes.agentUpgradeRestart') }}
            </p>
          </div>
          <p v-else role="status" class="text-muted-foreground break-words">
            {{ agentTarget?.reason || $t('nodes.agentCheckFailed') }}
          </p>
        </template>
        <p v-if="agentSubmitError" role="alert" class="text-destructive break-words">
          {{ agentSubmitError }}
        </p>
      </div>
      <template #footer>
        <FaButton variant="outline" :disabled="agentSubmitting" @click="agentUpgradeModal = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton :disabled="!agentTarget?.updatable || agentSubmitting" :loading="agentSubmitting" @click="submitAgentUpgrade">
          {{ $t('nodes.agentUpgradeBtn') }}
        </FaButton>
      </template>
    </FaModal>
  </div>
</template>

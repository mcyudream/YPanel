<script setup lang="ts">
import type { ContainerOption, MonitorProbe, MonitorProbeInput, SiteOption } from '@/api/modules/probe'

import containerApi from '@/api/modules/container'
import { probeApi } from '@/api/modules/probe'
import siteApi from '@/api/modules/site'
import YdDangerDelete from '@/components/YdDangerDelete/index.vue'
import { i18n, tr } from '@/locales'

defineOptions({
  name: 'ProbeIndex',
})

type ProbeType = MonitorProbeInput['targetType']

const TYPE_OPTIONS: { key: ProbeType, label: string, desc: string }[] = [
  { key: 'site', label: 'monitor.probe.types.site', desc: 'monitor.probe.typeDescs.site' },
  { key: 'container', label: 'monitor.probe.types.container', desc: 'monitor.probe.typeDescs.container' },
  { key: 'http', label: 'monitor.probe.types.http', desc: 'monitor.probe.typeDescs.http' },
  { key: 'tcp', label: 'monitor.probe.types.tcp', desc: 'monitor.probe.typeDescs.tcp' },
]

function typeLabel(v: string) {
  return tr(`monitor.probe.typeLabels.${v}`, v)
}

const toast = useFaToast()

const probes = ref<MonitorProbe[]>([])
const loading = ref(false)
const sites = ref<SiteOption[]>([])
const containers = ref<ContainerOption[]>([])

const stats = computed(() => {
  const up = probes.value.filter(p => p.enabled && p.status === 'up').length
  const down = probes.value.filter(p => p.enabled && p.status === 'down').length
  const paused = probes.value.filter(p => !p.enabled).length
  return { total: probes.value.length, up, down, paused }
})

async function refresh(silent = true) {
  if (!silent) {
    loading.value = true
  }
  try {
    probes.value = await probeApi.list()
  }
  catch (e: any) {
    if (!silent) {
      toast.error(i18n.global.t('monitor.probe.loadFailed'), { description: e?.message })
    }
  }
  finally {
    loading.value = false
  }
}

// ---------- 新建 / 编辑 ----------

const modalVisible = ref(false)
const editingId = ref<number | null>(null)
const saving = ref(false)
const testing = ref(false)

const form = reactive<Required<MonitorProbeInput>>({
  name: '',
  targetType: 'site',
  targetRef: '',
  method: 'GET',
  expectStatus: '2xx',
  keyword: '',
  intervalSec: 60,
  timeoutSec: 5,
  retries: 3,
  webhookUrl: '',
  webhookType: 'generic',
})

// 各类型默认模板：开启即带一套可直接用的探测参数
function applyTemplate(t: ProbeType) {
  form.targetType = t
  form.targetRef = ''
  form.method = 'GET'
  form.expectStatus = '2xx'
  form.keyword = ''
  form.intervalSec = 60
  form.timeoutSec = 5
  form.retries = 3
}

async function openCreate() {
  editingId.value = null
  Object.assign(form, {
    name: '',
    targetType: 'site',
    targetRef: '',
    method: 'GET',
    expectStatus: '2xx',
    keyword: '',
    intervalSec: 60,
    timeoutSec: 5,
    retries: 3,
    webhookUrl: '',
    webhookType: 'generic',
  })
  await loadOptions()
  modalVisible.value = true
}

async function openEdit(row: MonitorProbe) {
  editingId.value = row.id
  Object.assign(form, {
    name: row.name,
    targetType: row.targetType,
    targetRef: row.targetRef,
    method: row.method || 'GET',
    expectStatus: row.expectStatus || '2xx',
    keyword: row.keyword || '',
    intervalSec: row.intervalSec,
    timeoutSec: row.timeoutSec,
    retries: row.retries,
    webhookUrl: row.webhookUrl || '',
    webhookType: row.webhookType || 'generic',
  })
  await loadOptions()
  modalVisible.value = true
}

async function loadOptions() {
  try {
    const [s, c] = await Promise.all([siteApi.list(), containerApi.list()])
    sites.value = (s as unknown as SiteOption[]) || []
    containers.value = (c as unknown as ContainerOption[]) || []
  }
  catch {
    // 下拉数据加载失败不阻塞表单（自定义类型不受影响）
  }
}

function formPayload(): MonitorProbeInput {
  return {
    name: form.name.trim(),
    targetType: form.targetType,
    targetRef: form.targetRef.trim(),
    method: form.method,
    expectStatus: form.expectStatus.trim(),
    keyword: form.keyword.trim(),
    intervalSec: form.intervalSec,
    timeoutSec: form.timeoutSec,
    retries: form.retries,
    webhookUrl: form.webhookUrl.trim(),
    webhookType: 'generic',
  }
}

async function save(enable: boolean) {
  if (!form.name.trim()) {
    toast.error(i18n.global.t('monitor.probe.nameRequired'))
    return
  }
  if (!form.targetRef.trim()) {
    toast.error(form.targetType === 'site' ? i18n.global.t('monitor.probe.targetRequiredSite') : form.targetType === 'container' ? i18n.global.t('monitor.probe.targetRequiredContainer') : i18n.global.t('monitor.probe.targetRequiredRef'))
    return
  }
  saving.value = true
  try {
    let id: number
    if (editingId.value) {
      const row = await probeApi.update(editingId.value, formPayload())
      id = row.id
    }
    else {
      const row = await probeApi.create(formPayload())
      id = row.id
    }
    if (enable) {
      await probeApi.setEnabled(id, true)
    }
    toast.success(editingId.value ? i18n.global.t('monitor.probe.updated') : enable ? i18n.global.t('monitor.probe.createdEnabled') : i18n.global.t('monitor.probe.createdPaused'), { description: enable ? i18n.global.t('monitor.probe.descNextCycle') : i18n.global.t('monitor.probe.descEnableAnytime') })
    modalVisible.value = false
    await refresh()
  }
  catch (e: any) {
    toast.error(i18n.global.t('monitor.probe.saveFailed'), { description: e?.message })
  }
  finally {
    saving.value = false
  }
}

async function runTest() {
  testing.value = true
  try {
    const res = await probeApi.test(formPayload())
    if (res.ok) {
      toast.success(i18n.global.t('monitor.probe.testOk'), { description: res.detail })
    }
    else {
      toast.error(i18n.global.t('monitor.probe.testFailed'), { description: res.detail })
    }
  }
  catch (e: any) {
    toast.error(i18n.global.t('monitor.probe.testFailed'), { description: e?.message })
  }
  finally {
    testing.value = false
  }
}

// ---------- 列表操作 ----------

async function toggleRow(row: MonitorProbe, enabled: boolean) {
  try {
    await probeApi.setEnabled(row.id, enabled)
    row.enabled = enabled
    row.status = enabled ? row.status : 'paused'
    toast.success(enabled ? i18n.global.t('monitor.probe.enabledToast', { name: row.name }) : i18n.global.t('monitor.probe.disabledToast', { name: row.name }))
  }
  catch (e: any) {
    toast.error(i18n.global.t('monitor.probe.operateFailed'), { description: e?.message })
  }
}

async function testRow(row: MonitorProbe) {
  testing.value = true
  try {
    const res = await probeApi.test({
      name: row.name,
      targetType: row.targetType,
      targetRef: row.targetRef,
      method: row.method,
      expectStatus: row.expectStatus,
      keyword: row.keyword,
      intervalSec: row.intervalSec,
      timeoutSec: row.timeoutSec,
      retries: row.retries,
    })
    if (res.ok) {
      toast.success(i18n.global.t('monitor.probe.testOkNamed', { name: row.name }), { description: res.detail })
    }
    else {
      toast.error(i18n.global.t('monitor.probe.testFailedNamed', { name: row.name }), { description: res.detail })
    }
  }
  catch (e: any) {
    toast.error(i18n.global.t('monitor.probe.testFailed'), { description: e?.message })
  }
  finally {
    testing.value = false
  }
}

const deleteVisible = ref(false)
const deleteTarget = ref<MonitorProbe | null>(null)
const deleting = ref(false)

function askDelete(row: MonitorProbe) {
  deleteTarget.value = row
  deleteVisible.value = true
}

async function doDelete() {
  if (!deleteTarget.value) {
    return
  }
  deleting.value = true
  try {
    await probeApi.remove(deleteTarget.value.id)
    toast.success(i18n.global.t('monitor.probe.deleted'))
    deleteVisible.value = false
    await refresh()
  }
  catch (e: any) {
    toast.error(i18n.global.t('monitor.probe.deleteFailed'), { description: e?.message })
  }
  finally {
    deleting.value = false
  }
}

// ---------- 展示辅助 ----------

function statusClass(status: string) {
  return status === 'up' ? 'bg-emerald-500' : status === 'down' ? 'bg-red-500' : 'bg-muted-foreground/40'
}

function statusLabel(row: MonitorProbe) {
  if (!row.enabled) {
    return i18n.global.t('monitor.probe.statusPaused')
  }
  return row.status === 'up' ? i18n.global.t('monitor.probe.statusUp') : row.status === 'down' ? i18n.global.t('monitor.probe.statusDown') : i18n.global.t('monitor.probe.statusPending')
}

function fmtTime(t: string | null) {
  if (!t) {
    return '—'
  }
  return new Date(t).toLocaleString()
}

function siteDomain(name: string) {
  return sites.value.find(s => s.name === name)?.domain || ''
}

let timer: ReturnType<typeof setInterval> | null = null

onMounted(() => {
  refresh(false)
  timer = setInterval(refresh, 30000)
})

onBeforeUnmount(() => {
  if (timer) {
    clearInterval(timer)
  }
})
</script>

<template>
  <div class="yd-page-fill">
    <YdTablePage>
      <YdTableToolbar>
        <span class="text-sm font-medium flex gap-1.5 items-center">
          <span class="i-lucide-radar text-primary size-4 inline-block" /> {{ $t('monitor.probe.title') }}
        </span>
        <span class="text-xs text-muted-foreground px-2 py-0.5 rounded-full bg-accent">{{ $t('monitor.probe.totalCount', { n: stats.total }) }}</span>
        <span class="text-xs text-emerald-600 px-2 py-0.5 rounded-full bg-emerald-500/10">{{ $t('monitor.probe.upCount', { n: stats.up }) }}</span>
        <span class="text-xs text-red-600 px-2 py-0.5 rounded-full bg-red-500/10">{{ $t('monitor.probe.downCount', { n: stats.down }) }}</span>
        <span class="text-xs text-muted-foreground px-2 py-0.5 rounded-full bg-accent">{{ $t('monitor.probe.pausedCount', { n: stats.paused }) }}</span>
        <span class="text-xs text-muted-foreground ml-auto">{{ $t('monitor.probe.hint') }}</span>
        <template #actions>
          <FaButton size="sm" :loading="loading" @click="refresh(false)">
            <span class="i-lucide-refresh-cw mr-1 size-3.5 inline-block" /> {{ $t('common.refresh') }}
          </FaButton>
          <FaButton size="sm" @click="openCreate">
            <span class="i-lucide-plus mr-1 size-3.5 inline-block" /> {{ $t('monitor.probe.create') }}
          </FaButton>
        </template>
      </YdTableToolbar>
      <!-- 列表 -->
      <YdTableFrame>
        <table v-if="probes.length" class="text-sm text-left w-full">
          <thead>
            <tr class="text-xs text-muted-foreground border-b border-border">
              <th class="font-medium px-2 py-1.5">
                {{ $t('common.status') }}
              </th>
              <th class="font-medium px-2 py-1.5">
                {{ $t('common.name') }}
              </th>
              <th class="font-medium px-2 py-1.5">
                {{ $t('common.type') }}
              </th>
              <th class="font-medium px-2 py-1.5">
                {{ $t('monitor.probe.target') }}
              </th>
              <th class="font-medium px-2 py-1.5">
                {{ $t('monitor.probe.interval') }}
              </th>
              <th class="font-medium px-2 py-1.5">
                {{ $t('monitor.probe.lastCheck') }}
              </th>
              <th class="font-medium px-2 py-1.5">
                {{ $t('monitor.probe.lastError') }}
              </th>
              <th class="font-medium px-2 py-1.5 text-right">
                {{ $t('common.operation') }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in probes" :key="row.id" class="border-b border-border/50 last:border-0">
              <td class="px-2 py-2">
                <span class="text-xs flex gap-1.5 whitespace-nowrap items-center">
                  <span class="rounded-full size-2 inline-block" :class="statusClass(row.enabled ? row.status : 'paused')" />
                  {{ statusLabel(row) }}
                </span>
              </td>
              <td class="font-medium px-2 py-2">
                {{ row.name }}
              </td>
              <td class="px-2 py-2">
                <span class="text-xs text-primary px-2 py-0.5 rounded-full bg-primary/10">{{ typeLabel(row.targetType) }}</span>
              </td>
              <td class="text-xs font-mono px-2 py-2 max-w-64 truncate" :title="row.targetType === 'site' ? (siteDomain(row.targetRef) || row.targetRef) : row.targetRef">
                {{ row.targetType === 'site' && siteDomain(row.targetRef) ? `${row.targetRef}（${siteDomain(row.targetRef)}）` : row.targetRef }}
              </td>
              <td class="text-xs text-muted-foreground px-2 py-2 whitespace-nowrap">
                {{ row.intervalSec }}s
              </td>
              <td class="text-xs text-muted-foreground px-2 py-2 whitespace-nowrap">
                {{ fmtTime(row.lastCheckedAt) }}
              </td>
              <td class="text-xs text-red-500 px-2 py-2 max-w-48 truncate" :title="row.lastError">
                {{ row.lastError || '—' }}
              </td>
              <td class="px-2 py-2 text-right whitespace-nowrap">
                <FaSwitch
                  :model-value="row.enabled"
                  @update:model-value="(v: boolean | undefined) => toggleRow(row, !!v)"
                />
                <FaButton size="sm" variant="outline" class="ml-2" :disabled="testing" :title="$t('monitor.probe.testRunTitle')" @click="testRow(row)">
                  {{ $t('monitor.probe.testRun') }}
                </FaButton>
                <FaButton size="sm" variant="outline" class="ml-1" @click="openEdit(row)">
                  {{ $t('common.edit') }}
                </FaButton>
                <FaButton size="sm" variant="outline" class="text-red-500 ml-1" @click="askDelete(row)">
                  {{ $t('common.delete') }}
                </FaButton>
              </td>
            </tr>
          </tbody>
        </table>
        <div v-else class="text-sm text-muted-foreground py-10 flex flex-col gap-2 items-center">
          <span class="i-lucide-radar opacity-40 size-8 inline-block" />
          <span>{{ $t('monitor.probe.empty') }}</span>
          <FaButton size="sm" variant="outline" @click="openCreate">
            {{ $t('monitor.probe.createFirst') }}
          </FaButton>
        </div>
      </YdTableFrame>
    </YdTablePage>

    <!-- 新建 / 编辑弹窗 -->
    <FaModal v-model="modalVisible" :title="editingId ? $t('monitor.probe.editTitle') : $t('monitor.probe.create')" :destroy-on-close="true" class="lg:w-[560px]">
      <div class="flex flex-col gap-3">
        <div class="gap-2 grid grid-cols-1 sm:grid-cols-2">
          <button
            v-for="t in TYPE_OPTIONS"
            :key="t.key"
            class="p-3 text-left border rounded-lg transition-colors"
            :class="form.targetType === t.key ? 'border-primary bg-primary/5' : 'border-border hover:bg-accent/50'"
            @click="applyTemplate(t.key)"
          >
            <div class="text-sm font-medium" :class="form.targetType === t.key ? 'text-primary' : ''">
              {{ $t(t.label) }}
            </div>
            <div class="text-xs text-muted-foreground leading-4 mt-0.5">
              {{ $t(t.desc) }}
            </div>
          </button>
        </div>

        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('common.name') }}</span>
          <FaInput v-model="form.name" :placeholder="$t('monitor.probe.namePlaceholder')" class="flex-1" />
        </div>

        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('monitor.probe.target') }}</span>
          <template v-if="form.targetType === 'site'">
            <YdSelect
              v-model="form.targetRef"
              :placeholder="$t('monitor.probe.selectSite')"
              :options="[
                { label: $t('monitor.probe.selectSite'), value: '', disabled: true },
                ...sites.map(s => ({ label: s.domain ? `${s.name}（${s.domain}）` : s.name, value: s.name })),
              ]"
              size="default"
              button-class="flex-1"
            />
          </template>
          <template v-else-if="form.targetType === 'container'">
            <YdSelect
              v-model="form.targetRef"
              :placeholder="$t('monitor.probe.selectContainer')"
              :options="[
                { label: $t('monitor.probe.selectContainer'), value: '', disabled: true },
                ...containers.map(c => ({ label: `${c.name}（${c.state}）`, value: c.name })),
              ]"
              size="default"
              button-class="flex-1"
            />
          </template>
          <template v-else-if="form.targetType === 'http'">
            <FaInput v-model="form.targetRef" placeholder="https://example.com/health" class="flex-1" />
          </template>
          <template v-else>
            <FaInput v-model="form.targetRef" :placeholder="$t('monitor.probe.targetTcpPlaceholder')" class="flex-1" />
          </template>
        </div>

        <template v-if="form.targetType === 'http' || form.targetType === 'site'">
          <div class="flex gap-3 items-center">
            <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('monitor.probe.methodExpect') }}</span>
            <YdSelect v-model="form.method" :options="['GET', 'HEAD', 'POST']" size="default" button-class="w-24" />
            <FaInput v-model="form.expectStatus" :placeholder="$t('monitor.probe.expectStatusPlaceholder')" class="flex-1" />
          </div>
          <div class="flex gap-3 items-center">
            <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('monitor.probe.responseContains') }}</span>
            <FaInput v-model="form.keyword" :placeholder="$t('monitor.probe.keywordPlaceholder')" class="flex-1" />
          </div>
        </template>

        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('monitor.probe.checkParams') }}</span>
          <div class="text-xs text-muted-foreground flex flex-1 gap-2 items-center">
            <span>{{ $t('monitor.probe.interval') }}</span><FaInput v-model.number="form.intervalSec" class="w-20" />
            <span>{{ $t('monitor.probe.secTimeout') }}</span><FaInput v-model.number="form.timeoutSec" class="w-16" />
            <span>{{ $t('monitor.probe.secRetries') }}</span><FaInput v-model.number="form.retries" class="w-16" />
            <span>{{ $t('monitor.probe.timesDown') }}</span>
          </div>
        </div>

        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">Webhook</span>
          <FaInput v-model="form.webhookUrl" :placeholder="$t('monitor.probe.webhookPlaceholder')" class="flex-1" />
        </div>

        <div class="text-xs text-muted-foreground leading-5">
          {{ $t('monitor.probe.templateHint', { mode: $t(form.targetType === 'container' ? 'monitor.probe.tmplContainer' : 'monitor.probe.tmplHttp') }) }}
        </div>
      </div>
      <template #footer>
        <div class="flex gap-2 items-center">
          <FaButton variant="outline" size="sm" :loading="testing" @click="runTest">
            {{ $t('monitor.probe.testOnce') }}
          </FaButton>
          <div class="flex-1" />
          <FaButton variant="outline" size="sm" :disabled="saving" @click="modalVisible = false">
            {{ $t('common.cancel') }}
          </FaButton>
          <FaButton variant="outline" size="sm" :loading="saving" @click="save(false)">
            {{ $t('monitor.probe.saveDisabled') }}
          </FaButton>
          <FaButton size="sm" :loading="saving" @click="save(true)">
            {{ $t('monitor.probe.saveEnable') }}
          </FaButton>
        </div>
      </template>
    </FaModal>

    <!-- 删除确认 -->
    <YdDangerDelete
      v-model:visible="deleteVisible"
      :title="$t('monitor.probe.deleteTitle', { name: deleteTarget?.name || '' })"
      :name="deleteTarget?.name || ''"
      :loading="deleting"
      @confirm="doDelete"
    />
  </div>
</template>

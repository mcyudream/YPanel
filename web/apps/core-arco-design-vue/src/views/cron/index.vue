<script setup lang="ts">
import type { CronTask, CronTaskLog, ScriptItem } from '@/api/modules/cron'
import type { NodeItem } from '@/api/modules/node'
import type { StorageAccount } from '@/api/modules/storage'
import type { ScheduleSpec } from '@/api/modules/workflow'
import type { YdDataTableColumn } from '@/components/YdDataTable/index.vue'
import { useIntervalFn } from '@vueuse/core'
import api from '@/api'
import apiCron, { scriptApi, scriptRunApi } from '@/api/modules/cron'
import { nodeDisplayName } from '@/api/modules/node'
import { storageApi } from '@/api/modules/storage'
import YdDataTable from '@/components/YdDataTable/index.vue'
import YdNodeSelect from '@/components/YdNodeSelect/index.vue'
import YdScheduleFields from '@/components/YdScheduleFields/index.vue'
import YdTableToolbar from '@/components/YdTableToolbar/index.vue'
import { i18n } from '@/locales'
import { formatScheduleDate, newSchedule, scheduleDescription, scheduleStatus } from '@/utils/schedule'

defineOptions({
  name: 'CronIndex',
})

const tasks = ref<CronTask[]>([])

// ---- 列定义（M67 YdDataTable）：任务名左固定，操作右固定，中间列可拖拽换序 ----
const taskColumns: YdDataTableColumn[] = [
  { key: 'name', label: i18n.global.t('cron.task'), width: 220, fixed: 'left' },
  { key: 'cron', label: i18n.global.t('automation.trigger'), width: 225 },
  { key: 'command', label: i18n.global.t('cron.command'), hidden: 'lg' },
  { key: 'status', label: i18n.global.t('common.status'), width: 150 },
  { key: 'lastRun', label: i18n.global.t('cron.lastRun'), hidden: 'xl' },
  { key: 'actions', label: i18n.global.t('common.operation'), width: 250, fixed: 'right', align: 'right' },
]
const loading = ref(false)

async function load(quiet = false) {
  if (loading.value) {
    return
  }
  loading.value = true
  try {
    const res = await apiCron.list(1, 100)
    tasks.value = res.items
  }
  catch (e) {
    if (!quiet) {
      useFaToast().error(i18n.global.t('cron.opFailed'), { description: e instanceof Error ? e.message : undefined })
    }
  }
  finally {
    loading.value = false
  }
}

// ---- 创建/编辑 ----
const editorVisible = ref(false)
const isCreate = ref(false)
const editorId = ref<number>(0)
const form = ref({ name: '', command: '', timeoutSecs: 300, type: 'shell', payload: '', nodeId: 'local' })
const schedule = ref<ScheduleSpec>(newSchedule('cron'))
const cronNodes = ref<Pick<NodeItem, 'id' | 'name' | 'hostname'>[]>([])
const scriptId = ref<number>()
const saving = ref(false)
// M34：备份类任务的结构化参数（含远程上传选项）
const backupFields = ref({ dbId: '', siteName: '', srcDir: '', name: '', project: '', storageAccountId: 0, keep: 0 })
const structuredTypes = ['db_backup', 'site_backup', 'dir_backup', 'compose_backup']
const isBackupType = computed(() => structuredTypes.includes(form.value.type))
const storageAccounts = ref<StorageAccount[]>([])
// M36：新类型参数
const curlUrls = ref('')
const certId = ref('')
const noPayloadTypes = ['cut_website_log', 'clean']

function loadStorageAccounts() {
  storageApi.list().then((a) => {
    storageAccounts.value = a
  }).catch(() => {
    storageAccounts.value = []
  })
}

function resetBackupFields() {
  backupFields.value = { dbId: '', siteName: '', srcDir: '', name: '', project: '', storageAccountId: 0, keep: 0 }
}

function openCreate() {
  isCreate.value = true
  editorId.value = 0
  form.value = { name: '', command: '', timeoutSecs: 300, type: 'shell', payload: '', nodeId: 'local' }
  schedule.value = newSchedule('cron')
  curlUrls.value = ''
  certId.value = ''
  scriptId.value = undefined
  resetBackupFields()
  editorVisible.value = true
}

function openEdit(t: CronTask) {
  isCreate.value = false
  editorId.value = t.id
  form.value = { name: t.name, command: t.command, timeoutSecs: t.timeoutSecs, type: t.type || 'shell', payload: t.payload || '', nodeId: t.nodeId || 'local' }
  schedule.value = t.schedule ? { ...t.schedule } : { kind: 'cron', cron: t.cron }
  const payload = readPayload(form.value.payload)
  curlUrls.value = Array.isArray(payload.urls) ? payload.urls.join('\n') : ''
  certId.value = payload.certId ? String(payload.certId) : ''
  scriptId.value = Number(payload.scriptId || t.payload) || undefined
  resetBackupFields()
  if (structuredTypes.includes(form.value.type)) {
    try {
      const p = JSON.parse(form.value.payload || '{}')
      backupFields.value = {
        dbId: p.dbId ? String(p.dbId) : '',
        siteName: p.siteName || '',
        srcDir: p.srcDir || '',
        name: p.name || '',
        project: p.project || '',
        storageAccountId: p.storageAccountId || 0,
        keep: p.keep || 0,
      }
    }
    catch {
      // 旧格式（裸 ID）兜底：db_backup 的 payload 直接是实例 ID
      if (/^\d+$/.test(form.value.payload.trim())) {
        backupFields.value.dbId = form.value.payload.trim()
      }
    }
  }
  editorVisible.value = true
}

function buildPayload(): string | null {
  const f = backupFields.value
  const common = { storageAccountId: f.storageAccountId || undefined, keep: f.keep || undefined }
  switch (form.value.type) {
    case 'db_backup':
      if (!f.dbId) {
        useFaToast().warning(i18n.global.t('cron.requireDbId'))
        return null
      }
      return JSON.stringify({ dbId: Number(f.dbId), ...common })
    case 'site_backup':
      if (!f.siteName) {
        useFaToast().warning(i18n.global.t('cron.requireSiteName'))
        return null
      }
      return JSON.stringify({ siteName: f.siteName, ...common })
    case 'dir_backup':
      if (!f.srcDir) {
        useFaToast().warning(i18n.global.t('cron.requireSrcDir'))
        return null
      }
      return JSON.stringify({ srcDir: f.srcDir, name: f.name || undefined, ...common })
    case 'compose_backup':
      if (!f.project) {
        useFaToast().warning(i18n.global.t('cron.requireProject'))
        return null
      }
      return JSON.stringify({ project: f.project, ...common })
    case 'curl': {
      const urls = curlUrls.value.split('\n').map(s => s.trim()).filter(Boolean)
      if (!urls.length) {
        useFaToast().warning(i18n.global.t('cron.requireUrl'))
        return null
      }
      return JSON.stringify({ urls })
    }
    case 'cert_renew':
      if (!certId.value) {
        useFaToast().warning(i18n.global.t('cron.requireCertId'))
        return null
      }
      return JSON.stringify({ certId: Number(certId.value) })
    case 'cut_website_log':
    case 'clean':
      return ''
    case 'script':
      return scriptId.value ? JSON.stringify({ scriptId: Number(scriptId.value) }) : ''
  }
  return form.value.payload
}

function readPayload(raw: string): Record<string, unknown> {
  try {
    return JSON.parse(raw) || {}
  }
  catch {
    return {}
  }
}

async function save() {
  if (!form.value.name || (schedule.value.kind === 'cron' && !schedule.value.cron)) {
    useFaToast().warning(i18n.global.t('cron.requireNameCron'))
    return
  }
  if (isBackupType.value || noPayloadTypes.includes(form.value.type) || ['curl', 'cert_renew', 'script'].includes(form.value.type)) {
    const payload = buildPayload()
    if (payload === null) {
      return
    }
    form.value.payload = payload
  }
  else if (form.value.type === 'shell' && !form.value.command) {
    useFaToast().warning(i18n.global.t('cron.requireCommand'))
    return
  }
  saving.value = true
  try {
    if (isCreate.value) {
      await apiCron.create({ ...form.value, schedule: schedule.value })
      useFaToast().success(i18n.global.t('cron.created'))
    }
    else {
      await apiCron.update(editorId.value, { ...form.value, schedule: schedule.value })
      useFaToast().success(i18n.global.t('cron.saved'))
    }
    editorVisible.value = false
    await load()
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('cron.saveFailed'), { description: e?.message })
  }
  finally {
    saving.value = false
  }
}

async function toggle(t: CronTask) {
  try {
    await apiCron.update(t.id, { enabled: !t.enabled })
    await load()
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('cron.opFailed'), { description: e?.message })
  }
}

async function runNow(t: CronTask) {
  try {
    await apiCron.run(t.id)
    useFaToast().success(i18n.global.t('cron.runTriggered'))
    setTimeout(load, 800, true)
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('cron.runFailed'), { description: e?.message })
  }
}

function remove(t: CronTask) {
  const modal = useFaModal()
  modal.confirm({
    title: i18n.global.t('cron.deleteTitle'),
    content: i18n.global.t('cron.deleteConfirm', { name: t.name }),
    onConfirm: async () => {
      try {
        await apiCron.remove(t.id)
        useFaToast().success(i18n.global.t('cron.deleted'))
        await load()
      }
      catch (e: any) {
        useFaToast().error(i18n.global.t('cron.deleteFailed'), { description: e?.message })
      }
    },
  })
}

// ---- 日志 ----
const logsVisible = ref(false)
const logsTaskId = ref<number | undefined>(undefined)
const logs = ref<CronTaskLog[]>([])
const logsTotal = ref(0)
const logsPage = ref(1)
const logsLoading = ref(false)
const expanded = ref<CronTaskLog | null>(null)

async function openLogs(taskId?: number) {
  logsTaskId.value = taskId
  logsPage.value = 1
  logs.value = []
  expanded.value = null
  logsVisible.value = true
  await loadLogs()
}

async function loadLogs(quiet = false) {
  const taskId = logsTaskId.value
  const page = logsPage.value
  if (quiet && logsLoading.value) {
    return
  }
  logsLoading.value = true
  try {
    const res = await apiCron.logs(taskId, page, 20)
    if (taskId === logsTaskId.value && page === logsPage.value) {
      logs.value = res.items
      logsTotal.value = res.total
      if (expanded.value) {
        expanded.value = res.items.find(item => item.id === expanded.value?.id) || null
      }
    }
  }
  catch (e) {
    if (!quiet) {
      useFaToast().error(i18n.global.t('cron.opFailed'), { description: e instanceof Error ? e.message : undefined })
    }
  }
  finally {
    logsLoading.value = false
  }
}

function fmtTime(iso?: string | null) {
  return formatScheduleDate(iso)
}

function taskSchedule(t: CronTask): ScheduleSpec {
  return t.schedule || { kind: 'cron', cron: t.cron }
}

function taskNode(t: CronTask) {
  if (!t.nodeId || t.nodeId === 'local') {
    return i18n.global.t('components.ydNodeSelect.local')
  }
  return nodeDisplayName(cronNodes.value.find(n => n.id === t.nodeId) || { id: t.nodeId, name: '' })
}

onMounted(() => {
  load()
  loadStorageAccounts()
  api.get('api/v1/nodes', { silent: true }).then((res) => {
    cronNodes.value = res.data as NodeItem[]
  }).catch(() => {})
})

let active = true
onActivated(() => {
  active = true
})
onDeactivated(() => {
  active = false
})
const { pause: stopRefresh } = useIntervalFn(() => {
  if (active && !editorVisible.value) {
    void load(true)
    if (logsVisible.value) {
      void loadLogs(true)
    }
  }
}, 5000)
onBeforeUnmount(stopRefresh)

// ---- 脚本库（M36） ----
const scriptsVisible = ref(false)
const scripts = ref<ScriptItem[]>([])
const scriptMode = ref<'list' | 'edit'>('list')
const scriptForm = ref({ id: 0, name: '', content: '' })
const scriptSaving = ref(false)
const runBusyId = ref(0)
const runResult = ref<{ name: string, success: boolean, output: string } | null>(null)

async function openScripts() {
  scriptsVisible.value = true
  scriptMode.value = 'list'
  runResult.value = null
  await loadScripts()
}

async function loadScripts() {
  try {
    scripts.value = await scriptApi.list()
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('cron.scriptListLoadFailed'), { description: e?.message })
  }
}

function newScript() {
  scriptForm.value = { id: 0, name: '', content: '' }
  scriptMode.value = 'edit'
}

function editScript(s: ScriptItem) {
  scriptForm.value = { id: s.id, name: s.name, content: s.content }
  scriptMode.value = 'edit'
}

async function saveScript() {
  if (!scriptForm.value.name || !scriptForm.value.content) {
    useFaToast().warning(i18n.global.t('cron.scriptRequired'))
    return
  }
  scriptSaving.value = true
  try {
    if (scriptForm.value.id) {
      await scriptApi.update(scriptForm.value.id, scriptForm.value)
    }
    else {
      await scriptApi.create(scriptForm.value)
    }
    useFaToast().success(i18n.global.t('cron.savedShort'))
    scriptMode.value = 'list'
    await loadScripts()
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('cron.saveFailed'), { description: e?.message })
  }
  finally {
    scriptSaving.value = false
  }
}

function removeScript(s: ScriptItem) {
  useFaModal().confirm({
    title: i18n.global.t('cron.scriptDeleteTitle'),
    content: i18n.global.t('cron.scriptDeleteConfirm', { name: s.name }),
    onConfirm: async () => {
      await scriptApi.remove(s.id)
      useFaToast().success(i18n.global.t('cron.deleted'))
      await loadScripts()
    },
  })
}

async function runScript(s: ScriptItem) {
  runBusyId.value = s.id
  runResult.value = null
  try {
    const out = await scriptRunApi.run(s.id)
    runResult.value = { name: s.name, success: out.success, output: out.output || i18n.global.t('cron.noOutput') }
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('cron.execFailed'), { description: e?.message })
  }
  finally {
    runBusyId.value = 0
  }
}
</script>

<template>
  <div class="yd-page-fill">
    <YdTablePage>
      <YdTableToolbar>
        <template #actions>
          <FaButton variant="outline" size="sm" @click="openScripts()">
            <FaIcon name="i-lucide:scroll" class="mr-1" /> {{ $t('cron.scripts') }}
          </FaButton>
          <FaButton variant="outline" size="sm" @click="openLogs()">
            <FaIcon name="i-lucide:scroll-text" class="mr-1" /> {{ $t('cron.allRecords') }}
          </FaButton>
          <FaButton v-auth="['cron:write']" size="sm" @click="openCreate">
            <FaIcon name="i-lucide:plus" class="mr-1" /> {{ $t('cron.newTask') }}
          </FaButton>
        </template>
      </YdTableToolbar>

      <YdDataTable
        :columns="taskColumns"
        :rows="tasks"
        storage-key="cron"
        :loading="loading && !tasks.length"
        :empty-text="$t('cron.noTasks')"
      >
        <template #cell-name="{ item: t }">
          <div class="font-medium">
            {{ t.name }}
          </div>
          <div class="text-xs text-muted-foreground">
            {{ taskNode(t) }} · {{ $t('cron.timeout', { n: t.timeoutSecs }) }}
          </div>
        </template>
        <template #cell-cron="{ item: t }">
          <div class="text-xs font-medium">
            {{ $t(`automation.kind.${taskSchedule(t).kind}`) }}
          </div>
          <div class="text-xs text-muted-foreground max-w-52 break-words">
            {{ scheduleDescription(taskSchedule(t)) }}
          </div>
          <div v-if="t.nextRunAt && taskSchedule(t).kind === 'cron'" class="text-xs text-muted-foreground">
            {{ $t('automation.next') }} {{ formatScheduleDate(t.nextRunAt, taskSchedule(t).timeZone) }}
          </div>
        </template>
        <template #cell-command="{ item: t }">
          <span class="text-xs text-muted-foreground font-mono max-w-72 block truncate" :title="t.command">{{ t.command }}</span>
        </template>
        <template #cell-status="{ item: t }">
          <span class="text-xs px-2 py-0.5 rounded-full inline-flex gap-1.5 items-center" :class="t.enabled ? 'bg-emerald-500/10 text-emerald-600' : 'bg-muted text-muted-foreground'">
            <span class="rounded-full size-1.5 inline-block" :class="t.enabled ? 'animate-pulse bg-current' : 'bg-current'" />
            {{ t.enabled ? $t('common.enabled') : $t('common.disabled') }}
          </span>
          <div v-if="t.enabled && t.scheduleStatus" class="text-xs text-muted-foreground mt-1">
            {{ scheduleStatus(t.scheduleStatus) }}
          </div>
          <span
            v-if="t.lastSuccess !== null && t.lastSuccess !== undefined"
            class="text-xs ml-1.5 px-2 py-0.5 rounded-full"
            :class="t.lastSuccess ? 'bg-emerald-500/10 text-emerald-600' : 'bg-red-500/10 text-red-600'"
          >
            {{ t.lastSuccess ? $t('common.success') : $t('common.failed') }}
          </span>
        </template>
        <template #cell-lastRun="{ item: t }">
          <span class="text-xs text-muted-foreground tabular-nums">{{ fmtTime(t.lastRunAt) }}</span>
        </template>
        <template #cell-actions="{ item: t }">
          <div class="flex gap-1 items-center justify-end">
            <FaButton v-auth="['cron:write']" variant="outline" size="sm" @click="runNow(t)">
              {{ $t('cron.run') }}
            </FaButton>
            <FaButton variant="ghost" size="sm" @click="openLogs(t.id)">
              {{ $t('cron.record') }}
            </FaButton>
            <FaButton v-auth="['cron:write']" variant="ghost" size="icon-sm" :title="t.enabled ? $t('common.disabled') : $t('common.enabled')" @click="toggle(t)">
              <FaIcon :name="t.enabled ? 'i-lucide:pause' : 'i-lucide:play'" class="text-sm" />
            </FaButton>
            <FaButton v-auth="['cron:write']" variant="ghost" size="icon-sm" :title="$t('common.edit')" @click="openEdit(t)">
              <FaIcon name="i-lucide:pen-line" class="text-sm" />
            </FaButton>
            <FaDropdown v-auth="['cron:write']" :items="[[{ label: $t('common.delete'), variant: 'destructive', handle: () => remove(t) }]]">
              <FaButton variant="ghost" size="icon-sm" :title="$t('common.operation')" :aria-label="$t('common.operation')">
                <FaIcon name="i-lucide:ellipsis" />
              </FaButton>
            </FaDropdown>
          </div>
        </template>
      </YdDataTable>
    </YdTablePage>

    <!-- 创建/编辑 -->
    <FaModal v-model="editorVisible" :title="isCreate ? $t('cron.createTitle') : $t('cron.editTitle', { name: form.name })" :destroy-on-close="true">
      <div class="flex flex-col gap-3">
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-24">{{ $t('cron.taskName') }}</span>
          <FaInput v-model="form.name" :placeholder="$t('cron.namePh')" class="flex-1" />
        </div>
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-24">{{ $t('cron.taskType') }}</span>
          <YdSelect
            v-model="form.type"
            :options="[
              { label: $t('cron.typeShell'), value: 'shell' },
              { label: $t('cron.typeDbBackup'), value: 'db_backup' },
              { label: $t('cron.typeSiteBackup'), value: 'site_backup' },
              { label: $t('cron.typeDirBackup'), value: 'dir_backup' },
              { label: $t('cron.typeComposeBackup'), value: 'compose_backup' },
              { label: $t('cron.typeCurl'), value: 'curl' },
              { label: $t('cron.typeCutLog'), value: 'cut_website_log' },
              { label: $t('cron.typeClean'), value: 'clean' },
              { label: $t('cron.typeCertRenew'), value: 'cert_renew' },
              { label: $t('cron.typeContainerOp'), value: 'container_op' },
              { label: $t('cron.typeScript'), value: 'script' },
            ]"
            size="default"
            button-class="flex-1"
          />
        </div>
        <div v-if="form.type === 'shell' || form.type === 'script'" class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-24">{{ $t('nodes.targetNode') }}</span>
          <YdNodeSelect
            v-model="form.nodeId"
            :nodes="cronNodes"
            size="default"
          />
        </div>
        <div v-if="form.type === 'shell'" class="flex gap-3 items-start">
          <span class="text-sm text-muted-foreground shrink-0 w-24">{{ $t('cron.command') }}</span>
          <textarea
            v-model="form.command"
            class="text-[13px] font-mono p-2 outline-none border border-input rounded-md bg-background flex-1 h-24 w-full resize-y focus:ring-1 focus:ring-primary"
            :placeholder="$t('cron.cmdPh')"
            spellcheck="false"
          />
        </div>
        <div v-if="form.type === 'db_backup'" class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-24">{{ $t('cron.instanceId') }}</span>
          <FaInput v-model="backupFields.dbId" type="number" :placeholder="$t('cron.instanceIdPh')" class="flex-1" />
        </div>
        <div v-if="form.type === 'site_backup'" class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-24">{{ $t('cron.siteName') }}</span>
          <FaInput v-model="backupFields.siteName" :placeholder="$t('cron.siteNamePh')" class="flex-1" />
        </div>
        <template v-if="form.type === 'dir_backup'">
          <div class="flex gap-3 items-center">
            <span class="text-sm text-muted-foreground shrink-0 w-24">{{ $t('cron.srcDir') }}</span>
            <FaInput v-model="backupFields.srcDir" :placeholder="$t('cron.srcDirPh')" class="flex-1" />
          </div>
          <div class="flex gap-3 items-center">
            <span class="text-sm text-muted-foreground shrink-0 w-24">{{ $t('cron.archiveName') }}</span>
            <FaInput v-model="backupFields.name" :placeholder="$t('cron.archiveNamePh')" class="flex-1" />
          </div>
        </template>
        <div v-if="form.type === 'compose_backup'" class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-24">{{ $t('cron.projectName') }}</span>
          <FaInput v-model="backupFields.project" :placeholder="$t('cron.projectNamePh')" class="flex-1" />
        </div>
        <template v-if="isBackupType">
          <div class="flex gap-3 items-center">
            <span class="text-sm text-muted-foreground shrink-0 w-24">{{ $t('cron.remoteStorage') }}</span>
            <div class="flex flex-1 gap-2 items-center">
              <YdSelect
                v-model="backupFields.storageAccountId" class="w-52"
                :options="[{ label: $t('cron.localOnly'), value: 0 }, ...storageAccounts.map(a => ({ label: a.name, value: a.id }))]"
              />
              <template v-if="backupFields.storageAccountId">
                <span class="text-xs text-muted-foreground">{{ $t('cron.keepCount') }}</span>
                <FaInput v-model="backupFields.keep" type="number" class="w-20" :placeholder="$t('cron.keepPh')" />
              </template>
              <span v-if="!storageAccounts.length" class="text-xs text-muted-foreground">
                {{ $t('cron.noStorage') }}
              </span>
            </div>
          </div>
        </template>
        <div v-if="form.type === 'curl'" class="flex gap-3 items-start">
          <span class="text-sm text-muted-foreground shrink-0 w-24">{{ $t('cron.urlList') }}</span>
          <textarea
            v-model="curlUrls"
            class="text-[13px] font-mono p-2 outline-none border border-input rounded-md bg-background flex-1 h-20 w-full resize-y focus:ring-1 focus:ring-primary"
            :placeholder="$t('cron.urlListPh')"
            spellcheck="false"
          />
        </div>
        <div v-if="form.type === 'cert_renew'" class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-24">{{ $t('cron.certId') }}</span>
          <FaInput v-model="certId" type="number" :placeholder="$t('cron.certIdPh')" class="flex-1" />
        </div>
        <div v-if="form.type === 'cut_website_log'" class="text-xs text-muted-foreground flex gap-3 items-center">
          <span class="shrink-0 w-24">{{ $t('cron.note') }}</span>
          <span>{{ $t('cron.cutLogNote') }}</span>
        </div>
        <div v-if="form.type === 'clean'" class="text-xs text-muted-foreground flex gap-3 items-center">
          <span class="shrink-0 w-24">{{ $t('cron.note') }}</span>
          <span>{{ $t('cron.cleanNote') }}</span>
        </div>
        <div v-if="form.type === 'container_op'" class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-24">{{ $t('cron.containerOp') }}</span>
          <FaInput v-model="form.payload" placeholder="{&quot;container&quot;:&quot;web&quot;,&quot;action&quot;:&quot;restart&quot;}" class="flex-1" />
        </div>
        <div v-if="form.type === 'script'" class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-24">{{ $t('cron.scriptId') }}</span>
          <FaInput v-model="scriptId" type="number" :placeholder="$t('cron.scriptIdPh')" class="flex-1" />
        </div>
        <YdScheduleFields v-model="schedule" />
        <div v-if="schedule.kind === 'cron'" class="flex flex-wrap gap-1.5">
          <FaButton
            v-for="preset in ['*/1 * * * *', '*/5 * * * *', '0 * * * *', '0 3 * * *', '0 3 * * 1']"
            :key="preset"
            size="sm"
            variant="outline"
            class="text-xs text-muted-foreground font-mono"
            @click="schedule.cron = preset"
          >
            {{ preset }}
          </FaButton>
        </div>
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-24">{{ $t('cron.timeoutSecs') }}</span>
          <FaInput v-model="form.timeoutSecs" type="number" class="w-32" />
        </div>
      </div>
      <template #footer>
        <FaButton variant="outline" @click="editorVisible = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton :loading="saving" @click="save">
          {{ $t('common.save') }}
        </FaButton>
      </template>
    </FaModal>

    <!-- 执行记录 -->
    <FaModal v-model="logsVisible" :title="logsTaskId ? $t('cron.recordsTitle', { id: logsTaskId }) : $t('cron.allRecords')" class="max-w-4xl!" :destroy-on-close="true">
      <div class="border rounded-lg overflow-x-auto">
        <table class="text-sm w-full">
          <thead class="text-xs text-muted-foreground text-left bg-muted/50">
            <tr>
              <th class="px-3 py-2">
                {{ $t('cron.startTime') }}
              </th>
              <th class="px-3 py-2">
                {{ $t('cron.task') }}
              </th>
              <th class="px-3 py-2">
                {{ $t('cron.trigger') }}
              </th>
              <th class="px-3 py-2">
                {{ $t('cron.result') }}
              </th>
              <th class="px-3 py-2 text-right">
                {{ $t('cron.duration') }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="logsLoading && !logs.length">
              <td colspan="5" class="text-muted-foreground px-3 py-8 text-center">
                {{ $t('common.loading') }}
              </td>
            </tr>
            <tr v-else-if="!logs.length">
              <td colspan="5" class="text-muted-foreground px-3 py-8 text-center">
                {{ $t('cron.noRecords') }}
              </td>
            </tr>
            <template v-for="l in logs" :key="l.id">
              <tr class="border-t cursor-pointer hover:bg-accent/30" @click="expanded = expanded?.id === l.id ? null : l">
                <td class="text-xs text-muted-foreground px-3 py-2 tabular-nums">
                  {{ fmtTime(l.startAt) }}
                </td>
                <td class="px-3 py-2">
                  {{ l.taskName }}
                </td>
                <td class="text-xs text-muted-foreground px-3 py-2">
                  {{ $t(`automation.kind.${l.trigger}`) }}
                </td>
                <td class="px-3 py-2">
                  <span class="text-xs px-2 py-0.5 rounded-full" :class="l.success ? 'bg-emerald-500/10 text-emerald-600' : l.status === 'running' ? 'bg-muted text-muted-foreground' : 'bg-red-500/10 text-red-600'">
                    {{ scheduleStatus(l.status || (l.endAt ? l.success ? 'success' : 'failed' : 'running')) }}
                  </span>
                </td>
                <td class="text-xs text-muted-foreground px-3 py-2 text-right tabular-nums">
                  {{ (l.durationMs / 1000).toFixed(1) }}s
                </td>
              </tr>
              <tr v-if="expanded?.id === l.id">
                <td colspan="5" class="p-0 bg-muted/30">
                  <pre class="text-xs leading-relaxed font-mono p-3 max-h-64 overflow-auto">{{ l.output || $t('cron.noOutput') }}</pre>
                </td>
              </tr>
            </template>
          </tbody>
        </table>
      </div>
      <div class="mt-3 flex justify-end">
        <div class="text-sm text-muted-foreground flex gap-2 items-center">
          <FaButton variant="outline" size="sm" :disabled="logsPage <= 1" @click="logsPage--; loadLogs()">
            {{ $t('cron.prevPage') }}
          </FaButton>
          <span>{{ logsPage }} / {{ Math.max(1, Math.ceil(logsTotal / 20)) }} · {{ $t('common.total', { n: logsTotal }) }}</span>
          <FaButton variant="outline" size="sm" :disabled="logsPage >= Math.ceil(logsTotal / 20)" @click="logsPage++; loadLogs()">
            {{ $t('cron.nextPage') }}
          </FaButton>
        </div>
      </div>
      <template #footer>
        <FaButton variant="outline" @click="logsVisible = false">
          {{ $t('common.close') }}
        </FaButton>
      </template>
    </FaModal>

    <!-- M36：脚本库 -->
    <FaModal v-model="scriptsVisible" :title="$t('cron.scripts')" class="max-w-3xl!" :destroy-on-close="true">
      <div v-if="scriptMode === 'list'">
        <div class="mb-2 flex gap-2 items-center">
          <span class="text-xs text-muted-foreground">{{ $t('cron.scriptsDesc') }}</span>
          <FaButton size="sm" class="ml-auto" @click="newScript">
            <FaIcon name="i-lucide:plus" class="mr-1" /> {{ $t('cron.newScript') }}
          </FaButton>
        </div>
        <div class="border rounded-lg overflow-hidden">
          <table class="text-sm w-full">
            <thead class="text-xs text-muted-foreground text-left bg-muted/50">
              <tr>
                <th class="px-3 py-2">
                  {{ $t('common.name') }}
                </th>
                <th class="px-3 py-2 hidden md:table-cell">
                  {{ $t('cron.contentPreview') }}
                </th>
                <th class="px-3 py-2 text-right">
                  {{ $t('common.operation') }}
                </th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="!scripts.length">
                <td colspan="3" class="text-muted-foreground px-3 py-8 text-center">
                  {{ $t('cron.noScripts') }}
                </td>
              </tr>
              <tr v-for="s in scripts" :key="s.id" class="border-t hover:bg-accent/30">
                <td class="font-medium px-3 py-2">
                  {{ s.name }}
                </td>
                <td class="text-xs text-muted-foreground font-mono px-3 py-2 max-w-64 hidden truncate md:table-cell">
                  {{ s.content.split('\n')[0] }}
                </td>
                <td class="px-3 py-2 text-right">
                  <FaButton variant="ghost" size="sm" :loading="runBusyId === s.id" @click="runScript(s)">
                    {{ $t('cron.run') }}
                  </FaButton>
                  <FaButton variant="ghost" size="sm" @click="editScript(s)">
                    {{ $t('common.edit') }}
                  </FaButton>
                  <FaButton variant="ghost" size="sm" class="text-red-500!" @click="removeScript(s)">
                    {{ $t('common.delete') }}
                  </FaButton>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-if="runResult" class="mt-3 p-3 border rounded-lg" :class="runResult.success ? 'border-emerald-500/30' : 'border-red-500/40'">
          <div class="text-xs mb-1" :class="runResult.success ? 'text-emerald-600' : 'text-red-500'">
            {{ runResult.name }} · {{ runResult.success ? $t('common.success') : $t('common.failed') }}
          </div>
          <pre class="text-xs leading-relaxed font-mono max-h-40 overflow-auto">{{ runResult.output }}</pre>
        </div>
      </div>
      <div v-else class="flex flex-col gap-3">
        <FaInput v-model="scriptForm.name" :placeholder="$t('cron.scriptNamePh')" class="w-full" />
        <textarea
          v-model="scriptForm.content"
          class="text-[13px] font-mono p-2 outline-none border border-input rounded-md bg-background h-56 w-full resize-y focus:ring-1 focus:ring-primary"
          :placeholder="$t('cron.scriptContentPh')"
          spellcheck="false"
        />
      </div>
      <template #footer>
        <template v-if="scriptMode === 'list'">
          <FaButton variant="outline" @click="scriptsVisible = false">
            {{ $t('common.close') }}
          </FaButton>
        </template>
        <template v-else>
          <FaButton variant="outline" @click="scriptMode = 'list'">
            {{ $t('cron.backToList') }}
          </FaButton>
          <FaButton :loading="scriptSaving" @click="saveScript">
            {{ $t('common.save') }}
          </FaButton>
        </template>
      </template>
    </FaModal>
  </div>
</template>

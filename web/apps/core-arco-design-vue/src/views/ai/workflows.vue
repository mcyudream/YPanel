<script setup lang="ts">
import type { WindowInstance } from '@yudream/yudream-webos-core'
import type { Workflow, WorkflowInput, WorkflowRun } from '@/api/modules/workflow'
import { useI18n } from 'vue-i18n'
import workflowApi from '@/api/modules/workflow'
import YdWorkflowEditor from '@/components/YdWorkflowEditor/index.vue'
import { cloneWorkflow, formatScheduleDate, newSchedule, scheduleDescription, scheduleStatus, workflowStepTarget } from '@/utils/schedule'

const props = defineProps<{ win?: WindowInstance }>()
const { t } = useI18n()
const { auth } = useAppAuth()
const account = useAppAccountStore()
const route = useRoute()
const rows = ref<Workflow[]>([])
const total = ref(0)
const page = ref(1)
const loading = ref(false)
const loadError = ref('')
const editor = ref(false)
const editorID = ref<number>()
const form = ref<WorkflowInput>(emptyWorkflow())
const active = ref<Workflow>()
const logsOpen = ref(false)
const logs = ref<WorkflowRun[]>([])
const logPage = ref(1)
const logTotal = ref(0)
const logError = ref('')
const logLoading = ref(false)
const expanded = ref<number>()
const canWrite = computed(() => auth('workflow:write'))
const pendingRun = ref(0)
const canceling = ref<number>()
let listRequest = 0
let logRequest = 0

function emptyWorkflow(): WorkflowInput {
  return { name: '', nodeId: 'local', schedule: newSchedule('manual'), steps: [{ type: 'check_node' }], enabled: false, shared: false }
}

function showError(error: unknown) {
  useFaToast().error(t('cron.opFailed'), { description: error instanceof Error ? error.message : undefined })
}

async function load() {
  const request = ++listRequest
  loading.value = true
  loadError.value = ''
  try {
    const data = await workflowApi.list(page.value)
    if (request === listRequest) {
      rows.value = data.items
      total.value = data.total
    }
  }
  catch (e) {
    if (request === listRequest) {
      loadError.value = e instanceof Error ? e.message : t('cron.opFailed')
    }
  }
  finally {
    if (request === listRequest) {
      loading.value = false
    }
  }
}

function openEditor(row?: Workflow) {
  editorID.value = row?.id
  form.value = row ? cloneWorkflow(row) : emptyWorkflow()
  editor.value = true
}

async function loadRuns() {
  if (!logsOpen.value || !active.value || logLoading.value) {
    return
  }
  const request = ++logRequest
  logLoading.value = true
  logError.value = ''
  try {
    const data = await workflowApi.runs(active.value.id, logPage.value)
    if (request === logRequest) {
      logs.value = data.items
      logTotal.value = data.total
      if (expanded.value === undefined && data.items.length) {
        expanded.value = data.items[0]?.id
      }
    }
  }
  catch (e) {
    if (request === logRequest) {
      logError.value = e instanceof Error ? e.message : t('cron.opFailed')
    }
  }
  finally {
    if (request === logRequest) {
      logLoading.value = false
    }
  }
}

function openRuns(row: Workflow) {
  logRequest++
  active.value = row
  logLoading.value = false
  logs.value = []
  logPage.value = 1
  logTotal.value = 0
  expanded.value = undefined
  logsOpen.value = true
  void loadRuns()
}

function changeLogPage(nextPage: number) {
  logPage.value = nextPage
  expanded.value = undefined
  void loadRuns()
}

async function cancelRun(run: WorkflowRun) {
  const id = active.value?.id
  const userId = account.userId
  if (!id || canceling.value !== undefined) {
    return
  }
  canceling.value = run.id
  try {
    await workflowApi.cancelRun(id, run.id)
    if (userId === account.userId && active.value?.id === id) {
      await loadRuns()
    }
  }
  catch (e) {
    if (userId === account.userId) {
      showError(e)
    }
  }
  finally {
    canceling.value = undefined
  }
}

function run(row: Workflow) {
  useFaModal().confirm({
    title: t('cron.run'),
    content: t('automation.runConfirm', { name: row.name }),
    onConfirm: async () => {
      pendingRun.value = row.id
      try {
        await workflowApi.run(row.id)
        openRuns(row)
        useFaToast().success(t('automation.runSubmitted'))
      }
      catch (e) {
        showError(e)
      }
      finally {
        pendingRun.value = 0
      }
    },
  })
}

function actions(row: Workflow) {
  return [[
    { label: t(row.enabled ? 'common.disabled' : 'common.enabled'), handle: async () => {
      try {
        await workflowApi.setEnabled(row.id, !row.enabled)
        await load()
      }
      catch (e) {
        showError(e)
      }
    } },
    { label: t('common.delete'), variant: 'destructive' as const, handle: () => {
      useFaModal().confirm({
        title: t('common.delete'),
        content: t('automation.deleteConfirm', { name: row.name }),
        onConfirm: async () => {
          try {
            await workflowApi.remove(row.id)
            if (rows.value.length === 1 && page.value > 1) {
              page.value--
            }
            await load()
          }
          catch (e) {
            showError(e)
          }
        },
      })
    } },
  ]]
}

function saved() {
  useFaToast().success(t('automation.saved'))
  void load()
}

async function openLinked(id: number, action: unknown) {
  const uid = account.userId
  try {
    const row = await workflowApi.get(id)
    if (uid !== account.userId) {
      return
    }
    if (action === 'edit' && row.canEdit) {
      openEditor(row)
    }
    else {
      openRuns(row)
    }
  }
  catch (e) {
    showError(e)
  }
}

watch(() => props.win?.launchOptions ?? (route.path === '/ai/workflows' ? route.query : undefined), (link) => {
  const id = Number(link?.workflow)
  if (Number.isSafeInteger(id) && id > 0) {
    void openLinked(id, link?.action)
  }
}, { immediate: true })
watch(logsOpen, (open) => {
  if (!open) {
    logRequest++
  }
})
watch(() => account.userId, () => {
  listRequest++
  logRequest++
  rows.value = []
  logs.value = []
  editor.value = false
  logsOpen.value = false
})
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  void load()
  timer = setInterval(() => {
    if (logsOpen.value) {
      void loadRuns()
    }
    else if (!editor.value && !loading.value) {
      void load()
    }
  }, 5000)
})
onBeforeUnmount(() => {
  listRequest++
  logRequest++
  clearInterval(timer)
})
</script>

<template>
  <div class="yd-page-fill">
    <YdTablePage>
      <YdTableToolbar>
        <template #actions>
          <FaButton v-if="canWrite" @click="openEditor()">
            <FaIcon name="i-lucide:plus" />{{ t('automation.newWorkflow') }}
          </FaButton>
        </template>
      </YdTableToolbar>
      <YdTableFrame :scroll-key="page">
        <p v-if="loadError" role="alert" class="text-sm text-destructive">
          {{ loadError }}
        </p>
        <p v-else-if="!rows.length" class="text-sm text-muted-foreground px-4 py-12 text-center">
          {{ t(loading ? 'common.loading' : 'automation.empty') }}
        </p>
        <div v-else class="p-3 space-y-3">
          <article v-for="row in rows" :key="row.id" class="p-4 border rounded-lg flex flex-wrap gap-x-5 gap-y-3 items-center">
            <div class="flex-1 basis-56 min-w-0 space-y-1.5">
              <div class="flex flex-wrap gap-x-2 gap-y-1 items-center">
                <h2 class="text-sm font-semibold break-words">
                  {{ row.name }}
                </h2>
                <span v-if="row.shared" class="text-xs text-muted-foreground px-1.5 py-0.5 rounded bg-muted">{{ t('automation.shared') }}</span>
              </div>
              <div class="text-xs text-muted-foreground flex flex-wrap gap-x-2 gap-y-1">
                <span>{{ t(`automation.kind.${row.schedule.kind}`) }}</span>
                <span v-if="scheduleDescription(row.schedule)">{{ scheduleDescription(row.schedule) }}</span>
                <span>{{ t('automation.stepCount', { count: row.steps.length }) }}</span>
              </div>
              <div class="text-xs flex flex-wrap gap-x-3 gap-y-1">
                <span :class="row.enabled ? 'text-primary' : 'text-muted-foreground'">{{ scheduleStatus(row.scheduleStatus) }}</span>
                <span v-if="row.nextRunAt" class="text-muted-foreground">{{ t('automation.next') }} {{ formatScheduleDate(row.nextRunAt, row.schedule.timeZone) }}</span>
                <span v-if="row.lastRunAt" class="text-muted-foreground">{{ t('cron.lastRun') }} {{ formatScheduleDate(row.lastRunAt) }} · {{ t(row.lastSuccess ? 'common.success' : 'common.failed') }}</span>
              </div>
            </div>
            <div class="flex flex-wrap gap-1.5 items-center">
              <FaButton v-if="canWrite" size="sm" variant="outline" :disabled="!row.enabled || pendingRun > 0" :title="row.enabled ? '' : t('automation.requiresEnabled')" @click="run(row)">
                {{ t('cron.run') }}
              </FaButton>
              <FaButton size="sm" variant="ghost" @click="openRuns(row)">
                {{ t('automation.runLogs') }}
              </FaButton>
              <FaButton v-if="row.canEdit" size="sm" variant="ghost" @click="openEditor(row)">
                {{ t('common.edit') }}
              </FaButton>
              <FaDropdown v-if="row.canEdit" :items="actions(row)">
                <FaButton size="icon-sm" variant="ghost" :title="t('common.operation')" :aria-label="t('common.operation')">
                  <FaIcon name="i-lucide:ellipsis" />
                </FaButton>
              </FaDropdown>
            </div>
          </article>
        </div>
        <template v-if="total > 20" #footer>
          <div class="text-sm ms-auto flex flex-wrap gap-2 items-center">
            <FaButton size="sm" variant="outline" :disabled="page <= 1 || loading" @click="page--; load()">
              {{ t('cron.prevPage') }}
            </FaButton>
            <span>{{ page }} / {{ Math.ceil(total / 20) }}</span>
            <FaButton size="sm" variant="outline" :disabled="page * 20 >= total || loading" @click="page++; load()">
              {{ t('cron.nextPage') }}
            </FaButton>
          </div>
        </template>
      </YdTableFrame>
    </YdTablePage>
    <YdWorkflowEditor v-if="editor" v-model="editor" :input="form" :workflow-id="editorID" @saved="saved" />
    <FaModal v-model="logsOpen" :destroy-on-close="true" :title="active ? `${t('automation.runLogs')} · ${active.name}` : t('automation.runLogs')" class="max-w-3xl!">
      <p v-if="logError" role="alert" class="text-sm text-destructive mb-3">
        {{ logError }}
      </p>
      <p v-if="!logs.length" class="text-sm text-muted-foreground py-6 text-center">
        {{ t(logLoading ? 'common.loading' : 'cron.noRecords') }}
      </p>
      <div v-else class="space-y-2">
        <article v-for="row in logs" :key="row.id" class="border rounded-lg overflow-hidden">
          <div class="flex flex-wrap gap-1 min-w-0 items-center">
            <FaButton variant="ghost" class="flex-1 min-w-0 px-3! py-2! h-auto! justify-start!" :aria-expanded="expanded === row.id" @click="expanded = expanded === row.id ? undefined : row.id">
              <FaIcon :name="expanded === row.id ? 'i-lucide:chevron-down' : 'i-lucide:chevron-right'" />
              <span class="text-xs text-left flex flex-wrap gap-x-2 gap-y-1">
                <span class="font-semibold">{{ scheduleStatus(row.status) }}</span>
                <span>{{ formatScheduleDate(row.startAt) }}</span>
                <span class="text-muted-foreground">{{ t(`automation.kind.${row.trigger}`) }} · #{{ row.id }}</span>
              </span>
            </FaButton>
            <FaButton v-if="row.canCancel" variant="outline" size="sm" class="mx-2" :loading="canceling === row.id" :disabled="canceling !== undefined" @click="cancelRun(row)">
              {{ t('automation.cancelRun') }}
            </FaButton>
          </div>
          <div v-if="expanded === row.id" class="p-3 border-t space-y-2">
            <p v-if="row.output" class="text-xs text-muted-foreground break-words">
              {{ row.output }}
            </p>
            <p v-if="row.status === 'running'" class="text-xs text-muted-foreground">
              {{ t('automation.runningLog') }}
            </p>
            <ol class="space-y-2">
              <li v-for="step in row.steps" :key="step.index" class="text-xs p-2 rounded bg-muted/40 space-y-1">
                <div class="flex flex-wrap gap-x-2 gap-y-1 items-center justify-between">
                  <span class="font-medium break-all">{{ step.index + 1 }}. {{ t(`automation.steps.${step.step.type}`) }} <span class="text-muted-foreground">{{ workflowStepTarget(step.step) }}</span></span>
                  <span>{{ scheduleStatus(step.status) }}<template v-if="step.exitCode != null"> · {{ t('automation.exitCode', { code: step.exitCode }) }}</template></span>
                </div>
                <p v-if="step.error" class="text-destructive break-all">
                  {{ step.error }}
                </p>
                <pre v-if="step.output" class="text-xs text-muted-foreground whitespace-pre-wrap break-all">{{ step.output }}</pre>
              </li>
            </ol>
          </div>
        </article>
      </div>
      <template #footer>
        <div v-if="logTotal > 10" class="text-xs mr-auto flex gap-2 items-center">
          <FaButton size="sm" variant="outline" :disabled="logPage <= 1 || logLoading" @click="changeLogPage(logPage - 1)">
            {{ t('cron.prevPage') }}
          </FaButton>
          <span>{{ logPage }} / {{ Math.ceil(logTotal / 10) }}</span>
          <FaButton size="sm" variant="outline" :disabled="logPage * 10 >= logTotal || logLoading" @click="changeLogPage(logPage + 1)">
            {{ t('cron.nextPage') }}
          </FaButton>
        </div>
        <FaButton variant="outline" @click="logsOpen = false">
          {{ t('common.close') }}
        </FaButton>
      </template>
    </FaModal>
  </div>
</template>

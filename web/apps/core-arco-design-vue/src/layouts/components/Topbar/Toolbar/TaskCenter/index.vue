<script setup lang="ts">
// 顶栏任务中心：图标（运行中红点）+ 全局弹窗（任务列表 / 日志两态）。
// 经典顶栏或桌面托盘挂载（互斥）；无工具栏时经典布局只挂载弹窗。
import type { AppTask } from '@/api/modules/task'
import { taskApi } from '@/api/modules/task'
import YdLogViewer from '@/components/YdLogViewer/index.vue'
import { i18n, tr } from '@/locales'
import { useTaskCenterStore } from '@/store/modules/taskCenter'

defineOptions({
  name: 'ToolbarTaskCenter',
})

const props = withDefaults(defineProps<{ showTrigger?: boolean }>(), { showTrigger: true })
const taskCenter = useTaskCenterStore()
// 任务中心是全局浮层，不能跟着桌面当前聚焦窗口切换挂载位置。
provide('fa:modal-container', undefined)

const running = ref(0)
let badgeTimer: ReturnType<typeof setInterval> | null = null

async function refreshBadge() {
  try {
    const out = await taskApi.list({ status: 'running', pageSize: 1 })
    running.value = out.total
  }
  catch {
    // 静默：角标轮询失败不打扰
  }
}

// ---------- 弹窗：任务列表 ----------
function typeLabel(v: string) {
  return tr(`layout.taskType.${v}`, v)
}

const STATUS_CLS: Record<string, string> = {
  running: 'bg-blue-500/10 text-blue-600',
  success: 'bg-emerald-500/10 text-emerald-600',
  failed: 'bg-red-500/10 text-red-600',
  canceled: 'bg-amber-500/10 text-amber-600',
}

function statusLabel(v: string) {
  return tr(`layout.taskStatus.${v}`, v)
}

const items = ref<Omit<AppTask, 'logText' | 'error'>[]>([])
const total = ref(0)
const page = ref(1)
const size = ref(20)
const statusFilter = ref('')
const listLoading = ref(false)
let listTimer: ReturnType<typeof setInterval> | null = null

async function loadList() {
  listLoading.value = true
  try {
    const out = await taskApi.list({ status: statusFilter.value, page: page.value, pageSize: size.value })
    items.value = out.items
    total.value = out.total
    // 角标必须按全部运行中任务统计，不能从当前分页结果推算。
    void refreshBadge()
  }
  finally {
    listLoading.value = false
  }
}

// ---------- 弹窗：任务日志 ----------
const activeTask = ref<AppTask | null>(null)
const logLoading = ref(false)
let logTimer: ReturnType<typeof setTimeout> | undefined
let logRequest: AbortController | undefined

function openLog(id: number) {
  stopLogPolling()
  if (activeTask.value?.id !== id) {
    activeTask.value = null
  }
  taskCenter.activeTaskId = id
  void refreshLog(id)
}

function isCurrentLog(id: number) {
  return taskCenter.visible && taskCenter.activeTaskId === id
}

async function refreshLog(id: number) {
  if (!isCurrentLog(id)) {
    return
  }
  const request = new AbortController()
  logRequest = request
  logLoading.value = true
  try {
    const task = await taskApi.get(id, request.signal)
    if (request.signal.aborted || !isCurrentLog(id)) {
      return
    }
    activeTask.value = task
    if (task.status === 'running') {
      logTimer = setTimeout(() => {
        void refreshLog(id)
      }, 2000)
    }
  }
  catch (e: any) {
    if (!request.signal.aborted && isCurrentLog(id)) {
      useFaToast().error(i18n.global.t('layout.taskCenter.loadFailed'), { description: e?.message })
    }
  }
  finally {
    if (logRequest === request) {
      logRequest = undefined
      logLoading.value = false
    }
  }
}

function stopLogPolling() {
  clearTimeout(logTimer)
  logTimer = undefined
  logRequest?.abort()
  logRequest = undefined
  logLoading.value = false
}

function backToList() {
  stopLogPolling()
  taskCenter.activeTaskId = 0
  activeTask.value = null
  void loadList()
}

// ---------- 操作 ----------
function removeTask(t: { id: number, title: string }) {
  const modal = useFaModal()
  modal.confirm({
    title: i18n.global.t('layout.taskCenter.deleteTitle'),
    content: i18n.global.t('layout.taskCenter.deleteConfirm', { name: t.title }),
    onConfirm: async () => {
      try {
        await taskApi.remove(t.id)
        if (activeTask.value?.id === t.id) {
          backToList()
        }
        else {
          await loadList()
        }
        void refreshBadge()
      }
      catch (e: any) {
        useFaToast().error(i18n.global.t('layout.taskCenter.deleteFailed'), { description: e?.message })
      }
    },
  })
}

function cancelTask(t: { id: number, title: string }) {
  const modal = useFaModal()
  modal.confirm({
    title: i18n.global.t('layout.taskCenter.cancelTitle'),
    content: i18n.global.t('layout.taskCenter.cancelConfirm', { name: t.title }),
    onConfirm: async () => {
      try {
        await taskApi.cancel(t.id)
        if (activeTask.value?.id === t.id) {
          stopLogPolling()
          await refreshLog(t.id)
        }
        else {
          await loadList()
        }
        void refreshBadge()
      }
      catch (e: any) {
        useFaToast().error(i18n.global.t('layout.taskCenter.cancelFailed'), { description: e?.message })
      }
    },
  })
}

async function clearFinished() {
  try {
    const out = await taskApi.clear()
    useFaToast().success(i18n.global.t('layout.taskCenter.cleared', { n: out.cleared }))
    await loadList()
    void refreshBadge()
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('layout.taskCenter.cleanFailed'), { description: e?.message })
  }
}

function fmtTime(t: string) {
  return new Date(t).toLocaleString(i18n.global.locale.value, { hour12: false })
}

// ---------- 生命周期与联动 ----------
watch(statusFilter, () => {
  page.value = 1
  loadList()
})
watch([page, size], () => loadList())

// open() 同时更改 visible 和 refreshTick，只用一个 watcher，避免重复读取日志。
watch([() => taskCenter.visible, () => taskCenter.refreshTick], ([v]) => {
  if (v) {
    if (taskCenter.activeTaskId > 0) {
      void openLog(taskCenter.activeTaskId)
    }
    else {
      stopLogPolling()
      activeTask.value = null
      void loadList()
    }
    if (listTimer) {
      clearInterval(listTimer)
    }
    listTimer = setInterval(() => {
      if (!taskCenter.activeTaskId) {
        void loadList()
      }
    }, 5000)
  }
  else {
    if (listTimer) {
      clearInterval(listTimer)
      listTimer = null
    }
    stopLogPolling()
    taskCenter.activeTaskId = 0
    activeTask.value = null
  }
}, { immediate: true })

onMounted(() => {
  if (props.showTrigger) {
    void refreshBadge()
    badgeTimer = setInterval(refreshBadge, 8000)
  }
})

onBeforeUnmount(() => {
  if (badgeTimer) {
    clearInterval(badgeTimer)
  }
  if (listTimer) {
    clearInterval(listTimer)
  }
  stopLogPolling()
})
</script>

<template>
  <div class="flex items-center">
    <FaButton v-if="showTrigger" variant="ghost" size="icon-sm" :title="$t('layout.taskCenter.title')" class="relative!" @click="taskCenter.open()">
      <FaIcon name="i-lucide:list-checks" class="size-4" />
      <span
        v-if="running > 0"
        class="rounded-full bg-red-500 inline-flex size-2 ring-2 ring-background right-0.5 top-0.5 absolute"
      />
    </FaButton>

    <!-- 任务中心全局弹窗 -->
    <FaModal
      v-model="taskCenter.visible"
      :title="taskCenter.activeTaskId > 0 ? $t('layout.taskCenter.taskLog') : $t('layout.taskCenter.title')"
      class="max-w-3xl!"
      :close-on-click-overlay="false"
    >
      <!-- 列表态 -->
      <div v-if="!taskCenter.activeTaskId" class="flex flex-col gap-3">
        <div class="flex gap-2 items-center">
          <YdSelect
            v-model="statusFilter"
            :options="[
              { label: $t('layout.taskCenter.allStatus'), value: '' },
              { label: $t('layout.taskStatus.running'), value: 'running' },
              { label: $t('layout.taskStatus.success'), value: 'success' },
              { label: $t('layout.taskStatus.failed'), value: 'failed' },
              { label: $t('layout.taskStatus.canceled'), value: 'canceled' },
            ]"
          />
          <span class="text-xs text-muted-foreground ml-auto">{{ $t('common.total', { n: total }) }}</span>
          <FaButton variant="outline" size="sm" @click="clearFinished">
            <FaIcon name="i-lucide:eraser" class="mr-1" /> {{ $t('layout.taskCenter.cleanFinished') }}
          </FaButton>
        </div>
        <div class="border rounded-lg max-h-[55vh] overflow-y-auto">
          <table class="text-sm w-full">
            <thead class="text-xs text-muted-foreground text-left bg-muted/60 top-0 sticky backdrop-blur">
              <tr>
                <th class="font-medium px-3 py-2">
                  {{ $t('layout.taskCenter.task') }}
                </th>
                <th class="font-medium px-3 py-2">
                  {{ $t('common.type') }}
                </th>
                <th class="font-medium px-3 py-2">
                  {{ $t('common.status') }}
                </th>
                <th class="font-medium px-3 py-2">
                  {{ $t('layout.taskCenter.createdAt') }}
                </th>
                <th class="font-medium px-3 py-2 text-right">
                  {{ $t('common.operation') }}
                </th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="t in items" :key="t.id" class="border-t hover:bg-accent/30">
                <td class="px-3 py-2">
                  <div>{{ t.title }}</div>
                  <div class="text-xs text-muted-foreground font-mono">
                    {{ t.ref }}
                  </div>
                </td>
                <td class="text-muted-foreground px-3 py-2">
                  {{ typeLabel(t.type) }}
                </td>
                <td class="px-3 py-2 w-20 whitespace-nowrap">
                  <span class="text-xs px-2 py-0.5 rounded-full inline-block whitespace-nowrap" :class="STATUS_CLS[t.status]">
                    {{ statusLabel(t.status) }}
                  </span>
                </td>
                <td class="text-xs text-muted-foreground px-3 py-2">
                  {{ fmtTime(t.createdAt) }}
                </td>
                <td class="px-3 py-2">
                  <div class="flex gap-1 justify-end">
                    <FaButton size="sm" variant="ghost" @click="openLog(t.id)">
                      {{ $t('layout.taskCenter.log') }}
                      <span v-if="t.status === 'running'" class="ml-1 rounded-full bg-blue-500 size-1.5 inline-block animate-pulse" />
                      <span v-else-if="t.status === 'failed'" class="ml-1 rounded-full bg-red-500 size-1.5 inline-block" />
                    </FaButton>
                    <FaButton v-if="t.status === 'running'" size="sm" variant="ghost" class="text-amber-600!" @click="cancelTask(t)">
                      {{ $t('common.cancel') }}
                    </FaButton>
                    <FaButton v-if="t.status !== 'running'" size="sm" variant="ghost" class="text-red-500!" @click="removeTask(t)">
                      {{ $t('common.delete') }}
                    </FaButton>
                  </div>
                </td>
              </tr>
              <tr v-if="!items.length && !listLoading">
                <td colspan="5" class="text-muted-foreground px-3 py-10 text-center">
                  {{ $t('layout.taskCenter.empty') }}
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-if="total > size" class="flex justify-end">
          <FaPagination v-model:page="page" v-model:size="size" :total="total" layout="pager, ->, jumper" @page-change="loadList" @size-change="loadList" />
        </div>
      </div>

      <!-- 日志态 -->
      <div v-else-if="activeTask" class="flex flex-col gap-3">
        <div class="text-sm flex gap-3 items-center">
          <FaButton variant="outline" size="sm" @click="backToList">
            <FaIcon name="i-lucide:arrow-left" class="mr-1" /> {{ $t('common.back') }}
          </FaButton>
          <span class="font-medium truncate">{{ activeTask.title }}</span>
          <span class="text-xs px-2 py-0.5 rounded-full" :class="STATUS_CLS[activeTask.status]">
            {{ statusLabel(activeTask.status) }}
          </span>
          <span class="text-xs text-muted-foreground ml-auto">{{ typeLabel(activeTask.type) }} · {{ fmtTime(activeTask.createdAt) }}</span>
          <span v-if="activeTask.status === 'running'" class="text-xs text-blue-500 inline-flex gap-1 items-center">
            <span class="rounded-full bg-blue-500 size-1.5 inline-block animate-pulse" /> {{ $t('layout.taskCenter.live') }}
          </span>
          <FaButton v-if="activeTask.status === 'running'" variant="outline" size="sm" class="text-amber-600!" @click="cancelTask(activeTask)">
            {{ $t('common.cancel') }}
          </FaButton>
        </div>
        <div v-if="activeTask.error" class="text-xs text-red-500 p-2 border border-red-500/30 rounded-md bg-red-500/5">
          {{ activeTask.error }}
        </div>
        <YdLogViewer :logs="activeTask.logText" height="50vh" :loading="logLoading" />
      </div>
      <template #footer>
        <FaButton variant="outline" @click="taskCenter.close()">
          {{ activeTask?.status === 'running' || (!taskCenter.activeTaskId && running > 0) ? $t('layout.taskCenter.backgroundRunning') : $t('common.close') }}
        </FaButton>
      </template>
    </FaModal>
  </div>
</template>

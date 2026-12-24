<script setup lang="ts">
import type { ComposeProject } from '@/api/modules/compose'
import type { ContainerItem } from '@/api/modules/container'
import type { StoreInstallMetadata } from '@/api/modules/store'
import { getDockerNode } from '@/api/dockerNode'
import apiCompose from '@/api/modules/compose'
import apiContainer, { LabelComposeProject, LabelComposeService } from '@/api/modules/container'
import apiFile from '@/api/modules/file'
import { storeApi } from '@/api/modules/store'
import { i18n, tr } from '@/locales'
import { useTaskCenterStore } from '@/store/modules/taskCenter'
import ComposeAutoUpdateModal from '@/views/container/components/ComposeAutoUpdateModal.vue'
import SrcCreateWizard from '@/views/container/components/SrcCreateWizard.vue'
import { useYwEmbed } from '@/views/desktop/embed'

const FileEditorWorkspace = defineAsyncComponent(() => import('@/views/file_management/editor/Workspace.vue'))

// 应用 tab（M23，开发者默认视角）：compose 项目 + 商店安装聚合为应用卡片（紧凑）。
// 子容器（服务）通过「子容器」按钮在弹窗表格中查看与操作（电源下拉/日志/终端/详情）；
// 未部署（容器已移除）项目默认隐藏，开关显示后可删除清理（down + 移除编排目录，含数据）。
const router = useRouter()
const toast = useFaToast()
const fileEditorStore = useFileEditorStore()
const appAccountStore = useAppAccountStore()

// webos 桌面承载时：详情下钻开新窗（router.push 会顶掉 /desktop 路由）；经典模式保持路由跳转
const ywEmbed = useYwEmbed()

function openAppDetail(projectName: string) {
  if (ywEmbed) {
    ywEmbed.openApp('container-app-detail', { title: projectName, launchOptions: { project: projectName } })
    return
  }
  router.push(`/container/app/${projectName}`)
}

function openContainerDetail(containerId: string) {
  if (ywEmbed) {
    ywEmbed.openApp('container-detail', { title: i18n.global.t('container.common.containerTitle', { name: containerId.slice(0, 12) }), launchOptions: { id: containerId } })
    return
  }
  router.push(`/container/detail/${containerId}`)
}

const projects = ref<ComposeProject[]>([])
const installs = ref<StoreInstallMetadata[]>([])
const containers = ref<ContainerItem[]>([])
const loading = ref(false)
const metadataError = ref('')
const dockerDisabled = ref(false)
const dockerMsg = ref('')
const acting = ref('')
const containersModalOpen = ref(false)
const containersModal = ref<ComposeProject | null>(null)
const revisionVisible = ref(false)
const revisionTarget = ref('')
const revisionPath = ref('')
let disposed = false
let loadBusy = false
let loadingNode = ''
let loadRequest: AbortController | null = null

async function load(background = false) {
  const node = getDockerNode() || 'local'
  if (background && loadBusy && node === loadingNode) {
    return
  }
  loadRequest?.abort()
  const request = new AbortController()
  loadRequest = request
  const isCurrent = () => !disposed && loadRequest === request && (getDockerNode() || 'local') === node
  if (loadingNode !== node) {
    projects.value = []
    installs.value = []
    containers.value = []
    metadataError.value = ''
    containersModalOpen.value = false
  }
  loadingNode = node
  loadBusy = true
  loading.value = true
  // 名称和图标独立补齐，编排卡片无需等待商店信息或其他节点。
  const metadataRequest = storeApi.installedMetadata(node, { signal: request.signal }).then((items) => {
    if (isCurrent()) {
      installs.value = items
      metadataError.value = ''
    }
  }).catch((e: any) => {
    if (isCurrent() && !request.signal.aborted) {
      metadataError.value = e?.message || i18n.global.t('container.common.loadFailed')
    }
  })
  try {
    const ps = await apiCompose.list({ signal: request.signal })
    if (!isCurrent()) {
      return
    }
    projects.value = ps
    if (containersModalOpen.value && containersModal.value) {
      containersModal.value = ps.find(p => p.name === containersModal.value?.name) ?? null
      containersModalOpen.value = containersModal.value !== null
      if (containersModalOpen.value) {
        void loadContainers()
      }
    }
    dockerDisabled.value = false
    dockerMsg.value = ''
  }
  catch (e: any) {
    if (!isCurrent() || request.signal.aborted) {
      return
    }
    if (e?.code === 5002) {
      dockerDisabled.value = true
      dockerMsg.value = i18n.global.t('container.apps.noDockerMsg')
    }
    else {
      dockerMsg.value = e?.message || i18n.global.t('container.common.loadFailed')
    }
  }
  finally {
    if (isCurrent()) {
      loading.value = false
    }
    await metadataRequest
    if (loadRequest === request) {
      loadBusy = false
    }
  }
}

function containersOf(projectName: string): ContainerItem[] {
  return containers.value.filter(c => c.labels?.[LabelComposeProject] === projectName)
}

function containerOf(projectName: string, service: string): ContainerItem | undefined {
  const list = containersOf(projectName)
  // compose 服务名（label）与展示名（容器名）可能不同，两级匹配
  return list.find(c => c.labels?.[LabelComposeService] === service)
    || list.find(c => c.name === service || c.name === `${projectName}-${service}` || c.name.startsWith(`${projectName}_${service}`))
}

interface AppCard {
  project: ComposeProject
  install?: StoreInstallMetadata
  iconUrl?: string
  appName?: string
}

const cards = computed<AppCard[]>(() => {
  return projects.value.map((raw) => {
    // agent 对无服务/新装项目可能返回 services: null，统一归一
    const p: ComposeProject = { ...raw, services: raw.services || [] }
    const install = installs.value.find(i => i.composeProject === p.name && (i.nodeId || 'local') === loadingNode)
    // 图标优先商店元数据外链，否则走后端代理端点（多源商店的相对 icon 路径）
    const icon = install?.iconUrl?.startsWith('http') ? install.iconUrl : (install ? storeApi.iconUrl(install.sourceId, install.key) : '')
    return { project: p, install, iconUrl: icon, appName: install?.appName }
  })
})

// 未部署（total=0，容器已移除）项目默认隐藏，开关显示后可删除清理
const showUndeployed = ref(true) // M55 默认全部展示（含未部署）
const undeployedCount = computed(() => cards.value.filter(c => c.project.total === 0).length)
const visibleCards = computed(() => showUndeployed.value ? cards.value : cards.value.filter(c => c.project.total > 0))

async function deleteProject(p: ComposeProject) {
  const modal = useFaModal()
  modal.confirm({
    title: i18n.global.t('container.apps.deleteProjectTitle'),
    content: i18n.global.t('container.apps.deleteProjectConfirm', { name: p.name, dir: p.dir }),
    onConfirm: async () => {
      acting.value = `del-${p.name}`
      try {
        await apiCompose.deleteProject(p.name)
        toast.success(i18n.global.t('container.apps.projectDeleted', { name: p.name }))
        await load()
      }
      catch (e: any) {
        toast.error(i18n.global.t('container.common.deleteFailed'), { description: e?.message })
      }
      finally {
        acting.value = ''
      }
    },
  })
}

// ---- M70 编排镜像拉取更新（类 watchtower）----
const updOpen = ref(false)
const updTarget = ref<{ project: string, dir: string, nodeId: string } | null>(null)
const pulling = ref('')

function nodeIdFor(_p: ComposeProject): string {
  return getDockerNode() || 'local'
}

function openAutoUpdate(p: ComposeProject) {
  updTarget.value = { project: p.name, dir: p.dir, nodeId: nodeIdFor(p) }
  updOpen.value = true
}

async function pullUpdate(p: ComposeProject) {
  const nodeId = nodeIdFor(p)
  const modal = useFaModal()
  modal.confirm({
    title: i18n.global.t('container.apps.pullUpdateTitle'),
    content: i18n.global.t('container.apps.pullUpdateConfirm', { name: p.name }),
    onConfirm: async () => {
      pulling.value = p.name
      try {
        const task = await apiCompose.pullUpdate(p.name, p.dir || undefined, nodeId)
        useTaskCenterStore().open(task.taskId)
        toast.info(i18n.global.t('container.apps.pullUpdateStarted'))
        await load()
      }
      catch (e: any) {
        toast.error(e?.message || i18n.global.t('container.apps.pullUpdateFailed'))
      }
      finally {
        pulling.value = ''
      }
    },
  })
}

function sourceLabel(p: ComposeProject, install?: StoreInstallMetadata) {
  if (install) {
    return i18n.global.t('container.common.srcStore')
  }
  return p.managed ? i18n.global.t('container.common.srcManaged') : i18n.global.t('container.common.srcExternal')
}

// 应用整体状态：全部运行=运行中；部分=部分运行；有定义但 0 运行=未运行（total=0 表示容器未创建）
function appState(p: ComposeProject) {
  if (p.running === 0) {
    return { label: p.total === 0 ? i18n.global.t('container.apps.stateUndeployed') : i18n.global.t('container.apps.stateStopped'), cls: 'bg-muted text-muted-foreground' }
  }
  if (p.running >= p.total) {
    return { label: i18n.global.t('container.apps.stateRunning'), cls: 'bg-emerald-500/10 text-emerald-600' }
  }
  return { label: i18n.global.t('container.apps.statePartial'), cls: 'bg-amber-500/10 text-amber-600' }
}

async function doUp(p: ComposeProject) {
  acting.value = `up-${p.name}`
  try {
    await apiCompose.up(p.name, p.managed ? '' : p.dir)
    toast.success(i18n.global.t('container.common.started', { name: p.name }))
    await load()
  }
  catch (e: any) {
    toast.error(i18n.global.t('container.common.startFailed'), { description: e?.message })
  }
  finally {
    acting.value = ''
  }
}

function confirmDown(p: ComposeProject) {
  const modal = useFaModal()
  modal.confirm({
    title: i18n.global.t('container.common.stopAppTitle'),
    content: i18n.global.t('container.common.stopAppConfirm', { name: p.name }),
    onConfirm: async () => {
      acting.value = `down-${p.name}`
      try {
        await apiCompose.down(p.name, p.managed ? '' : p.dir)
        toast.success(i18n.global.t('container.common.stopped', { name: p.name }))
        await load()
      }
      catch (e: any) {
        toast.error(i18n.global.t('container.common.stopFailed'), { description: e?.message })
      }
      finally {
        acting.value = ''
      }
    },
  })
}

// ---- 子容器弹窗：服务表格 + 电源下拉 + 日志/终端/详情 ----
const modalActing = ref('')
const containersLoading = ref(false)
const containersError = ref('')
let containersRequest: AbortController | null = null

async function loadContainers() {
  containersRequest?.abort()
  const request = new AbortController()
  containersRequest = request
  const node = getDockerNode() || 'local'
  const isCurrent = () => !disposed && containersRequest === request && containersModalOpen.value && (getDockerNode() || 'local') === node
  containersLoading.value = true
  containersError.value = ''
  try {
    const items = await apiContainer.list({ signal: request.signal })
    if (isCurrent()) {
      containers.value = items
    }
  }
  catch (e: any) {
    if (isCurrent() && !request.signal.aborted) {
      containersError.value = e?.message || i18n.global.t('container.common.loadFailed')
    }
  }
  finally {
    if (containersRequest === request) {
      containersLoading.value = false
    }
  }
}

watch(containersModalOpen, (open) => {
  containers.value = []
  if (open) {
    void loadContainers()
  }
  else {
    containersRequest?.abort()
    containersRequest = null
    containersLoading.value = false
  }
})

const modalRows = computed(() => {
  const p = containersModal.value
  if (!p) {
    return []
  }
  return (p.services || []).map((service) => {
    const container = containerOf(p.name, service.name)
    return { service, container, state: container?.state || service.state }
  })
})

async function modalServiceAction(service: string, action: 'start' | 'stop' | 'restart' | 'up') {
  const p = containersModal.value
  if (!p) {
    return
  }
  modalActing.value = `${service}-${action}`
  try {
    await apiCompose.serviceAction(p.name, service, action, p.managed ? '' : p.dir)
    const msgKey = action === 'up' ? 'container.common.svcRebuilt' : action === 'start' ? 'container.common.svcStarted' : action === 'stop' ? 'container.common.svcStopped' : 'container.common.svcRestarted'
    toast.success(i18n.global.t(msgKey, { name: service }))
    await load()
  }
  catch (e: any) {
    toast.error(i18n.global.t('container.apps.svcActionFailed', { name: service, action }), { description: e?.message })
  }
  finally {
    modalActing.value = ''
  }
}

function modalDropdownItems(service: string) {
  const running = modalRows.value.find(x => x.service.name === service)?.state === 'running'
  return [[
    ...(running ? [] : [{ label: i18n.global.t('common.start'), icon: 'i-lucide:play', handle: () => modalServiceAction(service, 'start') }]),
    ...(running ? [{ label: i18n.global.t('common.restart'), icon: 'i-lucide:rotate-cw', handle: () => modalServiceAction(service, 'restart') }] : []),
    ...(running ? [{ label: i18n.global.t('common.stop'), icon: 'i-lucide:square', handle: () => modalServiceAction(service, 'stop') }] : []),
    { label: i18n.global.t('container.common.recreateByCompose'), icon: 'i-lucide:hammer', handle: () => modalServiceAction(service, 'up') },
  ]]
}

function openServiceTerminal(p: ComposeProject, service: string) {
  const c = containerOf(p.name, service)
  if (!c) {
    toast.warning(i18n.global.t('container.apps.svcNoContainer', { name: service }))
    return
  }
  fileEditorStore.openWorkspace(undefined, 'local', c.id)
  fileEditorStore.layout.terminalVisible = true
}

// ---- 服务日志弹窗（compose logs 按服务流式） ----
const svcLogsVisible = ref(false)
const svcLogsProject = ref<ComposeProject | null>(null)
const svcLogsTarget = ref('')
const svcLogsContent = ref('')
const svcLogsFollowing = ref(false)
let svcLogsAbort: AbortController | null = null

function openServiceLogs(p: ComposeProject, service: string) {
  svcLogsProject.value = p
  svcLogsTarget.value = service
  svcLogsContent.value = ''
  svcLogsVisible.value = true
  loadServiceLogs(p, service, false)
}

function wsBase() {
  return (import.meta.env.DEV && import.meta.env.VITE_ENABLE_PROXY) ? '/proxy' : ''
}

async function loadServiceLogs(p: ComposeProject, service: string, follow: boolean) {
  svcLogsAbort?.abort()
  svcLogsAbort = new AbortController()
  svcLogsFollowing.value = follow
  try {
    const token = appAccountStore.token
    const url = `${wsBase()}/${apiCompose.logsURL(p.name, p.managed ? '' : p.dir, token, 1000, follow, service)}`
    const resp = await fetch(url, {
      headers: { Authorization: `Bearer ${token}` },
      signal: svcLogsAbort.signal,
    })
    if (!resp.ok || !resp.body) {
      throw new Error(`HTTP ${resp.status}`)
    }
    const reader = resp.body.getReader()
    const decoder = new TextDecoder()
    for (;;) {
      const { done, value } = await reader.read()
      if (done) {
        break
      }
      svcLogsContent.value += decoder.decode(value, { stream: true })
      if (svcLogsContent.value.length > 2_000_000) {
        svcLogsContent.value = svcLogsContent.value.slice(-1_000_000)
      }
      await nextTick()
      const el = document.getElementById('svc-logs-box')
      if (el) {
        el.scrollTop = el.scrollHeight
      }
    }
  }
  catch (e: any) {
    if (e?.name !== 'AbortError') {
      svcLogsContent.value += `\n${i18n.global.t('container.common.logStreamError', { msg: e?.message || e })}`
    }
  }
  finally {
    svcLogsFollowing.value = false
  }
}

function closeServiceLogs() {
  svcLogsAbort?.abort()
  svcLogsVisible.value = false
}

// ---- 配置编辑：统一走文件工作台（M23） ----
// 主 compose 文件名不固定（compose.yaml / docker-compose.yml…），点击时探测目录取实际文件
const MAIN_YAML_RE = /^compose\.ya?ml$|^docker-compose\.ya?ml$/

async function mainYamlOf(p: ComposeProject): Promise<string | null> {
  try {
    const list = await apiFile.list(p.dir.replace(/\/$/, ''), 'local')
    const hit = (list.entries || []).find(e => !e.isDir && MAIN_YAML_RE.test(e.name))
    return hit ? hit.path : null
  }
  catch {
    return null
  }
}

async function openEdit(p: ComposeProject) {
  if (!p.managed) {
    toast.warning(i18n.global.t('container.apps.externalNotEditable'))
    return
  }
  const path = await mainYamlOf(p)
  if (!path) {
    toast.error(i18n.global.t('container.apps.composeNotFound'), { description: p.dir })
    return
  }
  fileEditorStore.openWorkspace(path, 'local', undefined, p.dir)
}

async function openRevisionHistory(p: ComposeProject) {
  const path = await mainYamlOf(p)
  if (!path) {
    toast.error(i18n.global.t('container.apps.composeNotFound'), { description: p.dir })
    return
  }
  revisionTarget.value = p.name
  revisionPath.value = path
  revisionVisible.value = true
}

// ---- 新建项目（保留一次性模板创建，编辑走工作台） ----
const createVisible = ref(false)
const createName = ref('')
const createContent = ref('')
const createSaving = ref(false)

const TEMPLATE = `services:
  web:
    image: nginx:alpine
    ports:
      - "8080:80"
    restart: unless-stopped
`

function openCreate() {
  createName.value = ''
  createContent.value = TEMPLATE
  createVisible.value = true
}

// ---- 从源码创建（M26 P2） ----
const srcWizardVisible = ref(false)

async function onSrcCreated() {
  await load()
}

async function submitCreate() {
  createSaving.value = true
  try {
    if (!/^[a-z0-9][\w-]{0,63}$/i.test(createName.value)) {
      toast.warning(i18n.global.t('container.apps.nameInvalid'))
      return
    }
    await apiCompose.write(createName.value, createContent.value)
    toast.success(i18n.global.t('container.apps.projectCreated'))
    createVisible.value = false
    await apiCompose.up(createName.value, '')
    await load()
  }
  catch (e: any) {
    toast.error(i18n.global.t('container.common.createFailed'), { description: e?.message })
  }
  finally {
    createSaving.value = false
  }
}

let timer: ReturnType<typeof setInterval> | null = null
onMounted(() => {
  load()
  timer = setInterval(() => {
    if (!dockerDisabled.value && !acting.value && !document.hidden) {
      void load(true)
    }
  }, 10000)
})
onBeforeUnmount(() => {
  disposed = true
  loadRequest?.abort()
  containersRequest?.abort()
  if (timer) {
    clearInterval(timer)
  }
  svcLogsAbort?.abort()
})
</script>

<template>
  <div>
    <FaPageMain>
      <div>
        <div v-if="dockerDisabled" class="text-sm text-amber-700 mb-4 p-4 border border-amber-300 rounded-md bg-amber-50 flex gap-2 items-center dark:text-amber-400 dark:border-amber-800 dark:bg-amber-950/30">
          <YdMorphIcon name="triangle-alert" :size="18" />
          {{ dockerMsg }}
        </div>
        <div v-else-if="dockerMsg" class="text-sm text-red-600 mb-4 p-3 border border-red-300 rounded-md bg-red-50 dark:bg-red-950/30">
          {{ dockerMsg }}
        </div>
        <div v-if="metadataError" class="text-xs text-muted-foreground mb-4 p-3 border rounded-md flex flex-wrap gap-2 items-center">
          <span class="flex-1 min-w-0">{{ $t('container.apps.metadataFailed', { msg: metadataError }) }}</span>
          <FaButton variant="outline" size="sm" @click="load()">
            {{ $t('common.refresh') }}
          </FaButton>
        </div>

        <div class="mb-3 flex flex-wrap gap-3 items-center">
          <YdDockerNodeSelect />
          <label class="text-xs text-muted-foreground flex gap-1.5 items-center">
            <input v-model="showUndeployed" type="checkbox" class="accent-[var(--primary)]">
            {{ $t('container.apps.showUndeployed') }}<template v-if="!showUndeployed && undeployedCount"> ({{ undeployedCount }})</template>
          </label>
          <span class="text-xs text-muted-foreground">{{ $t('container.apps.cardHint') }}</span>
          <FaButton class="ml-auto" size="sm" :disabled="dockerDisabled" variant="outline" @click="srcWizardVisible = true">
            <FaIcon name="i-lucide:git-branch" class="mr-1" /> {{ $t('container.apps.createFromSrc') }}
          </FaButton>
          <FaButton size="sm" :disabled="dockerDisabled" @click="openCreate">
            <FaIcon name="i-lucide:plus" class="mr-1" /> {{ $t('container.apps.newProject') }}
          </FaButton>
        </div>

        <div v-if="loading && !visibleCards.length" class="text-sm text-muted-foreground p-10 text-center border rounded-lg">
          {{ $t('common.loading') }}
        </div>
        <div v-else-if="!dockerDisabled && !dockerMsg && !visibleCards.length" class="text-sm text-muted-foreground p-10 text-center border rounded-lg">
          {{ $t('container.apps.empty') }}
        </div>

        <div class="gap-4 grid xl:grid-cols-2">
          <div
            v-for="c in visibleCards"
            :key="c.project.name + c.project.dir"
            class="p-4 border rounded-lg bg-background cursor-pointer transition-shadow hover:shadow-md"
            @click="openAppDetail(c.project.name)"
          >
            <div class="flex gap-2 items-start justify-between">
              <div class="flex gap-2.5 min-w-0 items-center">
                <YdAppIcon :image="c.iconUrl" :name="c.project.name" :size="30" />
                <div class="min-w-0">
                  <div class="flex gap-2 items-center">
                    <span class="font-medium truncate">{{ c.appName || c.project.name }}</span>
                    <span v-if="c.install?.nodeId && c.install.nodeId !== 'local'" class="text-[10px] text-sky-600 px-1.5 py-0.5 rounded-full bg-sky-500/10">@{{ c.install.nodeId }}</span>
                    <span
                      class="text-xs px-2 py-0.5 rounded-full shrink-0"
                      :class="c.install ? 'bg-violet-500/10 text-violet-600' : c.project.managed ? 'bg-primary/10 text-primary' : 'bg-muted text-muted-foreground'"
                    >
                      {{ sourceLabel(c.project, c.install) }}
                    </span>
                    <span v-if="c.install" class="text-xs text-muted-foreground font-mono px-2 py-0.5 rounded-full bg-muted shrink-0">
                      v{{ c.install.version }}
                    </span>
                  </div>
                  <div class="text-xs text-muted-foreground font-mono mt-0.5 truncate">
                    {{ c.project.name }}
                  </div>
                </div>
              </div>
              <span class="text-xs px-2 py-0.5 rounded-full shrink-0 tabular-nums" :class="appState(c.project).cls">
                {{ appState(c.project).label }}<span v-if="c.project.total > 0"> {{ c.project.running }}/{{ c.project.total }}</span>
              </span>
            </div>

            <!-- 服务摘要（紧凑）：名称 + 状态，入口在「子容器」按钮 -->
            <div v-if="(c.project.services || []).length" class="mt-2.5 flex flex-wrap gap-1.5 items-center">
              <span
                v-for="s in (c.project.services || [])"
                :key="s.name"
                class="text-xs px-1.5 py-0.5 border rounded-md inline-flex gap-1 max-w-full items-center"
                :title="`${s.image} · ${s.state}`"
              >
                <span class="rounded-full size-1.5 inline-block" :class="s.state === 'running' ? 'bg-emerald-500' : 'bg-muted-foreground/40'" />
                <span class="truncate">{{ s.name }}</span>
              </span>
            </div>

            <div class="mt-3 pt-3 border-t flex flex-wrap gap-1.5 items-center" @click.stop>
              <FaButton
                v-if="(c.project.services || []).length" variant="outline" size="sm"
                @click="containersModal = c.project; containersModalOpen = true"
              >
                <FaIcon name="i-lucide:boxes" class="mr-1" /> {{ $t('container.apps.subContainers', { n: (c.project.services || []).length }) }}
              </FaButton>
              <FaButton v-if="c.project.running === 0" variant="outline" size="sm" :disabled="acting === `up-${c.project.name}`" @click="doUp(c.project)">
                {{ $t('common.start') }}
              </FaButton>
              <template v-else>
                <FaButton variant="outline" size="sm" :disabled="acting === `up-${c.project.name}`" :title="$t('container.common.recreateTitle')" @click="doUp(c.project)">
                  {{ $t('container.common.recreate') }}
                </FaButton>
                <FaButton variant="outline" size="sm" :disabled="acting === `down-${c.project.name}`" @click="confirmDown(c.project)">
                  {{ $t('common.stop') }}
                </FaButton>
              </template>
              <FaButton variant="ghost" size="sm" @click="openAppDetail(c.project.name)">
                {{ $t('common.detail') }}
              </FaButton>
              <FaButton v-if="c.project.managed" variant="ghost" size="sm" @click="openEdit(c.project)">
                <FaIcon name="i-lucide:pen-line" class="mr-1" /> {{ $t('container.common.editConfig') }}
              </FaButton>
              <FaButton v-if="c.project.managed" variant="ghost" size="sm" :title="$t('container.common.revisionHistory')" @click="openRevisionHistory(c.project)">
                <FaIcon name="i-lucide:history" class="mr-1" /> {{ $t('container.apps.revision') }}
              </FaButton>
              <FaButton
                v-if="c.project.total > 0" variant="ghost" size="sm"
                :disabled="pulling === c.project.name" :title="$t('container.apps.pullUpdateTip')"
                @click="pullUpdate(c.project)"
              >
                <FaIcon name="i-lucide:download" :class="pulling === c.project.name ? 'animate-pulse' : ''" />
              </FaButton>
              <FaButton variant="ghost" size="sm" :title="$t('container.apps.autoUpdateTip')" @click="openAutoUpdate(c.project)">
                <FaIcon name="i-lucide:refresh-cw" />
              </FaButton>
              <FaButton
                variant="ghost" size="sm" :title="$t('container.apps.openDirTip')"
                @click="router.push({ path: '/file_management', query: { ...(nodeIdFor(c.project) !== 'local' ? { node: nodeIdFor(c.project) } : {}), path: c.project.dir || `/opt/ypanel/compose/${c.project.name}` } })"
              >
                <FaIcon name="i-lucide:folder-open" />
              </FaButton>
              <FaButton
                v-if="c.project.managed && c.project.total === 0" variant="ghost" size="sm"
                class="ml-auto text-red-500!" :disabled="acting === `del-${c.project.name}`" :title="$t('container.apps.deleteProjectTip')"
                @click="deleteProject(c.project)"
              >
                <FaIcon name="i-lucide:trash" class="mr-1" /> {{ $t('common.delete') }}
              </FaButton>
            </div>
          </div>
        </div>

        <!-- 子容器弹窗：服务表格 + 电源下拉 + 日志/终端/详情 -->
        <FaModal
          v-model="containersModalOpen"
          :title="$t('container.apps.subContainersTitle', { name: containersModal?.name || '' })"
          class="max-w-4xl!"
          :destroy-on-close="true"
        >
          <div v-if="containersLoading" class="text-xs text-muted-foreground mb-2">
            {{ $t('common.loading') }}
          </div>
          <div v-if="containersError" class="text-xs text-red-500 mb-2 flex gap-2 items-center">
            <span class="flex-1 min-w-0">{{ containersError }}</span>
            <FaButton variant="outline" size="sm" @click="loadContainers()">
              {{ $t('common.refresh') }}
            </FaButton>
          </div>
          <div class="border rounded-md overflow-x-auto">
            <table class="text-sm w-full">
              <thead class="text-xs text-muted-foreground text-left bg-muted/50">
                <tr>
                  <th class="px-3 py-2">
                    {{ $t('container.apps.svcOrContainer') }}
                  </th>
                  <th class="px-3 py-2">
                    {{ $t('common.status') }}
                  </th>
                  <th class="px-3 py-2 hidden md:table-cell">
                    {{ $t('container.common.image') }}
                  </th>
                  <th class="px-3 py-2 text-right">
                    {{ $t('common.operation') }}
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr v-if="!modalRows.length">
                  <td colspan="4" class="text-muted-foreground px-3 py-8 text-center">
                    {{ $t('container.apps.undeployedRow') }}
                  </td>
                </tr>
                <tr v-for="row in modalRows" :key="row.service.name" class="border-t transition-colors hover:bg-accent/30">
                  <td class="px-3 py-2">
                    <div class="text-[13px] font-medium font-mono">
                      {{ row.service.name }}
                    </div>
                    <div class="text-xs text-muted-foreground font-mono truncate">
                      {{ row.container?.name || '—' }}
                    </div>
                  </td>
                  <td class="px-3 py-2">
                    <span class="text-xs px-2 py-0.5 rounded-full inline-flex gap-1.5 whitespace-nowrap items-center" :class="row.state === 'running' ? 'bg-emerald-500/10 text-emerald-600' : 'bg-muted text-muted-foreground'">
                      <span class="rounded-full size-1.5 inline-block" :class="row.state === 'running' ? 'animate-pulse bg-current' : 'bg-current'" />
                      {{ row.state ? tr(`container.state.${row.state}`, row.state) : $t('container.state.notCreated') }}
                    </span>
                  </td>
                  <td class="text-xs text-muted-foreground font-mono px-3 py-2 max-w-40 hidden truncate md:table-cell" :title="row.service.image">
                    {{ row.service.image }}
                  </td>
                  <td class="px-3 py-2">
                    <div class="flex gap-1 items-center justify-end">
                      <FaButton variant="ghost" size="icon-sm" :title="$t('container.common.svcLogs')" @click="containersModal && openServiceLogs(containersModal, row.service.name)">
                        <FaIcon name="i-lucide:scroll-text" class="text-sm" />
                      </FaButton>
                      <FaButton variant="ghost" size="icon-sm" :disabled="containersLoading || !row.container" :title="$t('container.common.openTerminal')" @click="containersModal && openServiceTerminal(containersModal, row.service.name)">
                        <FaIcon name="i-lucide:square-terminal" class="text-sm" />
                      </FaButton>
                      <FaButton
                        v-if="row.container" variant="ghost" size="icon-sm" :title="$t('container.common.containerDetail')"
                        @click="openContainerDetail(row.container.id)"
                      >
                        <FaIcon name="i-lucide:info" class="text-sm" />
                      </FaButton>
                      <FaDropdown :items="modalDropdownItems(row.service.name)">
                        <FaButton
                          variant="ghost" size="icon-sm" :title="$t('container.common.powerActions')"
                          :loading="modalActing === `${row.service.name}-start` || modalActing === `${row.service.name}-restart` || modalActing === `${row.service.name}-stop` || modalActing === `${row.service.name}-up`"
                        >
                          <FaIcon name="i-lucide:power" class="text-sm" />
                        </FaButton>
                      </FaDropdown>
                    </div>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
          <template #footer>
            <FaButton variant="outline" @click="containersModalOpen = false">
              {{ $t('common.close') }}
            </FaButton>
          </template>
        </FaModal>

        <!-- 服务日志 -->
        <FaModal
          v-model="svcLogsVisible"
          :title="$t('container.common.svcLogsTitle', { name: svcLogsTarget })"
          class="max-w-5xl!"
          :destroy-on-close="true"
          @close="closeServiceLogs"
        >
          <div class="mb-2 flex gap-2 items-center">
            <FaButton size="sm" :variant="svcLogsFollowing ? 'default' : 'outline'" @click="svcLogsProject && loadServiceLogs(svcLogsProject, svcLogsTarget, !svcLogsFollowing)">
              <FaIcon name="i-lucide:radio" class="mr-1" :class="svcLogsFollowing ? 'animate-pulse' : ''" />
              {{ svcLogsFollowing ? $t('container.common.following') : $t('container.common.followLogs') }}
            </FaButton>
            <FaButton variant="outline" size="sm" @click="svcLogsProject && loadServiceLogs(svcLogsProject, svcLogsTarget, false)">
              {{ $t('common.refresh') }}
            </FaButton>
          </div>
          <YdLogViewer :logs="svcLogsContent" height="384px" :loading="svcLogsFollowing" />
          <template #footer>
            <FaButton variant="outline" @click="closeServiceLogs">
              {{ $t('common.close') }}
            </FaButton>
          </template>
        </FaModal>

        <!-- 新建项目 -->
        <FaModal v-model="createVisible" :title="$t('container.apps.newProjectModalTitle')" class="max-w-4xl!" :destroy-on-close="true">
          <div class="flex flex-col gap-3">
            <div class="flex gap-3 items-center">
              <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('container.apps.projectName') }}</span>
              <FaInput v-model="createName" :placeholder="$t('container.apps.namePlaceholder')" class="flex-1" />
            </div>
            <textarea
              v-model="createContent"
              class="text-[13px] leading-relaxed font-mono p-3 outline-none border rounded-md bg-background h-96 w-full resize-y focus:ring-1 focus:ring-primary"
              spellcheck="false"
            />
          </div>
          <template #footer>
            <FaButton variant="outline" @click="createVisible = false">
              {{ $t('common.cancel') }}
            </FaButton>
            <FaButton :loading="createSaving" @click="submitCreate">
              {{ $t('container.common.createAndStart') }}
            </FaButton>
          </template>
        </FaModal>

        <!-- 版本历史（组件自含弹窗） -->
        <YdRevisionHistory
          v-if="revisionPath" v-model="revisionVisible"
          node="local" :path="revisionPath" @restored="load()"
        />

        <!-- 从源码创建（M26 P2，组件自含弹窗） -->
        <SrcCreateWizard v-model="srcWizardVisible" @created="onSrcCreated" />
      </div>
    </FaPageMain>
    <FileEditorWorkspace v-if="fileEditorStore.everOpened" />

    <ComposeAutoUpdateModal
      v-if="updTarget" v-model="updOpen"
      :project="updTarget.project" :dir="updTarget.dir" :node-id="updTarget.nodeId"
    />
  </div>
</template>

<script setup lang="ts">
import type { DockerPrecheck, InstallDryRunResp, InstallStep, SourceTest } from '@/api/modules/dockerinstall'
import { dockerInstallApi } from '@/api/modules/dockerinstall'
import { taskApi } from '@/api/modules/task'
import YdLogViewer from '@/components/YdLogViewer/index.vue'
import { i18n } from '@/locales'

// M52：Docker/Compose 一键安装向导（预检 → 选源 → 确认 → 执行 → 结果）。
// 弹窗自含（exp：FaModal 插槽内 defineModel 断链——组件自身持 FaModal，面板随打开重建）。
const emit = defineEmits<{
  (e: 'installed'): void
}>()

const visible = defineModel<boolean>({ default: false })

const toast = useFaToast()

type Phase = 'precheck' | 'source' | 'confirm' | 'running' | 'done'
const phase = ref<Phase>('precheck')
const prechecking = ref(false)
const pk = ref<DockerPrecheck | null>(null)

const source = ref('official')
const sourceTesting = ref(false)
const sourceTest = ref<SourceTest | null>(null)

const dryRunning = ref(false)
const dryRun = ref<InstallDryRunResp | null>(null)

const installing = ref(false)
const taskId = ref(0)
const taskStatus = ref<'running' | 'success' | 'failed' | 'canceled'>('running')
const taskLog = ref('')
const taskError = ref('')
let pollTimer: ReturnType<typeof setInterval> | null = null

// 安装完成后可选配置加速器（服务端合并写 daemon.json + 重启 docker）
const withMirror = ref(false)
const PRESET_MIRRORS = [
  { url: 'https://docker.m.daocloud.io', label: 'DaoCloud' },
  { url: 'https://docker.1ms.run', label: '1MS' },
  { url: 'https://docker.1panel.live', label: '1Panel' },
  { url: 'https://hub.rat.dev', label: 'RAT' },
]
const checkedMirrors = ref<string[]>([])
const customMirror = ref('')

const SOURCES = [
  { key: 'aliyun', labelKey: 'container.install.sourceAliyun' },
  { key: 'tuna', labelKey: 'container.install.sourceTuna' },
  { key: 'ustc', labelKey: 'container.install.sourceUstc' },
  { key: 'official', labelKey: 'container.install.sourceOfficial' },
]

watch(visible, (v) => {
  if (v) {
    reset()
  }
  else {
    stopPoll()
  }
})

onUnmounted(() => stopPoll())

function reset() {
  phase.value = 'precheck'
  pk.value = null
  source.value = 'official'
  sourceTest.value = null
  dryRun.value = null
  taskId.value = 0
  taskLog.value = ''
  taskError.value = ''
  withMirror.value = false
  checkedMirrors.value = []
  customMirror.value = ''
  doPrecheck()
}

function stopPoll() {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

async function doPrecheck() {
  prechecking.value = true
  try {
    const res = await dockerInstallApi.precheck()
    pk.value = res.precheck
  }
  catch (e: any) {
    toast.error(i18n.global.t('container.install.precheckFailed'), { description: e?.message })
    visible.value = false
  }
  finally {
    prechecking.value = false
  }
}

async function doTest() {
  sourceTesting.value = true
  sourceTest.value = null
  try {
    const res = await dockerInstallApi.precheck(source.value)
    sourceTest.value = res.sourceTest || null
  }
  catch (e: any) {
    toast.error(i18n.global.t('container.install.testFailed'), { description: e?.message })
  }
  finally {
    sourceTesting.value = false
  }
}

async function doDryRun() {
  dryRunning.value = true
  dryRun.value = null
  try {
    const res = await dockerInstallApi.install({ source: source.value, dryRun: true })
    dryRun.value = res as InstallDryRunResp
  }
  catch (e: any) {
    toast.error(i18n.global.t('container.install.dryRunFailed'), { description: e?.message })
    phase.value = 'source'
  }
  finally {
    dryRunning.value = false
  }
}

async function doInstall() {
  installing.value = true
  try {
    const mirrors = collectMirrors()
    const res = await dockerInstallApi.install({
      source: source.value,
      configureMirror: withMirror.value && mirrors.length > 0,
      mirrors: withMirror.value ? mirrors : undefined,
    })
    taskId.value = res.taskId
    phase.value = 'running'
    taskStatus.value = 'running'
    taskLog.value = ''
    taskError.value = ''
    startPoll()
  }
  catch (e: any) {
    toast.error(i18n.global.t('container.install.startFailed'), { description: e?.message })
  }
  finally {
    installing.value = false
  }
}

function collectMirrors() {
  const list = [...checkedMirrors.value]
  const custom = customMirror.value.trim()
  if (custom && !list.includes(custom)) {
    list.push(custom)
  }
  return list
}

function startPoll() {
  stopPoll()
  pollTimer = setInterval(async () => {
    if (!taskId.value) {
      return
    }
    try {
      const t = await taskApi.get(taskId.value)
      taskLog.value = t.logText || ''
      if (t.status !== 'running') {
        stopPoll()
        taskStatus.value = t.status
        taskError.value = t.error || ''
        if (t.status === 'success') {
          phase.value = 'done'
          emit('installed')
        }
      }
    }
    catch {}
  }, 2000)
}

const installSteps = computed<InstallStep[]>(() => dryRun.value?.steps || [])

function matrixOk(v: boolean | undefined) {
  return v ? 'ok' : 'bad'
}
</script>

<template>
  <FaModal v-model="visible" :title="$t('container.install.title')" class="max-w-2xl!" :destroy-on-close="true">
    <div class="flex flex-col gap-4">
      <!-- ① 预检 -->
      <div v-if="phase === 'precheck'">
        <div v-if="prechecking" class="text-sm text-muted-foreground py-10 flex gap-2 items-center justify-center">
          <FaIcon name="i-lucide:loader-circle" class="text-lg animate-spin" />
          {{ $t('container.install.prechecking') }}
        </div>
        <template v-else-if="pk">
          <div class="text-sm border rounded-md overflow-hidden">
            <div class="px-3 py-2 border-b bg-muted/40 flex items-center justify-between">
              <span class="font-medium">{{ pk.prettyName || pk.distro || '—' }}</span>
              <span class="text-xs text-muted-foreground font-mono">{{ pk.arch }} / {{ pk.distro }} {{ pk.version }}</span>
            </div>
            <div class="text-xs px-3 py-2 gap-x-4 gap-y-1 grid grid-cols-1 sm:grid-cols-2">
              <div class="flex gap-1 items-center">
                <span class="text-muted-foreground">systemd</span>
                <FaIcon :name="pk.systemd ? 'i-lucide:check' : 'i-lucide:x'" :class="pk.systemd ? 'text-emerald-500' : 'text-red-500'" />
              </div>
              <div class="flex gap-1 items-center">
                <span class="text-muted-foreground">Docker</span>
                <FaIcon :name="matrixOk(pk.dockerInstalled) === 'ok' ? 'i-lucide:check' : 'i-lucide:x'" :class="pk.dockerInstalled ? 'text-emerald-500' : 'text-muted-foreground'" />
                <span v-if="pk.dockerVersion" class="text-[11px] text-muted-foreground font-mono truncate">{{ pk.dockerVersion }}</span>
              </div>
              <div class="flex gap-1 items-center">
                <span class="text-muted-foreground">{{ $t('container.install.composePlugin') }}</span>
                <FaIcon :name="matrixOk(pk.composeInstalled) === 'ok' ? 'i-lucide:check' : 'i-lucide:x'" :class="pk.composeInstalled ? 'text-emerald-500' : 'text-muted-foreground'" />
                <span v-if="pk.composeVersion" class="text-[11px] text-muted-foreground font-mono truncate">{{ pk.composeVersion }}</span>
              </div>
              <div class="flex gap-1 items-center">
                <span class="text-muted-foreground">{{ $t('container.install.dockerService') }}</span>
                <span :class="pk.dockerRunning ? 'text-emerald-600' : 'text-muted-foreground'">{{ pk.dockerRunning ? $t('container.install.running') : $t('container.install.stopped') }}</span>
              </div>
            </div>
          </div>
          <div v-if="!pk.supported" class="text-sm text-red-600 mt-3 p-3 border border-red-300 rounded-md bg-red-50 dark:text-red-400 dark:border-red-800 dark:bg-red-950/30">
            <FaIcon name="i-lucide:circle-x" class="mr-1" /> {{ pk.reason }}
          </div>
          <div v-else-if="pk.action === 'none'" class="text-sm text-emerald-700 mt-3 p-3 border border-emerald-300 rounded-md bg-emerald-50 dark:text-emerald-400 dark:border-emerald-800 dark:bg-emerald-950/30">
            <FaIcon name="i-lucide:circle-check" class="mr-1" /> {{ $t('container.install.allReady') }}
          </div>
          <div v-else class="text-sm text-sky-700 mt-3 p-3 border border-sky-300 rounded-md bg-sky-50 dark:text-sky-400 dark:border-sky-800 dark:bg-sky-950/30">
            <FaIcon name="i-lucide:info" class="mr-1" />
            {{ pk.action === 'full' ? $t('container.install.pathFull') : $t('container.install.pathComposeOnly') }}
            <div v-if="pk.note" class="text-xs mt-1 opacity-80">
              {{ pk.note }}
            </div>
          </div>
        </template>
      </div>

      <!-- ② 选源 -->
      <div v-else-if="phase === 'source'">
        <p class="text-xs text-muted-foreground">
          {{ $t('container.install.sourceHint') }}
        </p>
        <div class="mt-2 gap-2 grid grid-cols-1 sm:grid-cols-2">
          <button
            v-for="s in SOURCES" :key="s.key"
            class="p-3 text-left border rounded-md flex flex-col transition-colors items-start hover:bg-accent/40"
            :class="source === s.key ? 'border-primary bg-primary/5 ring-1 ring-primary' : ''"
            @click="source = s.key; sourceTest = null"
          >
            <span class="text-sm font-medium flex gap-1.5 items-center">
              {{ $t(s.labelKey) }}
              <span v-if="s.key !== 'official'" class="text-[10px] text-emerald-600 px-1.5 py-0.5 rounded-full bg-emerald-500/10">{{ $t('container.install.domestic') }}</span>
            </span>
            <span class="text-[11px] text-muted-foreground font-mono mt-0.5">{{ s.key === 'official' ? 'download.docker.com' : `mirrors.*` }}</span>
          </button>
        </div>
        <div class="mt-3 flex gap-2 items-center">
          <FaButton variant="outline" size="sm" :loading="sourceTesting" @click="doTest">
            <FaIcon name="i-lucide:plug-zap" class="mr-1" /> {{ $t('container.install.testConn') }}
          </FaButton>
          <span v-if="sourceTest" class="text-xs truncate" :class="sourceTest.ok ? 'text-emerald-600' : 'text-red-500'" :title="sourceTest.detail || sourceTest.url">
            {{ sourceTest.ok ? $t('container.install.connOk') : sourceTest.detail || $t('container.install.connFail', { status: sourceTest.status }) }}
          </span>
        </div>
      </div>

      <!-- ③ 确认（dryRun 步骤清单 + 可选加速器） -->
      <div v-else-if="phase === 'confirm'">
        <div v-if="dryRunning" class="text-sm text-muted-foreground py-8 flex gap-2 items-center justify-center">
          <FaIcon name="i-lucide:loader-circle" class="text-lg animate-spin" /> {{ $t('container.install.generating') }}
        </div>
        <template v-else-if="dryRun">
          <div class="text-sm flex gap-2 items-center">
            <span class="font-medium">{{ $t('container.install.stepsTitle') }}</span>
            <span class="text-xs px-2 py-0.5 rounded-full" :class="dryRun.syntaxOk ? 'bg-emerald-500/10 text-emerald-600' : 'bg-red-500/10 text-red-500'">
              {{ dryRun.syntaxOk ? $t('container.install.syntaxOk') : $t('container.install.syntaxBad') }}
            </span>
            <span class="text-xs text-muted-foreground">{{ $t('container.install.stepsCount', { n: installSteps.length }) }}</span>
          </div>
          <ol class="mt-2 space-y-1.5">
            <li v-for="(st, i) in installSteps" :key="i" class="text-sm px-3 py-1.5 border rounded-md">
              <span class="text-xs text-muted-foreground font-mono mr-2">{{ i + 1 }}.</span>{{ st.name }}
              <details class="mt-1">
                <summary class="text-[11px] text-muted-foreground cursor-pointer select-none">
                  {{ $t('container.install.showCmd') }}
                </summary>
                <pre class="text-[11px] font-mono mt-1 p-2 rounded bg-muted/50 max-h-40 whitespace-pre-wrap overflow-auto">{{ st.cmd }}</pre>
              </details>
            </li>
          </ol>
          <div class="mt-3 p-3 border rounded-md">
            <label class="text-sm flex gap-2 items-center">
              <input v-model="withMirror" type="checkbox" class="accent---primary">
              {{ $t('container.install.mirrorOpt') }}
            </label>
            <div v-if="withMirror" class="mt-2 flex flex-col gap-2">
              <div class="text-xs flex flex-wrap gap-3">
                <label v-for="m in PRESET_MIRRORS" :key="m.url" class="flex gap-1 items-center">
                  <input v-model="checkedMirrors" type="checkbox" :value="m.url" class="accent---primary">
                  {{ m.label }} <span class="text-muted-foreground font-mono">{{ m.url }}</span>
                </label>
              </div>
              <FaInput v-model="customMirror" :placeholder="$t('container.install.mirrorCustomPh')" class="text-xs w-full" />
              <p class="text-[11px] text-muted-foreground">
                {{ $t('container.install.mirrorHint') }}
              </p>
            </div>
          </div>
        </template>
      </div>

      <!-- ④ 执行 -->
      <div v-else-if="phase === 'running'">
        <div v-if="taskStatus === 'failed' || taskStatus === 'canceled'" class="text-sm mb-3 p-3 border rounded-md" :class="taskStatus === 'canceled' ? 'border-amber-300 bg-amber-50 text-amber-700 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-400' : 'border-red-300 bg-red-50 text-red-600 dark:border-red-800 dark:bg-red-950/30 dark:text-red-400'">
          <FaIcon :name="taskStatus === 'canceled' ? 'i-lucide:circle-stop' : 'i-lucide:circle-x'" class="mr-1" /> {{ taskStatus === 'canceled' ? $t('layout.taskStatus.canceled') : $t('container.install.installFailed') }}
          <div v-if="taskError" class="text-xs font-mono mt-1 opacity-90">
            {{ taskError }}
          </div>
        </div>
        <YdLogViewer :logs="taskLog" height="320px" />
      </div>

      <!-- ⑤ 结果 -->
      <div v-else-if="phase === 'done'" class="py-6 flex flex-col gap-2 items-center">
        <FaIcon name="i-lucide:circle-check" class="text-3xl text-emerald-500" />
        <p class="text-sm font-medium">
          {{ $t('container.install.installDone') }}
        </p>
        <p class="text-xs text-muted-foreground">
          {{ $t('container.install.installDoneHint') }}
        </p>
      </div>
    </div>

    <template #footer>
      <div class="flex w-full items-center">
        <div class="ml-auto flex gap-2 items-center">
          <template v-if="phase === 'precheck'">
            <FaButton variant="outline" @click="visible = false">
              {{ $t('common.close') }}
            </FaButton>
            <FaButton v-if="pk?.supported && pk?.action !== 'none'" @click="phase = 'source'">
              {{ $t('container.install.next') }} <FaIcon name="i-lucide:chevron-right" class="ml-1" />
            </FaButton>
          </template>
          <template v-else-if="phase === 'source'">
            <FaButton variant="outline" @click="phase = 'precheck'">
              <FaIcon name="i-lucide:chevron-left" class="mr-1" /> {{ $t('container.install.prev') }}
            </FaButton>
            <FaButton @click="phase = 'confirm'; doDryRun()">
              {{ $t('container.install.next') }}
            </FaButton>
          </template>
          <template v-else-if="phase === 'confirm'">
            <FaButton variant="outline" :disabled="dryRunning" @click="phase = 'source'">
              <FaIcon name="i-lucide:chevron-left" class="mr-1" /> {{ $t('container.install.prev') }}
            </FaButton>
            <FaButton :loading="installing" :disabled="dryRunning || !dryRun?.syntaxOk" @click="doInstall">
              <FaIcon name="i-lucide:download" class="mr-1" /> {{ $t('container.install.startInstall') }}
            </FaButton>
          </template>
          <template v-else-if="phase === 'running'">
            <FaButton v-if="taskStatus === 'failed'" variant="outline" @click="phase = 'source'">
              {{ $t('container.install.retry') }}
            </FaButton>
            <FaButton v-if="taskStatus !== 'running'" @click="visible = false">
              {{ $t('common.close') }}
            </FaButton>
          </template>
          <template v-else-if="phase === 'done'">
            <FaButton @click="visible = false">
              {{ $t('container.install.done') }}
            </FaButton>
          </template>
        </div>
      </div>
    </template>
  </FaModal>
</template>

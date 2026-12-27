<script setup lang="ts">
import type { WindowInstance } from '@yudream/yudream-webos-core'
import type { TreeSelection } from './composables/useDbResourceTree'
import type { DbAdminInstance, DbAuditItem } from '@/api/modules/dbadmin'
import { useElementSize } from '@vueuse/core'
import { onBeforeRouteLeave } from 'vue-router'
import apiDBA from '@/api/modules/dbadmin'
import { i18n, tr } from '@/locales'
import { useYwEmbed } from '@/views/desktop/embed'
import InstanceTree from './components/InstanceTree.vue'
import MongoWorkbench from './components/MongoWorkbench.vue'
import Neo4jWorkbench from './components/Neo4jWorkbench.vue'
import RedisWorkbench from './components/RedisWorkbench.vue'
import S3Workbench from './components/S3Workbench.vue'
import SqlWorkbench from './components/SqlWorkbench.vue'
import { provideDbConfirmation } from './composables/useDbConfirmation'
import { DB_ENGINE, instanceSelection, isDatabaseLeaf, sameResource } from './composables/useDbResourceTree'
import { useRecentDbResources } from './composables/useRecentDbResources'

defineOptions({
  name: 'DbAdminIndex',
})

const props = defineProps<{ win?: WindowInstance }>()
const route = useRoute()
const router = useRouter()
const embed = useYwEmbed()
const { auth } = useAppAuth()
const modalLayer = useTemplateRef<HTMLElement>('modalLayer')
const { confirmation, settle } = provideDbConfirmation()

provide('fa:modal-container', computed(() => modalLayer.value ?? undefined))

const instances = ref<DbAdminInstance[]>([])
const loading = ref(false)
const loadFailed = ref(false)
const refreshing = ref(false)
const explorerOpen = ref(true)
const explorerId = `db-explorer-${useId()}`
const explorerToggleId = `${explorerId}-toggle`
const layoutRoot = useTemplateRef<HTMLElement>('layoutRoot')
const { width: workspaceWidth } = useElementSize(layoutRoot)
const sqlWorkbench = useTemplateRef<InstanceType<typeof SqlWorkbench>>('sqlWorkbench')
let choosingResource = false
const instanceTree = useTemplateRef<InstanceType<typeof InstanceTree>>('instanceTree')
const { recent, record, clear } = useRecentDbResources()

const sel = ref(instanceSelection())
const requestedId = computed(() => {
  const raw = embed ? props.win?.launchOptions?.instance : route.query.instance
  const id = typeof raw === 'string' || typeof raw === 'number' ? Number(raw) : 0
  return Number.isSafeInteger(id) && id > 0 ? id : 0
})
const activeInst = computed(() => instances.value.find(i => i.id === sel.value.instanceId))
const isSql = computed(() => activeInst.value?.type === 'mysql' || activeInst.value?.type === 'postgres')
const requiresDatabase = computed(() => activeInst.value?.type === 'redis' || activeInst.value?.type === 'mongo')
const workbenchReady = computed(() => activeInst.value?.running && (!requiresDatabase.value || !!sel.value.db))
const latency = ref<number>()
let pingRequest = 0

function selectRequestedInstance() {
  const id = sel.value.instanceId || requestedId.value
  const inst = id
    ? instances.value.find(item => item.id === id)
    : instances.value.find(item => item.running) ?? instances.value[0]
  if (inst?.id !== activeInst.value?.id || (!inst && sel.value.instanceId)) {
    sel.value = instanceSelection(inst)
  }
}

async function loadInstances() {
  if (loading.value) {
    return false
  }
  loading.value = true
  try {
    instances.value = (await apiDBA.instances() ?? []).filter(inst => inst.id > 0)
    loadFailed.value = false
    selectRequestedInstance()
    return true
  }
  catch {
    loadFailed.value = true
    return false
  }
  finally {
    loading.value = false
  }
}

async function checkConnection() {
  const request = ++pingRequest
  const instance = activeInst.value
  latency.value = undefined
  if (!instance?.running) {
    return
  }
  try {
    const ms = await apiDBA.ping(instance.id)
    if (request === pingRequest) {
      latency.value = ms
    }
  }
  catch {
    if (request === pingRequest) {
      latency.value = -1
    }
  }
}

watch([() => activeInst.value?.id, () => activeInst.value?.running, () => activeInst.value?.host, () => activeInst.value?.port], checkConnection)

async function refreshResources() {
  if (refreshing.value || loading.value) {
    return
  }
  refreshing.value = true
  try {
    const current = activeInst.value
    if (await loadInstances()) {
      await nextTick()
      const runPing = current?.id === activeInst.value?.id && current?.running === activeInst.value?.running
        && current?.host === activeInst.value?.host && current?.port === activeInst.value?.port
      await Promise.all([instanceTree.value?.refresh(), runPing ? checkConnection() : undefined])
    }
  }
  finally {
    refreshing.value = false
  }
}

async function openInstances() {
  const instance = activeInst.value?.id
  if (embed) {
    if (sqlWorkbench.value && !await sqlWorkbench.value.prepareToLeave()) {
      return
    }
    embed.openApp('database', { launchOptions: { instance } })
  }
  else {
    router.push({ name: 'databaseIndex', query: instance ? { instance: String(instance) } : {} })
  }
}

if (!embed) {
  onBeforeRouteLeave(async () => await sqlWorkbench.value?.prepareToLeave() ?? true)
}

async function selectResource(next: TreeSelection, automatic = false) {
  if (choosingResource || !instances.value.some(instance => instance.id === next.instanceId && instance.type === next.type)) {
    return
  }
  choosingResource = true
  try {
    if (!sameResource(next, sel.value) && sqlWorkbench.value && !await sqlWorkbench.value.prepareToLeave()) {
      return
    }
    if (!instances.value.some(instance => instance.id === next.instanceId && instance.type === next.type)) {
      return
    }
    sel.value = next
    if (!automatic) {
      record(next)
      instanceTree.value?.reveal(next)
      if (workspaceWidth.value < 704 && (next.table || (next.db && isDatabaseLeaf(next.type)))) {
        const restoreFocus = document.getElementById(explorerId)?.contains(document.activeElement)
        explorerOpen.value = false
        if (restoreFocus) {
          await nextTick()
          document.getElementById(explorerToggleId)?.focus()
        }
      }
    }
  }
  finally {
    choosingResource = false
  }
}

function selectBucket(bucket: string) {
  if (activeInst.value) {
    sel.value = { ...instanceSelection(activeInst.value), db: bucket }
    record(sel.value)
    instanceTree.value?.refreshDatabases()
  }
}

function selectCollection(name: string) {
  sel.value = { ...sel.value, table: name, kind: name ? 'collection' : '', rows: 0 }
  if (name) {
    record(sel.value)
  }
  instanceTree.value?.refreshBranch()
}

// ---- 审计 ----
const auditsOpen = ref(false)
const audits = ref<DbAuditItem[]>([])
const auditsTotal = ref(0)
const auditsPage = ref(1)
const auditsLoading = ref(false)
const auditPageSize = 20

async function loadAudits() {
  const page = auditsPage.value
  auditsLoading.value = true
  try {
    const r = await apiDBA.audits(undefined, page, auditPageSize)
    if (auditsOpen.value && page === auditsPage.value) {
      audits.value = r.items ?? []
      auditsTotal.value = r.total
    }
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('dbadmin.audit.loadFailed'), { description: e?.message })
  }
  finally {
    if (page === auditsPage.value) {
      auditsLoading.value = false
    }
  }
}

function openAudits() {
  auditsOpen.value = true
  if (auditsPage.value === 1) {
    loadAudits()
  }
  else {
    auditsPage.value = 1
  }
}

watch(auditsPage, () => {
  if (auditsOpen.value) {
    loadAudits()
  }
})

// 操作类型文案：动态枚举键，词条缺失时回落原值
function kindLabel(kind: string): string {
  return tr(`dbadmin.kind.${kind}`, kind)
}

// 操作类型徽标色：删/建/改/导/迁移/命令
function kindColor(kind: string): string {
  if (kind.includes('delete') || kind.includes('drop') || kind === 'redis_delete') {
    return 'bg-red-500/12 text-red-600'
  }
  if (kind.includes('insert') || kind.includes('create') || kind === 'backup_import' || kind === 'mongo_import') {
    return 'bg-emerald-500/12 text-emerald-600'
  }
  if (kind.includes('update') || kind === 'redis_write' || kind === 'redis_ttl' || kind === 'row_update') {
    return 'bg-amber-500/12 text-amber-600'
  }
  if (kind === 'sql_import') {
    return 'bg-sky-500/12 text-sky-600'
  }
  if (kind === 'migrate') {
    return 'bg-violet-500/12 text-violet-600'
  }
  return 'bg-slate-500/12 text-slate-600'
}

const PAD2 = (n: number) => String(n).padStart(2, '0')

function fmtTime(iso: string): string {
  const d = new Date(iso)
  return `${PAD2(d.getMonth() + 1)}-${PAD2(d.getDate())} ${PAD2(d.getHours())}:${PAD2(d.getMinutes())}:${PAD2(d.getSeconds())}`
}

onMounted(loadInstances)
onBeforeUnmount(() => {
  pingRequest++
})
</script>

<template>
  <div class="dbadmin-page yd-page-fill">
    <YdTablePage>
      <YdTableToolbar>
        <FaButton
          :id="explorerToggleId" variant="outline" size="icon-sm"
          :title="$t('dbadmin.tree.title')" :aria-label="$t('dbadmin.tree.title')"
          :aria-expanded="explorerOpen" :aria-controls="explorerId" @click="explorerOpen = !explorerOpen"
        >
          <FaIcon name="i-lucide:panel-left" />
        </FaButton>
        <div v-if="activeInst" class="flex flex-wrap gap-x-3 gap-y-1 min-w-0 items-center">
          <div class="min-w-0">
            <div class="flex gap-2 min-w-0 items-center">
              <h2 class="text-sm font-semibold min-w-0 truncate" :title="activeInst.name">
                {{ activeInst.name }}
              </h2>
              <span class="text-xs px-2 py-0.5 rounded-md bg-background shrink-0 ring-1 ring-border">{{ DB_ENGINE[activeInst.type].label }}</span>
            </div>
            <div v-if="sel.db" class="text-xs text-muted-foreground font-mono flex flex-wrap gap-x-1.5 gap-y-1 break-all items-center">
              <span>{{ sel.db }}</span>
              <template v-if="sel.schema">
                <span>/</span><span>{{ sel.schema }}</span>
              </template>
              <template v-if="sel.table">
                <span>/</span><span class="text-foreground">{{ sel.table }}</span>
              </template>
              <span v-if="sel.rows" class="font-sans">{{ sel.kind === 'collection' ? $t('dbadmin.docsCount', { n: sel.rows }) : $t('dbadmin.rowsCount', { n: sel.rows }) }}</span>
            </div>
          </div>
          <span v-if="!explorerOpen" class="text-xs text-muted-foreground inline-flex gap-1.5 items-center" role="status">
            <span class="rounded-full size-1.5" :class="!activeInst.running || latency === undefined ? 'bg-muted-foreground/50' : latency < 0 ? 'bg-destructive' : 'bg-emerald-500'" />
            {{ !activeInst.running ? $t('database.stopped') : latency === undefined ? $t('dbadmin.checkingConnection') : latency < 0 ? $t('dbadmin.connectionUnavailable') : $t('dbadmin.connected', { ms: latency }) }}
          </span>
        </div>
        <template #actions>
          <FaButton v-if="!explorerOpen" variant="ghost" size="icon-sm" :title="$t('common.refresh')" :aria-label="$t('dbadmin.tree.refresh')" :loading="loading || refreshing" @click="refreshResources">
            <FaIcon v-if="!loading && !refreshing" name="i-lucide:refresh-cw" />
          </FaButton>
          <FaButton v-if="auth('db:read')" variant="outline" size="sm" @click="openInstances">
            <FaIcon name="i-lucide:arrow-left" /> {{ $t('database.title') }}
          </FaButton>
          <FaButton v-if="auth('*')" variant="outline" size="sm" @click="openAudits">
            <FaIcon name="i-lucide:scroll-text" /> {{ $t('dbadmin.audit.title') }}
          </FaButton>
        </template>
      </YdTableToolbar>

      <div ref="layoutRoot" class="dbadmin-layout flex-1 grid min-h-0 min-w-0" :class="{ 'dbadmin-with-explorer': explorerOpen }">
        <aside v-show="explorerOpen" class="dbadmin-explorer flex flex-col min-h-0 min-w-0 overflow-hidden" :aria-label="$t('dbadmin.tree.title')">
          <InstanceTree
            :id="explorerId" ref="instanceTree"
            :instances="instances" :selection="sel" :recent="recent" :loading="loading" :load-failed="loadFailed"
            :latency="latency" :open="explorerOpen" :refreshing="refreshing"
            @select="selectResource" @refresh="refreshResources" @clear-recent="clear"
          />
        </aside>
        <section class="flex flex-col min-h-0 min-w-0 overflow-hidden" :aria-label="$t('dbadmin.title')">
          <div v-if="!workbenchReady" class="text-sm text-muted-foreground p-6 text-center flex-1 gap-2 grid content-center justify-items-center" role="status">
            <FaIcon :name="loading ? 'i-line-md:loading-twotone-loop' : 'i-lucide:database'" class="size-6" />
            <span v-if="loading">{{ $t('common.loading') }}</span>
            <span v-else-if="loadFailed">{{ $t('dbadmin.tree.loadFailed') }}</span>
            <span v-else-if="!activeInst">{{ $t(requestedId ? 'dbadmin.instanceUnavailable' : 'dbadmin.selectInstanceHint') }}</span>
            <span v-else>{{ $t(activeInst.running ? 'dbadmin.selectDatabaseHint' : 'dbadmin.tree.notRunning') }}</span>
          </div>
          <div v-show="workbenchReady" class="dbadmin-engine flex flex-1 flex-col min-h-0 min-w-0">
            <KeepAlive include="SqlWorkbench" :max="8">
              <SqlWorkbench
                v-if="workbenchReady && isSql" ref="sqlWorkbench"
                :key="`${sel.instanceId}:${sel.db}`"
                :tables="instanceTree?.tables ?? []" :kind="sel.kind"
                :instance-id="sel.instanceId" :db="sel.db" :schema="sel.schema" :table="sel.table"
              />
              <RedisWorkbench
                v-else-if="workbenchReady && activeInst?.type === 'redis'"
                :key="`${sel.instanceId}:${sel.db}`" :instance-id="sel.instanceId" :db="sel.db"
              />
              <MongoWorkbench
                v-else-if="workbenchReady && activeInst?.type === 'mongo'"
                :key="JSON.stringify([sel.instanceId, sel.db, sel.table])" :instance-id="sel.instanceId" :db="sel.db" :collection="sel.table"
                @collections-change="selectCollection"
              />
              <Neo4jWorkbench
                v-else-if="workbenchReady && activeInst?.type === 'neo4j'"
                :key="`${sel.instanceId}:${sel.db}`" :instance-id="sel.instanceId" :db="sel.db || 'neo4j'"
              />
              <S3Workbench
                v-else-if="workbenchReady && activeInst?.type === 's3'"
                :key="sel.instanceId" :instance-id="sel.instanceId" :db="sel.db"
                @bucket-change="selectBucket"
              />
            </KeepAlive>
          </div>
        </section>
      </div>

      <!-- 审计弹窗 -->
      <FaModal v-model="auditsOpen" :destroy-on-close="true" :title="$t('dbadmin.audit.title')" class="max-w-[640px]!">
        <div class="space-y-1" :aria-busy="auditsLoading">
          <div
            v-for="a in audits"
            :key="a.id"
            class="text-xs px-2 py-1.5 rounded-md flex gap-2 transition-colors items-start hover:bg-accent/40"
            :class="{ 'border-l-2 border-red-400': !a.success }"
            :title="`${$t('dbadmin.audit.operator', { name: a.username })} · ${a.success ? $t('common.success') : $t('common.failed')}`"
          >
            <span class="text-muted-foreground font-mono pt-0.5 shrink-0 w-[104px] tabular-nums">{{ fmtTime(a.createdAt) }}</span>
            <span class="text-[10px] leading-4 px-1.5 py-0.5 rounded shrink-0" :class="kindColor(a.kind)">{{ kindLabel(a.kind) }}</span>
            <div class="flex-1 min-w-0">
              <div class="flex gap-1.5 items-baseline">
                <span class="font-medium shrink-0">{{ a.instanceName }}</span>
                <span class="text-muted-foreground font-mono truncate" :title="a.target">{{ a.target }}</span>
              </div>
              <div class="text-muted-foreground/90 font-mono truncate" :title="a.detail">
                {{ a.detail || '—' }}
              </div>
            </div>
            <span class="pt-0.5 shrink-0" :class="a.success ? 'text-emerald-600' : 'text-red-500'">{{ a.success ? '✓' : '✗' }}</span>
          </div>
          <div v-if="!audits.length || auditsLoading" class="text-muted-foreground py-8 text-center">
            {{ $t(auditsLoading ? 'common.loading' : 'dbadmin.audit.empty') }}
          </div>
        </div>
        <template #footer>
          <div class="flex flex-wrap gap-2 w-full items-center justify-between">
            <span class="text-xs text-muted-foreground">{{ $t('common.total', { n: auditsTotal }) }}</span>
            <FaPagination v-if="auditsTotal > auditPageSize" v-model:page="auditsPage" :size="auditPageSize" :total="auditsTotal" layout="pager" class="max-w-full overflow-x-auto" />
          </div>
        </template>
      </FaModal>
    </YdTablePage>
    <FaModal
      :model-value="!!confirmation" :title="confirmation?.title" :destroy-on-close="true"
      :close-on-click-overlay="false" class="max-w-md!" @update:model-value="!$event && settle(false)"
    >
      {{ confirmation?.content }}
      <template #footer>
        <FaButton variant="outline" @click="settle(false)">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton :variant="confirmation?.danger ? 'destructive' : 'default'" @click="settle(true)">
          {{ $t('common.confirm') }}
        </FaButton>
      </template>
    </FaModal>
    <div v-if="embed" ref="modalLayer" class="dbadmin-modal-layer" />
  </div>
</template>

<style scoped>
.dbadmin-page {
  position: relative;
  container-type: inline-size;
}

.dbadmin-modal-layer {
  position: absolute;
  inset: 0;
  z-index: 30;
  pointer-events: none;
}

.dbadmin-modal-layer :deep([data-modal-id]) {
  position: absolute;
}

.dbadmin-modal-layer :deep([role="dialog"]) {
  position: absolute;
  inset: 1rem 1rem auto;
  width: auto;
  min-height: 0;
  max-height: calc(100% - 2rem);
  pointer-events: auto;
  translate: none;
}

.dbadmin-layout {
  grid-template-rows: minmax(0, 1fr);
  grid-template-columns: minmax(0, 1fr);
}

.dbadmin-with-explorer {
  grid-template-rows: minmax(0, 46%) minmax(0, 1fr);
}

.dbadmin-explorer {
  background-color: oklch(var(--muted) / 28%);
  border-bottom: 1px solid oklch(var(--border));
}

@container (min-width: 44rem) {
  .dbadmin-with-explorer {
    grid-template-rows: minmax(0, 1fr);
    grid-template-columns: clamp(15rem, 26%, 21rem) minmax(0, 1fr);
  }

  .dbadmin-explorer {
    border-inline-end: 1px solid oklch(var(--border));
    border-bottom: 0;
  }
}
</style>

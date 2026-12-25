<script setup lang="ts">
import type { WindowInstance } from '@yudream/yudream-webos-core'
import type { TreeSelection } from './components/InstanceTree.vue'
import type { DbAdminInstance, DbAuditItem } from '@/api/modules/dbadmin'
import apiDBA from '@/api/modules/dbadmin'
import { i18n, tr } from '@/locales'
import { useYwEmbed } from '@/views/desktop/embed'
import InstanceTree from './components/InstanceTree.vue'
import MongoWorkbench from './components/MongoWorkbench.vue'
import Neo4jWorkbench from './components/Neo4jWorkbench.vue'
import RedisWorkbench from './components/RedisWorkbench.vue'
import S3Workbench from './components/S3Workbench.vue'
import SqlWorkbench from './components/SqlWorkbench.vue'

defineOptions({
  name: 'DbAdminIndex',
})

const props = defineProps<{ win?: WindowInstance }>()
const route = useRoute()
const router = useRouter()
const embed = useYwEmbed()
const { auth } = useAppAuth()
const modalLayer = useTemplateRef<HTMLElement>('modalLayer')

provide('fa:modal-container', computed(() => modalLayer.value ?? undefined))

const TYPE_LABEL: Record<DbAdminInstance['type'], string> = {
  mysql: 'MySQL',
  postgres: 'PostgreSQL',
  redis: 'Redis',
  mongo: 'MongoDB',
  neo4j: 'Neo4j',
  s3: 'S3',
}

const instances = ref<DbAdminInstance[]>([])
const loading = ref(false)
const loadFailed = ref(false)
const explorerOpen = ref(true)
const instanceTree = useTemplateRef<InstanceType<typeof InstanceTree>>('instanceTree')

function instanceSelection(instance?: DbAdminInstance): TreeSelection {
  return { instanceId: instance?.id ?? 0, type: instance?.type ?? '', db: '', schema: '', table: '', kind: '', rows: 0 }
}

const sel = ref(instanceSelection())
const requestedId = computed(() => {
  const raw = embed ? props.win?.launchOptions?.instance : route.query.instance
  const id = typeof raw === 'string' || typeof raw === 'number' ? Number(raw) : 0
  return Number.isSafeInteger(id) && id > 0 ? id : 0
})
const activeInst = computed(() => instances.value.find(i => i.id === sel.value.instanceId))
const isSql = computed(() => activeInst.value?.type === 'mysql' || activeInst.value?.type === 'postgres')
const requiresDatabase = computed(() => activeInst.value?.type === 'redis' || activeInst.value?.type === 'mongo')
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

watch([() => activeInst.value?.id, () => activeInst.value?.running], checkConnection)

async function refreshResources() {
  const current = activeInst.value
  if (await loadInstances() && current && current.id === activeInst.value?.id && current.running === activeInst.value.running) {
    await Promise.all([checkConnection(), instanceTree.value?.refreshDatabases(), instanceTree.value?.refreshBranch()])
  }
}

function openInstances() {
  const instance = activeInst.value?.id
  if (embed) {
    embed.openApp('database', { launchOptions: { instance } })
  }
  else {
    router.push({ name: 'databaseIndex', query: instance ? { instance: String(instance) } : {} })
  }
}

function selectBucket(bucket: string) {
  if (activeInst.value) {
    sel.value = { ...instanceSelection(activeInst.value), db: bucket }
    instanceTree.value?.refreshDatabases()
  }
}

function selectCollection(name: string) {
  sel.value = { ...sel.value, table: name, kind: name ? 'collection' : '', rows: 0 }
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
  <div class="dbadmin-page" :class="{ 'dbadmin-embedded': embed }">
    <FaPageHeader class="shrink-0">
      <template #title>
        <div class="flex gap-2 items-center">
          <YdMorphIcon name="database" :size="24" />
          <span>{{ $t('dbadmin.title') }}</span>
        </div>
      </template>
      <template #description>
        {{ $t('dbadmin.description') }}
      </template>
      <div class="flex flex-wrap gap-2 items-center">
        <FaButton v-if="auth('db:read')" variant="outline" size="sm" @click="openInstances">
          <FaIcon name="i-lucide:arrow-left" /> {{ $t('database.title') }}
        </FaButton>
        <FaButton v-if="auth('*')" variant="outline" size="sm" @click="openAudits">
          <FaIcon name="i-lucide:scroll-text" /> {{ $t('dbadmin.audit.title') }}
        </FaButton>
      </div>
    </FaPageHeader>

    <FaPageMain class="flex-1 min-h-0 min-w-0 border-0! bg-transparent!" main-class="h-auto! min-h-0 flex flex-1 p-0! max-md:px-3! max-md:pb-3!">
      <div class="dbadmin-layout flex-1 gap-3 grid min-h-0 min-w-0">
        <aside class="dbadmin-explorer p-3 border rounded-xl bg-card flex flex-col min-h-0 min-w-0 overflow-hidden">
          <div class="mb-2 flex gap-2 items-center justify-between">
            <h2 class="text-sm font-semibold flex gap-2 items-center">
              <FaIcon name="i-lucide:folder-tree" class="text-muted-foreground size-4" /> {{ $t('dbadmin.tree.title') }}
            </h2>
            <div class="flex gap-1 items-center">
              <FaButton variant="ghost" size="icon-sm" :title="$t('common.refresh')" :aria-label="$t('common.refresh')" :loading="loading" @click="refreshResources">
                <FaIcon v-if="!loading" name="i-lucide:refresh-cw" />
              </FaButton>
              <FaButton variant="ghost" size="icon-sm" class="dbadmin-explorer-toggle" :aria-label="$t('dbadmin.tree.title')" :aria-expanded="explorerOpen" @click="explorerOpen = !explorerOpen">
                <FaIcon :name="explorerOpen ? 'i-lucide:chevron-up' : 'i-lucide:chevron-down'" />
              </FaButton>
            </div>
          </div>
          <InstanceTree
            ref="instanceTree" :class="{ 'dbadmin-explorer-collapsed': !explorerOpen }"
            :instances="instances" :selection="sel" :loading="loading" :load-failed="loadFailed"
            @select="sel = $event"
          />
        </aside>

        <section class="border rounded-xl bg-card flex flex-col min-h-0 min-w-0 overflow-hidden" :aria-label="$t('dbadmin.title')">
          <div v-if="activeInst" class="px-4 py-3 border-b bg-muted/25 flex shrink-0 flex-wrap gap-2 items-center justify-between">
            <div class="min-w-0">
              <div class="flex gap-2 min-w-0 items-center">
                <h2 class="text-sm font-semibold min-w-0 truncate" :title="activeInst.name">
                  {{ activeInst.name }}
                </h2>
                <span class="text-xs px-2 py-0.5 rounded-md bg-background shrink-0 ring-1 ring-border">{{ TYPE_LABEL[activeInst.type] }}</span>
              </div>
              <div v-if="sel.db" class="text-xs text-muted-foreground font-mono mt-1 flex flex-wrap gap-x-1.5 gap-y-1 break-all items-center">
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
            <span class="text-xs text-muted-foreground px-2 py-1 border rounded-full bg-background inline-flex shrink-0 gap-1.5 items-center" role="status">
              <span class="rounded-full size-1.5" :class="!activeInst.running || latency === undefined ? 'bg-muted-foreground/50' : latency < 0 ? 'bg-destructive' : 'bg-emerald-500'" />
              {{ !activeInst.running ? $t('database.stopped') : latency === undefined ? $t('dbadmin.checkingConnection') : latency < 0 ? $t('dbadmin.connectionUnavailable') : $t('dbadmin.connected', { ms: latency }) }}
            </span>
          </div>

          <div v-if="!activeInst || !activeInst.running || (requiresDatabase && !sel.db)" class="text-sm text-muted-foreground p-6 text-center flex-1 gap-2 grid content-center justify-items-center" role="status">
            <FaIcon :name="loading ? 'i-line-md:loading-twotone-loop' : 'i-lucide:database'" class="size-6" />
            <span v-if="loading">{{ $t('common.loading') }}</span>
            <span v-else-if="loadFailed">{{ $t('dbadmin.tree.loadFailed') }}</span>
            <span v-else-if="!activeInst">{{ $t(requestedId ? 'dbadmin.instanceUnavailable' : 'dbadmin.selectInstanceHint') }}</span>
            <span v-else>{{ $t(activeInst.running ? 'dbadmin.selectDatabaseHint' : 'dbadmin.tree.notRunning') }}</span>
          </div>
          <div v-else class="p-3 flex-1 min-h-0 min-w-0 overflow-auto">
            <div class="dbadmin-engine size-full min-w-0">
              <SqlWorkbench
                v-if="isSql"
                :key="`${sel.instanceId}:${sel.db}`"
                :tables="instanceTree?.tables ?? []"
                :instance-id="sel.instanceId" :db="sel.db" :schema="sel.schema" :table="sel.table"
              />
              <RedisWorkbench
                v-else-if="activeInst.type === 'redis'"
                :key="`${sel.instanceId}:${sel.db}`" :instance-id="sel.instanceId" :db="sel.db"
              />
              <MongoWorkbench
                v-else-if="activeInst.type === 'mongo'"
                :key="JSON.stringify([sel.instanceId, sel.db, sel.table])" :instance-id="sel.instanceId" :db="sel.db" :collection="sel.table"
                @collections-change="selectCollection"
              />
              <Neo4jWorkbench
                v-else-if="activeInst.type === 'neo4j'"
                :key="`${sel.instanceId}:${sel.db}`" :instance-id="sel.instanceId" :db="sel.db || 'neo4j'"
              />
              <S3Workbench
                v-else-if="activeInst.type === 's3'"
                :key="sel.instanceId" :instance-id="sel.instanceId" :db="sel.db"
                @bucket-change="selectBucket"
              />
            </div>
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
    </FaPageMain>
    <div v-if="embed" ref="modalLayer" class="dbadmin-modal-layer" />
  </div>
</template>

<style scoped>
.dbadmin-page {
  display: flex;
  flex-direction: column;
  min-inline-size: 0;
  block-size: max(35rem, calc(100dvh - var(--g-slots-layout-top-height, 0px) - var(--g-header-actual-height, 0px) - var(--g-topbar-actual-height, 0px) - var(--g-slots-layout-bottom-height, 0px) - var(--g-main-container-padding-top, 0px)));
  container-type: inline-size;
}

.dbadmin-embedded {
  position: relative;
  block-size: 100%;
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
  grid-template-rows: auto minmax(0, 1fr);
  grid-template-columns: minmax(0, 1fr);
}

.dbadmin-explorer {
  max-block-size: min(14rem, 36dvh);
}

.dbadmin-explorer-collapsed {
  display: none;
}

.dbadmin-engine {
  min-block-size: 22rem;
}

@container (min-width: 44rem) {
  .dbadmin-layout {
    grid-template-rows: minmax(0, 1fr);
    grid-template-columns: minmax(12rem, 23%) minmax(0, 1fr);
  }

  .dbadmin-explorer {
    max-block-size: none;
  }

  .dbadmin-explorer-toggle {
    display: none;
  }

  .dbadmin-explorer-collapsed {
    display: flex;
  }
}
</style>

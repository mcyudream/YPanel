<script setup lang="ts">
import type { DbBrowseFilter, DbColumnInfo, DbPagedResult, DbTableInfo } from '@/api/modules/dbadmin'
import apiDBA from '@/api/modules/dbadmin'
import { i18n } from '@/locales'
import { useSqlQueries } from '../composables/useSqlQueries'
import DataGrid from './DataGrid.vue'
import SqlEditor from './SqlEditor.vue'
import SqlFilters from './SqlFilters.vue'
import TableMeta from './TableMeta.vue'

defineOptions({ name: 'SqlWorkbench' })
const props = defineProps<{
  instanceId: number
  db: string
  schema: string
  table: string
  tables: DbTableInfo[]
  kind: string
}>()

const toast = useFaToast()
const mode = ref<'sql' | 'browse' | 'structure'>(props.table ? 'browse' : 'sql')

const sqlEditor = useTemplateRef<InstanceType<typeof SqlEditor>>('sqlEditor')
const browseGrid = useTemplateRef<InstanceType<typeof DataGrid>>('browseGrid')
const { tabs, activeId, active, maxTabs, addTab, closeTab, run, cancel, saved, recent, saveQuery, removeSaved, clearHistory } = useSqlQueries(props.instanceId, props.db)
const queriesOpen = ref(false)
const libraryTab = ref<'history' | 'saved'>('history')
const queryName = ref('')
const importing = ref(false)
const isView = computed(() => props.kind === 'view')

function runQuery() {
  const query = sqlEditor.value?.getQuery() || active.value.sql.trim()
  if (!query || !props.db) {
    toast.warning(i18n.global.t('dbadmin.workbench.selectDbAndQuery'))
    return
  }
  return run(query)
}

function recall(sql: string) {
  if (active.value.sql.trim() && active.value.sql !== sql) {
    addTab(sql)
  }
  else {
    active.value.sql = sql
  }
  queriesOpen.value = false
}

function saveCurrentQuery() {
  const name = queryName.value.trim()
  if (!name || !active.value.sql.trim()) {
    return
  }
  saveQuery(name, active.value.sql)
  queryName.value = ''
}

async function prepareToLeave() {
  return !importing.value && (await browseGrid.value?.prepareToLeave() ?? true)
}

defineExpose({ prepareToLeave })

async function changeMode(next: typeof mode.value) {
  if (next !== mode.value && await prepareToLeave()) {
    mode.value = next
  }
}

// ---- SQL 文件导入（恢复通道执行） ----
const importOpen = ref(false)
const importMode = ref<'upload' | 'path'>('upload')
const importFile = ref<File | null>(null)
const importFileInput = useTemplateRef<HTMLInputElement>('importFileInput')
const importPath = ref('')
const importResult = ref('')

function openImport() {
  importFile.value = null
  importPath.value = ''
  importResult.value = ''
  importOpen.value = true
}

async function submitImport() {
  if (importing.value) {
    return
  }
  if (!props.db) {
    toast.warning(i18n.global.t('dbadmin.import.selectDbFirst'))
    return
  }
  let content = ''
  let srcPath = ''
  if (importMode.value === 'upload') {
    if (!importFile.value) {
      toast.warning(i18n.global.t('dbadmin.import.chooseFile'))
      return
    }
    if (/\.gz$/.test(importFile.value.name)) {
      toast.warning(i18n.global.t('dbadmin.import.gzUnsupported'))
      return
    }
    content = await importFile.value.text()
  }
  else {
    srcPath = importPath.value.trim()
    if (!srcPath) {
      toast.warning(i18n.global.t('dbadmin.import.pathRequired'))
      return
    }
  }
  importing.value = true
  try {
    await apiDBA.importSQL(props.instanceId, { db: props.db, content: content || undefined, srcPath: srcPath || undefined })
    importResult.value = i18n.global.t('dbadmin.import.done')
    toast.success(i18n.global.t('dbadmin.import.importedTo', { db: props.db }))
    importOpen.value = false
    if (mode.value === 'browse') {
      loadBrowse(0)
    }
  }
  catch (e: any) {
    importResult.value = e?.message || i18n.global.t('dbadmin.common.importFailed')
    toast.error(i18n.global.t('dbadmin.common.importFailed'), { description: importResult.value })
  }
  finally {
    importing.value = false
  }
}

// ---- 表浏览（真分页 + 编辑） ----
const browse = ref<DbPagedResult>()
const browseLoading = ref(false)
const browseColumnsMeta = ref<DbColumnInfo[]>([])
const browsePK = ref<string[]>([])
const sortCol = ref('')
const sortDir = ref<'asc' | 'desc'>('asc')
const browseError = ref('')

const browseSize = ref(50)
const filters = ref<DbBrowseFilter[]>([])
const tableScope = computed(() => JSON.stringify([props.schema, props.table]))
let browseController: AbortController | undefined

async function loadBrowse(offset = 0) {
  browseController?.abort()
  if (!props.table || !props.db) {
    return
  }
  const controller = new AbortController()
  browseController = controller
  browseLoading.value = true
  browseError.value = ''
  try {
    const result = await apiDBA.browse(props.instanceId, {
      db: props.db,
      schema: props.schema || undefined,
      table: props.table,
      sortCol: sortCol.value || undefined,
      sortDir: sortDir.value,
      offset,
      limit: browseSize.value,
      filters: filters.value.length ? filters.value : undefined,
    }, controller.signal)
    if (controller.signal.aborted) {
      return
    }
    if (result.offset > 0 && result.offset >= result.total) {
      await loadBrowse(Math.max(0, Math.floor((result.total - 1) / result.limit) * result.limit))
      return
    }
    browse.value = result
  }
  catch (error: any) {
    if (!controller.signal.aborted) {
      browseError.value = error?.message || i18n.global.t('dbadmin.workbench.loadFailed')
    }
  }
  finally {
    if (browseController === controller) {
      browseController = undefined
      browseLoading.value = false
    }
  }
}

function onSort(column: string) {
  sortDir.value = sortCol.value === column && sortDir.value === 'asc' ? 'desc' : 'asc'
  sortCol.value = column
  loadBrowse(0)
}

function applyFilters(next: DbBrowseFilter[]) {
  filters.value = next
  loadBrowse(0)
}

function changeSize(size: number) {
  browseSize.value = size
  loadBrowse(0)
}

async function saveRows(changes: { pk: Record<string, unknown>, values: Record<string, unknown> }[]) {
  const target = { db: props.db, schema: props.schema || undefined, table: props.table }
  const scope = tableScope.value
  const results = await Promise.allSettled(changes.map(change => apiDBA.rowUpdate(props.instanceId, { ...target, ...change })))
  const failure = results.find(result => result.status === 'rejected')
  if (failure) {
    toast.error(i18n.global.t('dbadmin.common.saveFailed'), { description: failure.reason?.message })
  }
  else {
    toast.success(i18n.global.t('dbadmin.common.saved'))
  }
  const saved = results.map(result => result.status === 'fulfilled')
  if (saved.some(Boolean) && tableScope.value === scope) {
    await loadBrowse(browse.value?.offset ?? 0)
  }
  return saved
}

async function rowDelete(pk: Record<string, unknown>) {
  try {
    await apiDBA.rowDelete(props.instanceId, { db: props.db, schema: props.schema || undefined, table: props.table, pk })
    toast.success(i18n.global.t('dbadmin.common.deleted'))
    await loadBrowse(browse.value?.offset ?? 0)
    return true
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.common.deleteFailed'), { description: e?.message })
    return false
  }
}

async function rowInsert(values: Record<string, unknown>) {
  const scope = tableScope.value
  try {
    await apiDBA.rowInsert(props.instanceId, { db: props.db, schema: props.schema || undefined, table: props.table, values })
    toast.success(i18n.global.t('dbadmin.common.inserted'))
    if (tableScope.value === scope) {
      await loadBrowse(0)
    }
    return true
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.common.insertFailed'), { description: e?.message })
    return false
  }
}

watch(tableScope, () => {
  browseController?.abort()
  filters.value = []
  sortCol.value = ''
  sortDir.value = 'asc'
  browse.value = undefined
  browseError.value = ''
  mode.value = props.table ? 'browse' : 'sql'
})

watch([tableScope, mode], () => {
  if (mode.value === 'browse') {
    loadBrowse(0)
  }
}, { immediate: true })

watch(tableScope, async (scope, _, onCleanup) => {
  browseColumnsMeta.value = []
  browsePK.value = []
  if (!props.table) {
    return
  }
  let current = true
  onCleanup(() => {
    current = false
  })
  try {
    const args = [props.instanceId, props.db, props.table, props.schema || undefined] as const
    const [columns, pk] = await Promise.all([apiDBA.columns(...args), apiDBA.primaryKey(...args)])
    if (current && scope === tableScope.value) {
      browseColumnsMeta.value = columns ?? []
      browsePK.value = pk ?? []
    }
  }
  catch (e: any) {
    if (current) {
      toast.error(i18n.global.t('dbadmin.meta.loadFailed'), { description: e?.message })
    }
  }
}, { immediate: true })

onBeforeUnmount(() => browseController?.abort())

watchEffect(() => {
  sqlEditor.value?.setHints(
    props.tables.filter(table => table.kind !== 'view').map(table => table.name),
    props.tables.filter(table => table.kind === 'view').map(table => table.name),
    browseColumnsMeta.value.map(column => column.name),
  )
})
</script>

<template>
  <div class="sql-workbench flex flex-1 flex-col min-h-0 min-w-0 overflow-auto">
    <YdTableToolbar>
      <FaButton :variant="mode === 'sql' ? 'secondary' : 'ghost'" size="sm" :aria-pressed="mode === 'sql'" @click="changeMode('sql')">
        <FaIcon name="i-lucide:terminal" /> {{ $t('dbadmin.workbench.sqlQuery') }}
      </FaButton>
      <FaButton :variant="mode === 'browse' ? 'secondary' : 'ghost'" size="sm" :aria-pressed="mode === 'browse'" :disabled="!table" @click="changeMode('browse')">
        <FaIcon name="i-lucide:table-2" /> {{ $t('dbadmin.workbench.browseData') }}
      </FaButton>
      <FaButton :variant="mode === 'structure' ? 'secondary' : 'ghost'" size="sm" :aria-pressed="mode === 'structure'" :disabled="!table" @click="changeMode('structure')">
        <FaIcon name="i-lucide:list-tree" /> {{ $t('dbadmin.workbench.structure') }}
      </FaButton>
      <template #actions>
        <template v-if="mode === 'sql' && db">
          <FaButton size="sm" variant="outline" @click="queriesOpen = true">
            <FaIcon name="i-lucide:bookmark" /> {{ $t('dbadmin.workbench.queryLibrary') }}
          </FaButton>
          <FaButton v-if="active.controller" size="sm" variant="outline" @click="cancel">
            <FaIcon name="i-lucide:square" /> {{ $t('common.cancel') }}
          </FaButton>
          <FaButton v-else size="sm" :disabled="!active.sql.trim()" :title="$t('dbadmin.workbench.sqlHint')" @click="runQuery">
            <FaIcon name="i-lucide:play" /> {{ $t('dbadmin.workbench.execute') }}
          </FaButton>
          <FaButton size="sm" variant="outline" @click="openImport">
            <FaIcon name="i-lucide:upload" /> {{ $t('dbadmin.workbench.importSql') }}
          </FaButton>
        </template>
        <FaButton v-if="mode === 'browse'" variant="outline" size="icon-sm" :title="$t('common.refresh')" :aria-label="$t('common.refresh')" :loading="browseLoading" @click="loadBrowse(browse?.offset ?? 0)">
          <FaIcon name="i-lucide:refresh-cw" />
        </FaButton>
      </template>
    </YdTableToolbar>

    <template v-if="mode === 'sql'">
      <template v-if="db">
        <div class="px-2 py-1 border-b bg-muted/25 flex shrink-0 min-w-0 items-center">
          <div class="flex flex-1 gap-1 min-w-0 items-center overflow-x-auto">
            <div v-for="tab in tabs" :key="tab.id" class="rounded flex shrink-0 items-center" :class="activeId === tab.id ? 'bg-muted' : ''">
              <FaButton variant="ghost" size="sm" :aria-pressed="activeId === tab.id" @click="activeId = tab.id">
                <FaIcon v-if="tab.controller" name="i-line-md:loading-twotone-loop" />
                {{ $t('dbadmin.workbench.queryTab', { n: tab.id }) }}
              </FaButton>
              <FaButton variant="ghost" size="icon-sm" :title="$t('dbadmin.workbench.closeTab')" :aria-label="$t('dbadmin.workbench.closeTab')" @click="closeTab(tab)">
                <FaIcon name="i-lucide:x" />
              </FaButton>
            </div>
          </div>
          <FaButton variant="ghost" size="icon-sm" :disabled="tabs.length >= maxTabs" :title="$t('dbadmin.workbench.newTab')" :aria-label="$t('dbadmin.workbench.newTab')" @click="addTab()">
            <FaIcon name="i-lucide:plus" />
          </FaButton>
        </div>
        <div class="sql-editor-area border-b min-h-0 min-w-0 relative">
          <SqlEditor :key="activeId" ref="sqlEditor" v-model="active.sql" @run="runQuery" />
        </div>
        <div v-if="active.error" class="text-xs text-destructive px-3 py-2 bg-destructive/5 max-h-20 break-words overflow-auto" role="alert">
          {{ active.error }}
        </div>
        <div v-if="active.cancelled" class="text-xs text-muted-foreground px-3 py-2 border-b" role="status">
          {{ $t('dbadmin.workbench.queryCancelled') }}
        </div>
        <DataGrid
          v-if="active.controller || active.result" :key="activeId" class="sql-results min-h-0"
          :columns="active.result?.columns ?? []" :rows="active.result?.rows ?? []" :loading="!!active.controller" :elapsed="active.result?.elapsed"
        />
        <div v-else class="text-sm text-muted-foreground px-3 py-4 text-center flex-1 grid place-items-center">
          {{ $t('dbadmin.workbench.sqlHint') }}
        </div>
      </template>
      <div v-else class="text-sm text-muted-foreground px-3 py-4 text-center flex-1 grid place-items-center">
        {{ $t('dbadmin.selectDatabaseHint') }}
      </div>
    </template>

    <template v-else-if="mode === 'browse'">
      <div v-if="browseError" class="text-xs text-destructive px-3 py-2 bg-destructive/5 shrink-0 max-h-20 break-words overflow-auto" role="alert">
        {{ browseError }}
      </div>
      <DataGrid
        v-if="table" :key="tableScope" ref="browseGrid" class="sql-results"
        :columns="browse?.columns ?? []" :rows="browse?.rows ?? []"
        :total="browse?.total ?? 0" :offset="browse?.offset" :limit="browse?.limit ?? browseSize" :loading="browseLoading" :load-failed="!!browseError" :elapsed="browse?.elapsed"
        :sort-column="sortCol" :sort-direction="sortDir" :sortable="true"
        :editable="!isView" :pk-columns="browsePK" :column-meta="browseColumnsMeta" :save-rows="saveRows" :insert-row="rowInsert" :delete-row="rowDelete"
        @page="loadBrowse" @size="changeSize" @sort="onSort"
      >
        <template #filters>
          <SqlFilters :filters="filters" :columns="browse?.columns ?? browseColumnsMeta.map(item => item.name)" :loading="browseLoading" @apply="applyFilters" />
        </template>
      </DataGrid>
    </template>
    <TableMeta v-else-if="table" :key="tableScope" :instance-id="instanceId" :db="db" :schema="schema" :table="table" :read-only="isView" />

    <FaModal v-model="queriesOpen" :title="$t('dbadmin.workbench.queryLibrary')" :destroy-on-close="true" class="max-w-2xl!">
      <FaTabs v-model="libraryTab" :list="[{ label: $t('dbadmin.workbench.history', { n: recent.length }), value: 'history' }, { label: $t('dbadmin.workbench.savedQueries'), value: 'saved' }]" />
      <div v-if="libraryTab === 'saved'" class="my-2 flex flex-wrap gap-2 items-center">
        <FaInput v-model="queryName" class="flex-1 min-w-0" :placeholder="$t('dbadmin.workbench.queryName')" :aria-label="$t('dbadmin.workbench.queryName')" @keyup.enter="saveCurrentQuery" />
        <FaButton size="sm" :disabled="!queryName.trim() || !active.sql.trim()" @click="saveCurrentQuery">
          {{ $t('dbadmin.workbench.saveQuery') }}
        </FaButton>
      </div>
      <div class="max-h-72 overflow-auto space-y-1">
        <template v-if="libraryTab === 'history'">
          <FaButton
            v-for="item in recent" :key="item.at + item.sql" variant="ghost" size="sm" class="font-mono w-full justify-start"
            :title="item.sql" :disabled="tabs.length >= maxTabs && !!active.sql.trim() && active.sql !== item.sql" @click="recall(item.sql)"
          >
            <span class="truncate">{{ item.sql }}</span>
          </FaButton>
          <p v-if="!recent.length" class="text-sm text-muted-foreground py-4 text-center">
            {{ $t('dbadmin.workbench.noHistory') }}
          </p>
        </template>
        <template v-else>
          <div v-for="item in saved" :key="item.name" class="flex gap-1 min-w-0 items-center">
            <FaButton variant="ghost" size="sm" class="flex-1 min-w-0 justify-start" :title="item.sql" :disabled="tabs.length >= maxTabs && !!active.sql.trim() && active.sql !== item.sql" @click="recall(item.sql)">
              <span class="truncate">{{ item.name }}</span>
            </FaButton>
            <FaButton variant="ghost" size="icon-sm" :aria-label="$t('common.remove')" @click="removeSaved(item.name)">
              <FaIcon name="i-lucide:trash" />
            </FaButton>
          </div>
          <p v-if="!saved.length" class="text-sm text-muted-foreground py-4 text-center">
            {{ $t('dbadmin.workbench.noSavedQueries') }}
          </p>
        </template>
      </div>
      <template #footer>
        <FaButton v-if="libraryTab === 'history' && recent.length" variant="outline" size="sm" @click="clearHistory">
          {{ $t('dbadmin.workbench.clearHistory') }}
        </FaButton>
        <FaButton variant="outline" size="sm" @click="queriesOpen = false">
          {{ $t('common.close') }}
        </FaButton>
      </template>
    </FaModal>
    <!-- 导入 SQL 弹窗 -->
    <FaModal v-model="importOpen" :title="$t('dbadmin.import.title')" class="max-w-xl!">
      <div class="text-sm p-1 space-y-3">
        <div class="text-xs text-muted-foreground">
          {{ $t('dbadmin.import.targetDb') }}<span class="text-foreground font-mono">{{ db }}</span> {{ $t('dbadmin.import.hint') }}
        </div>
        <FaTabs
          v-model="importMode" :list="[
            { label: $t('dbadmin.import.upload'), value: 'upload' },
            { label: $t('dbadmin.import.path'), value: 'path' },
          ]"
        />
        <template v-if="importMode === 'upload'">
          <input ref="importFileInput" type="file" accept=".sql,.sql.gz,.gz" class="hidden" @change="importFile = ($event.target as HTMLInputElement).files?.[0] ?? null">
          <div class="flex flex-wrap gap-2 items-center">
            <FaButton variant="outline" size="sm" @click="importFileInput?.click()">
              {{ $t('dbadmin.import.upload') }}
            </FaButton>
            <span v-if="importFile" class="text-xs text-muted-foreground break-all">{{ importFile.name }}</span>
          </div>
          <p class="text-xs text-muted-foreground">
            {{ $t('dbadmin.import.uploadHint') }}
          </p>
        </template>
        <template v-else>
          <FaInput v-model="importPath" class="w-full" input-class="font-mono text-xs" :aria-label="$t('dbadmin.import.path')" placeholder="/opt/ypanel/backups/mysql/xx/backup.sql" />
          <p class="text-xs text-muted-foreground">
            {{ $t('dbadmin.import.pathHint') }}
          </p>
        </template>
        <div v-if="importResult" class="text-xs p-2 rounded bg-muted/50">
          {{ importResult }}
        </div>
      </div>
      <template #footer>
        <FaButton variant="outline" size="sm" @click="importOpen = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton size="sm" :loading="importing" @click="submitImport">
          {{ $t('dbadmin.import.submit') }}
        </FaButton>
      </template>
    </FaModal>
  </div>
</template>

<style scoped>
.sql-editor-area {
  flex: 0 0 clamp(5rem, 34%, 17rem);
}

.sql-results {
  flex: 1 0 8rem;
}
</style>

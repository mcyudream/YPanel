<script setup lang="ts">
import type { DbColumnInfo, DbPagedResult, DbQueryResult, DbTableInfo } from '@/api/modules/dbadmin'
import apiDBA from '@/api/modules/dbadmin'
import { i18n } from '@/locales'
import { useQueryHistory } from '../composables/useQueryHistory'
import DataGrid from './DataGrid.vue'
import SqlEditor from './SqlEditor.vue'
import TableMeta from './TableMeta.vue'

// SQL 工作台（MySQL/PG）：SQL 编辑器 + 只读结果网格 ⇄ 表浏览（可编辑）+ 结构面板。
const props = defineProps<{
  instanceId: number
  db: string
  schema: string
  table: string
  tables: DbTableInfo[]
}>()

const toast = useFaToast()
const mode = ref<'sql' | 'browse' | 'structure'>(props.table ? 'browse' : 'sql')

const sqlEditorRef = useTemplateRef<InstanceType<typeof SqlEditor>>('sqlEditor')
const sqlDraft = ref('')

// ---- 查询历史 ----
const history = useQueryHistory(() => props.instanceId)
const histOpen = ref(false)

// ---- SQL 查询 ----
const queryResult = ref<DbQueryResult>()
const queryError = ref('')
const querying = ref(false)

async function runQuery() {
  if (querying.value) {
    return
  }
  const sql = sqlEditorRef.value?.getValue().trim()
  if (!sql || !props.db) {
    toast.warning(i18n.global.t('dbadmin.workbench.selectDbAndQuery'))
    return
  }
  queryError.value = ''
  querying.value = true
  try {
    queryResult.value = await apiDBA.query(props.instanceId, props.db, sql)
    history.push(sql)
  }
  catch (e: any) {
    queryError.value = e?.message || i18n.global.t('dbadmin.common.queryFailed')
    queryResult.value = undefined
  }
  finally {
    querying.value = false
  }
}

function recall(item: { sql: string }) {
  sqlEditorRef.value?.setValue(item.sql)
  histOpen.value = false
}

// ---- SQL 文件导入（恢复通道执行） ----
const importOpen = ref(false)
const importMode = ref<'upload' | 'path'>('upload')
const importFile = ref<File | null>(null)
const importFileInput = useTemplateRef<HTMLInputElement>('importFileInput')
const importPath = ref('')
const importing = ref(false)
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

const LIMIT = 200
const tableScope = computed(() => JSON.stringify([props.schema, props.table]))
let browseRequest = 0

async function loadBrowse(offset = 0) {
  const request = ++browseRequest
  if (!props.table || !props.db) {
    browse.value = undefined
    browseLoading.value = false
    return
  }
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
      limit: LIMIT,
    })
    if (request === browseRequest) {
      browse.value = result
    }
  }
  catch (e: any) {
    if (request === browseRequest) {
      browseError.value = e?.message || i18n.global.t('dbadmin.workbench.loadFailed')
      browse.value = undefined
    }
  }
  finally {
    if (request === browseRequest) {
      browseLoading.value = false
    }
  }
}

function onSort(col: string) {
  if (sortCol.value === col) {
    sortDir.value = sortDir.value === 'asc' ? 'desc' : 'asc'
  }
  else {
    sortCol.value = col
    sortDir.value = 'asc'
  }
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
    loadBrowse(browse.value?.offset ?? 0)
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.common.deleteFailed'), { description: e?.message })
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
  browseRequest++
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

watch(mode, (next, previous) => {
  if (previous === 'sql' && next !== 'sql' && sqlEditorRef.value) {
    sqlDraft.value = sqlEditorRef.value.getValue()
    histOpen.value = false
  }
})

watchEffect(() => {
  sqlEditorRef.value?.setHints(
    props.tables.filter(table => table.kind !== 'view').map(table => table.name),
    props.tables.filter(table => table.kind === 'view').map(table => table.name),
    browseColumnsMeta.value.map(column => column.name),
  )
})
</script>

<template>
  <div class="flex flex-col gap-3 size-full min-h-0 min-w-0">
    <div class="flex shrink-0 flex-wrap gap-2 items-center">
      <div class="p-1 rounded-lg bg-muted/65 flex flex-wrap gap-1 items-center">
        <FaButton :variant="mode === 'sql' ? 'outline' : 'ghost'" size="sm" :aria-pressed="mode === 'sql'" @click="mode = 'sql'">
          {{ $t('dbadmin.workbench.sqlQuery') }}
        </FaButton>
        <FaButton :variant="mode === 'browse' ? 'outline' : 'ghost'" size="sm" :aria-pressed="mode === 'browse'" :disabled="!table" @click="mode = 'browse'">
          {{ $t('dbadmin.workbench.browseData') }}
        </FaButton>
        <FaButton :variant="mode === 'structure' ? 'outline' : 'ghost'" size="sm" :aria-pressed="mode === 'structure'" :disabled="!table" @click="mode = 'structure'">
          {{ $t('dbadmin.workbench.structure') }}
        </FaButton>
      </div>
      <div v-if="mode === 'sql'" class="ml-auto flex flex-wrap gap-2 items-center">
        <FaButton size="sm" variant="outline" :disabled="!db" @click="openImport">
          {{ $t('dbadmin.workbench.importSql') }}
        </FaButton>
        <FaButton size="sm" :loading="querying" :disabled="!db" @click="runQuery">
          <FaIcon name="i-lucide:play" /> {{ $t('dbadmin.workbench.execute') }}
        </FaButton>
      </div>
    </div>

    <template v-if="mode === 'sql'">
      <div class="border rounded-lg shrink-0 h-36 relative md:h-44">
        <SqlEditor v-if="db" ref="sqlEditor" :initial-value="sqlDraft" @run="runQuery" />
        <div v-else class="text-sm text-muted-foreground p-3 text-center grid size-full place-items-center">
          {{ $t('dbadmin.selectDatabaseHint') }}
        </div>
        <FaButton
          v-if="db"
          variant="outline" size="sm" class="text-xs px-2 bg-background h-7 right-3 top-2 absolute z-10"
          :aria-expanded="histOpen" @click="histOpen = !histOpen"
        >
          <FaIcon name="i-lucide:history" /> {{ $t('dbadmin.workbench.history', { n: history.list.value.length }) }}
        </FaButton>
        <div v-if="histOpen" class="p-1 border rounded-lg bg-popover max-h-48 max-w-[calc(100%-1.5rem)] w-80 shadow-lg right-3 top-10 absolute z-20 overflow-auto">
          <FaButton
            v-for="(item, i) in history.list.value" :key="i" variant="ghost" size="sm" class="text-xs font-mono px-2 w-full justify-start"
            :title="item.sql" @click="recall(item)"
          >
            <span class="min-w-0 truncate">{{ item.sql }}</span>
          </FaButton>
          <div v-if="!history.list.value.length" class="text-xs text-muted-foreground px-2 py-3 text-center">
            {{ $t('dbadmin.workbench.noHistory') }}
          </div>
          <div v-else class="p-1 text-right border-t">
            <FaButton variant="ghost" size="sm" class="text-destructive!" @click="history.clear()">
              {{ $t('dbadmin.workbench.clearHistory') }}
            </FaButton>
          </div>
        </div>
      </div>
      <p v-if="db" class="text-xs text-muted-foreground">
        {{ $t('dbadmin.workbench.sqlHint') }}
      </p>
      <div v-if="queryError" class="text-xs text-destructive p-2 border border-destructive/30 rounded-lg bg-destructive/5 shrink-0" role="alert">
        {{ queryError }}
      </div>
      <DataGrid
        v-if="querying || queryResult" class="flex-1 min-h-28"
        :columns="queryResult?.columns ?? []" :rows="queryResult?.rows ?? []" :loading="querying" :elapsed="queryResult?.elapsed"
      />
    </template>

    <template v-else-if="mode === 'browse'">
      <div v-if="browseError" class="text-xs text-destructive p-2 border border-destructive/30 rounded-lg bg-destructive/5 shrink-0" role="alert">
        {{ browseError }}
      </div>
      <DataGrid
        v-if="table" :key="tableScope" class="flex-1 min-h-36"
        :columns="browse?.columns ?? []" :rows="browse?.rows ?? []"
        :total="browse?.total" :offset="browse?.offset" :limit="browse?.limit" :loading="browseLoading" :elapsed="browse?.elapsed"
        editable :pk-columns="browsePK" :column-meta="browseColumnsMeta" :save-rows="saveRows" :insert-row="rowInsert"
        @page="loadBrowse" @sort="onSort" @row-delete="rowDelete"
      />
    </template>
    <TableMeta v-else-if="table" :key="tableScope" class="flex-1 min-h-36" :instance-id="instanceId" :db="db" :schema="schema" :table="table" />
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

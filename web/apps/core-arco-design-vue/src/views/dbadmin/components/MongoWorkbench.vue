<script setup lang="ts">
import type * as Monaco from 'monaco-editor'
import type { MongoDocPage, MongoIndex } from '@/api/modules/dbadmin'
import apiDBA from '@/api/modules/dbadmin'
import YdCodeEditor from '@/components/YdCodeEditor/index.vue'
import JsonNode from '@/components/YdJsonViewer/JsonNode.vue'
import { i18n } from '@/locales'
import { loadMonaco } from '@/utils/monacoLoader'
import { useDbConfirmation } from '../composables/useDbConfirmation'

// MongoDB 工作台（对齐 Compass 核心体验）：
// Documents（列表/表格双视图 + filter/project/sort/分页 + 克隆/导出）｜Aggregations（管道构建器，只读）｜Indexes（定义/唯一/大小/使用统计）。
const props = defineProps<{
  instanceId: number
  db: string
  collection: string
}>()
const emit = defineEmits<{ collectionsChange: [name: string] }>()

const toast = useFaToast()
const confirm = useDbConfirmation()

const tab = ref<'docs' | 'agg' | 'idx'>('docs')

// ---- 文档浏览 ----
const filterText = ref('')
const projectText = ref('')
const sortField = ref('_id')
const sortDir = ref<'asc' | 'desc'>('desc')
const pageSize = ref(50)
const page = ref<MongoDocPage>()
const loading = ref(false)
const error = ref('')
const viewMode = ref<'list' | 'table'>('list')
let docRequest = 0

const skip = computed(() => page.value?.skip ?? 0)

async function load(offset = skip.value) {
  const request = ++docRequest
  if (!props.collection || !props.db) {
    page.value = undefined
    return
  }
  loading.value = true
  error.value = ''
  try {
    if (filterText.value.trim()) {
      JSON.parse(filterText.value)
    }
    if (projectText.value.trim()) {
      JSON.parse(projectText.value)
    }
    const result = await apiDBA.mongoDocs(props.instanceId, {
      db: props.db,
      collection: props.collection,
      filter: filterText.value || undefined,
      project: projectText.value || undefined,
      sort: sortField.value || undefined,
      dir: sortDir.value,
      skip: offset,
      limit: pageSize.value,
    })
    if (request === docRequest) {
      page.value = result
    }
  }
  catch (e: any) {
    if (request === docRequest) {
      error.value = e?.message || i18n.global.t('dbadmin.common.queryFailed')
      page.value = undefined
    }
  }
  finally {
    if (request === docRequest) {
      loading.value = false
    }
  }
}

function gotoPage(pageNumber: number) {
  load((pageNumber - 1) * pageSize.value)
}

const curPageNo = computed(() => Math.floor((page.value?.skip ?? 0) / pageSize.value) + 1)

watch(() => [props.instanceId, props.db, props.collection] as const, () => {
  page.value = undefined
  load()
}, { immediate: true })

// ---- 展示转换 ----
function docId(docStr: string): string {
  try {
    const id = JSON.parse(docStr)._id
    return JSON.stringify(id)
  }
  catch {
    return ''
  }
}

// 展示用：ExtJSON 特殊类型转可读形态（编辑仍用原始 ExtJSON 串）
function toDisplayDoc(docStr: string): unknown {
  const DATE_RE = /^\d{4}-\d{2}-\d{2}T/
  function walk(v: unknown): unknown {
    if (Array.isArray(v)) {
      return v.map(walk)
    }
    if (v && typeof v === 'object') {
      const obj = v as Record<string, unknown>
      const keys = Object.keys(obj)
      if (keys.length === 1 && '$oid' in obj && typeof obj.$oid === 'string') {
        return `ObjectId("${obj.$oid}")`
      }
      if (keys.length === 1 && '$date' in obj) {
        const d = obj.$date
        if (typeof d === 'string' && DATE_RE.test(d)) {
          return `Date("${d}")`
        }
        if (d && typeof d === 'object' && '$numberLong' in (d as Record<string, unknown>)) {
          const ms = Number((d as Record<string, unknown>).$numberLong)
          if (!Number.isNaN(ms)) {
            return `Date("${new Date(ms).toISOString()}")`
          }
        }
      }
      const out: Record<string, unknown> = {}
      for (const [k, vv] of Object.entries(obj)) {
        out[k] = walk(vv)
      }
      return out
    }
    return v
  }
  try {
    return walk(JSON.parse(docStr))
  }
  catch {
    return docStr
  }
}

// 编辑器内展示用：仅格式化，不转换 ExtJSON（保存按原文提交）
function pretty(docStr: string): string {
  try {
    return JSON.stringify(JSON.parse(docStr), null, 2)
  }
  catch {
    return docStr
  }
}

// ---- 表格视图：动态列 + 单元格摘要 ----
const tableCols = computed<string[]>(() => {
  const cols: string[] = []
  for (const ds of page.value?.docs ?? []) {
    try {
      for (const k of Object.keys(JSON.parse(ds))) {
        if (!cols.includes(k)) {
          cols.push(k)
        }
      }
    }
    catch {
      // 跳过坏文档
    }
  }
  return ['_id', ...cols.filter(c => c !== '_id')].slice(0, 12)
})

function cellValue(docStr: string, col: string): unknown {
  try {
    return (JSON.parse(docStr) as Record<string, unknown>)[col]
  }
  catch {
    return undefined
  }
}

function cellSummary(v: unknown): string {
  if (v === null || v === undefined) {
    return '—'
  }
  if (Array.isArray(v)) {
    return `[ ] ${v.length} items`
  }
  if (typeof v === 'object') {
    const obj = v as Record<string, unknown>
    if (Object.keys(obj).length === 1 && '$oid' in obj) {
      return String(obj.$oid)
    }
    return `{ } ${Object.keys(obj).length} fields`
  }
  const s = String(v)
  return s.length > 36 ? `${s.slice(0, 36)}…` : s
}

// ---- 文档编辑（monaco json，ExtJSON 往返） ----
const editorOpen = ref(false)
const editorMode = ref<'insert' | 'edit' | 'clone'>('insert')
const editId = ref('')
const docModel = shallowRef<Monaco.editor.ITextModel | null>(null)

async function openEditor(mode: 'insert' | 'edit' | 'clone', docStr?: string) {
  editorMode.value = mode
  editId.value = mode === 'edit' && docStr ? docId(docStr) : ''
  const m = await loadMonaco()
  let text = '{\n  \n}'
  if (mode === 'edit' && docStr) {
    text = pretty(docStr)
  }
  else if (mode === 'clone' && docStr) {
    // 克隆：去掉 _id 预填
    try {
      const doc = JSON.parse(docStr) as Record<string, unknown>
      delete doc._id
      text = JSON.stringify(doc, null, 2)
    }
    catch {
      text = '{\n  \n}'
    }
  }
  docModel.value?.dispose()
  docModel.value = m.editor.createModel(text, 'json')
  editorOpen.value = true
}

async function submitDoc() {
  const text = docModel.value?.getValue().trim()
  if (!text) {
    toast.warning(i18n.global.t('dbadmin.mongo.emptyDoc'))
    return
  }
  try {
    JSON.parse(text)
  }
  catch {
    toast.error(i18n.global.t('dbadmin.mongo.invalidJson'))
    return
  }
  try {
    if (editorMode.value === 'insert' || editorMode.value === 'clone') {
      await apiDBA.mongoDocInsert(props.instanceId, { db: props.db, collection: props.collection, doc: text })
      toast.success(i18n.global.t('dbadmin.common.inserted'))
    }
    else {
      await apiDBA.mongoDocUpdate(props.instanceId, { db: props.db, collection: props.collection, id: editId.value, doc: text })
      toast.success(i18n.global.t('dbadmin.mongo.updated'))
    }
    editorOpen.value = false
    load()
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.common.saveFailed'), { description: e?.message })
  }
}

async function delDoc(docStr: string) {
  const id = docId(docStr)
  const ok = await confirm({ danger: true, title: i18n.global.t('dbadmin.mongo.deleteDoc'), content: i18n.global.t('dbadmin.mongo.deleteDocConfirm') })
  if (!ok) {
    return
  }
  try {
    await apiDBA.mongoDocDelete(props.instanceId, { db: props.db, collection: props.collection, id })
    toast.success(i18n.global.t('dbadmin.common.deleted'))
    load()
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.common.deleteFailed'), { description: e?.message })
  }
}

// ---- 导出当前结果（JSON） ----
function exportDocs() {
  const docs = (page.value?.docs ?? []).map(d => pretty(d)).join(',\n')
  const blob = new Blob([`[\n${docs}\n]`], { type: 'application/json' })
  const a = document.createElement('a')
  a.href = URL.createObjectURL(blob)
  a.download = `${props.collection || 'export'}-${Date.now()}.json`
  a.click()
  URL.revokeObjectURL(a.href)
}

// ---- 聚合管道（只读，$out/$merge 后端拦截） ----
const stages = ref<string[]>(['{ "$match": { } }'])
const aggResult = ref<MongoDocPage>()
const aggLoading = ref(false)
const aggError = ref('')
const MAX_DOCS = 200

function addStage() {
  stages.value.push('{ "$sort": { "_id": -1 } }')
}

function removeStage(i: number) {
  stages.value.splice(i, 1)
}

async function runAggregate() {
  aggError.value = ''
  aggResult.value = undefined
  const valid = stages.value.map(s => s.trim()).filter(Boolean)
  if (!valid.length) {
    toast.warning(i18n.global.t('dbadmin.mongo.stageRequired'))
    return
  }
  aggLoading.value = true
  try {
    aggResult.value = await apiDBA.mongoAggregate(props.instanceId, {
      db: props.db,
      collection: props.collection,
      stages: valid,
      maxDocs: MAX_DOCS,
    })
  }
  catch (e: any) {
    aggError.value = e?.message || i18n.global.t('dbadmin.mongo.aggFailed')
  }
  finally {
    aggLoading.value = false
  }
}

// ---- Compass JSON 导入 ----
const importOpen = ref(false)
const importFile = ref<File | null>(null)
const importFileInput = useTemplateRef<HTMLInputElement>('importFileInput')
const importing = ref(false)

function openImport() {
  importFile.value = null
  importOpen.value = true
}

async function submitImport() {
  if (!importFile.value) {
    toast.warning(i18n.global.t('dbadmin.mongo.chooseImportFile'))
    return
  }
  const content = await importFile.value.text()
  const trimmed = content.trimStart()
  const format = trimmed.startsWith('[') || trimmed.startsWith('{') ? 'json' : 'ndjson'
  importing.value = true
  try {
    const r = await apiDBA.mongoImport(props.instanceId, { db: props.db, collection: props.collection, content, format })
    toast.success(i18n.global.t('dbadmin.mongo.imported', { n: r.imported }))
    importOpen.value = false
    load()
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.common.importFailed'), { description: e?.message })
  }
  finally {
    importing.value = false
  }
}

// ---- 索引管理 ----
const indexes = ref<MongoIndex[]>([])
const idxLoading = ref(false)
const idxOpen = ref(false)
const idxForm = ref({ name: '', keysText: '', unique: false })

async function loadIndexes() {
  if (!props.collection) {
    indexes.value = []
    return
  }
  idxLoading.value = true
  try {
    indexes.value = await apiDBA.mongoIndexes(props.instanceId, props.db, props.collection)
  }
  catch {
    indexes.value = []
  }
  finally {
    idxLoading.value = false
  }
}

async function submitIndex() {
  const keys: Record<string, number> = {}
  for (const pair of idxForm.value.keysText.split(',')) {
    const [f, d] = pair.split(':').map(s => s.trim())
    if (f) {
      keys[f] = d === '-1' ? -1 : 1
    }
  }
  if (!Object.keys(keys).length) {
    toast.warning(i18n.global.t('dbadmin.mongo.keysRequired'))
    return
  }
  try {
    await apiDBA.mongoIndexCreate(props.instanceId, {
      db: props.db,
      collection: props.collection,
      name: idxForm.value.name || undefined,
      keys,
      unique: idxForm.value.unique,
    })
    toast.success(i18n.global.t('dbadmin.common.indexCreated'))
    idxOpen.value = false
    loadIndexes()
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.common.createFailed'), { description: e?.message })
  }
}

async function dropIndex(name: string) {
  if (name === '_id_') {
    toast.warning(i18n.global.t('dbadmin.mongo.idIndexProtected'))
    return
  }
  const ok = await confirm({ danger: true, title: i18n.global.t('dbadmin.common.indexDeleteTitle'), content: i18n.global.t('dbadmin.common.indexDeleteConfirm', { name }) })
  if (!ok) {
    return
  }
  try {
    await apiDBA.mongoIndexDrop(props.instanceId, { db: props.db, collection: props.collection, name })
    toast.success(i18n.global.t('dbadmin.common.deleted'))
    loadIndexes()
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.common.deleteFailed'), { description: e?.message })
  }
}

function keysText(idx: MongoIndex): string {
  return Object.entries(idx.keys).map(([k, v]) => `${k}:${v}`).join(', ')
}

// ---- 集合管理（本地输入弹窗） ----
const collOpen = ref(false)
const collAction = ref<'create' | 'rename'>('create')
const collName = ref('')
const collSaving = ref(false)

function openCollAction(action: 'create' | 'rename') {
  if (action === 'rename' && !props.collection) {
    return
  }
  collAction.value = action
  collName.value = action === 'rename' ? props.collection : ''
  collOpen.value = true
}

async function submitColl() {
  const name = collName.value.trim()
  if (!name || collSaving.value) {
    toast.warning(i18n.global.t('dbadmin.mongo.collNameRequired'))
    return
  }
  collSaving.value = true
  try {
    if (collAction.value === 'create') {
      await apiDBA.mongoCollection(props.instanceId, { db: props.db, action: 'create', name })
      toast.success(i18n.global.t('dbadmin.mongo.collCreated'))
    }
    else {
      await apiDBA.mongoCollection(props.instanceId, { db: props.db, action: 'rename', name: props.collection, to: name })
      toast.success(i18n.global.t('dbadmin.mongo.collRenamed'))
    }
    collOpen.value = false
    emit('collectionsChange', name)
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.common.operationFailed'), { description: e?.message })
  }
  finally {
    collSaving.value = false
  }
}

async function dropCollection() {
  if (!props.collection) {
    return
  }
  const ok = await confirm({ danger: true, title: i18n.global.t('dbadmin.mongo.deleteCollection'), content: i18n.global.t('dbadmin.mongo.deleteCollectionConfirm', { name: props.collection }) })
  if (!ok) {
    return
  }
  try {
    await apiDBA.mongoCollection(props.instanceId, { db: props.db, action: 'drop', name: props.collection })
    toast.success(i18n.global.t('dbadmin.mongo.collDropped'))
    emit('collectionsChange', '')
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.common.deleteFailed'), { description: e?.message })
  }
}

watch(tab, (t) => {
  if (t === 'idx') {
    loadIndexes()
  }
})

onBeforeUnmount(() => {
  docRequest++
  docModel.value?.dispose()
})
</script>

<template>
  <div class="mongo-workbench flex flex-1 flex-col min-h-0 min-w-0 overflow-auto">
    <YdTableToolbar>
      <div v-if="collection" class="max-w-full overflow-x-auto">
        <FaTabs
          v-model="tab" :list="[
            { value: 'docs', label: $t('dbadmin.mongo.documents') },
            { value: 'agg', label: $t('dbadmin.mongo.aggregations') },
            { value: 'idx', label: $t('dbadmin.meta.indexes') },
          ]" list-class="w-max"
        />
      </div>
      <template #actions>
        <FaButton size="sm" variant="outline" @click="openCollAction('create')">
          <FaIcon name="i-lucide:plus" /> {{ $t('dbadmin.mongo.createCollection') }}
        </FaButton>
        <FaDropdown
          v-if="collection" align="end" :items="[
            [{ label: $t('dbadmin.mongo.rename'), handle: () => openCollAction('rename') }],
            [{ label: $t('dbadmin.mongo.deleteCollection'), variant: 'destructive', handle: dropCollection }],
          ]"
        >
          <FaButton size="icon-sm" variant="outline" :title="$t('common.more')" :aria-label="$t('common.more')">
            <FaIcon name="i-lucide:ellipsis" />
          </FaButton>
        </FaDropdown>
      </template>
    </YdTableToolbar>

    <div v-if="!collection" class="text-sm text-muted-foreground flex flex-1 items-center justify-center">
      {{ $t('dbadmin.mongo.selectCollectionHint') }}
    </div>

    <!-- ============ Documents ============ -->
    <template v-else-if="tab === 'docs'">
      <YdTableToolbar class="bg-muted/20">
        <FaInput v-model="filterText" class="flex-1 min-w-40" input-class="font-mono text-xs" :placeholder="$t('dbadmin.mongo.filterPlaceholder')" :aria-label="$t('dbadmin.mongo.filterPlaceholder')" @keydown.enter="load(0)" />
        <FaInput v-model="projectText" class="flex-1 min-w-36" input-class="font-mono text-xs" :placeholder="$t('dbadmin.mongo.projectPlaceholder')" :aria-label="$t('dbadmin.mongo.projectPlaceholder')" @keydown.enter="load(0)" />
        <FaInput v-model="sortField" class="w-24" input-class="font-mono text-xs" :placeholder="$t('dbadmin.mongo.sortField')" :aria-label="$t('dbadmin.mongo.sortField')" @keydown.enter="load(0)" />
        <FaButton variant="outline" size="icon" :title="$t('dbadmin.mongo.sortDirection')" :aria-label="$t('dbadmin.mongo.sortDirection')" @click="sortDir = sortDir === 'asc' ? 'desc' : 'asc'">
          <FaIcon :name="sortDir === 'asc' ? 'i-lucide:arrow-up' : 'i-lucide:arrow-down'" />
        </FaButton>
        <template #actions>
          <FaButton size="sm" :loading="loading" @click="load(0)">
            {{ $t('dbadmin.mongo.query') }}
          </FaButton>
        </template>
      </YdTableToolbar>
      <div class="px-3 py-1 border-b flex shrink-0 flex-wrap gap-2 items-center">
        <div class="p-1 rounded-lg bg-muted/65 flex gap-1 items-center">
          <FaButton :variant="viewMode === 'list' ? 'outline' : 'ghost'" size="icon-sm" :aria-pressed="viewMode === 'list'" :title="$t('dbadmin.mongo.listView')" :aria-label="$t('dbadmin.mongo.listView')" @click="viewMode = 'list'">
            <FaIcon name="i-lucide:list" />
          </FaButton>
          <FaButton :variant="viewMode === 'table' ? 'outline' : 'ghost'" size="icon-sm" :aria-pressed="viewMode === 'table'" :title="$t('dbadmin.mongo.tableView')" :aria-label="$t('dbadmin.mongo.tableView')" @click="viewMode = 'table'">
            <FaIcon name="i-lucide:table-2" />
          </FaButton>
        </div>
        <div class="ml-auto flex flex-wrap gap-2 items-center">
          <FaButton size="sm" variant="outline" @click="exportDocs">
            {{ $t('dbadmin.mongo.exportJson') }}
          </FaButton>
          <FaButton size="sm" variant="outline" @click="openImport">
            {{ $t('dbadmin.mongo.importJson') }}
          </FaButton>
          <FaButton size="sm" @click="openEditor('insert')">
            <FaIcon name="i-lucide:plus" /> {{ $t('dbadmin.mongo.insertDoc') }}
          </FaButton>
        </div>
      </div>

      <div v-if="error" class="text-xs text-red-600 p-2 border border-red-300 rounded-md bg-red-50 shrink-0 dark:bg-red-950/30">
        {{ error }}
      </div>

      <YdTableFrame class="mongo-documents" :scroll-key="skip">
        <div v-if="viewMode === 'list'" class="p-2 space-y-2">
          <div v-for="(docStr, i) in page?.docs ?? []" :key="i" class="border rounded-md">
            <div class="text-xs text-muted-foreground px-3 py-1.5 border-b bg-muted/40 flex gap-2 items-center">
              <span class="font-mono truncate" :title="$t('dbadmin.mongo.editFullHint')">{{ docId(docStr) }}</span>
              <span class="flex-1" />
              <FaButton variant="ghost" size="icon-sm" :title="$t('dbadmin.mongo.cloneHint')" @click="openEditor('clone', docStr)">
                <FaIcon name="i-lucide:copy" class="text-sm" />
              </FaButton>
              <FaButton variant="ghost" size="icon-sm" :title="$t('dbadmin.mongo.editDoc')" @click="openEditor('edit', docStr)">
                <FaIcon name="i-lucide:pencil" class="text-sm" />
              </FaButton>
              <FaButton variant="ghost" size="icon-sm" :title="$t('dbadmin.mongo.deleteDoc')" @click="delDoc(docStr)">
                <FaIcon name="i-lucide:trash-2" class="text-sm" />
              </FaButton>
            </div>
            <div class="text-xs leading-relaxed font-mono p-3 max-h-64 overflow-auto">
              <JsonNode name="doc" :value="toDisplayDoc(docStr)" root :expand-level="3" />
            </div>
          </div>
          <div v-if="!loading && !page?.docs.length" class="text-sm text-muted-foreground py-8 text-center">
            {{ $t('dbadmin.mongo.noDocs') }}
          </div>
        </div>

        <!-- 表格视图 -->
        <table v-else class="text-xs min-w-full w-max">
          <thead class="text-left">
            <tr>
              <th class="text-muted-foreground px-2 py-1.5 border-b w-10">
                #
              </th>
              <th v-for="c in tableCols" :key="c" class="font-mono px-2 py-1.5 border-b whitespace-nowrap">
                {{ c }}
              </th>
              <th class="text-muted-foreground px-2 py-1.5 border-b w-20">
                {{ $t('common.operation') }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="loading">
              <td :colspan="tableCols.length + 2" class="text-muted-foreground px-3 py-6 text-center">
                {{ $t('common.loading') }}
              </td>
            </tr>
            <tr v-else-if="!page?.docs.length">
              <td :colspan="tableCols.length + 2" class="text-muted-foreground px-3 py-6 text-center">
                {{ $t('dbadmin.mongo.noDocs') }}
              </td>
            </tr>
            <tr v-for="(docStr, i) in page?.docs ?? []" :key="i" class="group border-t hover:bg-accent/30">
              <td class="text-muted-foreground px-2 py-1 tabular-nums">
                {{ skip + i + 1 }}
              </td>
              <td v-for="c in tableCols" :key="c" class="font-mono px-2 py-1 border-t max-w-56 truncate" :title="c === '_id' ? docId(docStr) : ''">
                {{ cellSummary(cellValue(docStr, c)) }}
              </td>
              <td class="px-1 py-1 border-t whitespace-nowrap">
                <FaButton variant="ghost" size="icon-sm" :title="$t('common.edit')" @click="openEditor('edit', docStr)">
                  <FaIcon name="i-lucide:pencil" class="text-xs" />
                </FaButton>
                <FaButton variant="ghost" size="icon-sm" :title="$t('dbadmin.mongo.clone')" @click="openEditor('clone', docStr)">
                  <FaIcon name="i-lucide:copy" class="text-xs" />
                </FaButton>
                <FaButton variant="ghost" size="icon-sm" class="text-destructive!" :title="$t('common.delete')" @click="delDoc(docStr)">
                  <FaIcon name="i-lucide:trash-2" class="text-xs" />
                </FaButton>
              </td>
            </tr>
          </tbody>
        </table>
        <template #footer>
          <span v-if="page" class="text-xs text-muted-foreground">{{ $t('common.total', { n: page.total }) }}</span>
          <YdSelect v-model="pageSize" :options="[25, 50, 100].map(value => ({ label: $t('dbadmin.mongo.perPage', { n: value }), value }))" @update:model-value="load(0)" />
          <FaPagination v-if="page && page.total > pageSize" :page="curPageNo" :size="pageSize" :total="page.total" layout="pager" @update:page="gotoPage" />
        </template>
      </YdTableFrame>
    </template>

    <!-- ============ Aggregations ============ -->
    <template v-else-if="tab === 'agg'">
      <div class="mongo-aggregation flex-1 gap-3 grid min-h-0 min-w-0">
        <!-- 管道编辑（窄屏堆叠为顶部限高面板） -->
        <div class="mongo-pipeline p-2 border rounded-lg min-w-0 overflow-auto space-y-2">
          <div class="text-xs text-muted-foreground flex items-center">
            {{ $t('dbadmin.mongo.pipelineHint', { n: MAX_DOCS }) }}
          </div>
          <div v-for="(_, i) in stages" :key="i" class="p-1.5 border rounded-md">
            <div class="text-xs text-muted-foreground mb-1 flex gap-1 items-center">
              <span class="font-mono px-1.5 py-0.5 rounded bg-muted">stage {{ i + 1 }}</span>
              <span class="flex-1" />
              <FaButton variant="ghost" size="icon-sm" class="text-destructive!" :title="$t('dbadmin.mongo.deleteStage')" @click="removeStage(i)">
                <YdMorphIcon name="trash" :size="12" />
              </FaButton>
            </div>
            <FaTextarea
              v-model="stages[i]" rows="3" class="w-full" input-class="font-mono text-xs"
              spellcheck="false"
              placeholder="{ &quot;$match&quot;: { &quot;age&quot;: { &quot;$gt&quot;: 18 } } }"
            />
          </div>
          <div class="flex gap-2 items-center">
            <FaButton size="sm" variant="outline" @click="addStage">
              <YdMorphIcon name="plus" :size="12" /> {{ $t('dbadmin.mongo.addStage') }}
            </FaButton>
            <FaButton size="sm" :loading="aggLoading" :disabled="!collection" @click="runAggregate">
              {{ $t('dbadmin.mongo.runPipeline') }}
            </FaButton>
          </div>
        </div>

        <!-- 结果 -->
        <div class="flex flex-1 flex-col gap-2 min-h-0">
          <div v-if="aggError" class="text-xs text-red-600 p-2 border border-red-300 rounded-md bg-red-50 shrink-0 dark:bg-red-950/30">
            {{ aggError }}
          </div>
          <div v-if="aggResult" class="text-xs text-muted-foreground shrink-0">
            {{ $t('dbadmin.mongo.resultCount', { n: aggResult.total }) }}
          </div>
          <div class="flex-1 min-h-0 overflow-auto space-y-2">
            <div v-for="(docStr, i) in aggResult?.docs ?? []" :key="i" class="text-xs leading-relaxed font-mono p-2 border rounded-md">
              <div class="max-h-48 overflow-auto">
                <JsonNode name="doc" :value="toDisplayDoc(docStr)" root :expand-level="2" />
              </div>
            </div>
            <div v-if="!aggLoading && !aggResult" class="text-sm text-muted-foreground flex size-full items-center justify-center">
              {{ $t('dbadmin.mongo.aggPlaceholder') }}
            </div>
          </div>
        </div>
      </div>
    </template>

    <!-- ============ Indexes ============ -->
    <template v-else>
      <div class="flex gap-2 items-center">
        <FaButton size="sm" @click="idxOpen = true">
          {{ $t('dbadmin.mongo.createIndex') }}
        </FaButton>
        <FaButton size="sm" variant="outline" :loading="idxLoading" @click="loadIndexes">
          {{ $t('common.refresh') }}
        </FaButton>
      </div>
      <div class="border rounded-md flex-1 min-h-0 overflow-auto">
        <table class="text-xs w-full">
          <thead class="text-muted-foreground text-left bg-muted/50">
            <tr>
              <th class="px-3 py-2">
                {{ $t('dbadmin.mongo.colNameDef') }}
              </th>
              <th class="px-3 py-2">
                {{ $t('dbadmin.common.uniqueLabel') }}
              </th>
              <th class="px-3 py-2 text-right">
                {{ $t('common.size') }}
              </th>
              <th class="px-3 py-2 text-right">
                {{ $t('dbadmin.mongo.colAccessCount') }}
              </th>
              <th class="px-3 py-2">
                {{ $t('dbadmin.mongo.colLastAccess') }}
              </th>
              <th class="px-3 py-2 w-14" />
            </tr>
          </thead>
          <tbody>
            <tr v-for="idx in indexes" :key="idx.name" class="border-t hover:bg-accent/30">
              <td class="px-3 py-1.5">
                <div class="font-mono">
                  {{ idx.name }}
                </div>
                <div class="text-muted-foreground font-mono">
                  {{ keysText(idx) }}
                </div>
              </td>
              <td class="px-3 py-1.5">
                <span v-if="idx.unique" class="text-[10px] text-emerald-600 px-1.5 py-0.5 rounded bg-emerald-500/15">UNIQUE</span>
                <span v-else-if="idx.name === '_id_'" class="text-[10px] text-muted-foreground px-1.5 py-0.5 rounded bg-muted">{{ $t('dbadmin.mongo.system') }}</span>
              </td>
              <td class="px-3 py-1.5 text-right tabular-nums">
                {{ idx.sizeMb > 0 ? `${idx.sizeMb.toFixed(2)} MB` : '—' }}
              </td>
              <td class="px-3 py-1.5 text-right tabular-nums">
                {{ idx.accesses }}
              </td>
              <td class="text-muted-foreground font-mono px-3 py-1.5">
                {{ idx.accessedAt || '—' }}
              </td>
              <td class="px-3 py-1.5 text-center">
                <FaButton
                  v-if="idx.name !== '_id_'" variant="ghost" size="icon-sm" class="text-destructive!"
                  :title="$t('dbadmin.common.indexDeleteTitle')"
                  @click="dropIndex(idx.name)"
                >
                  <YdMorphIcon name="trash" :size="13" />
                </FaButton>
              </td>
            </tr>
            <tr v-if="!indexes.length && !idxLoading">
              <td colspan="6" class="text-muted-foreground px-3 py-6 text-center">
                {{ $t('dbadmin.common.noIndexes') }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- 创建索引弹窗 -->
      <FaModal v-model="idxOpen" :destroy-on-close="true" :title="$t('dbadmin.mongo.createIndex')" class="max-w-lg!">
        <div class="text-sm p-1 space-y-3">
          <div class="flex gap-2 items-center">
            <label class="text-xs text-right w-24">{{ $t('dbadmin.common.indexName') }}</label>
            <FaInput
              v-model="idxForm.name"
              class="flex-1 min-w-0" input-class="font-mono text-xs" :aria-label="$t('dbadmin.common.indexName')"
              :placeholder="$t('dbadmin.common.autoGenerate')"
            />
          </div>
          <div class="flex gap-2 items-center">
            <label class="text-xs text-right w-24">{{ $t('dbadmin.mongo.keysLabel') }}</label>
            <FaInput
              v-model="idxForm.keysText"
              class="flex-1 min-w-0" input-class="font-mono text-xs" :aria-label="$t('dbadmin.mongo.keysLabel')"
              placeholder="name: 1, age: -1"
            />
          </div>
          <div class="flex gap-2 items-center">
            <label class="text-xs text-right w-24">{{ $t('dbadmin.common.uniqueIndex') }}</label>
            <FaSwitch v-model="idxForm.unique" />
          </div>
        </div>
        <template #footer>
          <FaButton size="sm" variant="outline" @click="idxOpen = false">
            {{ $t('common.cancel') }}
          </FaButton>
          <FaButton size="sm" @click="submitIndex">
            {{ $t('common.create') }}
          </FaButton>
        </template>
      </FaModal>
    </template>

    <!-- Compass JSON 导入弹窗 -->
    <FaModal v-model="importOpen" :title="$t('dbadmin.mongo.importTitle')" class="max-w-xl!">
      <div class="text-sm p-1 space-y-3">
        <div class="text-xs text-muted-foreground">
          {{ $t('dbadmin.mongo.targetLabel') }}<span class="text-foreground font-mono">{{ db }}.{{ collection }}</span> {{ $t('dbadmin.mongo.importHint') }}
        </div>
        <input ref="importFileInput" type="file" accept=".json,.jsonl,.ndjson" class="hidden" @change="importFile = ($event.target as HTMLInputElement).files?.[0] ?? null">
        <div class="flex flex-wrap gap-2 items-center">
          <FaButton size="sm" variant="outline" @click="importFileInput?.click()">
            {{ $t('dbadmin.import.upload') }}
          </FaButton>
          <span v-if="importFile" class="text-xs text-muted-foreground break-all">{{ importFile.name }}</span>
        </div>
        <p class="text-xs text-muted-foreground">
          {{ $t('dbadmin.mongo.importFileHint') }}
        </p>
      </div>
      <template #footer>
        <FaButton size="sm" variant="outline" @click="importOpen = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton size="sm" :loading="importing" @click="submitImport">
          {{ $t('dbadmin.mongo.importSubmit') }}
        </FaButton>
      </template>
    </FaModal>

    <!-- 文档编辑弹窗 -->
    <FaModal v-model="editorOpen" :destroy-on-close="true" :title="editorMode === 'insert' ? $t('dbadmin.mongo.insertDoc') : editorMode === 'clone' ? $t('dbadmin.mongo.cloneDoc') : $t('dbadmin.mongo.editDoc')" class="max-w-2xl!">
      <div class="border rounded-lg h-[min(20rem,50dvh)] overflow-hidden">
        <YdCodeEditor v-if="docModel" :model="docModel" :minimap="false" />
      </div>
      <p class="text-xs text-muted-foreground mt-2">
        {{ $t('dbadmin.mongo.docEditorHint') }}
      </p>
      <template #footer>
        <FaButton size="sm" variant="outline" @click="editorOpen = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton size="sm" @click="submitDoc">
          {{ $t('common.save') }}
        </FaButton>
      </template>
    </FaModal>

    <!-- 集合创建/重命名弹窗 -->
    <FaModal v-model="collOpen" :destroy-on-close="true" :title="collAction === 'create' ? $t('dbadmin.mongo.createCollectionTitle') : $t('dbadmin.mongo.renameCollectionTitle')" class="max-w-md!">
      <div class="p-1 flex gap-2 items-center">
        <label class="text-xs text-right w-20">{{ $t('dbadmin.mongo.collName') }}</label>
        <FaInput
          v-model="collName"
          class="flex-1 min-w-0" input-class="font-mono text-xs" :aria-label="$t('dbadmin.mongo.collName')"
          @keydown.enter="submitColl"
        />
      </div>
      <template #footer>
        <FaButton size="sm" variant="outline" @click="collOpen = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton size="sm" :loading="collSaving" @click="submitColl">
          {{ $t('dbadmin.mongo.ok') }}
        </FaButton>
      </template>
    </FaModal>
  </div>
</template>

<style scoped>
.mongo-workbench {
  container-type: inline-size;
}

.mongo-documents,
.mongo-aggregation {
  flex: 1 0 9rem;
}

.mongo-aggregation {
  grid-template-rows: minmax(0, 40%) minmax(0, 1fr);
  grid-template-columns: minmax(0, 1fr);
}

@container (min-width: 39rem) {
  .mongo-aggregation {
    grid-template-rows: minmax(0, 1fr);
    grid-template-columns: minmax(15rem, 42%) minmax(0, 1fr);
  }
}
</style>

<script setup lang="ts">
import type { DbQueryResult } from '@/api/modules/dbadmin'
// M68 Neo4j 图工作台：标签/关系侧栏 + 节点分页浏览（表格）+ Cypher 控制台 + 节点编辑 + 索引/约束。
import apiDBA from '@/api/modules/dbadmin'
import { i18n } from '@/locales'
import DataGrid from './DataGrid.vue'

const props = defineProps<{ instanceId: number, db: string }>()
const toast = useFaToast()
const modal = useFaModal()
const t = i18n.global.t
const mode = ref<'nodes' | 'cypher'>('nodes')

const labels = ref<{ name: string, nodes: number }[]>([])
const relTypes = ref<{ name: string, nodes: number }[]>([])
const activeLabel = ref('')
const metaLoading = ref(false)

const nodes = ref<Record<string, any>[]>([])
const nodesTotal = ref(0)
const page = ref(1)
const pageSize = 20
const nodesLoading = ref(false)

// ---- 编辑弹窗 ----
const editOpen = ref(false)
const editProps = ref('{}')
const editId = ref('')
const editSaving = ref(false)
const createOpen = ref(false)
const creatingNode = ref(false)
const createLabel = ref('')
const createProps = ref('{}')

// ---- Cypher 控制台 ----
const cypher = ref('MATCH (n) RETURN n LIMIT 20')
const cypherResult = ref<DbQueryResult | null>(null)
const cypherRunning = ref(false)

let nodesRequest = 0

async function loadMeta() {
  metaLoading.value = true
  try {
    const meta = await apiDBA.neo4jMeta(props.instanceId, props.db)
    labels.value = meta.labels || []
    relTypes.value = meta.relTypes || []
    if (!labels.value.some(l => l.name === activeLabel.value)) {
      activeLabel.value = labels.value[0]?.name || ''
    }
  }
  catch (e: any) {
    toast.error(t('dbadmin.neo4j.loadMetaFailed'), { description: e?.message })
  }
  finally {
    metaLoading.value = false
  }
}

async function loadNodes() {
  const request = ++nodesRequest
  const label = activeLabel.value
  if (!label) {
    nodes.value = []
    nodesTotal.value = 0
    nodesLoading.value = false
    return
  }
  nodesLoading.value = true
  try {
    const r = await apiDBA.neo4jNodes(props.instanceId, props.db, label, (page.value - 1) * pageSize, pageSize)
    if (request === nodesRequest) {
      nodes.value = (r.nodes || []).map(s => JSON.parse(s))
      nodesTotal.value = r.total
    }
  }
  catch (e: any) {
    if (request === nodesRequest) {
      toast.error(t('dbadmin.neo4j.loadNodesFailed'), { description: e?.message })
    }
  }
  finally {
    if (request === nodesRequest) {
      nodesLoading.value = false
    }
  }
}

watch(() => [props.instanceId, props.db], () => {
  activeLabel.value = ''
  cypherResult.value = null
  loadMeta()
}, { immediate: true })

watch(activeLabel, () => {
  nodes.value = []
  nodesTotal.value = 0
  page.value = 1
}, { flush: 'sync' })

watch([activeLabel, page], loadNodes)
onBeforeUnmount(() => {
  nodesRequest++
})

const propKeys = computed(() => {
  const keys = new Set<string>()
  for (const n of nodes.value) {
    for (const k of Object.keys(n)) {
      if (!k.startsWith('_')) {
        keys.add(k)
      }
    }
  }
  return [...keys].slice(0, 6)
})

function cellOf(row: Record<string, any>, key: string) {
  const v = row[key]
  if (v === null || v === undefined) {
    return ''
  }
  if (typeof v === 'object') {
    return JSON.stringify(v)
  }
  return String(v)
}

function openEdit(row: Record<string, any>) {
  editId.value = JSON.stringify({ elementId: row._elementId, id: row._id })
  const propsOnly: Record<string, any> = {}
  for (const [k, v] of Object.entries(row)) {
    if (!k.startsWith('_')) {
      propsOnly[k] = v
    }
  }
  editProps.value = JSON.stringify(propsOnly, null, 2)
  editOpen.value = true
}

async function doSaveEdit() {
  editSaving.value = true
  try {
    JSON.parse(editProps.value)
  }
  catch {
    toast.error(t('dbadmin.neo4j.invalidProperties'))
    editSaving.value = false
    return
  }
  try {
    await apiDBA.neo4jNodeUpdate(props.instanceId, { db: props.db, id: editId.value, props: editProps.value })
    toast.success(t('dbadmin.common.saved'))
    editOpen.value = false
    await loadNodes()
  }
  catch (e: any) {
    toast.error(t('dbadmin.common.saveFailed'), { description: e?.message })
  }
  finally {
    editSaving.value = false
  }
}

async function doCreate() {
  const label = createLabel.value.trim()
  if (!label || creatingNode.value) {
    return
  }
  try {
    JSON.parse(createProps.value)
  }
  catch {
    toast.error(t('dbadmin.neo4j.invalidProperties'))
    return
  }
  creatingNode.value = true
  try {
    await apiDBA.neo4jNodeCreate(props.instanceId, { db: props.db, label, props: createProps.value })
    toast.success(t('dbadmin.neo4j.nodeCreated'))
    createOpen.value = false
    await loadMeta()
    if (activeLabel.value === label) {
      await loadNodes()
    }
    else {
      activeLabel.value = label
    }
  }
  catch (e: any) {
    toast.error(t('dbadmin.common.createFailed'), { description: e?.message })
  }
  finally {
    creatingNode.value = false
  }
}

async function doDelete(row: Record<string, any>, detach = true) {
  const ok = await modal.confirm({
    title: t('dbadmin.neo4j.deleteNode'),
    content: t('dbadmin.neo4j.deleteNodeConfirm', { id: row._elementId ?? row._id }),
  })
  if (!ok) {
    return
  }
  try {
    await apiDBA.neo4jNodeDelete(props.instanceId, { db: props.db, id: JSON.stringify({ elementId: row._elementId, id: row._id }), detach })
    toast.success(t('dbadmin.common.deleted'))
    await Promise.all([loadNodes(), loadMeta()])
  }
  catch (e: any) {
    toast.error(t('dbadmin.common.deleteFailed'), { description: e?.message })
  }
}

async function runCypher() {
  if (!cypher.value.trim() || cypherRunning.value) {
    return
  }
  cypherRunning.value = true
  try {
    cypherResult.value = await apiDBA.neo4jCypher(props.instanceId, props.db, cypher.value, 200)
  }
  catch (e: any) {
    toast.error(t('dbadmin.common.queryFailed'), { description: e?.message })
  }
  finally {
    cypherRunning.value = false
  }
}

// ---- 索引/约束 ----
const schemaOpen = ref(false)
const schemaRows = ref<Record<string, unknown>[]>([])
const schemaTab = ref<'indexes' | 'constraints'>('indexes')
const schemaLoading = ref(false)
let schemaRequest = 0

async function openSchema(tab: 'indexes' | 'constraints') {
  const request = ++schemaRequest
  schemaOpen.value = true
  schemaTab.value = tab
  schemaRows.value = []
  schemaLoading.value = true
  try {
    const rows = tab === 'indexes'
      ? await apiDBA.neo4jIndexes(props.instanceId, props.db)
      : await apiDBA.neo4jConstraints(props.instanceId, props.db)
    if (request === schemaRequest) {
      schemaRows.value = rows ?? []
    }
  }
  catch (e: any) {
    if (request === schemaRequest) {
      toast.error(t('dbadmin.meta.loadFailed'), { description: e?.message })
    }
  }
  finally {
    if (request === schemaRequest) {
      schemaLoading.value = false
    }
  }
}

// 索引创建
const idxOpen = ref(false)
const idxForm = ref({ name: '', label: '', props: '', unique: false })
const indexSaving = ref(false)

function openIndexCreate() {
  idxForm.value = { name: '', label: activeLabel.value, props: '', unique: schemaTab.value === 'constraints' }
  idxOpen.value = true
}

async function doIndexCreate() {
  const propsList = idxForm.value.props.split(',').map(s => s.trim()).filter(Boolean)
  if (!idxForm.value.label.trim() || !propsList.length || indexSaving.value) {
    return
  }
  indexSaving.value = true
  try {
    await apiDBA.neo4jIndexCreate(props.instanceId, { db: props.db, name: idxForm.value.name || undefined, label: idxForm.value.label, props: propsList, unique: idxForm.value.unique })
    toast.success(t(idxForm.value.unique ? 'dbadmin.neo4j.constraintCreated' : 'dbadmin.common.indexCreated'))
    idxOpen.value = false
    await openSchema(idxForm.value.unique ? 'constraints' : 'indexes')
  }
  catch (e: any) {
    toast.error(t('dbadmin.common.createFailed'), { description: e?.message })
  }
  finally {
    indexSaving.value = false
  }
}

async function doIndexDrop(name: unknown) {
  const ok = await modal.confirm({
    title: t('common.delete'),
    content: t('dbadmin.neo4j.deleteSchemaConfirm', { name: String(name) }),
  })
  if (!ok) {
    return
  }
  try {
    await apiDBA.neo4jIndexDrop(props.instanceId, { db: props.db, name: String(name) })
    toast.success(t('dbadmin.common.deleted'))
    await openSchema(schemaTab.value)
  }
  catch (e: any) {
    toast.error(t('dbadmin.common.deleteFailed'), { description: e?.message })
  }
}
</script>

<template>
  <div class="neo4j-workbench flex flex-col gap-3 size-full min-h-0 min-w-0">
    <div class="flex shrink-0 flex-wrap gap-2 items-center">
      <FaTabs
        v-model="mode" :list="[
          { label: $t('dbadmin.neo4j.nodes'), value: 'nodes' },
          { label: 'Cypher', value: 'cypher' },
        ]"
      />
      <div class="ml-auto flex flex-wrap gap-2 items-center">
        <FaButton variant="outline" size="sm" @click="openSchema('indexes')">
          {{ $t('dbadmin.meta.indexes') }}
        </FaButton>
        <FaButton variant="outline" size="sm" @click="openSchema('constraints')">
          {{ $t('dbadmin.neo4j.constraints') }}
        </FaButton>
        <FaButton v-if="mode === 'nodes'" size="sm" @click="createLabel = activeLabel; createProps = '{}'; createOpen = true">
          <FaIcon name="i-lucide:plus" /> {{ $t('dbadmin.neo4j.createNode') }}
        </FaButton>
      </div>
    </div>

    <div v-if="mode === 'nodes'" class="neo4j-nodes flex-1 gap-3 grid min-h-0 min-w-0">
      <div class="neo4j-labels p-2 border rounded-lg min-h-0 min-w-0 overflow-auto" :aria-busy="metaLoading">
        <div class="text-xs text-muted-foreground font-medium px-2 py-1">
          {{ $t('dbadmin.neo4j.labels') }}
        </div>
        <p v-if="metaLoading" class="text-xs text-muted-foreground px-2 py-1">
          {{ $t('common.loading') }}
        </p>
        <FaButton
          v-for="label in labels" :key="label.name" variant="ghost" size="sm" class="px-2 w-full justify-start"
          :class="{ 'bg-primary/10 text-primary': activeLabel === label.name }"
          :aria-current="activeLabel === label.name ? 'true' : undefined" :title="label.name" @click="activeLabel = label.name"
        >
          <span class="text-left flex-1 min-w-0 truncate">{{ label.name }}</span>
          <span class="text-xs text-muted-foreground shrink-0">{{ label.nodes }}</span>
        </FaButton>
        <div v-if="relTypes.length" class="text-xs text-muted-foreground font-medium mt-2 px-2 pb-1 pt-2 border-t">
          {{ $t('dbadmin.neo4j.relationships') }}
        </div>
        <div v-for="rel in relTypes" :key="rel.name" class="text-xs text-muted-foreground px-2 py-1 flex gap-2 items-center">
          <span class="flex-1 min-w-0 truncate" :title="rel.name">{{ rel.name }}</span><span>{{ rel.nodes }}</span>
        </div>
      </div>

      <div class="flex flex-col gap-2 min-h-0 min-w-0">
        <div class="border rounded-lg flex-1 min-h-0 overflow-auto" :aria-busy="nodesLoading">
          <table class="text-sm w-full">
            <thead class="text-xs text-muted-foreground text-left bg-muted top-0 sticky">
              <tr>
                <th class="font-medium px-3 py-2">
                  ID
                </th>
                <th v-for="key in propKeys" :key="key" class="font-medium px-3 py-2 whitespace-nowrap">
                  {{ key }}
                </th>
                <th class="font-medium px-3 py-2 text-right">
                  {{ $t('common.operation') }}
                </th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="nodesLoading || !nodes.length">
                <td :colspan="propKeys.length + 2" class="text-sm text-muted-foreground px-3 py-6 text-center">
                  {{ $t(nodesLoading ? 'common.loading' : activeLabel ? 'dbadmin.neo4j.noNodes' : 'dbadmin.neo4j.selectLabel') }}
                </td>
              </tr>
              <tr v-for="(row, i) in nodes" v-else :key="row._elementId || i" class="border-t hover:bg-accent/30">
                <td class="text-xs text-muted-foreground font-mono px-3 py-2">
                  {{ row._id }}
                </td>
                <td v-for="key in propKeys" :key="key" class="text-xs font-mono px-3 py-2 max-w-56 truncate" :title="cellOf(row, key)">
                  {{ cellOf(row, key) }}
                </td>
                <td class="px-2 py-2 text-right">
                  <div class="inline-flex gap-1">
                    <FaButton variant="ghost" size="icon-sm" :aria-label="$t('common.edit')" :title="$t('common.edit')" @click="openEdit(row)">
                      <FaIcon name="i-lucide:pencil" />
                    </FaButton>
                    <FaButton variant="ghost" size="icon-sm" class="text-destructive!" :aria-label="$t('common.delete')" :title="$t('common.delete')" @click="doDelete(row)">
                      <FaIcon name="i-lucide:trash-2" />
                    </FaButton>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-if="activeLabel" class="text-xs text-muted-foreground flex flex-wrap gap-2 items-center justify-between">
          <span>{{ $t('common.total', { n: nodesTotal }) }}</span>
          <FaPagination v-if="nodesTotal > pageSize" v-model:page="page" :size="pageSize" :total="nodesTotal" layout="pager" class="max-w-full overflow-x-auto" />
        </div>
      </div>
    </div>

    <div v-else class="flex flex-1 flex-col gap-2 min-h-0">
      <FaTextarea v-model="cypher" rows="4" class="shrink-0 w-full" input-class="font-mono text-xs" aria-label="Cypher" spellcheck="false" @keydown.ctrl.enter.prevent="runCypher" />
      <div class="flex flex-wrap gap-2 items-center justify-between">
        <span class="text-xs text-muted-foreground">{{ $t('dbadmin.neo4j.cypherHint') }}</span>
        <FaButton :loading="cypherRunning" size="sm" @click="runCypher">
          <FaIcon name="i-lucide:play" /> {{ $t('dbadmin.neo4j.execute') }}
        </FaButton>
      </div>
      <DataGrid
        v-if="cypherResult" class="flex-1 min-h-36" :columns="cypherResult.columns" :rows="cypherResult.rows" :elapsed="cypherResult.elapsed" :loading="cypherRunning"
      />
    </div>

    <FaModal v-model="editOpen" :title="$t('dbadmin.neo4j.editNode')" class="max-w-xl!">
      <p class="text-xs text-muted-foreground mb-2 break-all">
        {{ $t('dbadmin.neo4j.editHint', { id: editId }) }}
      </p>
      <FaTextarea v-model="editProps" rows="10" input-class="font-mono text-xs" :aria-label="$t('dbadmin.neo4j.properties')" />
      <template #footer>
        <FaButton variant="outline" @click="editOpen = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton :loading="editSaving" @click="doSaveEdit">
          {{ $t('common.save') }}
        </FaButton>
      </template>
    </FaModal>

    <FaModal v-model="createOpen" :title="$t('dbadmin.neo4j.createNode')" class="max-w-xl!">
      <div class="gap-3 grid">
        <label class="text-sm gap-1 grid">
          {{ $t('dbadmin.neo4j.label') }}
          <FaInput v-model="createLabel" class="w-full" placeholder="Person" />
        </label>
        <label class="text-sm gap-1 grid">
          {{ $t('dbadmin.neo4j.properties') }}
          <FaTextarea v-model="createProps" rows="6" input-class="font-mono text-xs" />
        </label>
      </div>
      <template #footer>
        <FaButton variant="outline" @click="createOpen = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton :disabled="!createLabel.trim()" :loading="creatingNode" @click="doCreate">
          {{ $t('common.create') }}
        </FaButton>
      </template>
    </FaModal>

    <FaModal v-model="schemaOpen" :title="$t(schemaTab === 'indexes' ? 'dbadmin.meta.indexes' : 'dbadmin.neo4j.constraints')" :footer="false" class="max-w-3xl!">
      <div class="mb-3 flex flex-wrap gap-2 items-center">
        <FaTabs
          :model-value="schemaTab" :list="[
            { label: $t('dbadmin.meta.indexes'), value: 'indexes' },
            { label: $t('dbadmin.neo4j.constraints'), value: 'constraints' },
          ]" @update:model-value="openSchema($event === 'constraints' ? 'constraints' : 'indexes')"
        />
        <FaButton class="ml-auto" size="sm" @click="openIndexCreate">
          <FaIcon name="i-lucide:plus" /> {{ $t(schemaTab === 'indexes' ? 'dbadmin.meta.createIndex' : 'dbadmin.neo4j.createConstraint') }}
        </FaButton>
      </div>
      <div class="border rounded-lg overflow-x-auto" :aria-busy="schemaLoading">
        <table class="text-xs w-full">
          <thead class="text-muted-foreground text-left bg-muted">
            <tr>
              <th class="px-2 py-2">
                {{ $t('common.name') }}
              </th>
              <th class="px-2 py-2">
                {{ $t('common.type') }}
              </th>
              <th class="px-2 py-2">
                {{ $t('dbadmin.neo4j.labels') }}
              </th>
              <th class="px-2 py-2">
                {{ $t('dbadmin.neo4j.propertyNames') }}
              </th>
              <th class="px-2 py-2 text-right">
                {{ $t('common.operation') }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(row, i) in schemaRows" :key="i" class="border-t">
              <td class="font-mono px-2 py-2">
                {{ row.name }}
              </td>
              <td class="px-2 py-2">
                {{ row.type || row.state }}
              </td>
              <td class="font-mono px-2 py-2">
                {{ (row.labelsOrTypes as string[] | undefined)?.join(', ') }}
              </td>
              <td class="font-mono px-2 py-2">
                {{ (row.properties as string[] | undefined)?.join(', ') }}
              </td>
              <td class="px-2 py-2 text-right">
                <FaButton variant="ghost" size="icon-sm" class="text-destructive!" :title="$t('common.delete')" :aria-label="$t('common.delete')" @click="doIndexDrop(row.name)">
                  <FaIcon name="i-lucide:trash-2" />
                </FaButton>
              </td>
            </tr>
            <tr v-if="!schemaRows.length">
              <td colspan="5" class="text-muted-foreground px-2 py-6 text-center">
                {{ $t(schemaLoading ? 'common.loading' : 'common.noData') }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </FaModal>

    <FaModal v-model="idxOpen" :title="$t(idxForm.unique ? 'dbadmin.neo4j.createConstraint' : 'dbadmin.meta.createIndex')" class="max-w-lg!">
      <div class="gap-3 grid">
        <label class="text-sm gap-1 grid">
          {{ $t('dbadmin.neo4j.label') }}
          <FaInput v-model="idxForm.label" class="w-full" />
        </label>
        <label class="text-sm gap-1 grid">
          {{ $t('dbadmin.neo4j.propertyNames') }}
          <FaInput v-model="idxForm.props" class="w-full" placeholder="email, name" />
        </label>
        <label class="text-sm gap-1 grid">
          {{ $t('common.name') }}
          <FaInput v-model="idxForm.name" class="w-full" :placeholder="$t('dbadmin.common.autoGenerate')" />
        </label>
        <FaCheckbox v-model="idxForm.unique">
          {{ $t('dbadmin.neo4j.uniqueConstraint') }}
        </FaCheckbox>
      </div>
      <template #footer>
        <FaButton variant="outline" @click="idxOpen = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton :disabled="!idxForm.label.trim() || !idxForm.props.trim()" :loading="indexSaving" @click="doIndexCreate">
          {{ $t('common.create') }}
        </FaButton>
      </template>
    </FaModal>
  </div>
</template>

<style scoped>
.neo4j-workbench {
  container-type: inline-size;
}

.neo4j-nodes {
  grid-template-rows: auto minmax(0, 1fr);
  grid-template-columns: minmax(0, 1fr);
}

.neo4j-labels {
  max-block-size: 8rem;
}

@container (min-width: 35rem) {
  .neo4j-nodes {
    grid-template-rows: minmax(0, 1fr);
    grid-template-columns: minmax(9rem, 24%) minmax(0, 1fr);
  }

  .neo4j-labels {
    max-block-size: none;
  }
}
</style>

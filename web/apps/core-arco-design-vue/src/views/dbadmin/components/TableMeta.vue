<script setup lang="ts">
import type { DbColumnInfo, DbIndexInfo, DbTableDetails } from '@/api/modules/dbadmin'
import apiDBA from '@/api/modules/dbadmin'
import { i18n } from '@/locales'
import { useDbConfirmation } from '../composables/useDbConfirmation'

// 表结构面板：字段 / 索引 / DDL 三视图 + 索引创建/删除（写路径后端审计）。
const props = defineProps<{
  instanceId: number
  db: string
  schema: string
  table: string
  readOnly?: boolean
}>()

const tab = ref<'columns' | 'indexes' | 'details' | 'ddl'>('columns')
const columns = ref<DbColumnInfo[]>([])
const indexes = ref<DbIndexInfo[]>([])
const ddl = ref('')
const details = ref<DbTableDetails>()
const loading = ref(false)
const loadError = ref('')
let requestId = 0

async function load() {
  if (!props.table) {
    return
  }
  const request = ++requestId
  const target = tab.value
  const args = [props.instanceId, props.db, props.table, props.schema || undefined] as const
  loadError.value = ''
  loading.value = true
  try {
    if (target === 'columns') {
      const rows = await apiDBA.columns(...args)
      if (request === requestId) {
        columns.value = rows ?? []
      }
    }
    else if (target === 'indexes') {
      const rows = await apiDBA.indexes(...args)
      if (request === requestId) {
        indexes.value = rows ?? []
      }
    }
    else if (target === 'details') {
      const result = await apiDBA.tableDetails(...args)
      if (request === requestId) {
        details.value = result
      }
    }
    else {
      const result = await apiDBA.ddl(...args)
      if (request === requestId) {
        ddl.value = result
      }
    }
  }
  catch (error: any) {
    if (request === requestId) {
      loadError.value = error?.message || i18n.global.t('dbadmin.meta.loadFailed')
    }
  }
  finally {
    if (request === requestId) {
      loading.value = false
    }
  }
}

watch([tab, () => props.table, () => props.db, () => props.schema], load, { immediate: true })
onBeforeUnmount(() => requestId++)

// ---- 索引操作 ----
const toast = useFaToast()
const confirm = useDbConfirmation()
const idxOpen = ref(false)
const indexSaving = ref(false)
const idxForm = ref({ name: '', columnsText: '', unique: false })

function openIndexCreate() {
  idxForm.value = { name: '', columnsText: '', unique: false }
  idxOpen.value = true
}

async function submitIndex() {
  if (indexSaving.value || props.readOnly) {
    return
  }
  const cols = idxForm.value.columnsText.split(',').map(s => s.trim()).filter(Boolean)
  if (!cols.length) {
    toast.warning(i18n.global.t('dbadmin.meta.columnsRequired'))
    return
  }
  indexSaving.value = true
  try {
    await apiDBA.indexCreate(props.instanceId, {
      db: props.db,
      table: props.table,
      schema: props.schema || undefined,
      name: idxForm.value.name || undefined,
      columns: cols,
      unique: idxForm.value.unique,
    })
    toast.success(i18n.global.t('dbadmin.common.indexCreated'))
    idxOpen.value = false
    load()
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.common.createFailed'), { description: e?.message })
  }
  finally {
    indexSaving.value = false
  }
}

async function dropIndex(name: string) {
  if (name === 'PRIMARY') {
    toast.warning(i18n.global.t('dbadmin.meta.pkProtected'))
    return
  }
  const ok = await confirm({ danger: true, title: i18n.global.t('dbadmin.common.indexDeleteTitle'), content: i18n.global.t('dbadmin.common.indexDeleteConfirm', { name }) })
  if (!ok) {
    return
  }
  try {
    await apiDBA.indexDrop(props.instanceId, { db: props.db, table: props.table, schema: props.schema || undefined, name })
    toast.success(i18n.global.t('dbadmin.meta.indexDropped'))
    load()
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.common.deleteFailed'), { description: e?.message })
  }
}
</script>

<template>
  <div class="flex flex-1 flex-col min-h-0 min-w-0">
    <YdTableToolbar>
      <FaTabs
        v-model="tab" :list="[
          { value: 'columns', label: $t('dbadmin.meta.columnsLabel') },
          { value: 'indexes', label: $t('dbadmin.meta.indexes') },
          { value: 'details', label: $t('dbadmin.meta.details') },
          { value: 'ddl', label: 'DDL' },
        ]"
      />
      <template #actions>
        <FaButton v-if="tab === 'indexes' && !readOnly" variant="outline" size="sm" @click="openIndexCreate">
          <YdMorphIcon name="plus" :size="12" /> {{ $t('dbadmin.meta.createIndex') }}
        </FaButton>
        <FaButton variant="outline" size="icon-sm" :aria-label="$t('common.refresh')" :loading="loading" @click="load">
          <FaIcon name="i-lucide:refresh-cw" />
        </FaButton>
      </template>
    </YdTableToolbar>

    <YdTableFrame>
      <div v-if="loadError" class="text-xs text-destructive p-3" role="alert">
        {{ loadError }}
      </div>
      <div v-else-if="loading" class="text-xs text-muted-foreground p-3" role="status">
        {{ $t('common.loading') }}
      </div>

      <!-- 字段 -->
      <table v-else-if="tab === 'columns'" class="text-xs w-full">
        <thead class="text-left bg-muted/60">
          <tr>
            <th class="font-mono px-2 py-1.5">
              {{ $t('dbadmin.meta.colField') }}
            </th>
            <th class="font-mono px-2 py-1.5">
              {{ $t('common.type') }}
            </th>
            <th class="px-2 py-1.5">
              {{ $t('dbadmin.meta.colNullable') }}
            </th>
            <th class="px-2 py-1.5">
              {{ $t('dbadmin.meta.colKey') }}
            </th>
            <th class="px-2 py-1.5">
              {{ $t('dbadmin.meta.colDefault') }}
            </th>
            <th class="px-2 py-1.5">
              {{ $t('common.remark') }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="c in columns" :key="c.name" class="border-t hover:bg-accent/30">
            <td class="font-mono px-2 py-1">
              {{ c.name }}
            </td>
            <td class="text-muted-foreground font-mono px-2 py-1">
              {{ c.dataType }}
            </td>
            <td class="px-2 py-1">
              {{ c.nullable ? 'YES' : 'NO' }}
            </td>
            <td class="px-2 py-1">
              <span v-if="c.key" class="text-[10px] text-amber-600 px-1 rounded bg-amber-500/20">{{ c.key }}</span>
            </td>
            <td class="font-mono px-2 py-1 max-w-40 truncate" :title="c.default ?? ''">
              {{ c.default ?? '' }}
            </td>
            <td class="px-2 py-1 max-w-48 truncate" :title="c.comment">
              {{ c.comment }}
            </td>
          </tr>
          <tr v-if="!columns.length">
            <td colspan="6" class="text-muted-foreground px-3 py-4 text-center">
              {{ $t('dbadmin.meta.noColumns') }}
            </td>
          </tr>
        </tbody>
      </table>

      <!-- 索引 -->
      <table v-else-if="tab === 'indexes'" class="text-xs w-full">
        <thead class="text-left bg-muted/60">
          <tr>
            <th class="font-mono px-2 py-1.5">
              {{ $t('dbadmin.common.indexName') }}
            </th>
            <th class="px-2 py-1.5">
              {{ $t('dbadmin.meta.colColumns') }}
            </th>
            <th class="px-2 py-1.5">
              {{ $t('dbadmin.common.uniqueLabel') }}
            </th>
            <th class="w-10" />
          </tr>
        </thead>
        <tbody>
          <tr v-for="idx in indexes" :key="idx.name" class="border-t hover:bg-accent/30">
            <td class="font-mono px-2 py-1">
              {{ idx.name }}
              <span v-if="idx.primary" class="text-[10px] text-amber-600 ml-1 px-1 rounded bg-amber-500/20">PK</span>
            </td>
            <td class="text-muted-foreground font-mono px-2 py-1">
              {{ idx.columns.join(', ') }}
            </td>
            <td class="px-2 py-1">
              {{ idx.unique ? '✓' : '' }}
            </td>
            <td class="px-1 text-center">
              <FaButton v-if="!idx.primary && !readOnly" variant="ghost" size="icon-sm" class="text-destructive!" :title="$t('dbadmin.common.indexDeleteTitle')" :aria-label="$t('dbadmin.common.indexDeleteTitle')" @click="dropIndex(idx.name)">
                <YdMorphIcon name="trash" :size="13" />
              </FaButton>
            </td>
          </tr>
          <tr v-if="!indexes.length">
            <td colspan="4" class="text-muted-foreground px-3 py-4 text-center">
              {{ $t('dbadmin.common.noIndexes') }}
            </td>
          </tr>
        </tbody>
      </table>

      <template v-else-if="tab === 'details'">
        <h3 class="text-sm font-medium px-3 py-2">
          {{ $t('dbadmin.meta.foreignKeys') }}
        </h3>
        <table v-if="details?.foreignKeys?.length" class="text-xs text-left w-full">
          <thead>
            <tr>
              <th scope="col" class="px-3 py-2">
                {{ $t('common.name') }}
              </th>
              <th scope="col" class="px-3 py-2">
                {{ $t('dbadmin.meta.colField') }}
              </th>
              <th scope="col" class="px-3 py-2">
                {{ $t('dbadmin.meta.references') }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="item in details.foreignKeys" :key="JSON.stringify([item.name, item.column])" class="border-t">
              <td class="font-mono px-3 py-2">
                {{ item.name }}
              </td>
              <td class="font-mono px-3 py-2">
                {{ item.column }}
              </td>
              <td class="font-mono px-3 py-2">
                {{ [item.targetSchema, item.targetTable, item.targetColumn].filter(Boolean).join('.') }}
              </td>
            </tr>
          </tbody>
        </table>
        <p v-else class="text-xs text-muted-foreground px-3 pb-3">
          {{ $t('dbadmin.meta.noForeignKeys') }}
        </p>
        <h3 class="text-sm font-medium px-3 py-2">
          {{ $t('dbadmin.meta.triggers') }}
        </h3>
        <details v-for="item in details?.triggers" :key="item.name" class="text-xs font-mono px-3 py-2 border-t">
          <summary class="cursor-pointer">
            {{ item.name }}
          </summary>
          <pre class="py-2 whitespace-pre-wrap break-words">{{ item.definition }}</pre>
        </details>
        <p v-if="!details?.triggers?.length" class="text-xs text-muted-foreground px-3 pb-3">
          {{ $t('dbadmin.meta.noTriggers') }}
        </p>
      </template>
      <pre v-else class="text-xs leading-relaxed font-mono p-3">{{ ddl || $t('dbadmin.meta.noDdl') }}</pre>
    </YdTableFrame>

    <!-- 新建索引弹窗 -->
    <FaModal v-model="idxOpen" :destroy-on-close="true" :title="$t('dbadmin.meta.createIndex')" class="max-w-lg!">
      <div class="text-sm p-1 space-y-3">
        <div class="flex gap-2 items-center">
          <label class="text-xs text-right w-24">{{ $t('dbadmin.common.indexName') }}</label>
          <FaInput
            v-model="idxForm.name"
            class="flex-1 min-w-0" input-class="font-mono text-xs" :aria-label="$t('dbadmin.common.indexName')"
            :placeholder="$t('dbadmin.meta.autoGenerateDdl')"
          />
        </div>
        <div class="flex gap-2 items-center">
          <label class="text-xs text-right w-24">{{ $t('dbadmin.meta.columnsComma') }}</label>
          <FaInput
            v-model="idxForm.columnsText"
            class="flex-1 min-w-0" input-class="font-mono text-xs" :aria-label="$t('dbadmin.meta.columnsComma')"
            placeholder="col1, col2"
          />
        </div>
        <div class="flex gap-2 items-center">
          <label class="text-xs text-right w-24">{{ $t('dbadmin.common.uniqueIndex') }}</label>
          <FaSwitch v-model="idxForm.unique" />
        </div>
      </div>
      <template #footer>
        <FaButton variant="outline" size="sm" @click="idxOpen = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton size="sm" :loading="indexSaving" @click="submitIndex">
          {{ $t('common.create') }}
        </FaButton>
      </template>
    </FaModal>
  </div>
</template>

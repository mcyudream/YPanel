<script setup lang="ts">
import type { DbColumnInfo, DbIndexInfo } from '@/api/modules/dbadmin'
import apiDBA from '@/api/modules/dbadmin'
import { i18n } from '@/locales'

// 表结构面板：字段 / 索引 / DDL 三视图 + 索引创建/删除（写路径后端审计）。
const props = defineProps<{
  instanceId: number
  db: string
  schema: string
  table: string
}>()

const tab = ref<'columns' | 'indexes' | 'ddl'>('columns')
const columns = ref<DbColumnInfo[]>([])
const indexes = ref<DbIndexInfo[]>([])
const ddl = ref('')
const loading = ref(false)

async function load() {
  if (!props.table) {
    return
  }
  loading.value = true
  try {
    if (tab.value === 'columns') {
      columns.value = await apiDBA.columns(props.instanceId, props.db, props.table, props.schema || undefined)
    }
    else if (tab.value === 'indexes') {
      indexes.value = await apiDBA.indexes(props.instanceId, props.db, props.table, props.schema || undefined)
    }
    else {
      ddl.value = await apiDBA.ddl(props.instanceId, props.db, props.table, props.schema || undefined)
    }
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('dbadmin.meta.loadFailed'), { description: e?.message })
  }
  finally {
    loading.value = false
  }
}

watch([tab, () => props.table, () => props.db, () => props.schema], load, { immediate: true })

// ---- 索引操作 ----
const toast = useFaToast()
const modal = useFaModal()
const idxOpen = ref(false)
const idxForm = ref({ name: '', columnsText: '', unique: false })

function openIndexCreate() {
  idxForm.value = { name: '', columnsText: '', unique: false }
  idxOpen.value = true
}

async function submitIndex() {
  const cols = idxForm.value.columnsText.split(',').map(s => s.trim()).filter(Boolean)
  if (!cols.length) {
    toast.warning(i18n.global.t('dbadmin.meta.columnsRequired'))
    return
  }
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
}

async function dropIndex(name: string) {
  if (name === 'PRIMARY') {
    toast.warning(i18n.global.t('dbadmin.meta.pkProtected'))
    return
  }
  const ok = await modal.confirm({ title: i18n.global.t('dbadmin.common.indexDeleteTitle'), content: i18n.global.t('dbadmin.common.indexDeleteConfirm', { name }) })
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
  <div class="flex flex-col size-full min-h-0">
    <div class="mb-2 flex flex-wrap gap-2 items-center">
      <FaTabs
        v-model="tab" :list="[
          { value: 'columns', label: $t('dbadmin.meta.columnsLabel') },
          { value: 'indexes', label: $t('dbadmin.meta.indexes') },
          { value: 'ddl', label: 'DDL' },
        ]"
      />
      <span class="flex-1" />
      <FaButton v-if="tab === 'indexes'" variant="outline" size="sm" @click="openIndexCreate">
        <YdMorphIcon name="plus" :size="12" /> {{ $t('dbadmin.meta.createIndex') }}
      </FaButton>
    </div>

    <div class="border rounded-md flex-1 min-h-0 overflow-auto">
      <div v-if="loading" class="text-xs text-muted-foreground p-3">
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
              <FaButton v-if="!idx.primary" variant="ghost" size="icon-sm" class="text-destructive!" :title="$t('dbadmin.common.indexDeleteTitle')" :aria-label="$t('dbadmin.common.indexDeleteTitle')" @click="dropIndex(idx.name)">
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

      <!-- DDL -->
      <pre v-else class="text-xs leading-relaxed font-mono p-3 overflow-auto">{{ ddl || $t('dbadmin.meta.noDdl') }}</pre>
    </div>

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
        <FaButton size="sm" @click="submitIndex">
          {{ $t('common.create') }}
        </FaButton>
      </template>
    </FaModal>
  </div>
</template>

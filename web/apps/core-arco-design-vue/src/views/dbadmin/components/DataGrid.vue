<script setup lang="ts">
// 通用数据网格：查询结果（只读）/ 表浏览（可编辑：单元格改写、行删除、行插入、CSV 导出）。
import type { ComponentPublicInstance } from 'vue'
import YdTableFrame from '@/components/YdTableFrame/index.vue'
import { i18n } from '@/locales'
import { useDbConfirmation } from '../composables/useDbConfirmation'

const props = defineProps<{
  columns: string[]
  rows: unknown[][]
  total?: number
  offset?: number
  limit?: number
  loading?: boolean
  loadFailed?: boolean
  elapsed?: string
  sortable?: boolean
  sortColumn?: string
  sortDirection?: 'asc' | 'desc'
  /** 表浏览模式开启编辑（需配合 pk 列名） */
  editable?: boolean
  pkColumns?: string[]
  columnMeta?: { name: string, dataType: string, nullable: boolean }[]
  saveRows?: (changes: { pk: Record<string, unknown>, values: Record<string, unknown> }[]) => Promise<boolean[]>
  insertRow?: (values: Record<string, unknown>) => Promise<boolean>
  deleteRow?: (pk: Record<string, unknown>) => Promise<boolean>
}>()

const emit = defineEmits<{
  page: [offset: number]
  size: [size: number]
  sort: [col: string]
}>()

const toast = useFaToast()
const confirm = useDbConfirmation()
const frame = useTemplateRef<InstanceType<typeof YdTableFrame>>('frame')
const columnsOpen = ref(false)
const hiddenColumns = ref(new Set<number>())
const allColumns = computed(() => props.columns.map((name, index) => ({ name, index })))
const visibleColumns = computed(() => allColumns.value.filter(col => !hiddenColumns.value.has(col.index)))
const sizeOptions = [20, 50, 100, 200, 500]

function toggleColumn(index: number) {
  if (hiddenColumns.value.has(index)) {
    hiddenColumns.value.delete(index)
  }
  else if (visibleColumns.value.length > 1) {
    hiddenColumns.value.add(index)
  }
}

// ---- 单元格显示 ----
function display(v: unknown): string {
  if (v === null || v === undefined) {
    return 'NULL'
  }
  if (typeof v === 'object') {
    try {
      return JSON.stringify(v)
    }
    catch {
      return String(v)
    }
  }
  return String(v)
}

function isNull(v: unknown) {
  return v === null || v === undefined
}

// ---- 列宽拖动 ----
const colWidths = ref<Record<number, number>>({})
const gridWidth = computed(() => (props.editable ? 44 : 0) + visibleColumns.value.reduce((total, col) => total + (colWidths.value[col.index] ?? 156), 0))
let finishResize: (() => void) | undefined

function startResize(e: MouseEvent, index: number) {
  finishResize?.()
  const startX = e.clientX
  const startWidth = (e.currentTarget as HTMLElement).closest('th')?.offsetWidth ?? 156
  const move = (ev: MouseEvent) => {
    colWidths.value[index] = Math.min(640, Math.max(72, startWidth + ev.clientX - startX))
  }
  const finish = () => {
    window.removeEventListener('mousemove', move)
    window.removeEventListener('mouseup', finish)
    finishResize = undefined
  }
  finishResize = finish
  window.addEventListener('mousemove', move)
  window.addEventListener('mouseup', finish, { once: true })
}

onBeforeUnmount(() => finishResize?.())
watch(() => JSON.stringify(props.columns), () => {
  hiddenColumns.value.clear()
  colWidths.value = {}
})

// ---- 脏单元格（批量保存） ----
const dirty = ref(new Map<string, { pk: Record<string, unknown>, values: Record<string, unknown> }>())

function pkOf(ri: number): Record<string, unknown> | null {
  if (!props.pkColumns?.length) {
    return null
  }
  const pk: Record<string, unknown> = Object.create(null)
  for (const c of props.pkColumns) {
    const ci = props.columns.indexOf(c)
    const value = props.rows[ri]?.[ci]
    if (ci < 0 || value === undefined || value === null || (typeof value === 'number' && Number.isInteger(value) && !Number.isSafeInteger(value))) {
      return null
    }
    pk[c] = value
  }
  return pk
}

const rowIdentity = computed(() => props.rows.map((_, index) => {
  const pk = pkOf(index)
  return pk ? { pk, key: JSON.stringify(pk) } : null
}))
const dirtyValues = computed(() => rowIdentity.value.map(row => row ? dirty.value.get(row.key)?.values : undefined))
const dirtyCount = computed(() => dirty.value.size)
const saving = ref(false)
const deleting = ref(false)
const inserting = ref(false)
const editing = ref<{ ri: number, ci: number, text: string } | null>(null)

function markDirty(ri: number, col: string, value: unknown) {
  const row = rowIdentity.value[ri]
  if (row) {
    dirty.value.set(row.key, { pk: row.pk, values: { ...dirty.value.get(row.key)?.values, [col]: value } })
  }
}

async function saveDirty() {
  if (saving.value || deleting.value || props.loading || !props.saveRows) {
    return
  }
  commitCell()
  const entries = [...dirty.value.entries()]
  if (!entries.length) {
    return
  }
  saving.value = true
  try {
    const accepted = await confirm({
      title: i18n.global.t('dbadmin.common.saveChanges'),
      content: i18n.global.t('dbadmin.grid.saveConfirm', { n: entries.length }),
    })
    if (!accepted) {
      return
    }
    const saved = await props.saveRows(entries.map(([, change]) => change))
    for (const [index, [key]] of entries.entries()) {
      if (saved[index]) {
        dirty.value.delete(key)
      }
    }
  }
  finally {
    saving.value = false
  }
}

function discardDirty() {
  editing.value = null
  dirty.value.clear()
}

async function prepareToLeave() {
  if (saving.value || deleting.value || inserting.value) {
    return false
  }
  commitCell()
  if (!dirtyCount.value) {
    return true
  }
  const accepted = await confirm({
    title: i18n.global.t('dbadmin.grid.discard'),
    content: i18n.global.t('dbadmin.grid.discardConfirm', { n: dirtyCount.value }),
    danger: true,
  })
  if (accepted) {
    discardDirty()
  }
  return accepted
}

defineExpose({ prepareToLeave })

// ---- 行删除 ----
async function delRow(ri: number) {
  const pk = pkOf(ri)
  if (!pk || deleting.value || saving.value || props.loading || !props.deleteRow) {
    return
  }
  deleting.value = true
  try {
    const accepted = await confirm({
      danger: true,
      title: i18n.global.t('dbadmin.common.deleteRow'),
      content: i18n.global.t('dbadmin.grid.deleteRowConfirm', { n: (props.offset ?? 0) + ri + 1, pk: (props.pkColumns ?? []).map(c => `${c}=${display(pk[c])}`).join(', ') }),
    })
    if (accepted && await props.deleteRow(pk)) {
      dirty.value.delete(JSON.stringify(pk))
    }
  }
  finally {
    deleting.value = false
  }
}

// ---- 行插入 ----
const insertOpen = ref(false)
const insertValues = ref<Record<string, string>>({})

function openInsert() {
  insertValues.value = Object.fromEntries(props.columns.map(c => [c, '']))
  insertOpen.value = true
}

async function submitInsert() {
  if (inserting.value || !props.insertRow) {
    return
  }
  const values: Record<string, unknown> = Object.create(null)
  for (const [k, v] of Object.entries(insertValues.value)) {
    if (v !== '') {
      values[k] = coerce(k, v)
    }
  }
  if (!Object.keys(values).length) {
    toast.warning(i18n.global.t('dbadmin.grid.fillOneColumn'))
    return
  }
  inserting.value = true
  try {
    if (await props.insertRow(values)) {
      insertOpen.value = false
    }
  }
  finally {
    inserting.value = false
  }
}

// 值类型推断：数字/布尔/JSON 对象，其余字符串
function coerce(col: string, raw: string): unknown {
  const meta = props.columnMeta?.find(c => c.name === col)
  const t = meta?.dataType.toLowerCase() ?? ''
  if (t.includes('int') || t.includes('numeric') || t.includes('decimal') || t.includes('real') || t.includes('double') || t.includes('float')) {
    const n = Number(raw)
    if (raw.trim() && Number.isFinite(n) && (!Number.isInteger(n) || Number.isSafeInteger(n))) {
      return n
    }
  }
  if (t.includes('bool')) {
    return raw === 'true' || raw === '1' || raw === 't'
  }
  if (raw.startsWith('{') || raw.startsWith('[')) {
    try {
      return JSON.parse(raw)
    }
    catch {
      return raw
    }
  }
  return raw
}

function csvCell(value: unknown) {
  let text = isNull(value) ? '' : display(value)
  // 文本值前缀避免电子表格把单元格内容解释为公式。
  if (typeof value === 'string' && (/^\s*[=+\-@＝＋－＠]/.test(text) || /^[\t\r\n]/.test(text))) {
    text = `'${text}`
  }
  return `"${text.replaceAll('"', '""')}"`
}

function exportRows(format: 'csv' | 'json') {
  const columns = visibleColumns.value.map(col => col.name)
  const rows = props.rows.map(row => visibleColumns.value.map(col => row[col.index]))
  const content = format === 'csv'
    ? `\uFEFF${[columns, ...rows].map(row => row.map(csvCell).join(',')).join('\r\n')}`
    : JSON.stringify({ columns, rows }, null, 2)
  const blob = new Blob([content], { type: format === 'csv' ? 'text/csv;charset=utf-8' : 'application/json' })
  const anchor = document.createElement('a')
  const url = URL.createObjectURL(blob)
  anchor.href = url
  anchor.download = `export-${Date.now()}.${format}`
  anchor.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

// ---- 分页 ----
const page = computed(() => {
  if (props.total === undefined) {
    return null
  }
  const off = props.offset ?? 0
  const lim = props.limit ?? 200
  return {
    cur: Math.floor(off / lim) + 1,
    pages: Math.max(1, Math.ceil(props.total / lim)),
    lim,
  }
})

function gotoPage(p: number) {
  if (page.value && !props.loading && p !== page.value.cur) {
    emit('page', (p - 1) * page.value.lim)
  }
}

// ---- 单元格编辑（双击就地 input，Enter/失焦记入脏集合，批量保存） ----

function beginCell(ri: number, ci: number) {
  if (!props.editable || props.loading || saving.value || deleting.value || !rowIdentity.value[ri]) {
    return
  }
  const original = cellValue(ri, ci)
  editing.value = { ri, ci, text: isNull(original) ? '' : display(original) }
}

function commitCell() {
  const ed = editing.value
  if (!ed) {
    return
  }
  const col = props.columns[ed.ci]
  const original = cellValue(ed.ri, ed.ci)
  const newText = ed.text
  // 与原值相同（或均为空）则不标记
  if (isNull(original) ? newText === '' : display(original) === newText) {
    editing.value = null
    return
  }
  markDirty(ed.ri, col, newText === '' ? null : coerce(col, newText))
  editing.value = null
}

function cellValue(ri: number, ci: number) {
  const value = dirtyValues.value[ri]?.[props.columns[ci]]
  return value === undefined ? props.rows[ri]?.[ci] : value
}

function focusCellInput(el: ComponentPublicInstance | Element | null) {
  const input = (el as { ref?: HTMLInputElement } | null)?.ref
  input?.focus()
}

watch(() => props.rows, () => {
  editing.value = null
})

watch(() => [props.offset, props.limit, props.sortColumn, props.sortDirection], () => frame.value?.scrollToStart())

function onCellKeydown(e: KeyboardEvent) {
  if (e.key === 'Enter') {
    e.preventDefault()
    commitCell()
  }
  else if (e.key === 'Escape') {
    editing.value = null
  }
}
</script>

<template>
  <YdTableFrame ref="frame" class="db-data-grid" :aria-busy="loading">
    <template v-if="columns.length || editable || $slots.filters" #toolbar>
      <YdTableToolbar>
        <slot name="filters" />
        <template #actions>
          <FaButton v-if="editable" size="sm" variant="outline" :disabled="loading || saving || deleting || !columns.length" @click="openInsert">
            <FaIcon name="i-lucide:plus" /> {{ $t('dbadmin.grid.insertRow') }}
          </FaButton>
          <FaButton size="sm" variant="outline" :disabled="columns.length < 2 || !!editing" @click="columnsOpen = true">
            <FaIcon name="i-lucide:columns-3" /> {{ $t('dbadmin.meta.columnsLabel') }}
          </FaButton>
          <FaDropdown :items="[[{ label: 'CSV', handle: () => exportRows('csv') }, { label: 'JSON', handle: () => exportRows('json') }]]">
            <FaButton size="sm" variant="outline" :disabled="loading || !columns.length" :title="$t('dbadmin.grid.exportLoaded')">
              <FaIcon name="i-lucide:download" /> {{ $t('common.export') }}
            </FaButton>
          </FaDropdown>
        </template>
      </YdTableToolbar>
    </template>
    <table class="text-xs min-w-full table-fixed" :style="{ width: `${gridWidth}px` }">
      <colgroup>
        <col v-if="editable" style="width: 44px;">
        <col v-for="{ index } in visibleColumns" :key="index" :style="{ width: `${colWidths[index] ?? 156}px` }">
      </colgroup>
      <thead class="text-left">
        <tr>
          <th v-if="editable" class="px-2 py-1.5 border-b w-8" />
          <th
            v-for="{ name: c, index: ci } in visibleColumns"
            :key="ci"
            scope="col"
            class="font-mono px-2 py-1.5 border-b whitespace-nowrap relative"
            :aria-sort="sortColumn === c ? (sortDirection === 'desc' ? 'descending' : 'ascending') : undefined"
            :title="$t('dbadmin.grid.sortBy', { col: c })"
          >
            <FaButton v-if="sortable" variant="ghost" size="sm" class="text-xs font-mono px-1 max-w-full" :disabled="loading || saving || deleting" :aria-label="$t('dbadmin.grid.sortBy', { col: c })" @click="emit('sort', c)">
              <span class="truncate">{{ c }}</span><FaIcon :name="sortColumn === c ? (sortDirection === 'desc' ? 'i-lucide:arrow-down' : 'i-lucide:arrow-up') : 'i-lucide:arrow-up-down'" class="text-muted-foreground shrink-0" />
            </FaButton>
            <span v-else>{{ c }}</span>
            <span
              v-if="pkColumns?.includes(c)"
              class="text-[9px] text-amber-600 ml-1 px-1 rounded bg-amber-500/20"
              :title="$t('dbadmin.grid.pk')"
            >PK</span>
            <span
              class="h-full w-1 cursor-col-resize right-0 top-0 absolute hover:bg-primary/40"
              @click.stop
              @mousedown.stop="startResize($event, ci)"
            />
          </th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="loading && !rows.length">
          <td :colspan="Math.max(1, visibleColumns.length + (editable ? 1 : 0))" class="text-muted-foreground px-3 py-6 text-center">
            {{ $t('common.loading') }}
          </td>
        </tr>
        <tr v-else-if="!rows.length && !loadFailed">
          <td :colspan="Math.max(1, visibleColumns.length + (editable ? 1 : 0))" class="text-muted-foreground px-3 py-6 text-center">
            {{ $t('dbadmin.grid.noData') }}
          </td>
        </tr>
        <tr v-for="(row, ri) in rows" :key="ri" class="border-t hover:bg-accent/30">
          <td v-if="editable" class="px-1 text-center border-t">
            <FaButton
              variant="ghost" size="icon-sm"
              class="text-muted-foreground hover:text-destructive!"
              :disabled="saving || deleting || loading || !rowIdentity[ri]" :aria-label="$t('dbadmin.common.deleteRow')"
              :title="$t('dbadmin.common.deleteRow')"
              @click="delRow(ri)"
            >
              <YdMorphIcon name="trash" :size="13" />
            </FaButton>
          </td>
          <td v-for="{ index: ci } in visibleColumns" :key="ci" class="px-2 py-1 align-top border-t">
            <FaInput
              v-if="editing && editing.ri === ri && editing.ci === ci"
              :ref="focusCellInput"
              v-model="editing.text"
              class="h-8 w-full" input-class="font-mono text-xs" :aria-label="columns[ci]"
              @keydown="onCellKeydown"
              @blur="commitCell"
            />
            <FaButton
              v-else-if="editable && rowIdentity[ri]" variant="ghost" size="sm"
              class="text-xs font-mono font-normal px-1 h-8 max-w-full justify-start"
              :class="{ 'bg-amber-500/15': dirtyValues[ri]?.[columns[ci]] !== undefined, 'text-muted-foreground italic': isNull(cellValue(ri, ci)) }"
              :title="display(cellValue(ri, ci))" @click="beginCell(ri, ci)"
            >
              <span class="truncate">{{ display(cellValue(ri, ci)) }}</span>
            </FaButton>
            <span
              v-else
              class="font-mono max-w-72 block truncate"
              :class="{ 'text-muted-foreground/60 italic': isNull(row[ci]) }"
              :title="display(row[ci])"
            >{{ display(row[ci]) }}</span>
          </td>
        </tr>
      </tbody>
    </table>
    <template #footer>
      <div class="text-xs text-muted-foreground flex flex-wrap gap-2 items-center" role="status">
        <span v-if="loading">{{ $t('common.loading') }}</span>
        <span v-else-if="total !== undefined">{{ $t('dbadmin.grid.totalRows', { n: total }) }}</span>
        <span v-else>{{ $t('dbadmin.grid.rowsCount', { n: rows.length }) }}</span>
        <span v-if="elapsed">{{ $t('dbadmin.grid.elapsed', { t: elapsed }) }}</span>
      </div>
      <div v-if="dirtyCount" class="flex flex-wrap gap-2 items-center">
        <span class="text-xs text-amber-600">{{ $t('dbadmin.grid.pendingRows', { n: dirtyCount }) }}</span>
        <FaButton size="sm" variant="outline" :disabled="saving || deleting" @click="discardDirty">
          {{ $t('dbadmin.grid.discard') }}
        </FaButton>
        <FaButton size="sm" :disabled="loading || deleting" :loading="saving" @click="saveDirty">
          {{ $t('dbadmin.common.saveChanges') }}
        </FaButton>
      </div>
      <YdSelect
        v-if="page" :model-value="page.lim" :disabled="loading || saving || deleting"
        :options="sizeOptions.map(value => ({ value, label: $t('dbadmin.grid.perPage', { n: value }) }))"
        @update:model-value="emit('size', Number($event))"
      />
      <FaPagination
        v-if="page && page.pages > 1" :page="page.cur" :size="page.lim" :total="total ?? 0"
        layout="pager, jumper" @update:page="gotoPage"
      />
    </template>

    <FaModal v-model="columnsOpen" :destroy-on-close="true" :title="$t('dbadmin.meta.columnsLabel')" class="max-w-md!">
      <div class="gap-2 grid grid-cols-1 sm:grid-cols-2">
        <label v-for="{ name, index } in allColumns" :key="index" class="text-sm flex gap-2 min-w-0 items-center">
          <input
            type="checkbox" :checked="!hiddenColumns.has(index)"
            :disabled="!hiddenColumns.has(index) && visibleColumns.length === 1" @change="toggleColumn(index)"
          >
          <span class="font-mono truncate" :title="name">{{ name }}</span>
        </label>
      </div>
      <template #footer>
        <FaButton variant="outline" @click="hiddenColumns.clear()">
          {{ $t('dbadmin.grid.showAllColumns') }}
        </FaButton>
        <FaButton @click="columnsOpen = false">
          {{ $t('common.close') }}
        </FaButton>
      </template>
    </FaModal>

    <!-- 插入行弹窗 -->
    <FaModal v-model="insertOpen" :destroy-on-close="true" :title="$t('dbadmin.grid.insertRow')" class="max-w-xl!">
      <div class="p-1 max-h-[60vh] overflow-auto space-y-2">
        <div v-for="c in columns" :key="c" class="flex gap-2 items-center">
          <label class="text-xs font-mono text-right shrink-0 w-40 truncate" :title="c">
            {{ c }}
            <span v-if="pkColumns?.includes(c)" class="text-amber-600">*</span>
          </label>
          <FaInput
            v-model="insertValues[c]"
            class="flex-1 min-w-0" input-class="font-mono text-xs" :aria-label="c"
            :placeholder="columnMeta?.find(m => m.name === c)?.dataType ?? ''"
          />
        </div>
        <p class="text-xs text-muted-foreground pt-1">
          {{ $t('dbadmin.grid.insertHint') }}
        </p>
      </div>
      <template #footer>
        <FaButton variant="outline" size="sm" @click="insertOpen = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton size="sm" :loading="inserting" @click="submitInsert">
          {{ $t('dbadmin.grid.insert') }}
        </FaButton>
      </template>
    </FaModal>
  </YdTableFrame>
</template>

<script setup lang="ts">
// 通用数据网格：查询结果（只读）/ 表浏览（可编辑：单元格改写、行删除、行插入、CSV 导出）。
import type { ComponentPublicInstance } from 'vue'
import { i18n } from '@/locales'

const props = defineProps<{
  columns: string[]
  rows: unknown[][]
  total?: number
  offset?: number
  limit?: number
  loading?: boolean
  elapsed?: string
  /** 表浏览模式开启编辑（需配合 pk 列名） */
  editable?: boolean
  pkColumns?: string[]
  columnMeta?: { name: string, dataType: string, nullable: boolean }[]
  saveRows?: (changes: { pk: Record<string, unknown>, values: Record<string, unknown> }[]) => Promise<boolean[]>
  insertRow?: (values: Record<string, unknown>) => Promise<boolean>
}>()

const emit = defineEmits<{
  page: [offset: number]
  rowDelete: [pk: Record<string, unknown>]
  sort: [col: string]
}>()

const toast = useFaToast()
const modal = useFaModal()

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
let resizing = { col: -1, startX: 0, startW: 0 }

function startResize(e: MouseEvent, idx: number) {
  resizing = { col: idx, startX: e.clientX, startW: colWidths.value[idx] ?? 160 }
  const onMove = (ev: MouseEvent) => {
    colWidths.value[resizing.col] = Math.max(60, resizing.startW + ev.clientX - resizing.startX)
  }
  const onUp = () => {
    window.removeEventListener('mousemove', onMove)
    window.removeEventListener('mouseup', onUp)
  }
  window.addEventListener('mousemove', onMove)
  window.addEventListener('mouseup', onUp)
}

// ---- 脏单元格（批量保存） ----
const dirty = ref(new Map<string, { pk: Record<string, unknown>, values: Record<string, unknown> }>())

function pkOf(ri: number): Record<string, unknown> | null {
  if (!props.pkColumns?.length) {
    return null
  }
  const pk: Record<string, unknown> = {}
  for (const c of props.pkColumns) {
    const ci = props.columns.indexOf(c)
    const value = props.rows[ri]?.[ci]
    if (ci < 0 || value === undefined || value === null) {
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

function markDirty(ri: number, col: string, value: unknown) {
  const row = rowIdentity.value[ri]
  if (row) {
    dirty.value.set(row.key, { pk: row.pk, values: { ...dirty.value.get(row.key)?.values, [col]: value } })
  }
}

async function saveDirty() {
  if (saving.value || !props.saveRows) {
    return
  }
  const entries = [...dirty.value.entries()]
  saving.value = true
  try {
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
  dirty.value.clear()
}

// ---- 行删除 ----
async function delRow(ri: number) {
  const pk = pkOf(ri)
  if (!pk) {
    toast.warning(i18n.global.t('dbadmin.grid.noPkDelete'))
    return
  }
  const ok = await modal.confirm({
    title: i18n.global.t('dbadmin.common.deleteRow'),
    content: i18n.global.t('dbadmin.grid.deleteRowConfirm', { n: ri + 1, pk: (props.pkColumns ?? []).map(c => `${c}=${display(pk[c])}`).join(', ') }),
  })
  if (ok) {
    dirty.value.delete(JSON.stringify(pk))
    emit('rowDelete', pk)
  }
}

// ---- 行插入 ----
const insertOpen = ref(false)
const insertValues = ref<Record<string, string>>({})
const inserting = ref(false)

function openInsert() {
  insertValues.value = Object.fromEntries(props.columns.map(c => [c, '']))
  insertOpen.value = true
}

async function submitInsert() {
  if (inserting.value || !props.insertRow) {
    return
  }
  const values: Record<string, unknown> = {}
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
    if (!Number.isNaN(n)) {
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

// ---- CSV 导出 ----
function csvCell(v: unknown) {
  const s = v === null || v === undefined ? '' : display(v)
  return `"${s.replaceAll('"', '""')}"`
}

function exportCsv() {
  const lines = [props.columns.map(csvCell).join(',')]
  for (const row of props.rows) {
    lines.push(row.map(csvCell).join(','))
  }
  const blob = new Blob([`\uFEFF${lines.join('\n')}`], { type: 'text/csv;charset=utf-8' })
  const a = document.createElement('a')
  a.href = URL.createObjectURL(blob)
  a.download = `export-${Date.now()}.csv`
  a.click()
  URL.revokeObjectURL(a.href)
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
  if (page.value) {
    emit('page', (p - 1) * page.value.lim)
  }
}

// ---- 单元格编辑（双击就地 input，Enter/失焦记入脏集合，批量保存） ----
const editing = ref<{ ri: number, ci: number, text: string } | null>(null)

function beginCell(ri: number, ci: number) {
  if (!props.editable || saving.value || !rowIdentity.value[ri]) {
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
  <div class="flex flex-col size-full min-h-0 min-w-0">
    <div class="border rounded-lg flex-1 min-h-0 overflow-auto" :aria-busy="loading">
      <table class="text-xs w-max">
        <thead class="text-left bg-muted/80 top-0 sticky z-10 backdrop-blur">
          <tr>
            <th v-if="editable" class="px-2 py-1.5 border-b w-8" />
            <th
              v-for="(c, ci) in columns"
              :key="c"
              class="font-mono px-2 py-1.5 border-b whitespace-nowrap relative"
              :style="{ width: `${colWidths[ci] ?? 160}px`, minWidth: `${colWidths[ci] ?? 160}px` }"
              :title="$t('dbadmin.grid.sortBy', { col: c })"
            >
              <FaButton v-if="editable" variant="ghost" size="sm" class="text-xs font-mono px-1 max-w-full" :aria-label="$t('dbadmin.grid.sortBy', { col: c })" @click="emit('sort', c)">
                <span class="truncate">{{ c }}</span><FaIcon name="i-lucide:arrow-up-down" class="text-muted-foreground shrink-0" />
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
          <tr v-if="loading">
            <td :colspan="columns.length + 1" class="text-muted-foreground px-3 py-6 text-center">
              {{ $t('common.loading') }}
            </td>
          </tr>
          <tr v-else-if="!rows.length">
            <td :colspan="columns.length + 1" class="text-muted-foreground px-3 py-6 text-center">
              {{ $t('dbadmin.grid.noData') }}
            </td>
          </tr>
          <tr v-for="(row, ri) in loading ? [] : rows" :key="ri" class="border-t hover:bg-accent/30">
            <td v-if="editable" class="px-1 text-center border-t">
              <FaButton
                variant="ghost" size="icon-sm"
                class="text-muted-foreground hover:text-destructive!"
                :disabled="saving || !rowIdentity[ri]" :aria-label="$t('dbadmin.common.deleteRow')"
                :title="$t('dbadmin.common.deleteRow')"
                @click="delRow(ri)"
              >
                <YdMorphIcon name="trash" :size="13" />
              </FaButton>
            </td>
            <td v-for="(cell, ci) in row" :key="ci" class="px-2 py-1 align-top border-t">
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
                class="text-xs font-mono font-normal px-1 h-8 max-w-72 justify-start"
                :class="{ 'bg-amber-500/15': dirtyValues[ri]?.[columns[ci]] !== undefined, 'text-muted-foreground italic': isNull(cellValue(ri, ci)) }"
                :title="display(cellValue(ri, ci))" @click="beginCell(ri, ci)"
              >
                <span class="truncate">{{ display(cellValue(ri, ci)) }}</span>
              </FaButton>
              <span
                v-else
                class="font-mono max-w-72 block truncate"
                :class="{ 'text-muted-foreground/60 italic': isNull(cell) }"
                :title="display(cell)"
              >{{ display(cell) }}</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <!-- 底部工具条 -->
    <div class="text-xs text-muted-foreground pt-2 flex flex-wrap gap-2 items-center">
      <span v-if="total !== undefined">{{ $t('dbadmin.grid.totalRows', { n: total }) }}</span>
      <span v-else>{{ $t('dbadmin.grid.rowsCount', { n: rows.length }) }}</span>
      <span v-if="elapsed">{{ $t('dbadmin.grid.elapsed', { t: elapsed }) }}</span>
      <FaPagination v-if="page && page.pages > 1" :page="page.cur" :size="page.lim" :total="total ?? 0" layout="pager" class="max-w-full overflow-x-auto" @update:page="gotoPage" />
      <span class="flex-1" />
      <span v-if="dirtyCount" class="text-amber-600">{{ $t('dbadmin.grid.pendingRows', { n: dirtyCount }) }}</span>
      <FaButton v-if="dirtyCount" size="sm" variant="outline" :disabled="saving" @click="discardDirty">
        {{ $t('dbadmin.grid.discard') }}
      </FaButton>
      <FaButton v-if="dirtyCount" size="sm" :loading="saving" @click="saveDirty">
        {{ $t('dbadmin.common.saveChanges') }}
      </FaButton>
      <FaButton v-if="editable" size="sm" variant="outline" :disabled="loading || saving || !columns.length" @click="openInsert">
        <YdMorphIcon name="plus" :size="12" /> {{ $t('dbadmin.grid.insertRow') }}
      </FaButton>
      <FaButton size="sm" variant="outline" :disabled="loading || !columns.length" @click="exportCsv">
        <YdMorphIcon name="download" :size="12" /> {{ $t('dbadmin.grid.exportCsv') }}
      </FaButton>
    </div>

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
  </div>
</template>

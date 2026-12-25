<script setup lang="ts">
import type { RedisKeyDetail, RedisKeyItem } from '@/api/modules/dbadmin'
import apiDBA from '@/api/modules/dbadmin'
import { i18n } from '@/locales'

// Redis 工作台：SCAN key 浏览（模式过滤+游标续页）→ 类型化详情（查看=结构化表格，编辑=行编辑）+ 命令控制台。
const props = defineProps<{
  instanceId: number
  db: string
}>()

const toast = useFaToast()
const modal = useFaModal()

// ---- key 浏览 ----
const pattern = ref('*')
const keys = ref<RedisKeyItem[]>([])
const cursor = ref('0')
const scanning = ref(false)
const selected = ref('')
let scanRequest = 0

async function scan(reset = true) {
  const request = ++scanRequest
  scanning.value = true
  try {
    const result = await apiDBA.redisKeys(props.instanceId, props.db, pattern.value || '*', reset ? '0' : cursor.value)
    if (request === scanRequest) {
      const merged = new Map((reset ? [] : keys.value).map(key => [key.name, key]))
      for (const key of result.keys ?? []) {
        merged.set(key.name, key)
      }
      keys.value = [...merged.values()]
      cursor.value = result.cursor
    }
  }
  catch (e: any) {
    if (request === scanRequest) {
      toast.error(i18n.global.t('dbadmin.redis.scanFailed'), { description: e?.message })
    }
  }
  finally {
    if (request === scanRequest) {
      scanning.value = false
    }
  }
}

// ---- key 详情 ----
const detail = ref<RedisKeyDetail | null>(null)
const detailLoading = ref(false)
const detailFailed = ref(false)
let detailRequest = 0

const TYPE_COLOR: Record<string, string> = {
  string: 'bg-sky-500/15 text-sky-600',
  hash: 'bg-emerald-500/15 text-emerald-600',
  list: 'bg-violet-500/15 text-violet-600',
  set: 'bg-amber-500/15 text-amber-600',
  zset: 'bg-rose-500/15 text-rose-600',
  stream: 'bg-teal-500/15 text-teal-600',
}

// ---- 编辑（结构化行编辑；保存=整体替换并审计） ----
const editing = ref(false)
const editString = ref('')
// 通用编辑行：hash(k+v) / zset(v=member+s=score) / list、set(v)
const editRows = ref<{ k: string, v: string, s: string }[]>([])
const editTTL = ref('')
const consoleOpen = ref(false)

async function selectKey(name: string) {
  const request = ++detailRequest
  selected.value = name
  detail.value = null
  detailLoading.value = true
  detailFailed.value = false
  editing.value = false
  try {
    const row = await apiDBA.redisKey(props.instanceId, props.db, name)
    if (request === detailRequest) {
      detail.value = row
      editTTL.value = row.ttl >= 0 ? String(row.ttl) : ''
    }
  }
  catch (e: any) {
    if (request === detailRequest) {
      detailFailed.value = true
      toast.error(i18n.global.t('dbadmin.redis.keyLoadFailed'), { description: e?.message })
    }
  }
  finally {
    if (request === detailRequest) {
      detailLoading.value = false
    }
  }
}

function buildEditRows() {
  const d = detail.value
  if (!d) {
    return
  }
  editTTL.value = d.ttl >= 0 ? String(d.ttl) : ''
  if (d.type === 'string') {
    editString.value = d.string ?? ''
    return
  }
  const rows: { k: string, v: string, s: string }[] = []
  if (d.type === 'hash') {
    for (const [k, v] of Object.entries(d.hash ?? {})) {
      rows.push({ k, v, s: '' })
    }
  }
  else if (d.type === 'zset') {
    for (const z of d.zset ?? []) {
      rows.push({ k: '', v: z.member, s: String(z.score) })
    }
  }
  else {
    const src = d.type === 'list' ? d.list : d.set
    for (const v of src ?? []) {
      rows.push({ k: '', v, s: '' })
    }
  }
  editRows.value = rows
}

const editableType = computed(() => !!detail.value && ['string', 'hash', 'list', 'set', 'zset'].includes(detail.value.type))

function startEdit() {
  buildEditRows()
  editing.value = true
}

function cancelEdit() {
  editing.value = false
}

function addRow() {
  editRows.value.push({ k: '', v: '', s: '0' })
}

function removeRow(i: number) {
  editRows.value.splice(i, 1)
}

async function saveKey() {
  const d = detail.value
  if (!d) {
    return
  }
  let value: unknown
  if (d.type === 'string') {
    value = editString.value
  }
  else if (d.type === 'hash') {
    value = Object.fromEntries(editRows.value.filter(r => r.k.trim() !== '').map(r => [r.k.trim(), r.v]))
  }
  else if (d.type === 'list' || d.type === 'set') {
    value = editRows.value.map(r => r.v).filter(v => v !== '')
  }
  else {
    value = editRows.value
      .filter(r => r.v.trim() !== '')
      .map(r => ({ member: r.v.trim(), score: Number(r.s) || 0 }))
  }
  const ok = await modal.confirm({
    title: i18n.global.t('dbadmin.redis.writeTitle'),
    content: i18n.global.t('dbadmin.redis.writeConfirm', { db: props.db, name: d.name }),
  })
  if (!ok) {
    return
  }
  try {
    await apiDBA.redisKeyWrite(props.instanceId, { db: props.db, name: d.name, type: d.type, value })
    toast.success(i18n.global.t('dbadmin.redis.written'))
    if (selected.value === d.name) {
      editing.value = false
      selectKey(d.name)
    }
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.redis.writeFailed'), { description: e?.message })
  }
}

async function delKey() {
  const d = detail.value
  if (!d) {
    return
  }
  const ok = await modal.confirm({ title: i18n.global.t('dbadmin.redis.deleteTitle'), content: i18n.global.t('dbadmin.redis.deleteConfirm', { db: props.db, name: d.name }) })
  if (!ok) {
    return
  }
  try {
    await apiDBA.redisKeyDelete(props.instanceId, { db: props.db, name: d.name })
    toast.success(i18n.global.t('dbadmin.common.deleted'))
    if (selected.value === d.name) {
      detailRequest++
      selected.value = ''
      detail.value = null
      detailLoading.value = false
    }
    scan(true)
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.common.deleteFailed'), { description: e?.message })
  }
}

async function saveTTL() {
  const d = detail.value
  if (!d) {
    return
  }
  const text = editTTL.value.trim()
  const ttl = text === '' ? -1 : Number(text)
  if (text !== '' && (Number.isNaN(ttl) || ttl < -1)) {
    toast.warning(i18n.global.t('dbadmin.redis.ttlInvalid'))
    return
  }
  try {
    await apiDBA.redisKeyTTL(props.instanceId, { db: props.db, name: d.name, ttl })
    toast.success(ttl < 0 ? i18n.global.t('dbadmin.redis.ttlPermanent') : i18n.global.t('dbadmin.redis.ttlSet', { n: ttl }))
    if (selected.value === d.name) {
      selectKey(d.name)
    }
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.redis.setFailed'), { description: e?.message })
  }
}

// ---- 命令控制台 ----
const consoleInput = ref('')
const consoleLines = ref<{ cmd: string, out: string, ok: boolean }[]>([])
const consoleBusy = ref(false)

async function execCommand() {
  const cmd = consoleInput.value.trim()
  if (!cmd || consoleBusy.value) {
    return
  }
  consoleBusy.value = true
  try {
    const out = await apiDBA.redisExec(props.instanceId, props.db, cmd)
    consoleLines.value.push({ cmd, out, ok: !out.startsWith('ERR') })
  }
  catch (e: any) {
    consoleLines.value.push({ cmd, out: e?.message || i18n.global.t('dbadmin.redis.execFailed'), ok: false })
  }
  finally {
    consoleBusy.value = false
    consoleInput.value = ''
    // 命令可能增删 key，从头重扫（追加模式会导致 key 重复出现）
    scan(true)
  }
}
watch(() => [props.instanceId, props.db] as const, () => {
  detailRequest++
  keys.value = []
  selected.value = ''
  detail.value = null
  detailLoading.value = false
  scan(true)
}, { immediate: true })

onBeforeUnmount(() => {
  scanRequest++
  detailRequest++
})
</script>

<template>
  <div class="redis-workbench flex flex-col gap-2 size-full min-h-0 min-w-0">
    <div class="flex shrink-0 justify-end">
      <FaButton size="sm" variant="outline" :aria-expanded="consoleOpen" @click="consoleOpen = !consoleOpen">
        <FaIcon name="i-lucide:terminal" /> {{ $t('dbadmin.redis.consoleToggle') }}
      </FaButton>
    </div>
    <div class="redis-main flex-1 gap-3 grid min-w-0">
      <!-- key 列表（窄屏堆叠为顶部限高面板） -->
      <div class="flex flex-col gap-2 min-h-0 min-w-0">
        <div class="flex gap-1 items-center">
          <FaInput
            v-model="pattern"
            class="flex-1 min-w-0" input-class="font-mono text-xs"
            :placeholder="$t('dbadmin.redis.patternPlaceholder')"
            @keydown.enter="scan(true)"
          />
          <FaButton size="sm" :loading="scanning" @click="scan(true)">
            {{ $t('dbadmin.redis.scan') }}
          </FaButton>
        </div>
        <div class="border rounded-md flex-1 min-h-0 overflow-auto">
          <FaButton
            v-for="k in keys"
            :key="k.name"
            variant="ghost" size="sm"
            class="text-xs font-mono px-2 w-full justify-start"
            :class="{ 'bg-primary/10': selected === k.name }"
            :title="k.name"
            @click="selectKey(k.name)"
          >
            <span class="text-[9px] px-1 rounded shrink-0" :class="TYPE_COLOR[k.type] ?? 'bg-muted text-muted-foreground'">{{ k.type }}</span>
            <span class="truncate">{{ k.name }}</span>
          </FaButton>
          <div v-if="!keys.length && !scanning" class="text-xs text-muted-foreground px-2 py-4 text-center">
            {{ $t('dbadmin.redis.noKeys') }}
          </div>
        </div>
        <FaButton
          v-if="cursor !== '0'" variant="outline" size="sm"
          :disabled="scanning"
          @click="scan(false)"
        >
          {{ $t('dbadmin.redis.loadMore', { cursor }) }}
        </FaButton>
      </div>

      <!-- 详情：查看（结构化）/ 编辑（行编辑） -->
      <div class="border rounded-lg flex flex-col min-h-0 min-w-0">
        <div class="text-xs px-3 py-2 border-b flex flex-wrap gap-2 items-center">
          <template v-if="detail">
            <span class="text-sm font-medium font-mono min-w-0 break-all">{{ detail.name }}</span>
            <span class="text-[10px] px-1.5 py-0.5 rounded" :class="TYPE_COLOR[detail.type] ?? 'bg-muted'">{{ detail.type }}</span>
            <span class="text-muted-foreground">{{ detail.length }} {{ detail.type === 'string' ? 'bytes' : $t('dbadmin.redis.items') }}<span v-if="detail.preview">{{ $t('dbadmin.redis.previewTruncated') }}</span></span>
            <span class="text-muted-foreground">
              {{ $t('dbadmin.redis.ttlLabel') }}<span :class="detail.ttl >= 0 ? 'text-amber-600' : ''">{{ detail.ttl >= 0 ? `${detail.ttl}s` : $t('dbadmin.redis.neverExpires') }}</span>
            </span>
            <span class="flex-1" />
            <FaInput
              v-model="editTTL"
              class="w-32" input-class="text-xs"
              :placeholder="$t('dbadmin.redis.ttlPlaceholder')"
            />
            <FaButton size="sm" @click="saveTTL">
              {{ $t('dbadmin.redis.setTtl') }}
            </FaButton>
            <template v-if="editableType">
              <template v-if="!editing">
                <FaButton size="sm" @click="startEdit">
                  {{ $t('common.edit') }}
                </FaButton>
              </template>
              <template v-else>
                <FaButton size="sm" @click="cancelEdit">
                  {{ $t('common.cancel') }}
                </FaButton>
                <FaButton size="sm" @click="saveKey">
                  {{ $t('dbadmin.common.saveChanges') }}
                </FaButton>
              </template>
            </template>
            <FaButton size="sm" variant="ghost" class="text-destructive!" @click="delKey">
              {{ $t('common.delete') }}
            </FaButton>
          </template>
        </div>

        <div class="p-3 flex-1 min-h-0 overflow-auto">
          <div v-if="!selected" class="text-sm text-muted-foreground flex size-full items-center justify-center">
            {{ $t('dbadmin.redis.selectKeyHint') }}
          </div>
          <div v-else-if="detailLoading" class="text-sm text-muted-foreground flex size-full items-center justify-center">
            {{ $t('common.loading') }}
          </div>

          <p v-else-if="detailFailed" class="text-sm text-destructive p-4" role="alert">
            {{ $t('dbadmin.redis.keyLoadFailed') }}
          </p>

          <!-- 编辑态 -->
          <template v-else-if="detail && editing">
            <FaTextarea v-if="detail.type === 'string'" v-model="editString" rows="7" class="w-full" input-class="font-mono text-xs" spellcheck="false" />
            <div v-else class="space-y-1.5">
              <div v-for="(row, i) in editRows" :key="i" class="flex flex-wrap gap-1.5 items-center">
                <FaInput
                  v-if="detail.type === 'hash'"
                  v-model="row.k"
                  class="min-w-0 w-32" input-class="font-mono text-xs"
                  placeholder="field"
                />
                <FaInput
                  v-model="row.v"
                  class="flex-1 min-w-24" input-class="font-mono text-xs"
                  :placeholder="detail.type === 'zset' ? 'member' : 'value'"
                />
                <FaInput
                  v-if="detail.type === 'zset'"
                  v-model="row.s"
                  class="min-w-0 w-20" input-class="font-mono text-xs"
                  placeholder="score"
                />
                <FaButton variant="ghost" size="icon-sm" class="text-destructive!" :title="$t('dbadmin.common.deleteRow')" @click="removeRow(i)">
                  <YdMorphIcon name="trash" :size="13" />
                </FaButton>
              </div>
              <FaButton v-if="detail.type !== 'string'" size="sm" variant="outline" @click="addRow">
                <YdMorphIcon name="plus" :size="12" /> {{ $t('dbadmin.redis.addRow') }}
              </FaButton>
              <p class="text-xs text-muted-foreground">
                {{ $t('dbadmin.redis.editHint') }}
              </p>
            </div>
          </template>

          <!-- 查看态（结构化） -->
          <template v-else-if="detail">
            <pre v-if="detail.type === 'string'" class="text-xs leading-relaxed font-mono p-3 rounded-md bg-muted/30 max-h-full whitespace-pre-wrap overflow-auto">{{ detail.binary ? detail.string : (detail.string || $t('dbadmin.redis.emptyString')) }}</pre>

            <table v-else-if="detail.type === 'hash'" class="text-xs w-full">
              <thead class="text-muted-foreground text-left bg-muted/50">
                <tr>
                  <th class="px-2 py-1.5">
                    field
                  </th><th class="px-2 py-1.5">
                    value
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="(v, k) in detail.hash" :key="k" class="border-t hover:bg-accent/30">
                  <td class="text-emerald-700 font-mono px-2 py-1">
                    {{ k }}
                  </td>
                  <td class="font-mono px-2 py-1 break-all">
                    {{ v }}
                  </td>
                </tr>
              </tbody>
            </table>

            <table v-else-if="detail.type === 'zset'" class="text-xs w-full">
              <thead class="text-muted-foreground text-left bg-muted/50">
                <tr>
                  <th class="px-2 py-1.5 w-10">
                    #
                  </th><th class="px-2 py-1.5">
                    member
                  </th><th class="px-2 py-1.5 text-right">
                    score
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="(z, i) in detail.zset" :key="i" class="border-t hover:bg-accent/30">
                  <td class="text-muted-foreground px-2 py-1 tabular-nums">
                    {{ i + 1 }}
                  </td>
                  <td class="font-mono px-2 py-1 break-all">
                    {{ z.member }}
                  </td>
                  <td class="text-rose-600 font-mono px-2 py-1 text-right tabular-nums">
                    {{ z.score }}
                  </td>
                </tr>
              </tbody>
            </table>

            <table v-else-if="detail.type === 'list'" class="text-xs w-full">
              <tbody>
                <tr v-for="(v, i) in detail.list" :key="i" class="border-t hover:bg-accent/30">
                  <td class="text-muted-foreground px-2 py-1 text-right w-10 tabular-nums">
                    {{ i }}
                  </td>
                  <td class="font-mono px-2 py-1 break-all">
                    {{ v }}
                  </td>
                </tr>
              </tbody>
            </table>

            <div v-else-if="detail.type === 'set'" class="flex flex-wrap gap-1.5">
              <span v-for="(v, i) in detail.set" :key="i" class="text-xs font-mono px-2 py-1 rounded-md bg-amber-500/10 break-all">{{ v }}</span>
            </div>

            <div v-else-if="detail.type === 'stream'" class="space-y-1.5">
              <div v-for="e in detail.stream" :key="e.id" class="text-xs font-mono p-2 border rounded">
                <div class="text-muted-foreground">
                  {{ e.id }}
                </div>
                <div v-for="(v, k) in e.fields" :key="k">
                  {{ k }}: {{ v }}
                </div>
              </div>
            </div>

            <div v-if="detail.preview" class="text-xs text-amber-600 mt-2 px-2 py-1 rounded bg-amber-500/10">
              {{ $t('dbadmin.redis.largeValue', { n: detail.length }) }}
            </div>
          </template>
        </div>
      </div>
    </div>

    <div v-if="consoleOpen" class="border rounded-lg flex shrink-0 flex-col h-40 min-w-0">
      <div class="text-xs text-muted-foreground font-medium px-2 py-1.5 border-b">
        {{ $t('dbadmin.redis.consoleTitle') }}
      </div>
      <div class="text-xs font-mono p-2 flex-1 min-h-0 overflow-auto">
        <div v-for="(l, i) in consoleLines" :key="i" class="mb-1.5">
          <div class="text-primary">
            &gt; {{ l.cmd }}
          </div>
          <pre class="whitespace-pre-wrap" :class="l.ok ? '' : 'text-red-500'">{{ l.out }}</pre>
        </div>
        <div v-if="!consoleLines.length" class="text-muted-foreground">
          {{ $t('dbadmin.redis.consoleHint') }}
        </div>
      </div>
      <div class="p-2 border-t flex gap-2 items-center">
        <FaInput
          v-model="consoleInput"
          class="flex-1 min-w-0" input-class="font-mono text-xs"
          placeholder="GET foo"
          :disabled="consoleBusy"
          @keydown.enter="execCommand"
        />
        <FaButton size="sm" :loading="consoleBusy" @click="execCommand">
          {{ $t('dbadmin.workbench.execute') }}
        </FaButton>
      </div>
    </div>
  </div>
</template>

<style scoped>
.redis-workbench {
  container-type: inline-size;
}

.redis-main {
  grid-template-rows: 9rem minmax(12rem, 1fr);
  grid-template-columns: minmax(0, 1fr);
}

@container (min-width: 36rem) {
  .redis-main {
    grid-template-rows: minmax(0, 1fr);
    grid-template-columns: minmax(10rem, 28%) minmax(0, 1fr);
    min-block-size: 14rem;
  }
}
</style>

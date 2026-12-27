<script setup lang="ts">
import type { ResourceNode, ResourcePath, TreeSelection } from '../composables/useDbResourceTree'
import type { DbAdminInstance } from '@/api/modules/dbadmin'
import { i18n } from '@/locales'
import { DB_ENGINE, instanceSelection, isDatabaseLeaf, resourceKey, useDbResourceTree } from '../composables/useDbResourceTree'

const props = defineProps<{
  id: string
  instances: DbAdminInstance[]
  selection: TreeSelection
  recent: ResourcePath[]
  loading: boolean
  loadFailed: boolean
  refreshing: boolean
  open: boolean
  latency?: number
}>()

const emit = defineEmits<{
  select: [selection: TreeSelection, automatic?: boolean]
  refresh: []
  clearRecent: []
}>()

const { instanceMap, roots, branches, load, locate } = useDbResourceTree(() => props.instances)
const expanded = reactive(new Set<string>())
const filter = ref<string>()
const recentOpen = ref(true)
const openingRecent = ref('')
const treeList = useTemplateRef<HTMLElement>('treeList')
const toast = useFaToast()
const active = computed(() => instanceMap.value.get(props.selection.instanceId))
const account = useAppAccountStore()
const currentKey = computed(() => resourceKey(props.selection))
const search = computed(() => filter.value?.trim().toLowerCase().split(/\s+/).filter(Boolean) ?? [])
const activeBranch = computed(() => ({ ...props.selection, table: '' }))
const tables = computed(() => branches.get(resourceKey(activeBranch.value))?.children.flatMap(node => node.table ? [node.table] : []) ?? [])
const countFormat = computed(() => new Intl.NumberFormat(i18n.global.locale.value))
const sizeFormat = computed(() => new Intl.NumberFormat(i18n.global.locale.value, { maximumFractionDigits: 1 }))
const instanceChoices = computed(() => [props.instances.map(instance => ({
  label: instance.name,
  description: [DB_ENGINE[instance.type].label, addressOf(instance)].join(' · '),
  icon: DB_ENGINE[instance.type].icon,
  handle: () => emit('select', instance.id === props.selection.instanceId ? props.selection : instanceSelection(instance)),
}))])

function addressOf(instance: DbAdminInstance) {
  const host = instance.host || '127.0.0.1'
  if (!instance.port) {
    return host
  }
  const address = host.includes(':') && !host.startsWith('[') ? `[${host}]` : host
  return [address, instance.port].join(':')
}

function instanceStatus(instance: DbAdminInstance) {
  if (!instance.running) {
    return { key: 'database.stopped', color: 'neutral' }
  }
  if (instance.id === props.selection.instanceId) {
    if (props.latency === undefined) {
      return { key: 'dbadmin.checkingConnection', color: 'pending' }
    }
    return props.latency < 0
      ? { key: 'dbadmin.connectionUnavailable', color: 'error' }
      : { key: 'dbadmin.tree.connected', color: 'success' }
  }
  return instance.origin === 'external'
    ? { key: 'database.originShort.external', color: 'neutral' }
    : { key: 'database.running', color: 'success' }
}

function matches(parts: string[]) {
  const text = parts.join(' ').toLowerCase()
  return search.value.every(term => text.includes(term))
}

function instanceTerms(instance: DbAdminInstance) {
  return [instance.name, instance.type, DB_ENGINE[instance.type].label, addressOf(instance), instance.remark ?? '']
}

const recentItems = computed(() => props.recent.flatMap((path) => {
  const instance = instanceMap.value.get(path.instanceId)
  const names = [path.db, path.schema, path.table].filter(Boolean)
  if (!instance || !matches([...instanceTerms(instance), ...names, names.join('.')])) {
    return []
  }
  return [{ path, instance, key: resourceKey(path), name: names.at(-1), context: [instance.name, ...names.slice(0, -1)].join(' / ') }]
}))

interface TreeRow {
  node: ResourceNode
  depth: number
  open: boolean
  instance?: DbAdminInstance
}

const rows = computed(() => {
  const visible: TreeRow[] = []
  const matched = new Set<string>()
  const matchedParents = new Set<string>()
  const filtering = search.value.length > 0

  function matchBranch(node: ResourceNode, terms: string[]): boolean {
    const children = branches.get(node.key)?.children ?? []
    let hasMatch = false
    for (const child of children) {
      hasMatch = matchBranch(child, [...terms, child.name]) || hasMatch
    }
    const { db, schema, table } = node.selection
    if (hasMatch) {
      matchedParents.add(node.key)
    }
    if (hasMatch || matches([...terms, [db, schema, table].filter(Boolean).join('.')])) {
      matched.add(node.key)
      return true
    }
    return false
  }

  function append(node: ResourceNode, depth: number, instance?: DbAdminInstance) {
    if (filtering && !matched.has(node.key)) {
      return
    }
    const open = node.expandable && (expanded.has(node.key) || matchedParents.has(node.key))
    visible.push({ node, depth, open, instance })
    if (open) {
      branches.get(node.key)?.children.forEach(child => append(child, depth + 1))
    }
  }

  for (const root of roots.value) {
    const instance = instanceMap.value.get(root.selection.instanceId)
    if (filtering && instance) {
      matchBranch(root, instanceTerms(instance))
    }
    append(root, 0, instance)
  }
  return visible
})

function resourceIcon(node: ResourceNode, open: boolean) {
  const { type, schema, table, kind } = node.selection
  if (table) {
    return kind === 'view' ? 'i-lucide:eye' : kind === 'collection' ? 'i-lucide:layers' : 'i-lucide:table-2'
  }
  if (schema) {
    return open ? 'i-lucide:folder-open' : 'i-lucide:folder'
  }
  if (type === 's3') {
    return 'i-lucide:hard-drive'
  }
  return 'i-lucide:database'
}

function resourceDetail(node: ResourceNode) {
  const children = branches.get(node.key)
  if (node.database && node.selection.type === 'redis') {
    return i18n.global.t('dbadmin.tree.keysCount', { n: countFormat.value.format(node.database.sizeMb) })
  }
  if (children && !children.request && !children.failed && node.selection.db) {
    const key = node.selection.type === 'mongo'
      ? 'collectionsCount'
      : node.selection.type === 'postgres' && !node.selection.schema && children.children.some(child => child.selection.schema) ? 'schemasCount' : 'tablesCount'
    return i18n.global.t(`dbadmin.tree.${key}`, { n: countFormat.value.format(children.children.length) })
  }
  if (node.database?.sizeMb && node.selection.type !== 'neo4j') {
    return i18n.global.t('dbadmin.tree.sizeCount', { n: sizeFormat.value.format(node.database.sizeMb) })
  }
  if (node.table && node.table.rows > 0) {
    const n = countFormat.value.format(node.table.rows)
    return i18n.global.t(node.selection.kind === 'collection' ? 'dbadmin.docsCount' : 'dbadmin.rowsCount', { n })
  }
  return ''
}

function emptyLabel(node: ResourceNode) {
  if (!node.selection.db) {
    return node.selection.type === 's3' ? 'dbadmin.tree.noBuckets' : 'dbadmin.tree.noDatabases'
  }
  return 'dbadmin.tree.noTables'
}

function reveal(selection: TreeSelection) {
  if (!selection.instanceId) {
    return
  }
  const parent = { instanceId: selection.instanceId, db: '', schema: '', table: '' }
  expanded.add(resourceKey(parent))
  if (selection.db && !isDatabaseLeaf(selection.type)) {
    expanded.add(resourceKey({ ...parent, db: selection.db }))
  }
  if (selection.schema) {
    expanded.add(resourceKey({ ...parent, db: selection.db, schema: selection.schema }))
  }
  if (search.value.length && !rows.value.some(row => row.node.key === resourceKey(selection))) {
    filter.value = undefined
  }
}

function toggle(row: TreeRow) {
  if (expanded.delete(row.node.key)) {
    return
  }
  expanded.add(row.node.key)
  void load(row.node)
}

async function openRecent(path: ResourcePath) {
  if (openingRecent.value) {
    return
  }
  openingRecent.value = resourceKey(path)
  const current = currentKey.value
  const owner = account.userId
  try {
    const node = await locate(path)
    if (owner !== account.userId || current !== currentKey.value) {
      return
    }
    if (node && instanceMap.value.get(path.instanceId)?.running) {
      emit('select', node.selection)
    }
    else {
      toast.warning(i18n.global.t('dbadmin.tree.recentUnavailable'))
    }
  }
  finally {
    openingRecent.value = ''
  }
}

function scrollToCurrent() {
  const area = treeList.value
  const row = area?.querySelector('[aria-current="true"]')
  if (!props.open || !area || !row) {
    return
  }
  const bounds = area.getBoundingClientRect()
  const target = row.getBoundingClientRect()
  if (target.top < bounds.top) {
    area.scrollTop += target.top - bounds.top - 3
  }
  else if (target.bottom > bounds.bottom) {
    area.scrollTop += target.bottom - bounds.bottom + 3
  }
}

async function refreshDatabases() {
  const root = roots.value.find(node => node.selection.instanceId === props.selection.instanceId)
  if (root) {
    await load(root, true)
  }
}

async function refreshBranch() {
  const node = await locate(activeBranch.value)
  if (node?.selection.db) {
    await load(node, true)
  }
}

async function refresh() {
  const current = props.selection
  const opened = new Set(expanded)
  const selectedParents = new Set([
    resourceKey({ ...current, db: '', schema: '', table: '' }),
    resourceKey({ ...current, schema: '', table: '' }),
    resourceKey({ ...current, table: '' }),
  ])
  async function refreshOpen(node: ResourceNode) {
    if (node.expandable && (opened.has(node.key) || selectedParents.has(node.key))) {
      for (const child of await load(node, true) ?? []) {
        await refreshOpen(child)
      }
    }
  }
  for (const root of roots.value) {
    await refreshOpen(root)
  }
}

watch([
  () => active.value?.id,
  () => active.value?.running,
  () => active.value?.type,
  () => active.value?.host,
  () => active.value?.port,
], async () => {
  const root = roots.value.find(node => node.selection.instanceId === props.selection.instanceId)
  if (!root?.expandable) {
    return
  }
  expanded.add(root.key)
  const children = await load(root)
  const first = children?.[0]
  if (first && (root.selection.type === 'redis' || root.selection.type === 's3')
    && props.selection.instanceId === root.selection.instanceId && !props.selection.db) {
    emit('select', first.selection, true)
  }
}, { immediate: true })

watch([() => resourceKey(activeBranch.value), () => active.value?.running, () => active.value?.host, () => active.value?.port], async () => {
  if (activeBranch.value.db && active.value?.running) {
    const node = await locate(activeBranch.value)
    if (node) {
      await load(node)
    }
  }
}, { immediate: true })

watch([currentKey, () => props.open, () => rows.value.find(row => row.node.key === currentKey.value)?.node.key], scrollToCurrent, { flush: 'post' })

defineExpose({ tables, reveal, refresh, refreshDatabases, refreshBranch })
</script>

<template>
  <div :id="id" class="flex flex-1 flex-col min-h-0 min-w-0">
    <div class="px-3 py-2 border-b border-border/70 shrink-0">
      <div class="mb-1.5 flex gap-1.5 items-center">
        <FaIcon name="i-lucide:database" class="text-primary shrink-0 size-4" />
        <h2 class="text-sm font-semibold flex-1 min-w-0 truncate">
          {{ $t('dbadmin.tree.title') }}
        </h2>
        <FaDropdown v-if="instances.length > 1" :items="instanceChoices" align="end">
          <FaButton
            type="button" variant="ghost" size="icon-sm" class="size-7!"
            :title="$t('dbadmin.tree.switchInstance')" :aria-label="$t('dbadmin.tree.switchInstance')"
          >
            <FaIcon name="i-lucide:server" />
          </FaButton>
        </FaDropdown>
        <FaButton
          type="button" variant="ghost" size="icon-sm" class="size-7!"
          :title="$t('common.refresh')" :aria-label="$t('dbadmin.tree.refresh')"
          :loading="loading || refreshing" @click="emit('refresh')"
        >
          <FaIcon v-if="!loading && !refreshing" name="i-lucide:refresh-cw" />
        </FaButton>
        <FaButton
          type="button" variant="ghost" size="icon-sm" class="size-7!"
          :title="$t('dbadmin.tree.collapseAll')" :aria-label="$t('dbadmin.tree.collapseAll')"
          :disabled="!expanded.size || !!search.length" @click="expanded.clear()"
        >
          <FaIcon name="i-lucide:chevrons-down-up" />
        </FaButton>
      </div>
      <FaInput
        v-model="filter" class="h-8 w-full" input-class="min-w-0 text-xs"
        :placeholder="$t('dbadmin.tree.searchPlaceholder')" :aria-label="$t('dbadmin.tree.searchPlaceholder')"
        @keydown.esc.stop="filter = undefined"
      >
        <template #start>
          <FaIcon name="i-lucide:search" class="text-muted-foreground size-3.5" />
        </template>
        <template v-if="filter" #end>
          <FaButton
            type="button" variant="ghost" size="icon-sm" class="size-6!"
            :title="$t('dbadmin.tree.clearSearch')" :aria-label="$t('dbadmin.tree.clearSearch')" @click="filter = undefined"
          >
            <FaIcon name="i-lucide:x" class="size-3.5" />
          </FaButton>
        </template>
      </FaInput>
    </div>

    <div ref="treeList" class="db-explorer-scroll p-2.5 flex-1 min-h-0 overflow-y-auto" :aria-busy="loading || refreshing">
      <div v-if="loadFailed || !instances.length || (!rows.length && !recentItems.length)" class="text-xs text-muted-foreground px-2 py-4 text-center">
        <p v-if="loadFailed" class="text-destructive" role="alert">
          {{ $t('dbadmin.tree.loadFailed') }}
        </p>
        <p v-else role="status">
          {{ $t(loading ? 'common.loading' : instances.length ? 'dbadmin.tree.noMatches' : 'dbadmin.tree.noInstances') }}
        </p>
      </div>

      <section v-if="recentItems.length" class="mb-2 pb-1.5 border-b border-border/70" :aria-label="$t('dbadmin.tree.recent')">
        <div class="flex gap-1 items-center">
          <FaButton
            type="button" variant="ghost" size="sm" class="text-xs text-muted-foreground px-2 flex-1 min-w-0 justify-start h-7!"
            :aria-expanded="recentOpen || !!search.length" :disabled="!!search.length" @click="recentOpen = !recentOpen"
          >
            <FaIcon name="i-lucide:clock-3" class="size-3.5" />
            <span class="text-start flex-1 truncate">{{ $t('dbadmin.tree.recent') }}</span>
            <FaIcon :name="recentOpen ? 'i-lucide:chevron-down' : 'i-lucide:chevron-right'" class="size-3.5" />
          </FaButton>
          <FaButton
            type="button" variant="ghost" size="icon-sm" class="text-muted-foreground size-7!"
            :title="$t('dbadmin.tree.clearRecent')" :aria-label="$t('dbadmin.tree.clearRecent')" @click="emit('clearRecent')"
          >
            <FaIcon name="i-lucide:eraser" class="size-3.5" />
          </FaButton>
        </div>
        <ul v-if="recentOpen || search.length" class="my-0 px-0 list-none">
          <li v-for="item in recentItems" :key="item.key">
            <FaButton
              type="button" variant="ghost" size="sm" class="text-xs px-2 gap-2 min-w-0 w-full justify-start"
              :title="[item.context, item.name].join(' / ')" :loading="openingRecent === item.key" :disabled="!item.instance.running"
              @click="openRecent(item.path)"
            >
              <FaIcon
                v-if="openingRecent !== item.key"
                :name="item.path.table ? item.instance.type === 'mongo' ? 'i-lucide:layers' : 'i-lucide:table-2' : 'i-lucide:database'"
                class="text-muted-foreground shrink-0 size-3.5"
              />
              <span class="text-start flex-1 min-w-0 truncate">{{ item.name }}</span>
              <span class="text-[11px] text-muted-foreground max-w-[45%] truncate">{{ item.context }}</span>
            </FaButton>
          </li>
        </ul>
      </section>

      <ul class="my-0 p-0 list-none">
        <li v-for="row in rows" :key="row.node.key" :style="{ '--depth': row.depth }">
          <div
            v-if="row.instance"
            class="db-instance-row border border-border/80 rounded-lg bg-card grid items-center"
            :data-active="row.node.selection.instanceId === selection.instanceId"
          >
            <FaButton
              type="button" variant="ghost" size="sm" class="db-instance-select px-2 gap-2 min-w-0 justify-start h-auto!"
              :aria-current="row.node.key === currentKey ? 'true' : undefined"
              :title="[row.node.name, DB_ENGINE[row.instance.type].label, addressOf(row.instance), row.instance.remark].filter(Boolean).join(' · ')"
              @click="emit('select', row.node.selection)"
            >
              <span class="border border-border/70 rounded-md bg-background flex shrink-0 size-8 items-center justify-center">
                <FaIcon :name="DB_ENGINE[row.instance.type].icon" class="text-primary size-[18px]" />
              </span>
              <span class="text-start flex flex-1 flex-col gap-0.5 min-w-0">
                <span class="flex gap-1.5 min-w-0 items-center justify-between">
                  <span class="text-sm font-semibold min-w-0 truncate">{{ row.node.name }}</span>
                  <span
                    class="db-instance-state text-[10px] font-medium px-1.5 py-0.5 rounded-full shrink-0"
                    :data-state="instanceStatus(row.instance).color"
                    :role="row.node.selection.instanceId === selection.instanceId ? 'status' : undefined"
                  >
                    {{ $t(instanceStatus(row.instance).key) }}
                  </span>
                </span>
                <span class="text-[11px] text-muted-foreground truncate">
                  {{ DB_ENGINE[row.instance.type].label }} · {{ addressOf(row.instance) }}
                </span>
              </span>
            </FaButton>
            <FaButton
              v-if="row.node.expandable" type="button" variant="ghost" size="icon-sm" class="db-disclosure text-muted-foreground size-7!"
              :aria-label="$t(row.open ? 'dbadmin.tree.collapseResource' : 'dbadmin.tree.expandResource', { name: row.node.name })"
              :aria-expanded="row.open" :disabled="!!search.length && row.open" @click="toggle(row)"
            >
              <FaIcon :name="row.open ? 'i-lucide:chevron-down' : 'i-lucide:chevron-right'" class="size-3.5" />
            </FaButton>
          </div>
          <div v-else class="db-resource-row rounded-md flex items-center" :data-active="row.node.key === currentKey">
            <FaButton
              v-if="row.node.expandable" type="button" variant="ghost" size="icon-sm" class="db-disclosure text-muted-foreground size-7!"
              :aria-label="$t(row.open ? 'dbadmin.tree.collapseResource' : 'dbadmin.tree.expandResource', { name: row.node.name })"
              :aria-expanded="row.open" :disabled="!!search.length && row.open" @click="toggle(row)"
            >
              <FaIcon :name="row.open ? 'i-lucide:chevron-down' : 'i-lucide:chevron-right'" class="size-3.5" />
            </FaButton>
            <span v-else class="db-leaf-space shrink-0" aria-hidden="true" />
            <FaButton
              type="button" variant="ghost" size="sm" class="text-xs px-1.5 flex-1 gap-2 min-w-0 justify-start"
              :aria-current="row.node.key === currentKey ? 'true' : undefined" :title="row.node.table?.comment ? [row.node.name, row.node.table.comment].join(' · ') : row.node.name"
              @click="emit('select', row.node.selection)"
            >
              <FaIcon :name="resourceIcon(row.node, row.open)" class="db-resource-icon text-muted-foreground shrink-0 size-4" />
              <span class="font-mono text-start flex-1 min-w-0 truncate">{{ row.node.name }}</span>
              <span class="db-resource-detail text-[10px] text-muted-foreground shrink-0 max-w-[45%] truncate tabular-nums">{{ resourceDetail(row.node) }}</span>
            </FaButton>
          </div>
          <div v-if="row.open" class="db-branch-state text-xs text-muted-foreground">
            <p v-if="branches.get(row.node.key)?.request" class="py-1" role="status">
              {{ $t('common.loading') }}
            </p>
            <div v-else-if="branches.get(row.node.key)?.failed" class="flex flex-wrap gap-1 items-center">
              <span class="text-destructive" role="alert">{{ $t(row.depth === 0 ? 'dbadmin.tree.dbListFailed' : 'dbadmin.tree.tableListFailed') }}</span>
              <FaButton type="button" variant="link" size="sm" class="text-xs p-0 h-6!" @click="load(row.node, true)">
                {{ $t('dbadmin.tree.retry') }}
              </FaButton>
            </div>
            <p v-else-if="branches.has(row.node.key) && !branches.get(row.node.key)?.children.length" class="py-1" role="status">
              {{ $t(emptyLabel(row.node)) }}
            </p>
          </div>
        </li>
      </ul>
    </div>
  </div>
</template>

<style scoped>
.db-explorer-scroll {
  overscroll-behavior: contain;
  scrollbar-width: thin;
}

.db-instance-row {
  grid-template-columns: minmax(0, 1fr) auto;
  padding-inline-end: 0.125rem;
  margin-block: 0.25rem;
  border-inline-start: 2px solid transparent;
}

.db-instance-select {
  min-height: 3.125rem;
}

.db-instance-row[data-active="true"] {
  background-color: oklch(var(--primary) / 6%);
  border-color: oklch(var(--primary) / 25%);
  border-inline-start-color: oklch(var(--primary));
}

.db-instance-state {
  color: oklch(var(--muted-foreground));
  background-color: oklch(var(--muted));
}

.db-instance-state[data-state="pending"] {
  color: oklch(var(--primary));
  background-color: oklch(var(--primary) / 8%);
}

.db-instance-state[data-state="success"] {
  color: light-dark(#047857, #6ee7b7);
  background-color: rgb(16 185 129 / 12%);
}

.db-instance-state[data-state="error"] {
  color: oklch(var(--destructive));
  background-color: oklch(var(--destructive) / 10%);
}

.db-resource-row {
  margin-block: 0.125rem;
  margin-inline-start: calc(var(--depth) * 0.625rem);
  border-inline-start: 2px solid oklch(var(--border));
}

.db-resource-row[data-active="true"] {
  color: oklch(var(--primary));
  background-color: oklch(var(--primary) / 12%);
  border-inline-start-color: oklch(var(--primary));
}

.db-resource-row[data-active="true"] .db-resource-icon {
  color: inherit;
}

.db-resource-detail:empty {
  display: none;
}

.db-leaf-space {
  inline-size: 1.75rem;
}

.db-branch-state {
  padding-inline-start: calc(1.75rem + var(--depth) * 0.625rem);
}

@media (pointer: coarse) {
  .db-resource-row :deep([data-slot="button"]) {
    min-height: 2.125rem;
  }
}
</style>

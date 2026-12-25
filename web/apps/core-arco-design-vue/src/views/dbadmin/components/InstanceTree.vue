<script setup lang="ts">
import type { DbAdminInstance, DbDatabaseInfo, DbTableInfo } from '@/api/modules/dbadmin'
import apiDBA from '@/api/modules/dbadmin'
import { i18n } from '@/locales'

export interface TreeSelection {
  instanceId: number
  type: string
  db: string
  schema: string
  table: string
  kind: string
  rows: number
}

const props = defineProps<{
  instances: DbAdminInstance[]
  selection: TreeSelection
  loading: boolean
  loadFailed: boolean
}>()

const emit = defineEmits<{
  select: [selection: TreeSelection]
}>()

const TYPE_DOT: Record<DbAdminInstance['type'], string> = {
  mysql: 'bg-sky-500',
  postgres: 'bg-teal-500',
  redis: 'bg-rose-500',
  mongo: 'bg-emerald-500',
  neo4j: 'bg-blue-500',
  s3: 'bg-amber-500',
}

const toast = useFaToast()
const databases = ref<DbDatabaseInfo[]>([])
const schemas = ref<string[]>([])
const tables = ref<DbTableInfo[]>([])
const databasesLoading = ref(false)
const branchLoading = ref(false)
const databasesFailed = ref(false)
const branchFailed = ref(false)
const filter = ref<string>()
const treeList = useTemplateRef<HTMLElement>('treeList')
let databasesRequest = 0
let branchRequest = 0

const active = computed(() => props.instances.find(inst => inst.id === props.selection.instanceId))
const search = computed(() => filter.value?.trim().toLowerCase() ?? '')

function match(...names: string[]) {
  return !search.value || names.some(name => name.toLowerCase().includes(search.value))
}

const visibleInstances = computed(() => props.instances.filter(inst =>
  match(inst.name, inst.host, inst.type) || inst.id === active.value?.id,
))
const visibleDatabases = computed(() => {
  const inst = active.value
  if (!inst) {
    return []
  }
  return databases.value.filter(db => match(inst.name, inst.host, inst.type, db.name)
    || (db.name === props.selection.db && (schemas.value.some(schema => match(schema)) || tables.value.some(table => match(table.name)))))
})
const visibleTables = computed(() => tables.value.filter(table =>
  match(active.value?.name ?? '', props.selection.db, props.selection.schema, table.name),
))
const visibleSchemas = computed(() => schemas.value.filter(schema =>
  match(active.value?.name ?? '', props.selection.db, schema)
  || (schema === props.selection.schema && visibleTables.value.length > 0),
))

function isDatabaseLeaf(inst: DbAdminInstance) {
  return inst.type === 'redis' || inst.type === 's3' || inst.type === 'neo4j'
}

function select(inst: DbAdminInstance, db = '', schema = '', table?: DbTableInfo) {
  emit('select', {
    instanceId: inst.id,
    type: inst.type,
    db,
    schema,
    table: table?.name ?? '',
    kind: table?.kind ?? '',
    rows: table?.rows ?? 0,
  })
}

async function refreshDatabases() {
  const request = ++databasesRequest
  const inst = active.value
  databasesLoading.value = !!inst?.running
  databasesFailed.value = false
  if (!inst?.running) {
    return
  }
  try {
    const rows = await apiDBA.databases(inst.id)
    if (request === databasesRequest) {
      databases.value = rows ?? []
      if (!props.selection.db && (inst.type === 's3' || inst.type === 'redis')) {
        const first = databases.value[0]
        if (first) {
          select(inst, first.name)
        }
      }
    }
  }
  catch {
    if (request === databasesRequest) {
      databasesFailed.value = true
    }
  }
  finally {
    if (request === databasesRequest) {
      databasesLoading.value = false
    }
  }
}

async function refreshBranch() {
  const request = ++branchRequest
  const inst = active.value
  const { db, schema } = props.selection
  branchLoading.value = false
  branchFailed.value = false
  if (!inst?.running || !db || isDatabaseLeaf(inst)) {
    return
  }
  branchLoading.value = true
  try {
    if (inst.type === 'postgres' && !schema) {
      const rows = await apiDBA.schemas(inst.id, db)
      if (request !== branchRequest) {
        return
      }
      schemas.value = rows ?? []
      if (schemas.value.length) {
        return
      }
    }
    const rows = await apiDBA.tables(inst.id, db, schema || undefined)
    if (request === branchRequest) {
      tables.value = rows ?? []
    }
  }
  catch (e: any) {
    if (request === branchRequest) {
      branchFailed.value = true
      toast.error(i18n.global.t('dbadmin.tree.tableListFailed'), { description: e?.message })
    }
  }
  finally {
    if (request === branchRequest) {
      branchLoading.value = false
    }
  }
}

watch([() => active.value?.id, () => active.value?.running], () => {
  databases.value = []
  refreshDatabases()
}, { immediate: true })

watch(() => props.selection.instanceId, () => {
  const list = treeList.value
  const current = list?.querySelector('[data-current-instance]')
  if (list && current) {
    const row = current.getBoundingClientRect()
    const area = list.getBoundingClientRect()
    if (row.bottom > area.bottom) {
      list.scrollTop += row.bottom - area.bottom
    }
    else if (row.top < area.top) {
      list.scrollTop -= area.top - row.top
    }
  }
}, { flush: 'post' })

watch([() => active.value?.id, () => active.value?.running, () => props.selection.db], () => {
  schemas.value = []
}, { immediate: true })

watch([() => active.value?.id, () => active.value?.running, () => props.selection.db, () => props.selection.schema], () => {
  tables.value = []
  refreshBranch()
}, { immediate: true })

onBeforeUnmount(() => {
  databasesRequest++
  branchRequest++
})

defineExpose({ tables, refreshDatabases, refreshBranch })
</script>

<template>
  <div class="flex flex-1 flex-col gap-2 min-h-0 min-w-0">
    <FaInput v-model="filter" class="w-full" :placeholder="$t('dbadmin.tree.searchPlaceholder')" :aria-label="$t('dbadmin.tree.searchPlaceholder')" clearable>
      <template #start>
        <FaIcon name="i-lucide:search" class="text-muted-foreground size-4" />
      </template>
    </FaInput>

    <div ref="treeList" class="flex-1 min-h-0 overflow-y-auto" :aria-busy="loading || databasesLoading || branchLoading">
      <p v-if="loadFailed" class="text-xs text-destructive px-2 py-2" role="alert">
        {{ $t('dbadmin.tree.loadFailed') }}
      </p>
      <p v-else-if="!instances.length" class="text-xs text-muted-foreground px-2 py-2" role="status">
        {{ loading ? $t('common.loading') : $t('dbadmin.tree.noInstances') }}
      </p>
      <p v-else-if="!visibleInstances.length" class="text-xs text-muted-foreground px-2 py-2">
        {{ $t('dbadmin.tree.noMatches') }}
      </p>

      <div v-for="inst in visibleInstances" :key="inst.id" class="mb-1 min-w-0">
        <FaButton
          variant="ghost" size="sm"
          class="font-medium px-2 gap-2 w-full justify-start"
          :class="selection.instanceId === inst.id ? 'bg-primary/10 text-primary' : ''"
          :data-current-instance="selection.instanceId === inst.id ? '' : undefined"
          :aria-current="selection.instanceId === inst.id && !selection.db ? 'true' : undefined"
          :title="inst.name"
          @click="select(inst)"
        >
          <FaIcon :name="selection.instanceId === inst.id ? 'i-lucide:chevron-down' : 'i-lucide:chevron-right'" class="text-muted-foreground shrink-0 size-3.5" />
          <span class="rounded-full shrink-0 size-2" :class="inst.running ? TYPE_DOT[inst.type] : 'bg-muted-foreground/50'" />
          <span class="text-left flex-1 min-w-0 truncate">{{ inst.name }}</span>
          <span v-if="!inst.running" class="text-xs text-muted-foreground font-normal shrink-0">{{ $t('database.stopped') }}</span>
        </FaButton>

        <div v-if="selection.instanceId === inst.id && inst.running" class="ml-3 mt-1 pl-1.5 border-l space-y-0.5">
          <p v-if="databasesLoading" class="text-xs text-muted-foreground px-2 py-1">
            {{ $t('common.loading') }}
          </p>
          <p v-else-if="databasesFailed" class="text-xs text-destructive px-2 py-1" role="alert">
            {{ $t('dbadmin.tree.dbListFailed') }}
          </p>
          <p v-else-if="!visibleDatabases.length" class="text-xs text-muted-foreground px-2 py-1">
            {{ search ? $t('dbadmin.tree.noMatches') : $t('dbadmin.tree.noDatabases') }}
          </p>
          <template v-for="db in visibleDatabases" :key="db.name">
            <FaButton
              variant="ghost" size="sm"
              class="text-xs font-normal px-2 w-full justify-start"
              :class="selection.db === db.name && !selection.schema && !selection.table ? 'bg-primary/10 text-primary' : ''"
              :aria-current="selection.db === db.name && !selection.schema && !selection.table ? 'true' : undefined"
              :title="db.name"
              @click="select(inst, db.name)"
            >
              <FaIcon
                :name="inst.type === 's3' ? 'i-lucide:hard-drive' : isDatabaseLeaf(inst) ? 'i-lucide:database' : selection.db === db.name ? 'i-lucide:chevron-down' : 'i-lucide:chevron-right'"
                class="text-muted-foreground shrink-0 size-3.5"
              />
              <span class="font-mono text-left flex-1 min-w-0 truncate">{{ db.name }}</span>
              <span v-if="inst.type === 'redis'" class="text-[11px] text-muted-foreground shrink-0">{{ $t('dbadmin.tree.keysCount', { n: db.sizeMb }) }}</span>
            </FaButton>

            <div v-if="selection.db === db.name && !isDatabaseLeaf(inst)" class="ml-2 pl-1.5 border-l space-y-0.5">
              <template v-for="schema in schemas.length ? visibleSchemas : ['']" :key="schema">
                <FaButton
                  v-if="schema"
                  variant="ghost" size="sm"
                  class="text-xs font-normal px-2 w-full justify-start"
                  :class="selection.schema === schema && !selection.table ? 'bg-primary/10 text-primary' : ''"
                  :aria-current="selection.schema === schema && !selection.table ? 'true' : undefined"
                  :title="schema"
                  @click="select(inst, db.name, schema)"
                >
                  <FaIcon name="i-lucide:folder-tree" class="text-muted-foreground shrink-0 size-3.5" />
                  <span class="font-mono truncate">{{ schema }}</span>
                </FaButton>
                <div v-if="schema === selection.schema" :class="{ 'ml-2 border-l pl-1.5': schema }">
                  <p v-if="branchLoading || branchFailed || !visibleTables.length" class="text-xs text-muted-foreground px-2 py-1">
                    {{ branchLoading ? $t('common.loading') : branchFailed ? $t('dbadmin.tree.tableListFailed') : search ? $t('dbadmin.tree.noMatches') : $t('dbadmin.tree.noTables') }}
                  </p>
                  <FaButton
                    v-for="table in visibleTables" :key="table.name"
                    variant="ghost" size="sm"
                    class="text-xs font-normal px-2 w-full justify-start"
                    :class="selection.table === table.name ? 'bg-primary/10 text-primary' : ''"
                    :aria-current="selection.table === table.name ? 'true' : undefined"
                    :title="table.comment || table.name"
                    @click="select(inst, db.name, schema, table)"
                  >
                    <FaIcon :name="table.kind === 'view' ? 'i-lucide:eye' : 'i-lucide:table-2'" class="text-muted-foreground shrink-0 size-3.5" />
                    <span class="font-mono min-w-0 truncate">{{ table.name }}</span>
                  </FaButton>
                </div>
              </template>
            </div>
          </template>
        </div>
      </div>
    </div>
  </div>
</template>

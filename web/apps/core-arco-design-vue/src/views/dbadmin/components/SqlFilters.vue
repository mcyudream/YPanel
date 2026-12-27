<script setup lang="ts">
import type { DbBrowseFilter } from '@/api/modules/dbadmin'

const props = defineProps<{
  filters: DbBrowseFilter[]
  columns: string[]
  loading: boolean
}>()
const emit = defineEmits<{ apply: [filters: DbBrowseFilter[]] }>()

const visible = ref(false)
const draft = ref<DbBrowseFilter[]>([])
const filterableColumns = computed(() => props.columns.filter(column => /^[a-z_]\w{0,62}$/i.test(column)))
const operators: DbBrowseFilter['op'][] = ['contains', 'eq', 'is_null', 'is_not_null']
const maxFilters = 8

function add() {
  const first = filterableColumns.value[0]
  if (first && draft.value.length < maxFilters) {
    draft.value.push({ column: first, op: 'contains', value: '' })
  }
}

function open() {
  draft.value = props.filters.map(filter => ({ ...filter }))
  if (!draft.value.length) {
    add()
  }
  visible.value = true
}

function apply() {
  emit('apply', draft.value.filter(filter => filter.op !== 'contains' || filter.value !== '').map(({ column, op, value }) => ({
    column,
    op,
    value: op === 'is_null' || op === 'is_not_null' ? undefined : value,
  })))
  visible.value = false
}
</script>

<template>
  <FaButton variant="outline" size="sm" :disabled="!filterableColumns.length" @click="open">
    <FaIcon name="i-lucide:list-filter" /> {{ $t('common.filter') }}
    <span v-if="filters.length" class="text-xs text-primary tabular-nums">{{ filters.length }}</span>
  </FaButton>
  <FaButton v-if="filters.length" variant="ghost" size="sm" @click="emit('apply', [])">
    {{ $t('dbadmin.filters.clear') }}
  </FaButton>
  <FaModal v-model="visible" :title="$t('dbadmin.filters.title')" :destroy-on-close="true" class="max-w-2xl!">
    <p class="text-xs text-muted-foreground mb-3">
      {{ $t('dbadmin.filters.hint') }}
    </p>
    <div class="space-y-2">
      <div v-for="(filter, index) in draft" :key="index" class="flex flex-wrap gap-2 items-center">
        <YdSelect v-model="filter.column" :options="filterableColumns" button-class="max-w-40" />
        <YdSelect v-model="filter.op" :options="operators.map(value => ({ label: $t(`dbadmin.filters.${value}`), value }))" />
        <FaInput
          v-if="filter.op === 'eq' || filter.op === 'contains'"
          v-model="filter.value" :aria-label="$t('dbadmin.filters.value')" :placeholder="$t('dbadmin.filters.value')"
          class="flex-1 min-w-28" :maxlength="4096" @keyup.enter="apply"
        />
        <FaButton variant="ghost" size="icon-sm" class="ms-auto" :aria-label="$t('common.remove')" @click="draft.splice(index, 1)">
          <FaIcon name="i-lucide:x" />
        </FaButton>
      </div>
    </div>
    <FaButton variant="outline" size="sm" class="mt-3" :disabled="draft.length >= maxFilters" @click="add">
      <FaIcon name="i-lucide:plus" /> {{ $t('dbadmin.filters.add') }}
    </FaButton>
    <template #footer>
      <FaButton variant="outline" @click="visible = false">
        {{ $t('common.cancel') }}
      </FaButton>
      <FaButton :loading="loading" @click="apply">
        {{ $t('common.filter') }}
      </FaButton>
    </template>
  </FaModal>
</template>

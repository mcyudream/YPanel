<script setup lang="ts">
import type { HTMLAttributes, VNode } from 'vue'
import { cn } from '@/utils'

defineOptions({
  name: 'YdTableToolbar',
})

const props = defineProps<{
  class?: HTMLAttributes['class']
}>()

const slots = defineSlots<{
  default?: () => VNode
  actions?: () => VNode
  secondary?: () => VNode
}>()
</script>

<template>
  <div :class="cn('yd-table-toolbar shrink-0 px-3 py-2 border-b border-border/60', props.class)">
    <div class="flex flex-wrap gap-2 min-w-0 items-center">
      <div v-if="slots.default" class="yd-table-filters flex flex-wrap gap-2 min-w-0 items-center empty:hidden">
        <slot />
      </div>
      <div v-if="slots.actions" class="yd-table-actions ms-auto flex flex-wrap gap-2 max-w-full min-w-0 items-center empty:hidden">
        <slot name="actions" />
      </div>
    </div>
    <div v-if="slots.secondary" class="mt-2 flex flex-wrap gap-2 items-center">
      <slot name="secondary" />
    </div>
  </div>
</template>

<style scoped>
.yd-table-toolbar {
  container-type: inline-size;
}

.yd-table-filters {
  flex: 1 1 auto;
}

.yd-table-filters > :deep(*) {
  max-inline-size: 100%;
}

.yd-table-toolbar :deep(input),
.yd-table-toolbar :deep(button) {
  max-inline-size: 100%;
}

@container (width < 37rem) {
  .yd-table-filters {
    flex-basis: 100%;
  }
}
</style>

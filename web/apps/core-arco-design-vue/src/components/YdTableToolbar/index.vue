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
  <div :class="cn('yd-table-toolbar mb-3 shrink-0 border-b border-border/60 pb-3', props.class)">
    <div class="flex flex-wrap gap-2 min-w-0 items-center">
      <div class="flex flex-1 flex-wrap gap-2 min-w-0 items-center">
        <slot />
      </div>
      <div v-if="slots.actions" class="flex shrink-0 flex-wrap gap-2 items-center">
        <slot name="actions" />
      </div>
    </div>
    <div v-if="slots.secondary" class="mt-2 flex flex-wrap gap-2 items-center">
      <slot name="secondary" />
    </div>
  </div>
</template>

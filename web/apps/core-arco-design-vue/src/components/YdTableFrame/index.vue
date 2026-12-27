<script setup lang="ts">
defineOptions({ name: 'YdTableFrame' })

const props = defineProps<{
  scrollKey?: number
}>()

const scrollArea = useTemplateRef<HTMLElement>('scrollArea')

function scrollToStart() {
  if (scrollArea.value) {
    scrollArea.value.scrollTop = 0
  }
}

watch(() => props.scrollKey, scrollToStart)

defineExpose({ scrollToStart })
</script>

<template>
  <div class="yd-table-frame flex flex-1 flex-col min-h-0 min-w-0">
    <slot name="toolbar" />
    <div ref="scrollArea" class="yd-table-scroll overscroll-contain flex-1 min-h-0 min-w-0 overflow-auto" tabindex="0">
      <slot />
    </div>
    <div v-if="$slots.footer" class="yd-table-footer px-3 py-2 border-t bg-card flex shrink-0 flex-wrap gap-x-4 gap-y-2 min-w-0 items-center">
      <slot name="footer" />
    </div>
  </div>
</template>

<style scoped>
.yd-table-frame {
  container-type: inline-size;
}

.yd-table-scroll :deep(table) {
  border-spacing: 0;
  border-collapse: separate;
}

.yd-table-scroll :deep(thead th) {
  position: sticky;
  inset-block-start: 0;
  z-index: 2;
  font-weight: 600;
  color: oklch(var(--muted-foreground));
  background: color-mix(in oklab, oklch(var(--muted)) 75%, oklch(var(--card)));
  border-bottom: 1px solid oklch(var(--border));
}

.yd-table-footer :deep([data-slot="pagination"]) {
  flex: 1 1 auto;
  flex-wrap: wrap;
  gap: 0.375rem 0.75rem;
  justify-content: flex-end;
  width: auto;
  min-width: 0;
}

@container (width < 36rem) {
  .yd-table-footer :deep([data-slot="pagination"]) {
    justify-content: space-between;
  }

  .yd-table-footer :deep([data-slot="pagination-content"]) {
    flex-wrap: wrap;
    justify-content: flex-end;
    margin-inline-start: auto;
  }

  .yd-table-footer :deep([data-slot="pagination-content"] > *) {
    min-width: 1.5rem;
    padding-inline: 0.25rem;
  }
}
</style>

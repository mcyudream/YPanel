<script setup lang="ts">
import { appearanceColor } from '@/utils/appearance'

const props = withDefaults(defineProps<{ label: string, fallback?: string }>(), { fallback: '#2563eb' })
const color = defineModel<string>({ required: true })
const picker = computed(() => appearanceColor.test(color.value) ? color.value : props.fallback)
</script>

<template>
  <div class="flex gap-2 items-center">
    <FaInput :model-value="picker" type="color" class="yd-color-picker shrink-0 size-9!" input-class="p-1 cursor-pointer" :aria-label="label" @update:model-value="color = String($event ?? '')" />
    <FaInput v-model="color" class="min-w-0 w-30!" input-class="font-mono uppercase" :aria-label="`${label} · Hex`" :placeholder="picker.toUpperCase()" maxlength="7" spellcheck="false" />
  </div>
</template>

<style scoped>
.yd-color-picker :deep(input::-webkit-color-swatch-wrapper) {
  padding: 0;
}

.yd-color-picker :deep(input::-webkit-color-swatch),
.yd-color-picker :deep(input::-moz-color-swatch) {
  border: 0;
  border-radius: 4px;
}
</style>

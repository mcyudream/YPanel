<script setup lang="ts">
import type { AppearanceBackground } from '@/api/modules/appearance'
import { appearanceBackdrop } from '@/utils/appearance'

const props = defineProps<{ background: AppearanceBackground, uploadUrl?: string }>()
const backdrop = computed(() => appearanceBackdrop(props.background, props.uploadUrl))
</script>

<template>
  <div class="yd-appearance-backdrop pointer-events-none" :style="{ background: backdrop.color }" aria-hidden="true">
    <img v-if="backdrop.image" :key="backdrop.image" :src="backdrop.image" :style="{ objectFit: backdrop.fit }" class="size-full" alt="" referrerpolicy="no-referrer" @error="($event.currentTarget as HTMLImageElement).hidden = true">
  </div>
</template>

<style scoped>
.yd-appearance-backdrop {
  position: absolute;
  inset: 0;
  overflow: hidden;
  background-color: var(--g-main-area-bg);
}
</style>

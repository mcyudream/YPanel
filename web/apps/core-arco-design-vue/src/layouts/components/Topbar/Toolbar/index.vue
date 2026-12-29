<script setup lang="ts">
import CenterSide from './centerSide.vue'
import EndSide from './endSide.vue'
import StartSide from './startSide.vue'

defineOptions({
  name: 'Toolbar',
})
</script>

<template>
  <div class="yd-classic-toolbar bg-[var(--g-toolbar-bg)] grid grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] h-[var(--g-toolbar-height)] items-center relative">
    <div class="start-side pe-8 ps-2 flex h-full min-w-0 items-center of-hidden">
      <StartSide />
    </div>
    <div class="center-side px-2 flex h-full min-w-0 items-center justify-center">
      <CenterSide />
    </div>
    <div class="px-2 flex h-full min-w-0 items-center justify-end">
      <EndSide />
    </div>
  </div>
</template>

<style scoped>
.start-side {
  mask-image: linear-gradient(to right, #000 0%, #000 calc(100% - 50px), transparent);
}
</style>

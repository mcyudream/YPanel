<script setup lang="ts">
import MenuSearch from './MenuSearch/index.vue'

defineOptions({
  name: 'ToolbarCenterSide',
})

const appSettingsStore = useAppSettingsStore()
</script>

<template>
  <MenuSearch v-if="appSettingsStore.settings.toolbar.menuSearch.enable" />
</template>

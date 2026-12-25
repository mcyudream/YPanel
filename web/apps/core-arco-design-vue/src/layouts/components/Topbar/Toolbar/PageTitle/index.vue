<script setup lang="ts">
defineOptions({
  name: 'ToolbarPageTitle',
})

const route = useRoute()
const { generateTitle } = useAppMenu()

const pageTitle = computed(() => {
  const matched = [...route.matched].reverse().find(item => item.meta?.title)
  return generateTitle(matched?.meta?.title)
})
</script>

<template>
  <div v-if="pageTitle" class="px-2 flex gap-2 min-w-0 items-center">
    <span class="rounded-full bg-primary/70 shrink-0 h-4 w-1" />
    <h1 class="text-base text-foreground font-semibold min-w-0 truncate md:text-lg" :title="pageTitle">
      {{ pageTitle }}
    </h1>
  </div>
</template>

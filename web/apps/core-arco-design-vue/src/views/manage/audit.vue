<script setup lang="ts">
import type { LoginLogItem } from '@/api/modules/user'
import apiUser from '@/api/modules/user'

defineOptions({
  name: 'ManageAudit',
})

const logs = ref<LoginLogItem[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = 20
const loading = ref(false)

async function load() {
  loading.value = true
  try {
    const res = await apiUser.loginLogs(page.value, pageSize)
    logs.value = res.items
    total.value = res.total
  }
  finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="yd-page-fill">
    <YdTablePage>
      <YdTableToolbar>
        <template #actions>
          <FaButton variant="outline" size="icon-sm" :title="$t('common.refresh')" @click="load()">
            <FaIcon name="i-lucide:refresh-cw" class="text-sm" :class="loading ? 'animate-spin' : ''" />
          </FaButton>
        </template>
      </YdTableToolbar>
      <YdTableFrame :scroll-key="page">
        <table class="text-sm min-w-160 w-full">
          <thead class="text-xs text-muted-foreground text-left bg-muted/50">
            <tr>
              <th class="px-3 py-2">
                {{ $t('common.time') }}
              </th>
              <th class="px-3 py-2">
                {{ $t('manage.audit.username') }}
              </th>
              <th class="px-3 py-2">
                {{ $t('manage.audit.result') }}
              </th>
              <th class="px-3 py-2 hidden md:table-cell">
                IP
              </th>
              <th class="px-3 py-2 hidden lg:table-cell">
                User-Agent
              </th>
              <th class="px-3 py-2">
                {{ $t('manage.audit.message') }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="loading && !logs.length">
              <td colspan="6" class="text-muted-foreground px-3 py-10 text-center">
                {{ $t('common.loading') }}
              </td>
            </tr>
            <tr v-else-if="!logs.length">
              <td colspan="6" class="text-muted-foreground px-3 py-10 text-center">
                {{ $t('manage.audit.empty') }}
              </td>
            </tr>
            <tr v-for="l in logs" :key="l.id" class="border-t transition-colors hover:bg-accent/30">
              <td class="text-xs text-muted-foreground px-3 py-2 tabular-nums">
                {{ new Date(l.createdAt).toLocaleString('zh-CN', { hour12: false }) }}
              </td>
              <td class="text-[13px] font-mono px-3 py-2">
                {{ l.username }}
              </td>
              <td class="px-3 py-2">
                <span
                  class="text-xs px-2 py-0.5 rounded-full"
                  :class="l.success ? 'bg-emerald-500/10 text-emerald-600' : 'bg-red-500/10 text-red-600'"
                >
                  {{ l.success ? $t('common.success') : $t('common.failed') }}
                </span>
              </td>
              <td class="text-xs text-muted-foreground font-mono px-3 py-2 hidden md:table-cell">
                {{ l.ip }}
              </td>
              <td class="text-xs text-muted-foreground px-3 py-2 max-w-64 hidden truncate lg:table-cell" :title="l.userAgent">
                {{ l.userAgent }}
              </td>
              <td class="text-xs text-muted-foreground px-3 py-2">
                {{ l.message }}
              </td>
            </tr>
          </tbody>
        </table>
        <template #footer>
          <div class="ms-auto">
            <div class="text-sm text-muted-foreground flex gap-2 items-center">
              <FaButton variant="outline" size="sm" :disabled="page <= 1" @click="page--; load()">
                {{ $t('manage.audit.prev') }}
              </FaButton>
              <span>{{ $t('manage.audit.pageInfo', { page, pages: Math.max(1, Math.ceil(total / pageSize)), total }) }}</span>
              <FaButton variant="outline" size="sm" :disabled="page >= Math.ceil(total / pageSize)" @click="page++; load()">
                {{ $t('manage.audit.next') }}
              </FaButton>
            </div>
          </div>
        </template>
      </YdTableFrame>
    </YdTablePage>
  </div>
</template>

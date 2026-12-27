<script setup lang="ts">
import type { DockerNetwork } from '@/api/modules/dockerext'
import { dockerExtApi } from '@/api/modules/dockerext'
import { i18n } from '@/locales'

// 网络管理（自 Docker 管理页迁入，M23）。
const toast = useFaToast()

const networks = ref<DockerNetwork[]>([])
const loading = ref(false)

// ---- 分页 ----
const page = ref(1)
const size = ref(20)
const paged = computed(() => networks.value.slice((page.value - 1) * size.value, page.value * size.value))

async function load() {
  loading.value = true
  try {
    networks.value = await dockerExtApi.networks()
  }
  catch (e: any) {
    toast.error(i18n.global.t('container.networks.loadFailed'), { description: e?.message })
  }
  finally {
    loading.value = false
  }
}

onMounted(load)

const visible = ref(false)
const form = ref({ name: '', driver: 'bridge' })

async function doCreate() {
  try {
    await dockerExtApi.createNetwork(form.value.name, form.value.driver)
    toast.success(i18n.global.t('container.networks.created'))
    visible.value = false
    await load()
  }
  catch (e: any) {
    toast.error(i18n.global.t('container.common.createFailed'), { description: e?.message })
  }
}

function remove(n: DockerNetwork) {
  const modal = useFaModal()
  modal.confirm({
    title: i18n.global.t('container.networks.deleteTitle'),
    content: i18n.global.t('container.networks.deleteConfirm', { name: n.name }),
    onConfirm: async () => {
      try {
        await dockerExtApi.removeNetwork(n.name)
        toast.success(i18n.global.t('container.common.deletedDone'))
        await load()
      }
      catch (e: any) {
        toast.error(i18n.global.t('container.common.deleteFailed'), { description: e?.message })
      }
    },
  })
}
</script>

<template>
  <div class="yd-page-fill">
    <YdTablePage>
      <YdTableToolbar>
        <YdDockerNodeSelect />
        <template #actions>
          <FaButton size="sm" @click="visible = true">
            <FaIcon name="i-lucide:plus" class="mr-1" /> {{ $t('container.networks.create') }}
          </FaButton>
          <FaButton variant="outline" size="icon-sm" :title="$t('common.refresh')" @click="load()">
            <FaIcon name="i-lucide:refresh-cw" class="text-sm" :class="loading ? 'animate-spin' : ''" />
          </FaButton>
        </template>
      </YdTableToolbar>
      <YdTableFrame :scroll-key="page">
        <table class="text-sm w-full">
          <thead class="text-xs text-muted-foreground text-left bg-muted/50">
            <tr>
              <th class="px-3 py-2">
                {{ $t('common.name') }}
              </th>
              <th class="px-3 py-2">
                {{ $t('container.common.driver') }}
              </th>
              <th class="px-3 py-2 hidden md:table-cell">
                {{ $t('container.networks.subnet') }}
              </th>
              <th class="px-3 py-2 hidden lg:table-cell">
                ID
              </th>
              <th class="px-3 py-2 text-right">
                {{ $t('common.operation') }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="loading && !networks.length">
              <td colspan="5" class="text-muted-foreground px-3 py-10 text-center">
                {{ $t('common.loading') }}
              </td>
            </tr>
            <tr v-for="n in paged" :key="n.id" class="border-t transition-colors hover:bg-accent/30">
              <td class="px-3 py-1.5">
                <div class="flex gap-2 items-center">
                  <FaIcon name="i-lucide:network" class="text-sm text-primary opacity-60" />
                  <span class="text-[13px] font-mono">{{ n.name }}</span>
                </div>
              </td>
              <td class="text-xs px-3 py-1.5">
                {{ n.driver }}
              </td>
              <td class="text-xs text-muted-foreground font-mono px-3 py-1.5 hidden md:table-cell">
                {{ n.subnet || '—' }}
              </td>
              <td class="text-xs text-muted-foreground font-mono px-3 py-1.5 hidden lg:table-cell">
                {{ n.id.slice(0, 12) }}
              </td>
              <td class="px-3 py-1.5 text-right">
                <FaButton
                  variant="outline" size="sm"
                  :disabled="n.name === 'bridge' || n.name === 'host' || n.name === 'none'"
                  @click="remove(n)"
                >
                  {{ $t('common.delete') }}
                </FaButton>
              </td>
            </tr>
          </tbody>
        </table>
        <template #footer>
          <FaPagination v-model:page="page" v-model:size="size" :total="networks.length" />
        </template>
      </YdTableFrame>
    </YdTablePage>

    <FaModal v-model="visible" :title="$t('container.networks.create')" :destroy-on-close="true">
      <div class="flex flex-col gap-3">
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('common.name') }}</span>
          <FaInput v-model="form.name" :placeholder="$t('container.networks.namePlaceholder')" class="flex-1" />
        </div>
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('container.common.driver') }}</span>
          <YdSelect v-model="form.driver" button-class="flex-1" :options="['bridge', 'host', 'overlay']" />
        </div>
      </div>
      <template #footer>
        <FaButton variant="outline" @click="visible = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton @click="doCreate">
          {{ $t('common.create') }}
        </FaButton>
      </template>
    </FaModal>
  </div>
</template>

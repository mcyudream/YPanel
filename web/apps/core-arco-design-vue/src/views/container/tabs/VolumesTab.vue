<script setup lang="ts">
import type { DockerVolume } from '@/api/modules/dockerext'
import { dockerExtApi } from '@/api/modules/dockerext'
import { i18n } from '@/locales'

// 卷管理（自 Docker 管理页迁入，M23）。
const toast = useFaToast()

const volumes = ref<DockerVolume[]>([])
const loading = ref(false)

// ---- 分页 ----
const page = ref(1)
const size = ref(20)
const paged = computed(() => volumes.value.slice((page.value - 1) * size.value, page.value * size.value))

async function load() {
  loading.value = true
  try {
    volumes.value = await dockerExtApi.volumes()
  }
  catch (e: any) {
    toast.error(i18n.global.t('container.volumes.loadFailed'), { description: e?.message })
  }
  finally {
    loading.value = false
  }
}

onMounted(load)

const visible = ref(false)
const volName = ref('')

async function doCreate() {
  try {
    await dockerExtApi.createVolume(volName.value)
    toast.success(i18n.global.t('container.volumes.created'))
    visible.value = false
    await load()
  }
  catch (e: any) {
    toast.error(i18n.global.t('container.common.createFailed'), { description: e?.message })
  }
}

function remove(v: DockerVolume) {
  const modal = useFaModal()
  modal.confirm({
    title: i18n.global.t('container.volumes.deleteTitle'),
    content: i18n.global.t('container.volumes.deleteConfirm', { name: v.name }),
    onConfirm: async () => {
      try {
        await dockerExtApi.removeVolume(v.name)
        toast.success(i18n.global.t('container.common.deletedDone'))
        await load()
      }
      catch (e: any) {
        toast.error(i18n.global.t('container.common.deleteFailed'), { description: e?.message })
      }
    },
  })
}

async function prune() {
  try {
    const out = await dockerExtApi.pruneVolumes()
    toast.success(out)
    await load()
  }
  catch (e: any) {
    toast.error(i18n.global.t('container.common.pruneFailed'), { description: e?.message })
  }
}
</script>

<template>
  <div class="yd-page-fill">
    <YdTablePage>
      <YdTableToolbar>
        <YdDockerNodeSelect />
        <template #actions>
          <FaButton variant="outline" size="sm" @click="prune">
            {{ $t('container.volumes.pruneUnused') }}
          </FaButton>
          <FaButton v-auth="['docker:write']" size="sm" @click="visible = true">
            <FaIcon name="i-lucide:plus" class="mr-1" /> {{ $t('container.volumes.create') }}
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
                {{ $t('container.volumes.nameCol') }}
              </th>
              <th class="px-3 py-2">
                {{ $t('container.common.driver') }}
              </th>
              <th class="px-3 py-2 hidden md:table-cell">
                {{ $t('container.volumes.mountpoint') }}
              </th>
              <th class="px-3 py-2 text-right">
                {{ $t('common.operation') }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="loading && !volumes.length">
              <td colspan="4" class="text-muted-foreground px-3 py-10 text-center">
                {{ $t('common.loading') }}
              </td>
            </tr>
            <tr v-for="v in paged" :key="v.name" class="border-t transition-colors hover:bg-accent/30">
              <td class="px-3 py-1.5">
                <div class="flex gap-2 items-center">
                  <FaIcon name="i-lucide:hard-drive" class="text-sm text-primary opacity-60" />
                  <span class="text-[13px] font-mono">{{ v.name }}</span>
                </div>
              </td>
              <td class="text-xs text-muted-foreground px-3 py-1.5">
                {{ v.driver }}
              </td>
              <td class="text-xs text-muted-foreground font-mono px-3 py-1.5 max-w-96 hidden truncate md:table-cell" :title="v.mountpoint">
                {{ v.mountpoint }}
              </td>
              <td class="px-3 py-1.5 text-right">
                <FaButton variant="outline" size="sm" @click="remove(v)">
                  {{ $t('common.delete') }}
                </FaButton>
              </td>
            </tr>
          </tbody>
        </table>
        <template #footer>
          <FaPagination v-model:page="page" v-model:size="size" :total="volumes.length" />
        </template>
      </YdTableFrame>
    </YdTablePage>

    <FaModal v-model="visible" :title="$t('container.volumes.create')" :destroy-on-close="true">
      <div class="flex gap-3 items-center">
        <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('container.volumes.nameCol') }}</span>
        <FaInput v-model="volName" :placeholder="$t('container.volumes.namePlaceholder')" class="flex-1" @keyup.enter="doCreate" />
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

<script setup lang="ts">
import dbApi from '@/api/modules/database'
import apiDBA from '@/api/modules/dbadmin'
import { i18n } from '@/locales'
import { useDbConfirmation } from '../composables/useDbConfirmation'

const props = defineProps<{ instanceId: number, db: string }>()
const emit = defineEmits<{ bucketChange: [name: string] }>()
const { auth } = useAppAuth()
const toast = useFaToast()
const confirm = useDbConfirmation()
const prefix = ref('')
const objects = ref<{ key: string, size: number, lastModified?: string, isDir: boolean }[]>([])
const loading = ref(false)
const loadFailed = ref(false)
const hasMore = ref(false)
const uploading = ref(false)
const fileInput = useTemplateRef<HTMLInputElement>('fileInput')
let objectRequest = 0

const crumbs = computed(() => {
  const list = [{ name: props.db, prefix: '' }]
  let path = ''
  for (const name of prefix.value.split('/').slice(0, -1)) {
    path += `${name}/`
    list.push({ name: name || '/', prefix: path })
  }
  return list
})

async function loadObjects(append = false) {
  const request = ++objectRequest
  const bucket = props.db
  const path = prefix.value
  const startAfter = append ? objects.value.at(-1)?.key : undefined
  loading.value = !!bucket
  loadFailed.value = false
  if (!bucket) {
    return
  }
  try {
    const result = await apiDBA.s3Objects(props.instanceId, bucket, path, startAfter)
    if (request === objectRequest && props.db === bucket && prefix.value === path) {
      const previous = append ? objects.value : []
      const known = new Set(previous.map(item => item.key))
      const next = (result.objects ?? []).filter(item => !known.has(item.key))
      objects.value = [...previous, ...next]
      hasMore.value = result.truncated && next.length > 0
    }
  }
  catch {
    if (request === objectRequest) {
      loadFailed.value = true
    }
  }
  finally {
    if (request === objectRequest) {
      loading.value = false
    }
  }
}

watch(() => props.db, () => {
  prefix.value = ''
}, { flush: 'sync' })
watch([() => props.db, prefix], () => {
  objects.value = []
  hasMore.value = false
  loadObjects()
}, { immediate: true })
onBeforeUnmount(() => {
  objectRequest++
})

function fmtSize(bytes: number) {
  if (bytes < 1024) {
    return `${bytes} B`
  }
  if (bytes < 1024 ** 2) {
    return `${(bytes / 1024).toFixed(1)} KB`
  }
  if (bytes < 1024 ** 3) {
    return `${(bytes / 1024 ** 2).toFixed(1)} MB`
  }
  return `${(bytes / 1024 ** 3).toFixed(2)} GB`
}

async function downloadObject(key: string) {
  try {
    await apiDBA.s3ObjectDownload(props.instanceId, props.db, key)
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.s3.downloadFailed'), { description: e?.message })
  }
}

async function deleteObject(key: string) {
  const bucket = props.db
  const ok = await confirm({ danger: true, title: i18n.global.t('dbadmin.s3.deleteObject'), content: i18n.global.t('dbadmin.s3.deleteObjectConfirm', { bucket, key }) })
  if (!ok) {
    return
  }
  try {
    await apiDBA.s3ObjectDelete(props.instanceId, bucket, key)
    toast.success(i18n.global.t('dbadmin.common.deleted'))
    if (bucket === props.db) {
      await loadObjects()
    }
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.common.deleteFailed'), { description: e?.message })
  }
}

async function onFileChosen(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  const bucket = props.db
  input.value = ''
  if (!file || !bucket || uploading.value) {
    return
  }
  uploading.value = true
  try {
    await apiDBA.s3ObjectUpload(props.instanceId, bucket, prefix.value + file.name, file)
    toast.success(i18n.global.t('dbadmin.s3.uploaded', { name: file.name }))
    if (bucket === props.db) {
      await loadObjects()
    }
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.s3.uploadFailed'), { description: e?.message })
  }
  finally {
    uploading.value = false
  }
}

const createBucketOpen = ref(false)
const newBucket = ref('')
const creatingBucket = ref(false)

async function createBucket() {
  const name = newBucket.value.trim()
  if (!name || creatingBucket.value) {
    return
  }
  creatingBucket.value = true
  try {
    await dbApi.createDatabase(props.instanceId, name)
    toast.success(i18n.global.t('dbadmin.s3.bucketCreated'))
    createBucketOpen.value = false
    emit('bucketChange', name)
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.common.createFailed'), { description: e?.message })
  }
  finally {
    creatingBucket.value = false
  }
}

async function deleteBucket() {
  const name = props.db
  const ok = await confirm({ danger: true, title: i18n.global.t('dbadmin.s3.deleteBucket'), content: i18n.global.t('dbadmin.s3.deleteBucketConfirm', { name }) })
  if (!ok) {
    return
  }
  try {
    await dbApi.dropDatabase(props.instanceId, name)
    toast.success(i18n.global.t('dbadmin.common.deleted'))
    emit('bucketChange', '')
  }
  catch (e: any) {
    toast.error(i18n.global.t('dbadmin.common.deleteFailed'), { description: e?.message })
  }
}
</script>

<template>
  <div class="flex flex-1 flex-col min-h-0 min-w-0 overflow-auto">
    <YdTableToolbar>
      <template #actions>
        <FaButton v-if="auth('db:write')" variant="outline" size="sm" @click="newBucket = ''; createBucketOpen = true">
          <FaIcon name="i-lucide:plus" /> {{ $t('dbadmin.s3.createBucket') }}
        </FaButton>
        <FaButton v-if="db && auth('db:write')" variant="ghost" size="sm" class="text-destructive!" @click="deleteBucket">
          {{ $t('dbadmin.s3.deleteBucket') }}
        </FaButton>
        <div v-if="db" class="ml-auto flex flex-wrap gap-2 items-center">
          <FaButton variant="outline" size="icon-sm" :title="$t('common.refresh')" :aria-label="$t('common.refresh')" :loading="loading" @click="loadObjects()">
            <FaIcon v-if="!loading" name="i-lucide:refresh-cw" />
          </FaButton>
          <input ref="fileInput" type="file" class="hidden" @change="onFileChosen">
          <FaButton size="sm" :loading="uploading" @click="fileInput?.click()">
            <FaIcon name="i-lucide:upload" /> {{ $t('dbadmin.s3.uploadObject') }}
          </FaButton>
        </div>
      </template>
    </YdTableToolbar>

    <nav v-if="db" class="text-xs text-muted-foreground px-2 border-b flex shrink-0 flex-wrap gap-1 min-w-0 items-center" :aria-label="$t('dbadmin.s3.objectPath')">
      <template v-for="(crumb, i) in crumbs" :key="crumb.prefix">
        <FaIcon v-if="i" name="i-lucide:chevron-right" class="shrink-0 size-3" />
        <FaButton variant="ghost" size="sm" class="text-xs px-2 max-w-full" :aria-current="i === crumbs.length - 1 ? 'location' : undefined" :title="crumb.name" @click="prefix = crumb.prefix">
          <span class="min-w-0 truncate">{{ crumb.name }}</span>
        </FaButton>
      </template>
    </nav>

    <YdTableFrame class="min-h-20" :aria-busy="loading">
      <p v-if="!objects.length" class="text-sm text-muted-foreground p-6 text-center" role="status">
        {{ $t(!db ? 'dbadmin.s3.selectBucket' : loading ? 'common.loading' : loadFailed ? 'dbadmin.s3.loadFailed' : 'dbadmin.s3.empty') }}
      </p>
      <table v-else class="text-sm w-full">
        <thead class="text-xs text-left">
          <tr>
            <th class="px-3 py-2">
              {{ $t('common.name') }}
            </th>
            <th class="px-3 py-2">
              {{ $t('common.size') }}
            </th>
            <th class="px-3 py-2 hidden md:table-cell">
              {{ $t('common.time') }}
            </th>
            <th class="px-3 py-2 text-right">
              {{ $t('common.operation') }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="obj in objects" :key="obj.key" class="border-t hover:bg-accent/30">
            <td class="px-3 py-2">
              <FaButton v-if="obj.isDir" variant="link" size="sm" class="px-0 text-left h-auto max-w-full" @click="prefix = obj.key">
                <FaIcon name="i-lucide:folder" /> <span class="text-xs font-mono whitespace-normal break-all">{{ obj.key.slice(prefix.length) }}</span>
              </FaButton>
              <span v-else class="text-xs font-mono break-all">{{ obj.key.slice(prefix.length) }}</span>
            </td>
            <td class="text-xs text-muted-foreground px-3 py-2 whitespace-nowrap">
              {{ obj.isDir ? '—' : fmtSize(obj.size) }}
            </td>
            <td class="text-xs text-muted-foreground px-3 py-2 hidden whitespace-nowrap md:table-cell">
              {{ obj.lastModified ? new Date(obj.lastModified).toLocaleString() : '—' }}
            </td>
            <td class="px-2 py-2 text-right">
              <div v-if="!obj.isDir" class="inline-flex gap-1">
                <FaButton variant="ghost" size="icon-sm" :title="$t('common.download')" :aria-label="$t('common.download')" @click="downloadObject(obj.key)">
                  <FaIcon name="i-lucide:download" />
                </FaButton>
                <FaButton variant="ghost" size="icon-sm" class="text-destructive!" :title="$t('common.delete')" :aria-label="$t('common.delete')" @click="deleteObject(obj.key)">
                  <FaIcon name="i-lucide:trash-2" />
                </FaButton>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
      <template v-if="objects.length && (hasMore || loadFailed)" #footer>
        <p v-if="loadFailed" class="text-xs text-destructive" role="alert">
          {{ $t('dbadmin.s3.loadFailed') }}
        </p>
        <FaButton v-if="hasMore" class="ml-auto" size="sm" variant="outline" :loading="loading" @click="loadObjects(true)">
          {{ $t('dbadmin.s3.loadMore') }}
        </FaButton>
      </template>
    </YdTableFrame>

    <FaModal v-model="createBucketOpen" :title="$t('dbadmin.s3.createBucket')" class="max-w-lg!">
      <label class="text-sm flex flex-col gap-2">
        <span>{{ $t('dbadmin.s3.bucketName') }}</span>
        <FaInput v-model="newBucket" class="w-full" placeholder="my-app-bucket" @keyup.enter="createBucket" />
      </label>
      <template #footer>
        <FaButton variant="outline" @click="createBucketOpen = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton :disabled="!newBucket.trim()" :loading="creatingBucket" @click="createBucket">
          {{ $t('common.create') }}
        </FaButton>
      </template>
    </FaModal>
  </div>
</template>

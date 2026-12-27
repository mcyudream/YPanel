import type { ResourcePath } from './useDbResourceTree'
import { resourceKey } from './useDbResourceTree'

const MAX_RECENT = 6

function readRecent(key: string): ResourcePath[] | undefined {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(key) ?? '[]')
    if (!Array.isArray(value)) {
      return []
    }
    const paths = new Map<string, ResourcePath>()
    for (const item of value.slice(0, MAX_RECENT)) {
      if (item && Number.isSafeInteger(item.instanceId) && item.instanceId > 0
        && typeof item.db === 'string' && item.db && typeof item.schema === 'string' && typeof item.table === 'string') {
        const path: ResourcePath = { instanceId: item.instanceId, db: item.db, schema: item.schema, table: item.table }
        paths.set(resourceKey(path), path)
      }
    }
    return [...paths.values()]
  }
  catch {
    return undefined
  }
}

export function useRecentDbResources() {
  const account = useAppAccountStore()
  const key = computed(() => account.userId > 0 ? `ypanel.dbadmin.recent-resources.v1.${account.userId}` : '')
  const recent = ref<ResourcePath[]>([])
  let writable = true

  watch(key, (value) => {
    writable = true
    recent.value = (value && readRecent(value)) || []
  }, { immediate: true, flush: 'sync' })

  function save(paths: ResourcePath[]) {
    recent.value = paths
    if (key.value) {
      try {
        localStorage.setItem(key.value, JSON.stringify(paths))
      }
      catch {
        writable = false
      }
    }
  }

  function record({ instanceId, db, schema, table }: ResourcePath) {
    if (!db || (schema && !table)) {
      return
    }
    const path = { instanceId, db, schema, table }
    const pathKey = resourceKey(path)
    const stored = key.value && writable ? readRecent(key.value) : undefined
    save([path, ...(stored ?? recent.value).filter(item => resourceKey(item) !== pathKey)].slice(0, MAX_RECENT))
  }

  return { recent, record, clear: () => save([]) }
}

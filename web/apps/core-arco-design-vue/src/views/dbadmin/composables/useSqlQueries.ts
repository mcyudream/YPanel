import type { DbQueryResult } from '@/api/modules/dbadmin'
import { useLocalStorage } from '@vueuse/core'
import apiDBA from '@/api/modules/dbadmin'
import { i18n } from '@/locales'
import { useDbConfirmation } from './useDbConfirmation'
import { useQueryHistory } from './useQueryHistory'

interface QueryTab {
  id: number
  sql: string
  result?: DbQueryResult
  error?: string
  cancelled?: boolean
  controller?: AbortController
}

export function useSqlQueries(instanceId: number, database: string) {
  const confirm = useDbConfirmation()
  const history = useQueryHistory(() => instanceId)
  const account = useAppAccountStore()
  const key = `ypanel.dbadmin.saved.${JSON.stringify([account.account, instanceId, database])}`
  const saved = useLocalStorage<{ name: string, sql: string }[]>(key, [])
  const maxTabs = 6
  let tabId = 1
  const tabs = ref<QueryTab[]>([{ id: tabId, sql: '' }])
  const activeId = ref(tabId)
  const active = computed(() => tabs.value.find(tab => tab.id === activeId.value) ?? tabs.value[0]!)

  function addTab(sql = '') {
    if (tabs.value.length >= maxTabs) {
      return
    }
    activeId.value = ++tabId
    tabs.value.push({ id: activeId.value, sql })
  }

  async function closeTab(tab: QueryTab) {
    if (tab.sql.trim() && !await confirm({
      title: i18n.global.t('dbadmin.workbench.closeTab'),
      content: i18n.global.t('dbadmin.workbench.closeTabConfirm', { n: tab.id }),
    })) {
      return
    }
    const index = tabs.value.indexOf(tab)
    tab.controller?.abort()
    tabs.value.splice(index, 1)
    if (tabs.value.length === 0) {
      addTab()
    }
    else if (activeId.value === tab.id) {
      activeId.value = tabs.value[Math.min(index, tabs.value.length - 1)]!.id
    }
  }

  async function run(sql: string) {
    const tab = active.value
    if (tab.controller || !sql || !database) {
      return
    }
    const controller = new AbortController()
    tab.controller = controller
    tab.error = undefined
    tab.cancelled = false
    try {
      const result = await apiDBA.query(instanceId, database, sql, 500, controller.signal)
      if (!controller.signal.aborted) {
        tab.result = result
        history.push(sql, database)
      }
    }
    catch (error: any) {
      if (!controller.signal.aborted) {
        tab.error = error?.message || i18n.global.t('dbadmin.common.queryFailed')
      }
    }
    finally {
      if (tab.controller === controller) {
        tab.controller = undefined
      }
    }
  }

  function cancel() {
    const tab = active.value
    tab.controller?.abort()
    tab.controller = undefined
    tab.cancelled = true
  }

  onBeforeUnmount(() => {
    for (const tab of tabs.value) {
      tab.controller?.abort()
    }
  })

  const recent = computed(() => history.list.value.filter(item => !item.db || item.db === database))

  function saveQuery(name: string, sql: string) {
    saved.value = [{ name, sql }, ...saved.value.filter(item => item.name !== name)].slice(0, 50)
  }

  function removeSaved(name: string) {
    saved.value = saved.value.filter(item => item.name !== name)
  }

  return { tabs, activeId, active, maxTabs, addTab, closeTab, run, cancel, saved, recent, saveQuery, removeSaved, clearHistory: () => history.clear(database) }
}

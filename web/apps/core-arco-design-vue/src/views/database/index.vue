<script setup lang="ts">
import type { WindowInstance } from '@yudream/yudream-webos-core'
import type { DbBackup, DbDatabase, DbExecEnvStatus, DbInstance, DbKV, DbUser, MigratePreview } from '@/api/modules/database'
import type { StorageAccount } from '@/api/modules/storage'
import apiDb, { dbTuningApi } from '@/api/modules/database'
import { storageApi } from '@/api/modules/storage'
import { storeApi } from '@/api/modules/store'
import YdDangerDelete from '@/components/YdDangerDelete/index.vue'
import YdOwnerDialog from '@/components/YdOwnerDialog/index.vue'
import { useTaskJob } from '@/composables/useTaskJob'
import { i18n } from '@/locales'
import { useYwEmbed } from '@/views/desktop/embed'

defineOptions({
  name: 'DatabaseIndex',
})

const props = defineProps<{ win?: WindowInstance }>()
const route = useRoute()
const appAccountStore = useAppAccountStore()
const router = useRouter()
const embed = useYwEmbed()
const { auth } = useAppAuth()
const canWrite = computed(() => auth('db:write'))
const canOpenWorkbench = computed(() => auth('plugin.db-admin:use'))
const pageRoot = useTemplateRef<HTMLElement>('pageRoot')
const focusedInstance = computed(() => {
  const value = embed ? props.win?.launchOptions?.instance : route.query.instance
  return typeof value === 'number' || typeof value === 'string' ? Number(value) : 0
})

const instances = ref<DbInstance[]>([])

// ---- M54-P3 属主分配 ----
const ownerVisible = ref(false)
const ownerTarget = ref<DbInstance | null>(null)

function openOwner(inst: DbInstance) {
  ownerTarget.value = inst
  ownerVisible.value = true
}

async function doSetOwner(uid: number) {
  if (!ownerTarget.value) {
    return
  }
  try {
    await apiDb.setOwner(ownerTarget.value.id, uid)
    useFaToast().success(i18n.global.t('common.owner.saved'))
    load()
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('common.owner.saveFailed'), { description: e?.message })
  }
}
const loading = ref(false)
const loadFailed = ref(false)
let listRequest = 0
let timer: ReturnType<typeof setInterval> | null = null
const manageVisible = ref(false)
const instanceFilter = ref<string>()
const typeFilter = ref('all')
const statusFilter = ref('all')
// 实例抽屉挂在页面外。抽屉打开时，子弹窗和遮罩使用同一挂载层。
const windowModalContainer = inject<Ref<string | HTMLElement | undefined>>('fa:modal-container')
provide('fa:modal-container', computed(() => manageVisible.value ? undefined : windowModalContainer?.value))

// ---- 管理面板 ----
const active = ref<DbInstance | null>(null)
const tab = ref<'databases' | 'users' | 'tuning' | 'backups'>('databases')
const panelLoading = ref(false)
const panelLoadFailed = ref(false)
const databases = ref<DbDatabase[]>([])
const users = ref<DbUser[]>([])
const backups = ref<DbBackup[]>([])
const activeId = computed(() => active.value?.id)
let panelRequest = 0

// ---- M39：MySQL 调优（参数/状态/慢查询）+ 授权矩阵 ----
const tuningVars = ref<DbKV[]>([])
const tuningFilter = ref('')
const tuningStatus = ref<Record<string, number>>({})
const varEditing = ref('')
const varEditVal = ref('')

const isMysql = computed(() => active.value?.type === 'mysql')
const supportsAccountAndBackup = computed(() => active.value?.type !== 'neo4j' && active.value?.type !== 's3')

const manageTabs = computed(() => [
  { label: i18n.global.t('database.tabs.databases'), value: 'databases' },
  ...(active.value?.type === 's3' ? [] : [{ label: i18n.global.t('database.tabs.users'), value: 'users' }]),
  ...(isMysql.value ? [{ label: i18n.global.t('database.tabs.tuning'), value: 'tuning' }] : []),
  ...(supportsAccountAndBackup.value ? [{ label: i18n.global.t('database.tabs.backups'), value: 'backups' }] : []),
])

const TYPE_META: Record<string, { label: string, icon: string, color: string }> = {
  mysql: { label: 'MySQL', icon: 'database', color: '#00758f' },
  postgres: { label: 'PostgreSQL', icon: 'database-zap', color: '#336791' },
  redis: { label: 'Redis', icon: 'database-backup', color: '#dc382d' },
  mongo: { label: 'MongoDB', icon: 'database-zap', color: '#47a248' },
  neo4j: { label: 'Neo4j', icon: 'network', color: '#168ac6' },
  s3: { label: 'S3', icon: 'hard-drive', color: '#b87516' },
}
const formTypes = ['mysql', 'postgres', 'redis', 'mongo'].map(value => ({ label: TYPE_META[value].label, value }))

async function load() {
  const request = ++listRequest
  loading.value = true
  try {
    const next = await apiDb.list()
    if (request !== listRequest) {
      return
    }
    loadFailed.value = false
    instances.value = next
    if (active.value) {
      const fresh = next.find(inst => inst.id === active.value?.id)
      active.value = fresh ?? null
      if (!fresh) {
        manageVisible.value = false
      }
    }
  }
  catch {
    if (request === listRequest) {
      loadFailed.value = true
    }
  }
  finally {
    if (request === listRequest) {
      loading.value = false
    }
  }
}

// ---- 创建 ----
const createVisible = ref(false)
const createForm = ref({ name: '', type: 'mysql', port: 0, password: '' })
const creating = ref(false)

function openCreate() {
  createForm.value = { name: '', type: 'mysql', port: 0, password: '' }
  createVisible.value = true
}

async function doCreate() {
  creating.value = true
  try {
    await apiDb.create(createForm.value)
    useFaToast().success(i18n.global.t('database.toast.creating'))
    createVisible.value = false
    await load()
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('database.toast.createFailed'), { description: e?.message })
  }
  finally {
    creating.value = false
  }
}

// 危险删除（选项 + 名称确认）；商店接管来源可反向级联卸载商店应用
const delVisible = ref(false)
const delTarget = ref<DbInstance | null>(null)
const deleting = ref(false)
const delIsStore = computed(() => delTarget.value?.origin === 'container' && (delTarget.value?.composeProject || '').startsWith('app-'))
const DEL_OPTS = computed(() => {
  const t = delTarget.value
  if (!t || t.origin === 'external') {
    return []
  }
  const opts = [
    { key: 'data', label: i18n.global.t('database.del.optData'), desc: i18n.global.t('database.del.optDataDesc') },
    { key: 'backups', label: i18n.global.t('database.del.optBackups'), desc: i18n.global.t('database.del.optBackupsDesc') },
  ]
  if (delIsStore.value) {
    opts.push({ key: 'uninstallApp', label: i18n.global.t('database.del.optUninstall'), desc: i18n.global.t('database.del.optUninstallDesc') + (t.origin === 'container' ? i18n.global.t('database.del.optUninstallDescExtra') : '') })
  }
  return opts
})

function remove(inst: DbInstance) {
  delTarget.value = inst
  delVisible.value = true
}

async function doDelete(checked: Record<string, boolean>) {
  if (!delTarget.value) {
    return
  }
  deleting.value = true
  try {
    await apiDb.remove(delTarget.value.id, !!checked.data, !!checked.backups)
    if (checked.uninstallApp && delIsStore.value) {
      await storeApi.uninstall(delTarget.value.composeProject, { purgeData: !!checked.data })
      useFaToast().success(i18n.global.t('database.toast.deletedWithApp'))
    }
    else {
      useFaToast().success(delTarget.value.origin === 'external' ? i18n.global.t('database.toast.adoptReleased') : i18n.global.t('database.toast.deleted'))
    }
    delVisible.value = false
    await load()
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('database.toast.deleteFailed'), { description: e?.message })
  }
  finally {
    deleting.value = false
  }
}

async function toggleRun(inst: DbInstance) {
  if (inst.origin === 'external') {
    useFaToast().info(i18n.global.t('database.toast.externalManaged'))
    return
  }
  try {
    if (inst.running) {
      await apiDb.stop(inst.id)
      useFaToast().success(i18n.global.t('database.stopped'))
    }
    else {
      await apiDb.start(inst.id)
      useFaToast().success(i18n.global.t('database.started'))
    }
    await load()
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('database.toast.operationFailed'), { description: e?.message })
  }
}

// ---- 接入外部实例 ----
const adopting = ref('')

async function doAdopt(inst: DbInstance) {
  adopting.value = inst.composeProject
  try {
    await apiDb.adopt(inst.composeProject)
    useFaToast().success(i18n.global.t('database.toast.adopted', { name: inst.name }))
    await load()
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('database.toast.adoptFailed'), { description: e?.message })
  }
  finally {
    adopting.value = ''
  }
}

const extVisible = ref(false)
const extForm = ref({ name: '', type: 'mysql', host: '127.0.0.1', port: 3306, user: 'root', password: '', remark: '' })
const extSaving = ref(false)

function openExternal() {
  extForm.value = { name: '', type: 'mysql', host: '127.0.0.1', port: 3306, user: 'root', password: '', remark: '' }
  extVisible.value = true
}

function extType(t: string) {
  const ports: Record<string, number> = { mysql: 3306, postgres: 5432, redis: 6379, mongo: 27017 }
  const users: Record<string, string> = { mysql: 'root', postgres: 'postgres', redis: 'default', mongo: 'root' }
  extForm.value.port = ports[t] || 3306
  extForm.value.user = users[t] || 'root'
  extForm.value.type = t
}

async function doCreateExternal() {
  extSaving.value = true
  try {
    await apiDb.createExternal(extForm.value)
    useFaToast().success(i18n.global.t('database.toast.externalAdopted'))
    extVisible.value = false
    await load()
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('database.toast.adoptExternalFailed'), { description: e?.message })
  }
  finally {
    extSaving.value = false
  }
}

// ---- 连接信息 ----
const connVisible = ref(false)
const conn = ref<{ user: string, password: string, host: string, port: number, container?: string, innerPort?: string, networks?: string, lanIp?: string, mapPort?: string } | null>(null)

async function showConn(inst: DbInstance) {
  try {
    conn.value = await apiDb.reveal(inst.id)
    connVisible.value = true
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('database.toast.revealFailed'), { description: e?.message })
  }
}

// ---- 打开管理面板和工作台 ----
function openPanel(inst: DbInstance) {
  databases.value = []
  users.value = []
  backups.value = []
  tuningVars.value = []
  tuningStatus.value = {}
  tuningFilter.value = ''
  varEditing.value = ''
  active.value = inst
  tab.value = 'databases'
  manageVisible.value = true
}

function openAdmin(inst: DbInstance) {
  if (embed) {
    embed.openApp('dbadmin', { launchOptions: { instance: inst.id } })
  }
  else {
    router.push({ name: 'dbAdminIndex', query: { instance: String(inst.id) } })
  }
}

function instanceActions(inst: DbInstance) {
  const actions = [
    { label: i18n.global.t('database.conn.title'), icon: 'i-lucide:plug', handle: () => showConn(inst) },
    { label: i18n.global.t('common.owner.title'), icon: 'i-lucide:user-round', handle: () => openOwner(inst) },
  ]
  if (inst.origin !== 'external') {
    actions.unshift({
      label: inst.running ? i18n.global.t('common.stop') : i18n.global.t('common.start'),
      icon: inst.running ? 'i-lucide:square' : 'i-lucide:play',
      handle: () => toggleRun(inst),
    })
  }
  return [actions, [{
    label: inst.origin === 'external' ? i18n.global.t('database.actions.release') : i18n.global.t('common.delete'),
    icon: inst.origin === 'external' ? 'i-lucide:unplug' : 'i-lucide:trash-2',
    variant: 'destructive' as const,
    handle: () => remove(inst),
  }]]
}

const filteredInstances = computed(() => {
  const keyword = instanceFilter.value?.trim().toLowerCase()
  return instances.value.filter((inst) => {
    const matchesKeyword = !keyword || [inst.name, inst.host, inst.remark, inst.composeProject, TYPE_META[inst.type]?.label]
      .some(value => value?.toLowerCase().includes(keyword))
    const matchesType = typeFilter.value === 'all' || inst.type === typeFilter.value
    const status = inst.origin === 'external' ? 'external' : inst.running ? 'running' : 'stopped'
    const matchesStatus = statusFilter.value === 'all' || status === statusFilter.value
    return matchesKeyword && matchesType && matchesStatus
  })
})

const focusedCardId = computed(() => focusedInstance.value > 0 && filteredInstances.value.some(inst => inst.id === focusedInstance.value) ? focusedInstance.value : 0)
watch(focusedCardId, (id) => {
  if (id) {
    pageRoot.value?.querySelector(`[data-instance-id="${id}"]`)?.scrollIntoView({ block: 'nearest' })
  }
}, { flush: 'post' })

const instanceStats = computed(() => ({
  total: instances.value.length,
  running: instances.value.filter(inst => inst.running && inst.origin !== 'external').length,
  managed: instances.value.filter(inst => inst.origin === 'container').length,
  external: instances.value.filter(inst => inst.origin === 'external').length,
}))

function resetFilters() {
  instanceFilter.value = undefined
  typeFilter.value = 'all'
  statusFilter.value = 'all'
}

const toast = useFaToast()

// ---- 实例迁移（同类型、按库选择） ----
const mOpen = ref(false)
const mTarget = ref<number>(0)
const mPreview = ref<MigratePreview | null>(null)
const mSelected = ref<string[]>([])
const mLoading = ref(false)
const mStarting = ref(false)

function openMigrate() {
  mTarget.value = 0
  mPreview.value = null
  mSelected.value = []
  mOpen.value = true
  loadMigrateEnv()
}

// 迁移目标下拉：禁用占位项（value 0）+ 同类型其它实例
const migrateTargetOptions = computed(() => [
  { label: i18n.global.t('database.migrate.selectPlaceholder'), value: 0, disabled: true },
  ...instances.value
    .filter(x => x.id > 0 && x.type === active.value?.type && x.id !== active.value?.id)
    .map(i => ({ label: `${i.name}（${i.origin === 'external' ? i18n.global.t('database.originShort.external') : i18n.global.t('database.origin.container')}）`, value: i.id })),
])

async function doPreview() {
  if (!active.value || !mTarget.value) {
    toast.warning(i18n.global.t('database.migrate.selectTarget'))
    return
  }
  const source = active.value.id
  const target = mTarget.value
  mPreview.value = null
  mSelected.value = []
  mLoading.value = true
  try {
    const preview = await apiDb.migratePreview(source, target)
    if (activeId.value !== source || mTarget.value !== target || !mOpen.value) {
      return
    }
    mPreview.value = preview
    if (!mPreview.value.compatible) {
      toast.error(i18n.global.t('database.migrate.typeMismatch'))
      return
    }
    mSelected.value = mPreview.value.dbs.map((d: { name: string }) => d.name)
  }
  catch (e: any) {
    toast.error(i18n.global.t('database.migrate.previewFailed'), { description: e?.message })
  }
  finally {
    mLoading.value = false
  }
}

// ---- 外接实例执行环境（dump/导入/备份/恢复经临时 Docker 容器执行，宿主无需客户端工具） ----
const ccOpen = ref(false)
const ccLoading = ref(false)
const ccInstalling = ref('')
const ccEnv = ref<DbExecEnvStatus | null>(null)

async function loadClients(notify: boolean) {
  ccLoading.value = true
  try {
    ccEnv.value = await apiDb.execEnvCheck()
  }
  catch (e: any) {
    if (notify) {
      toast.error(i18n.global.t('database.clients.checkFailed'), { description: e?.message })
    }
  }
  finally {
    ccLoading.value = false
  }
}

function openClients() {
  ccOpen.value = true
  loadClients(true)
}

// 预拉走任务中心（M65）：docker pull 输出实时进任务日志，完成后回读环境状态
const { run: runPullJob } = useTaskJob()

async function installClients(type: string) {
  ccInstalling.value = type
  const out = await runPullJob(() => apiDb.execEnvPull(type), {
    onSuccess: async () => {
      ccEnv.value = await apiDb.execEnvCheck()
      toast.success(i18n.global.t('database.clients.installed'))
    },
  })
  if (out) {
    toast.info(i18n.global.t('common.taskSubmitted'))
  }
  ccInstalling.value = ''
}

// 迁移链路上涉及外接实例的实例类型（源 dump / 目标导入都在宿主机经临时容器执行）
const mEnv = ref<DbExecEnvStatus | null>(null)
const mClientsLoading = ref(false)
const mClientsInstalling = ref('')

const mNeedTypes = computed(() => {
  const types = new Set<string>()
  if (active.value?.origin === 'external') {
    types.add(active.value.type)
  }
  const tgt = instances.value.find(x => x.id === mTarget.value)
  if (tgt?.origin === 'external') {
    types.add(tgt.type)
  }
  return [...types]
})

// 外接类型对应镜像尚未缓存的项（首次使用需拉取，可在此预拉）
const mClientWarning = computed(() => (mEnv.value?.images ?? [])
  .filter(x => mNeedTypes.value.includes(x.type) && !x.ready))

async function loadMigrateEnv() {
  if (!mNeedTypes.value.length) {
    mEnv.value = null
    return
  }
  mClientsLoading.value = true
  try {
    mEnv.value = await apiDb.execEnvCheck()
  }
  catch {
    mEnv.value = null
  }
  finally {
    mClientsLoading.value = false
  }
}

async function installForMigrate(type: string) {
  mClientsInstalling.value = type
  const out = await runPullJob(() => apiDb.execEnvPull(type), {
    onSuccess: async () => {
      mEnv.value = await apiDb.execEnvCheck()
      ccEnv.value = mEnv.value
      toast.success(i18n.global.t('database.clients.installed'))
    },
  })
  if (out) {
    toast.info(i18n.global.t('common.taskSubmitted'))
  }
  mClientsInstalling.value = ''
}

watch(mTarget, () => {
  mPreview.value = null
  mSelected.value = []
  loadMigrateEnv()
})

async function doMigrate() {
  if (mStarting.value) {
    return
  }
  if (!active.value || !mTarget.value || !mPreview.value?.compatible || !mSelected.value.length) {
    toast.warning(i18n.global.t('database.migrate.selectDb'))
    return
  }
  const request = { src: active.value.id, target: mTarget.value, dbs: [...mSelected.value] }
  // 外接实例经临时容器执行；镜像未缓存不拦截（任务内会自动拉取），仅提示可先预拉
  if (mNeedTypes.value.length) {
    await loadMigrateEnv()
    if (mClientWarning.value.length) {
      toast.info(i18n.global.t('database.clients.migrateAutoPull'))
    }
  }
  const ok = await useFaModal().confirm({
    title: i18n.global.t('database.migrate.confirmTitle'),
    content: i18n.global.t('database.migrate.confirmContent', { n: mSelected.value.length }),
  })
  if (!ok || !mOpen.value || activeId.value !== request.src || mTarget.value !== request.target) {
    return
  }
  mStarting.value = true
  try {
    await apiDb.migrateStart(request)
    toast.success(i18n.global.t('database.migrate.started'))
    mOpen.value = false
  }
  catch (e: any) {
    toast.error(i18n.global.t('database.migrate.startFailed'), { description: e?.message })
  }
  finally {
    mStarting.value = false
  }
}

// ---- 备份文件导入（1Panel 等标准 dump 格式） ----
const backupFileInput = useTemplateRef<HTMLInputElement>('backupFileInput')
const biBusy = ref(false)

async function doBackupImport(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  const id = activeId.value
  input.value = ''
  if (!id || !file || biBusy.value) {
    return
  }
  if (file.size > 100 * 1024 * 1024) {
    toast.warning(i18n.global.t('database.backup.fileTooLarge'))
    return
  }
  biBusy.value = true
  try {
    const bytes = new Uint8Array(await file.arrayBuffer())
    let bin = ''
    const chunk = 0x8000
    for (let i = 0; i < bytes.length; i += chunk) {
      bin += String.fromCharCode(...bytes.subarray(i, i + chunk))
    }
    await apiDb.backupImport(id, file.name, btoa(bin))
    toast.success(i18n.global.t('database.backup.imported'))
    if (activeId.value === id) {
      refreshPanel()
    }
  }
  catch (e: any) {
    toast.error(i18n.global.t('database.backup.importFailed'), { description: e?.message })
  }
  finally {
    biBusy.value = false
  }
}

// ---- 远程访问开关（B3 remote 管理用户） ----
const remoteOn = ref(false)
const remoteBusy = ref(false)
const remoteAvailable = ref(false)

async function loadRemote() {
  const id = activeId.value
  if (!id || !manageVisible.value || !canWrite.value || !supportsAccountAndBackup.value) {
    return
  }
  remoteOn.value = false
  remoteBusy.value = true
  remoteAvailable.value = false
  try {
    const on = await apiDb.remoteAccessStatus(id)
    if (activeId.value === id) {
      remoteOn.value = on
      remoteAvailable.value = true
    }
  }
  catch {
    // 连接失败时由当前页签的加载状态提供反馈。
  }
  finally {
    if (activeId.value === id) {
      remoteBusy.value = false
    }
  }
}

async function toggleRemote(v: boolean | undefined) {
  const on = !!v
  if (!active.value) {
    return
  }
  remoteBusy.value = true
  try {
    await apiDb.remoteAccess(active.value.id, on)
    remoteOn.value = on
    useFaToast().success(on ? i18n.global.t('database.remote.created') : i18n.global.t('database.remote.removed'))
  }
  catch (e: any) {
    remoteOn.value = !on
    useFaToast().error(i18n.global.t('database.toast.operationFailed'), { description: e?.message })
  }
  finally {
    remoteBusy.value = false
  }
}

async function refreshPanel() {
  const request = ++panelRequest
  const id = activeId.value
  const currentTab = tab.value
  if (!id || !manageVisible.value) {
    panelLoading.value = false
    return
  }
  panelLoading.value = true
  panelLoadFailed.value = false
  const isCurrent = () => request === panelRequest && activeId.value === id && tab.value === currentTab && manageVisible.value
  try {
    if (currentTab === 'databases') {
      const rows = await apiDb.databases(id)
      if (isCurrent()) {
        databases.value = rows ?? []
      }
    }
    else if (currentTab === 'users') {
      const rows = await apiDb.users(id)
      if (isCurrent()) {
        users.value = rows ?? []
      }
    }
    else if (currentTab === 'backups') {
      const rows = await apiDb.backups(id)
      if (isCurrent()) {
        backups.value = rows ?? []
      }
    }
    else if (isMysql.value) {
      const [vars, status] = await Promise.all([
        dbTuningApi.variables(id, tuningFilter.value),
        dbTuningApi.status(id).catch(() => ({})),
      ])
      if (isCurrent()) {
        tuningVars.value = vars ?? []
        tuningStatus.value = status
      }
    }
  }
  catch (e: any) {
    if (isCurrent()) {
      panelLoadFailed.value = true
      toast.error(i18n.global.t(currentTab === 'tuning' ? 'database.tuning.loadFailed' : 'database.toast.loadFailed'), { description: e?.message })
    }
  }
  finally {
    if (isCurrent()) {
      panelLoading.value = false
    }
  }
}

watch([manageVisible, activeId, tab], refreshPanel)
watch([manageVisible, activeId], loadRemote)

// 库操作
const dbModalVisible = ref(false)
const dbForm = ref({ name: '', charset: 'utf8mb4' })

function openCreateDb() {
  dbForm.value = { name: '', charset: 'utf8mb4' }
  dbModalVisible.value = true
}

async function doCreateDb() {
  if (!active.value) {
    return
  }
  try {
    await apiDb.createDatabase(active.value.id, dbForm.value.name, active.value.type === 'mysql' ? dbForm.value.charset : undefined)
    useFaToast().success(i18n.global.t('database.toast.created'))
    dbModalVisible.value = false
    refreshPanel()
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('database.toast.createFailed'), { description: e?.message })
  }
}

function dropDb(name: string) {
  const modal = useFaModal()
  const isBucket = active.value?.type === 's3'
  modal.confirm({
    title: i18n.global.t(isBucket ? 'dbadmin.s3.deleteBucket' : 'database.db.deleteTitle'),
    content: i18n.global.t(isBucket ? 'dbadmin.s3.deleteBucketConfirm' : 'database.db.deleteConfirm', { name }),
    onConfirm: async () => {
      if (!active.value) {
        return
      }
      try {
        await apiDb.dropDatabase(active.value.id, name)
        useFaToast().success(i18n.global.t('database.toast.deleted'))
        refreshPanel()
      }
      catch (e: any) {
        useFaToast().error(i18n.global.t('database.toast.deleteFailed'), { description: e?.message })
      }
    },
  })
}

// 用户操作
const userModalVisible = ref(false)
const userForm = ref({ name: '', host: '%', password: '' })

function openCreateUser() {
  userForm.value = { name: '', host: '%', password: '' }
  userModalVisible.value = true
}

async function doCreateUser() {
  if (!active.value) {
    return
  }
  try {
    await apiDb.createUser(active.value.id, userForm.value)
    useFaToast().success(i18n.global.t('database.toast.created'))
    userModalVisible.value = false
    refreshPanel()
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('database.toast.createFailed'), { description: e?.message })
  }
}

function dropUser(u: DbUser) {
  const modal = useFaModal()
  modal.confirm({
    title: i18n.global.t('database.user.deleteTitle'),
    content: i18n.global.t('database.user.deleteConfirm', { name: u.name, host: u.host ? `@${u.host}` : '' }),
    onConfirm: async () => {
      if (!active.value) {
        return
      }
      try {
        await apiDb.dropUser(active.value.id, u.name, u.host)
        useFaToast().success(i18n.global.t('database.toast.deleted'))
        refreshPanel()
      }
      catch (e: any) {
        useFaToast().error(i18n.global.t('database.toast.deleteFailed'), { description: e?.message })
      }
    },
  })
}

const pwdModalVisible = ref(false)
const pwdForm = ref({ name: '', host: '', password: '' })

function openChangePwd(u: DbUser) {
  pwdForm.value = { name: u.name, host: u.host, password: '' }
  pwdModalVisible.value = true
}

async function doChangePwd() {
  if (!active.value) {
    return
  }
  try {
    await apiDb.changeUserPassword(active.value.id, pwdForm.value.name, pwdForm.value.password, pwdForm.value.host)
    useFaToast().success(i18n.global.t('database.toast.pwdChanged'))
    pwdModalVisible.value = false
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('database.toast.updateFailed'), { description: e?.message })
  }
}

// 备份操作
// M34：远程上传选项
const storageAccounts = ref<StorageAccount[]>([])
const backupStorageId = ref(0)
const backupKeep = ref(0)

async function loadStorageAccounts() {
  try {
    storageAccounts.value = await storageApi.list()
  }
  catch {
    storageAccounts.value = []
  }
}

// 备份走任务中心（M65）：秒回 taskId，耗时与远端上传过程任务日志可查
const { running: backupBusy, run: runBackupJob } = useTaskJob()

async function doBackup() {
  if (!active.value) {
    return
  }
  const out = await runBackupJob(() => apiDb.createBackup(active.value!.id, {
    storageAccountId: backupStorageId.value || undefined,
    keep: backupKeep.value || undefined,
  }), {
    onSuccess: async () => {
      useFaToast().success(i18n.global.t('database.backup.done'))
      refreshPanel()
    },
  })
  if (out) {
    useFaToast().info(i18n.global.t('common.taskSubmitted'))
  }
}

function downloadBackup(b: DbBackup) {
  window.open(apiDb.backupDownloadURL(b.path, appAccountStore.token))
}

function removeBackup(b: DbBackup) {
  const modal = useFaModal()
  modal.confirm({
    title: i18n.global.t('database.backup.deleteTitle'),
    content: i18n.global.t('database.backup.deleteConfirm', { name: b.name }),
    onConfirm: async () => {
      if (!active.value) {
        return
      }
      try {
        await apiDb.deleteBackup(active.value.id, b.name)
        useFaToast().success(i18n.global.t('database.toast.deleted'))
        refreshPanel()
      }
      catch (e: any) {
        useFaToast().error(i18n.global.t('database.toast.deleteFailed'), { description: e?.message })
      }
    },
  })
}

// 恢复走任务中心（M65）
const { run: runRestoreJob } = useTaskJob()

function restoreBackup(b: DbBackup) {
  const modal = useFaModal()
  modal.confirm({
    title: i18n.global.t('database.backup.restoreTitle'),
    content: i18n.global.t('database.backup.restoreConfirm', { name: b.name }),
    onConfirm: async () => {
      if (!active.value) {
        return
      }
      // 恢复走任务中心（M65）：危险操作确认仍在弹窗，过程日志任务中心可查
      const out = await runRestoreJob(() => apiDb.restoreBackup(active.value!.id, b.name), {
        onSuccess: async () => {
          useFaToast().success(i18n.global.t('database.backup.restored'))
          refreshPanel()
        },
      })
      if (out) {
        useFaToast().info(i18n.global.t('common.taskSubmitted'))
      }
    },
  })
}

const varAllowlist = ['max_connections', 'wait_timeout', 'interactive_timeout', 'slow_query_log', 'long_query_time', 'character_set_server', 'collation_server', 'innodb_buffer_pool_size', 'innodb_flush_log_at_trx_commit', 'max_allowed_packet', 'tmp_table_size', 'max_heap_table_size', 'sort_buffer_size', 'join_buffer_size', 'read_rnd_buffer_size', 'table_open_cache', 'thread_cache_size', 'open_files_limit', 'log_bin_trust_function_creators', 'sql_mode']

function editVar(kv: DbKV) {
  if (!varAllowlist.includes(kv.name.toLowerCase())) {
    useFaToast().warning(i18n.global.t('database.tuning.notAllowed'))
    return
  }
  varEditing.value = kv.name
  varEditVal.value = kv.value
}

async function saveVar() {
  if (!active.value || !varEditing.value) {
    return
  }
  try {
    await dbTuningApi.setVariable(active.value.id, varEditing.value, varEditVal.value)
    useFaToast().success(i18n.global.t('database.tuning.varApplied', { name: varEditing.value }))
    varEditing.value = ''
    await refreshPanel()
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('database.toast.updateFailed'), { description: e?.message })
  }
}

const privVisible = ref(false)
const privDBs = ref<string[]>([])
const privDB = ref('')
const privUser = ref('')
const privHost = ref('')
const privList = ['SELECT', 'INSERT', 'UPDATE', 'DELETE', 'CREATE', 'DROP', 'ALTER', 'INDEX', 'CREATE VIEW', 'SHOW VIEW', 'ALL PRIVILEGES']
const privChecked = ref<Set<string>>(new Set())
const privSaving = ref(false)
const privLoading = ref(false)
let matrixRequest = 0

async function openPrivs(u: DbUser) {
  if (!active.value || active.value.type !== 'mysql') {
    useFaToast().warning(i18n.global.t('database.priv.mysqlOnly'))
    return
  }
  privUser.value = u.name
  privHost.value = u.host
  privDBs.value = []
  privDB.value = ''
  privChecked.value = new Set()
  privVisible.value = true
  try {
    privDBs.value = (await apiDb.databases(active.value.id)).map(d => d.name)
    if (privDBs.value.length) {
      privDB.value = privDBs.value[0]
      await loadMatrix()
    }
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('database.priv.dbListFailed'), { description: e?.message })
  }
}

async function loadMatrix() {
  const id = activeId.value
  const db = privDB.value
  if (!id || !db) {
    return
  }
  const request = ++matrixRequest
  privLoading.value = true
  privChecked.value = new Set()
  try {
    const rows = await dbTuningApi.grantMatrix(id, db)
    if (request === matrixRequest && activeId.value === id && privVisible.value && privDB.value === db) {
      const mine = rows?.find(r => r.user === privUser.value && r.host === privHost.value)
      privChecked.value = new Set((mine?.privs || []).map(p => p.toUpperCase()))
    }
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('database.priv.grantLoadFailed'), { description: e?.message })
  }
  finally {
    if (request === matrixRequest) {
      privLoading.value = false
    }
  }
}

function setMigrateSelected(name: string, checked: boolean) {
  const selected = new Set(mSelected.value)
  if (checked === true) {
    selected.add(name)
  }
  else {
    selected.delete(name)
  }
  mSelected.value = [...selected]
}

function setPrivilegeSelected(name: string, checked: boolean) {
  const selected = new Set(privChecked.value)
  if (checked) {
    selected.add(name)
  }
  else {
    selected.delete(name)
  }
  privChecked.value = selected
}

async function applyPrivs(grant: boolean) {
  if (!active.value || !privDB.value || privLoading.value || privSaving.value) {
    return
  }
  const privs = [...privChecked.value]
  if (!privs.length) {
    useFaToast().warning(i18n.global.t('database.priv.selectOne'))
    return
  }
  privSaving.value = true
  try {
    await dbTuningApi.setPrivileges(active.value.id, { db: privDB.value, user: privUser.value, host: privHost.value, privs, grant })
    useFaToast().success(grant ? i18n.global.t('database.priv.granted') : i18n.global.t('database.priv.revoked'))
    await loadMatrix()
  }
  catch (e: any) {
    useFaToast().error(i18n.global.t('database.toast.operationFailed'), { description: e?.message })
  }
  finally {
    privSaving.value = false
  }
}

onMounted(() => {
  load()
  loadStorageAccounts()
  timer = setInterval(() => {
    if (!loading.value) {
      load()
    }
  }, 8000)
})

onBeforeUnmount(() => {
  listRequest++
  panelRequest++
  if (timer) {
    clearInterval(timer)
  }
})
</script>

<template>
  <div ref="pageRoot" class="database-page">
    <FaPageHeader>
      <template #title>
        <div class="flex gap-2 items-center">
          <YdMorphIcon name="database" :size="24" />
          <span>{{ $t('database.title') }}</span>
        </div>
      </template>
      <template #description>
        <span>{{ $t('database.description') }}</span>
      </template>
      <div class="flex flex-wrap gap-2">
        <FaButton v-auth="['db:write']" size="sm" variant="outline" @click="openExternal">
          <FaIcon name="i-lucide:plug-zap" class="mr-1" /> {{ $t('database.actions.external') }}
        </FaButton>
        <FaButton v-auth="['db:write']" size="sm" @click="openCreate">
          <FaIcon name="i-lucide:plus" class="mr-1" /> {{ $t('database.actions.create') }}
        </FaButton>
      </div>
    </FaPageHeader>

    <FaPageMain class="min-w-0 border-0! bg-transparent!" main-class="space-y-4 p-0! max-md:px-3! max-md:pb-3!">
      <div class="database-stats gap-3 grid grid-cols-2">
        <FaCard v-for="(count, key) in instanceStats" :key="key" class="py-3 min-w-0" content-class="px-4">
          <div class="text-xs text-muted-foreground flex gap-2 items-center">
            <span v-if="key === 'running'" class="rounded-full bg-emerald-500 shrink-0 size-2" />
            {{ $t(`database.stats.${key}`) }}
          </div>
          <div class="text-2xl font-semibold mt-1 tabular-nums">
            {{ (loadFailed || loading) && !instances.length ? '—' : count }}
          </div>
        </FaCard>
      </div>

      <div class="flex flex-wrap gap-2 items-center">
        <FaInput v-model="instanceFilter" class="max-w-full min-w-0 w-72" :aria-label="$t('database.filterPlaceholder')" :placeholder="$t('database.filterPlaceholder')" clearable>
          <template #start>
            <FaIcon name="i-lucide:search" class="text-muted-foreground" />
          </template>
        </FaInput>
        <YdSelect
          v-model="typeFilter" size="default" :options="[
            { label: $t('database.filterAllTypes'), value: 'all' },
            ...Object.entries(TYPE_META).map(([value, meta]) => ({ label: meta.label, value })),
          ]"
        />
        <YdSelect
          v-model="statusFilter" size="default" :options="[
            { label: $t('database.filterAllStatus'), value: 'all' },
            { label: $t('database.running'), value: 'running' },
            { label: $t('database.stopped'), value: 'stopped' },
            { label: $t('database.originShort.external'), value: 'external' },
          ]"
        />
        <FaButton class="ml-auto" variant="outline" size="icon" :aria-label="$t('common.refresh')" :title="$t('common.refresh')" :loading="loading" @click="load">
          <FaIcon v-if="!loading" name="i-lucide:refresh-cw" />
        </FaButton>
      </div>

      <!-- 实例卡片 -->
      <div v-if="loadFailed" role="alert" class="text-sm text-destructive p-3 border border-destructive/30 rounded-lg bg-destructive/5">
        {{ $t('database.toast.loadFailed') }}
      </div>
      <div class="database-instance-grid gap-3 grid" :aria-busy="loading">
        <FaCard
          v-for="inst in filteredInstances"
          :key="inst.id || inst.composeProject"
          :data-instance-id="inst.id || undefined"
          class="p-0 min-w-0 transition-shadow overflow-hidden hover:shadow-md"
          :class="{ 'ring-2 ring-primary/40': inst.id > 0 && inst.id === focusedCardId }"
          content-class="flex flex-1 flex-col p-0"
        >
          <div class="px-4 py-3 border-b bg-muted/[0.18]">
            <div class="flex gap-3 items-start justify-between">
              <div class="flex gap-3 min-w-0 items-center">
                <span class="rounded-xl bg-background flex shrink-0 size-10 ring-1 ring-border/60 shadow-sm items-center justify-center">
                  <YdMorphIcon :name="TYPE_META[inst.type]?.icon || 'database'" :size="22" :color="TYPE_META[inst.type]?.color" />
                </span>
                <div class="min-w-0">
                  <h2 class="text-sm font-semibold truncate" :title="inst.name">
                    {{ inst.name }}
                  </h2>
                  <div class="text-xs text-muted-foreground font-mono mt-1 truncate">
                    {{ TYPE_META[inst.type]?.label || inst.type }}<template v-if="inst.port">
                      · {{ inst.host || '127.0.0.1' }}:{{ inst.port }}
                    </template>
                  </div>
                </div>
              </div>
              <span class="text-xs px-2 py-0.5 rounded-full shrink-0" :class="inst.origin === 'external' ? 'bg-primary/10 text-primary' : inst.running ? 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-400' : 'bg-muted text-muted-foreground'">
                {{ inst.origin === 'external' ? $t('database.originShort.external') : inst.running ? $t('database.running') : $t('database.stopped') }}
              </span>
            </div>
          </div>
          <div class="p-4 flex flex-1 flex-col gap-3 justify-between">
            <p v-if="inst.remark && !inst.adoptable" class="text-xs text-muted-foreground break-all line-clamp-2" :title="inst.remark">
              {{ inst.remark }}
            </p>
            <template v-if="inst.adoptable">
              <div class="mt-auto flex flex-wrap gap-2 items-center justify-between">
                <span class="text-xs text-muted-foreground">{{ $t('database.origin.store') }}</span>
                <FaButton v-if="canWrite" size="sm" :loading="adopting === inst.composeProject" :title="$t('database.adoptHint')" @click="doAdopt(inst)">
                  <FaIcon name="i-lucide:plug-zap" class="mr-1" /> {{ $t('database.actions.adopt') }}
                </FaButton>
              </div>
            </template>
            <template v-else>
              <div class="mt-auto flex flex-wrap gap-2 items-center">
                <FaButton v-if="canOpenWorkbench" size="sm" @click="openAdmin(inst)">
                  {{ $t('database.actions.openWorkbench') }} <FaIcon name="i-lucide:arrow-up-right" />
                </FaButton>
                <FaButton variant="outline" size="sm" @click="openPanel(inst)">
                  {{ $t('database.actions.manage') }}
                </FaButton>
                <FaDropdown v-if="canWrite" :items="instanceActions(inst)" align="end">
                  <FaButton variant="ghost" size="icon-sm" class="ml-auto" :aria-label="$t('common.more')" :title="$t('common.more')">
                    <FaIcon name="i-lucide:ellipsis" />
                  </FaButton>
                </FaDropdown>
              </div>
            </template>
          </div>
        </FaCard>
      </div>
      <div v-if="!filteredInstances.length && !loadFailed" class="text-sm text-muted-foreground px-4 py-10 text-center border rounded-xl border-dashed gap-3 grid justify-items-center" role="status">
        <FaIcon :name="loading ? 'i-line-md:loading-twotone-loop' : 'i-lucide:database'" class="size-5" />
        {{ loading ? $t('common.loading') : instances.length ? $t('database.filteredEmpty') : $t('database.empty') }}
        <FaButton v-if="!loading && instances.length" size="sm" variant="outline" @click="resetFilters">
          {{ $t('common.reset') }}
        </FaButton>
      </div>
    </FaPageMain>

    <FaDrawer
      v-model="manageVisible"
      :title="active ? $t('database.panelTitle', { name: active.name }) : $t('database.title')"
      :description="active ? TYPE_META[active.type]?.label : undefined"
      :footer="false"
      content-class="w-full! max-w-4xl!"
    >
      <div v-if="active" class="min-w-0 space-y-4">
        <div class="pb-4 border-b flex flex-wrap gap-2 items-center">
          <FaButton v-if="canOpenWorkbench" variant="outline" size="sm" @click="manageVisible = false; openAdmin(active)">
            {{ $t('database.actions.openWorkbench') }} <FaIcon name="i-lucide:arrow-up-right" />
          </FaButton>
          <FaButton v-if="canOpenWorkbench && supportsAccountAndBackup" variant="ghost" size="sm" @click="openMigrate">
            {{ $t('database.migrate.title') }}
          </FaButton>
          <FaButton variant="ghost" size="sm" :title="$t('database.clients.title')" @click="openClients">
            <FaIcon name="i-lucide:package-check" /> {{ $t('database.clients.short') }}
          </FaButton>
          <label v-if="canWrite && supportsAccountAndBackup" class="text-xs text-muted-foreground flex gap-2 items-center" :title="$t('database.remote.tip')">
            {{ $t('database.remote.label') }}
            <FaSwitch :model-value="remoteOn" :disabled="remoteBusy || !remoteAvailable" :aria-label="$t('database.remote.label')" @update:model-value="toggleRemote" />
          </label>
        </div>
        <div class="overflow-x-auto">
          <FaTabs v-model="tab" :list="manageTabs" list-class="w-max" />
        </div>
        <div class="flex flex-wrap gap-2 items-center justify-end">
          <template v-if="canWrite">
            <FaButton v-if="tab === 'databases' && active.type !== 'redis' && active.type !== 'neo4j'" size="sm" @click="openCreateDb">
              {{ $t(active.type === 's3' ? 'dbadmin.s3.createBucket' : 'database.db.createTitle') }}
            </FaButton>
            <FaButton v-if="tab === 'users' && supportsAccountAndBackup && active.type !== 'redis'" size="sm" @click="openCreateUser">
              {{ $t('database.user.createTitle') }}
            </FaButton>
            <template v-if="tab === 'backups'">
              <YdSelect
                v-if="storageAccounts.length" v-model="backupStorageId" button-class="w-36"
                :options="[{ label: $t('database.backup.localOnly'), value: 0 }, ...storageAccounts.map(a => ({ label: `↑ ${a.name}`, value: a.id }))]"
              />
              <FaInput v-if="backupStorageId" v-model="backupKeep" type="number" class="w-24" :title="$t('database.backup.keepTip')" :aria-label="$t('database.backup.keepTip')" :placeholder="$t('database.backup.keepPlaceholder')" />
              <input ref="backupFileInput" type="file" class="hidden" accept=".sql,.sql.gz,.rdb,.gz,.archive" @change="doBackupImport">
              <FaButton variant="outline" size="sm" :loading="biBusy" @click="backupFileInput?.click()">
                {{ $t('database.backup.importAction') }}
              </FaButton>
              <FaButton size="sm" :loading="backupBusy" @click="doBackup">
                {{ $t('database.backup.now') }}
              </FaButton>
            </template>
          </template>
          <FaButton variant="outline" size="icon-sm" :aria-label="$t('common.refresh')" :title="$t('common.refresh')" :loading="panelLoading" @click="refreshPanel">
            <FaIcon v-if="!panelLoading" name="i-lucide:refresh-cw" />
          </FaButton>
        </div>

        <div v-if="active.type === 'redis' && tab === 'databases'" class="text-xs text-muted-foreground px-4 py-2">
          {{ $t('database.hints.redisDbs') }}
        </div>
        <div v-if="active.type === 'redis' && tab === 'users'" class="text-xs text-muted-foreground px-4 py-2">
          {{ $t('database.hints.redisUsers') }}
        </div>

        <div v-if="panelLoading" class="text-sm text-muted-foreground py-8 text-center" role="status">
          {{ $t('common.loading') }}
        </div>
        <div v-else-if="panelLoadFailed && tab !== 'tuning'" class="text-sm text-destructive p-4 border rounded-lg" role="alert">
          {{ $t('database.toast.loadFailed') }}
        </div>
        <div v-else-if="tab !== 'tuning'" class="border rounded-lg overflow-x-auto">
          <!-- 数据库表 -->
          <table v-if="tab === 'databases'" class="text-sm w-full">
            <thead class="text-xs text-muted-foreground text-left bg-muted/50">
              <tr>
                <th class="px-4 py-2">
                  {{ $t('common.name') }}
                </th>
                <th class="px-4 py-2">
                  {{ $t('common.size') }}
                </th>
                <th class="px-4 py-2 hidden sm:table-cell">
                  {{ $t('database.charset') }}
                </th>
                <th class="px-4 py-2 text-right">
                  {{ $t('common.operation') }}
                </th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="d in databases" :key="d.name" class="border-t hover:bg-accent/30">
                <td class="text-[13px] font-mono px-4 py-2">
                  {{ d.name }}
                </td>
                <td class="text-xs px-4 py-2 tabular-nums">
                  {{ d.sizeMb.toFixed(2) }} {{ active.type === 'redis' ? 'keys' : 'MB' }}
                </td>
                <td class="text-xs text-muted-foreground px-4 py-2 hidden sm:table-cell">
                  {{ d.charset || '—' }}
                </td>
                <td class="px-4 py-2 text-right">
                  <FaButton v-if="canWrite && active.type !== 'neo4j'" variant="ghost" size="sm" class="text-destructive!" @click="dropDb(d.name)">
                    {{ $t(active.type === 's3' ? 'dbadmin.s3.deleteBucket' : 'common.delete') }}
                  </FaButton>
                </td>
              </tr>
              <tr v-if="!databases.length && !panelLoading">
                <td colspan="4" class="text-muted-foreground px-4 py-8 text-center">
                  {{ $t('database.db.noData') }}
                </td>
              </tr>
            </tbody>
          </table>

          <!-- 用户表 -->
          <table v-else-if="tab === 'users'" class="text-sm w-full">
            <thead class="text-xs text-muted-foreground text-left bg-muted/50">
              <tr>
                <th class="px-4 py-2">
                  {{ $t('database.username') }}
                </th>
                <th class="px-4 py-2 hidden md:table-cell">
                  {{ $t('database.host') }}
                </th>
                <th class="px-4 py-2 hidden md:table-cell">
                  {{ $t('database.desc') }}
                </th>
                <th class="px-4 py-2 text-right">
                  {{ $t('common.operation') }}
                </th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="u in users" :key="u.name + u.host" class="border-t hover:bg-accent/30">
                <td class="text-[13px] font-mono px-4 py-2">
                  {{ u.name }}
                </td>
                <td class="text-xs text-muted-foreground font-mono px-4 py-2 hidden md:table-cell">
                  {{ u.host || '—' }}
                </td>
                <td class="text-xs text-muted-foreground font-mono px-4 py-2 hidden md:table-cell">
                  {{ u.extra }}
                </td>
                <td class="px-4 py-2 text-right">
                  <FaButton v-if="canWrite && supportsAccountAndBackup" variant="ghost" size="sm" @click="openChangePwd(u)">
                    {{ $t('database.actions.changePwd') }}
                  </FaButton>
                  <FaButton v-if="canWrite && isMysql" variant="ghost" size="sm" @click="openPrivs(u)">
                    {{ $t('database.actions.privs') }}
                  </FaButton>
                  <FaButton v-if="canWrite && supportsAccountAndBackup && u.name !== 'default' && u.name !== 'postgres'" variant="ghost" size="sm" class="text-destructive!" @click="dropUser(u)">
                    {{ $t('common.delete') }}
                  </FaButton>
                </td>
              </tr>
              <tr v-if="!users.length && !panelLoading">
                <td colspan="4" class="text-muted-foreground px-4 py-8 text-center">
                  {{ $t('database.user.noData') }}
                </td>
              </tr>
            </tbody>
          </table>

          <!-- 备份表 -->
          <table v-else-if="tab === 'backups'" class="text-sm w-full">
            <thead class="text-xs text-muted-foreground text-left bg-muted/50">
              <tr>
                <th class="px-4 py-2">
                  {{ $t('database.file') }}
                </th>
                <th class="px-4 py-2">
                  {{ $t('common.size') }}
                </th>
                <th class="px-4 py-2 hidden md:table-cell">
                  {{ $t('common.time') }}
                </th>
                <th class="px-4 py-2 text-right">
                  {{ $t('common.operation') }}
                </th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="b in backups" :key="b.name" class="border-t hover:bg-accent/30">
                <td class="text-[13px] font-mono px-4 py-2">
                  {{ b.name }}
                </td>
                <td class="text-xs px-4 py-2 tabular-nums">
                  {{ b.sizeMb.toFixed(2) }} MB
                </td>
                <td class="text-xs text-muted-foreground px-4 py-2 hidden tabular-nums md:table-cell">
                  {{ new Date(b.modTime).toLocaleString('zh-CN', { hour12: false }) }}
                </td>
                <td class="px-4 py-2 text-right">
                  <FaButton variant="ghost" size="sm" @click="downloadBackup(b)">
                    {{ $t('common.download') }}
                  </FaButton>
                  <FaButton v-if="canWrite" variant="ghost" size="sm" @click="restoreBackup(b)">
                    {{ $t('database.actions.restore') }}
                  </FaButton>
                  <FaButton v-if="canWrite" variant="ghost" size="sm" class="text-destructive!" @click="removeBackup(b)">
                    {{ $t('common.delete') }}
                  </FaButton>
                </td>
              </tr>
              <tr v-if="!backups.length && !panelLoading">
                <td colspan="4" class="text-muted-foreground px-4 py-8 text-center">
                  {{ $t('database.backup.noData') }}
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <!-- M39：MySQL 调优面板 -->
        <div v-else-if="isMysql" class="space-y-4">
          <div class="gap-3 grid grid-cols-2 md:grid-cols-4">
            <div class="p-3 border rounded-lg">
              <div class="text-xs text-muted-foreground">
                {{ $t('database.tuning.threadsConnected') }}
              </div>
              <div class="text-xl font-semibold tabular-nums">
                {{ tuningStatus.threads_connected ?? '—' }}
              </div>
            </div>
            <div class="p-3 border rounded-lg">
              <div class="text-xs text-muted-foreground">
                {{ $t('database.tuning.threadsRunning') }}
              </div>
              <div class="text-xl font-semibold tabular-nums">
                {{ tuningStatus.threads_running ?? '—' }}
              </div>
            </div>
            <div class="p-3 border rounded-lg">
              <div class="text-xs text-muted-foreground">
                {{ $t('database.tuning.slowQueries') }}
              </div>
              <div class="text-xl font-semibold tabular-nums">
                {{ tuningStatus.slow_queries ?? '—' }}
              </div>
            </div>
            <div class="p-3 border rounded-lg">
              <div class="text-xs text-muted-foreground">
                {{ $t('database.tuning.slowLog') }}
              </div>
              <div class="text-xl font-semibold">
                {{ tuningStatus.slow_query_log === 1 ? $t('common.on') : tuningStatus.slow_query_log === 0 ? $t('common.off') : '—' }}
              </div>
            </div>
          </div>
          <div class="flex flex-wrap gap-2 items-center">
            <FaInput v-model="tuningFilter" :placeholder="$t('database.tuning.filterPlaceholder')" :aria-label="$t('database.tuning.filterPlaceholder')" class="max-w-full w-56" @keyup.enter="refreshPanel" />
            <FaButton variant="outline" size="sm" @click="refreshPanel">
              {{ $t('database.actions.query') }}
            </FaButton>
            <span class="text-xs text-muted-foreground">{{ $t('database.tuning.allowlistHint') }}</span>
          </div>
          <div v-if="panelLoadFailed" class="text-sm text-destructive" role="alert">
            {{ $t('database.tuning.loadFailed') }}
          </div>
          <div v-else class="border rounded-lg overflow-x-auto">
            <table class="text-sm w-full">
              <thead class="text-xs text-muted-foreground text-left bg-muted/50">
                <tr>
                  <th class="px-3 py-2">
                    {{ $t('database.tuning.param') }}
                  </th><th class="px-3 py-2">
                    {{ $t('database.tuning.value') }}
                  </th><th class="px-3 py-2 text-right">
                    {{ $t('common.operation') }}
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr v-if="!tuningVars.length">
                  <td colspan="3" class="text-muted-foreground px-3 py-6 text-center">
                    {{ $t('database.tuning.noMatch') }}
                  </td>
                </tr>
                <tr v-for="kv in tuningVars" :key="kv.name" class="border-t hover:bg-accent/30">
                  <td class="text-xs font-mono px-3 py-1.5">
                    {{ kv.name }}
                  </td>
                  <td class="px-3 py-1.5">
                    <template v-if="varEditing === kv.name">
                      <span class="inline-flex gap-1 items-center">
                        <FaInput v-model="varEditVal" class="h-8 w-36" input-class="font-mono text-xs" :aria-label="$t('database.tuning.value')" @keyup.enter="saveVar" />
                        <FaButton size="sm" @click="saveVar">{{ $t('database.tuning.save') }}</FaButton>
                        <FaButton variant="ghost" size="sm" @click="varEditing = ''">{{ $t('common.cancel') }}</FaButton>
                      </span>
                    </template>
                    <template v-else>
                      <span class="text-xs font-mono">{{ kv.value }}</span>
                    </template>
                  </td>
                  <td class="px-3 py-1.5 text-right">
                    <FaButton v-if="canWrite && varAllowlist.includes(kv.name.toLowerCase())" variant="ghost" size="sm" @click="editVar(kv)">
                      {{ $t('database.tuning.edit') }}
                    </FaButton>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </div>
    </FaDrawer>

    <!-- 接入外部实例 -->
    <FaModal v-model="extVisible" :title="$t('database.ext.title')" :destroy-on-close="true">
      <div class="flex flex-col gap-3">
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('common.type') }}</span>
          <YdSelect :model-value="extForm.type" :options="formTypes" button-class="flex-1" size="default" @update:model-value="extType(String($event))" />
        </div>
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('database.instanceName') }}</span>
          <FaInput v-model="extForm.name" :placeholder="$t('database.ext.namePlaceholder')" class="flex-1" />
        </div>
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('database.host') }}</span>
          <FaInput v-model="extForm.host" :placeholder="$t('database.ext.hostPlaceholder')" class="flex-1" />
        </div>
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('database.port') }}</span>
          <FaInput v-model="extForm.port" type="number" class="flex-1" />
        </div>
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('database.userLabel') }}</span>
          <FaInput v-model="extForm.user" class="flex-1" />
        </div>
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('database.password') }}</span>
          <FaInput v-model="extForm.password" type="password" :placeholder="$t('database.required')" class="flex-1" />
        </div>
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('common.remark') }}</span>
          <FaInput v-model="extForm.remark" :placeholder="$t('database.optional')" class="flex-1" />
        </div>
        <div class="text-xs text-muted-foreground">
          {{ $t('database.ext.hint') }}
        </div>
      </div>
      <template #footer>
        <FaButton variant="outline" @click="extVisible = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton :loading="extSaving" @click="doCreateExternal">
          {{ $t('database.ext.submit') }}
        </FaButton>
      </template>
    </FaModal>

    <!-- 删除实例（选项 + 名称确认；商店接管来源可级联卸载应用） -->
    <YdDangerDelete
      v-model:visible="delVisible"
      :title="delTarget?.origin === 'external' ? $t('database.del.releaseTitle', { name: delTarget?.name || '' }) : $t('database.del.title', { name: delTarget?.name || '' })"
      :name="delTarget?.name || ''"
      :options="DEL_OPTS"
      :loading="deleting"
      :confirm-text="delTarget?.origin === 'external' ? $t('database.actions.release') : $t('common.delete')"
      @confirm="doDelete"
    />

    <!-- 创建实例 -->
    <FaModal v-model="createVisible" :title="$t('database.create.title')" :destroy-on-close="true">
      <div class="flex flex-col gap-3">
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('common.type') }}</span>
          <YdSelect v-model="createForm.type" :options="formTypes" button-class="flex-1" size="default" />
        </div>
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('database.instanceName') }}</span>
          <FaInput v-model="createForm.name" :placeholder="$t('database.create.namePlaceholder')" class="flex-1" />
        </div>
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('database.port') }}</span>
          <FaInput v-model="createForm.port" type="number" :placeholder="$t('database.create.portPlaceholder')" class="flex-1" />
        </div>
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('database.create.rootPassword') }}</span>
          <FaInput v-model="createForm.password" :placeholder="$t('database.create.pwdPlaceholder')" class="flex-1" />
        </div>
        <div class="text-xs text-muted-foreground">
          {{ $t('database.create.hint') }}
        </div>
      </div>
      <template #footer>
        <FaButton variant="outline" @click="createVisible = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton :loading="creating" @click="doCreate">
          {{ $t('database.create.submit') }}
        </FaButton>
      </template>
    </FaModal>

    <!-- 连接信息 -->
    <FaModal v-model="connVisible" :title="$t('database.conn.title')" :destroy-on-close="true">
      <div v-if="conn" class="text-sm font-mono flex flex-col gap-2">
        <div class="text-xs text-muted-foreground font-medium">
          {{ $t('database.conn.containerAccess') }}
        </div>
        <div>{{ $t('database.conn.addr') }}<span class="px-1.5 rounded bg-muted">{{ conn.container ? `${conn.container}:${conn.innerPort}` : '—' }}</span></div>
        <div v-if="conn.networks" class="text-xs text-muted-foreground">
          {{ $t('database.conn.networks', { networks: conn.networks }) }}
        </div>
        <div class="text-xs text-muted-foreground font-medium mt-1">
          {{ $t('database.conn.externalAccess') }}
        </div>
        <div>{{ $t('database.conn.addr') }}<span class="px-1.5 rounded bg-muted">{{ conn.lanIp || conn.host }}:{{ conn.mapPort || conn.port }}</span></div>
        <div class="text-xs text-muted-foreground font-medium mt-1">
          {{ $t('database.conn.rootCred') }}
        </div>
        <div>{{ $t('database.conn.account') }}<span class="px-1.5 rounded bg-muted">{{ conn.user || '—' }}</span></div>
        <div>{{ $t('database.conn.pwd') }}<span class="px-1.5 rounded bg-muted">{{ conn.password }}</span></div>
      </div>
      <template #footer>
        <FaButton variant="outline" @click="connVisible = false">
          {{ $t('common.close') }}
        </FaButton>
      </template>
    </FaModal>

    <!-- 新建数据库 -->
    <FaModal v-model="dbModalVisible" :title="$t(active?.type === 's3' ? 'dbadmin.s3.createBucket' : 'database.db.createTitle')" :destroy-on-close="true">
      <div class="flex flex-col gap-3">
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('common.name') }}</span>
          <FaInput v-model="dbForm.name" :placeholder="$t('database.ph.alphanumeric')" class="flex-1" @keyup.enter="doCreateDb" />
        </div>
        <div v-if="active?.type === 'mysql'" class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('database.charset') }}</span>
          <YdSelect v-model="dbForm.charset" button-class="flex-1" :options="['utf8mb4', 'utf8mb3', 'ascii']" />
        </div>
      </div>
      <template #footer>
        <FaButton variant="outline" @click="dbModalVisible = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton @click="doCreateDb">
          {{ $t('common.create') }}
        </FaButton>
      </template>
    </FaModal>

    <!-- 新建用户 -->
    <FaModal v-model="userModalVisible" :title="$t('database.user.createTitle')" :destroy-on-close="true">
      <div class="flex flex-col gap-3">
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('database.username') }}</span>
          <FaInput v-model="userForm.name" :placeholder="$t('database.ph.alphanumeric')" class="flex-1" />
        </div>
        <div v-if="active?.type === 'mysql'" class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('database.host') }}</span>
          <FaInput v-model="userForm.host" :placeholder="$t('database.user.hostPlaceholder')" class="flex-1" />
        </div>
        <div class="flex gap-3 items-center">
          <span class="text-sm text-muted-foreground shrink-0 w-20">{{ $t('database.password') }}</span>
          <FaInput v-model="userForm.password" :placeholder="$t('database.pwdPlaceholder')" class="flex-1" />
        </div>
      </div>
      <template #footer>
        <FaButton variant="outline" @click="userModalVisible = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton @click="doCreateUser">
          {{ $t('common.create') }}
        </FaButton>
      </template>
    </FaModal>

    <!-- 改密 -->
    <FaModal v-model="pwdModalVisible" :title="$t('database.pwd.title', { name: pwdForm.name })" :destroy-on-close="true">
      <FaInput v-model="pwdForm.password" :placeholder="$t('database.pwd.newPlaceholder')" class="w-full" />
      <template #footer>
        <FaButton variant="outline" @click="pwdModalVisible = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton @click="doChangePwd">
          {{ $t('common.confirm') }}
        </FaButton>
      </template>
    </FaModal>
    <!-- 迁移向导 -->
    <FaModal v-model="mOpen" :title="$t('database.migrate.title')" class="max-w-xl!">
      <div class="text-sm p-1 space-y-3">
        <div class="text-xs text-muted-foreground">
          {{ $t('database.migrate.source') }}<span class="text-foreground font-mono">{{ active?.name }}{{ $t('database.migrate.typeWrap', { t: active?.type }) }}</span> {{ $t('database.migrate.hint') }}
        </div>
        <div class="flex gap-2 items-center">
          <label class="text-xs text-right w-20">{{ $t('database.migrate.target') }}</label>
          <YdSelect v-model="mTarget" button-class="min-w-0 flex-1" :options="migrateTargetOptions" :disabled="mLoading || mStarting" />
          <FaButton variant="outline" size="sm" :loading="mLoading" :disabled="!mTarget" @click="doPreview">
            {{ $t('database.migrate.preview') }}
          </FaButton>
        </div>
        <div v-if="mClientsLoading" class="text-xs text-muted-foreground" role="status">
          {{ $t('common.loading') }}
        </div>
        <div v-else-if="mClientWarning.length" class="text-xs p-2 border border-amber-500/40 rounded-md bg-amber-500/10">
          <div class="text-amber-600 font-medium mb-1.5 flex gap-1 items-center dark:text-amber-500">
            <FaIcon name="i-lucide:triangle-alert" />
            {{ $t('database.clients.migrateWarn', { images: mClientWarning.map(x => x.image).join(' / ') }) }}
          </div>
          <div class="flex flex-wrap gap-2 items-center">
            <template v-for="st in mClientWarning" :key="st.type">
              <span class="text-muted-foreground font-mono">{{ st.image }}</span>
              <span class="text-muted-foreground font-mono">({{ st.tools.join(' / ') }})</span>
              <FaButton
                size="sm" variant="outline"
                :loading="mClientsInstalling === st.type" @click="installForMigrate(st.type)"
              >
                {{ $t('database.clients.install') }}
              </FaButton>
            </template>
          </div>
        </div>
        <div v-if="mPreview?.compatible" class="p-2 border rounded">
          <div class="text-xs text-muted-foreground mb-1.5 flex items-center">
            {{ $t('database.migrate.dbsSelected', { sel: mSelected.length, total: mPreview.dbs.length }) }}
            <span class="flex-1" />
            <FaButton variant="link" size="sm" @click="mSelected = mPreview.dbs.map(d => d.name)">
              {{ $t('database.migrate.selectAll') }}
            </FaButton>
          </div>
          <div class="max-h-48 overflow-auto space-y-1">
            <FaCheckbox v-for="d in mPreview.dbs" :key="d.name" :model-value="mSelected.includes(d.name)" class="px-2 py-1.5 rounded hover:bg-accent/50" label-class="min-w-0 flex-1" @update:model-value="setMigrateSelected(d.name, $event === true)">
              <span class="text-xs font-mono flex flex-wrap gap-2 break-all justify-between">
                {{ d.name }}
                <span v-if="d.sizeMb > 0" class="text-muted-foreground tabular-nums">{{ d.sizeMb.toFixed(1) }} MB</span>
              </span>
            </FaCheckbox>
          </div>
        </div>
        <div v-else-if="mPreview && !mPreview.compatible" class="text-xs text-red-600 p-2 rounded bg-red-50 dark:bg-red-950/30">
          {{ $t('database.migrate.incompatible', { src: mPreview.srcType, target: mPreview.targetType }) }}
        </div>
      </div>
      <template #footer>
        <FaButton variant="outline" size="sm" @click="mOpen = false">
          {{ $t('common.cancel') }}
        </FaButton>
        <FaButton size="sm" :loading="mStarting" :disabled="mLoading || !mSelected.length" @click="doMigrate">
          {{ $t('database.migrate.start') }}
        </FaButton>
      </template>
    </FaModal>

    <!-- 外接实例执行环境 -->
    <FaModal v-model="ccOpen" :title="$t('database.clients.title')" :loading="ccLoading" class="max-w-xl!">
      <div class="text-sm p-1 space-y-3">
        <div class="text-xs text-muted-foreground">
          {{ $t('database.clients.tip') }}
        </div>
        <div class="space-y-2">
          <div v-if="ccEnv && !ccEnv.dockerOk" class="text-xs text-destructive px-3 py-2 border border-destructive/40 rounded-md bg-destructive/10 flex gap-2 items-center">
            <FaIcon name="i-lucide:triangle-alert" />
            {{ ccEnv.hint }}
          </div>
          <div v-for="st in ccEnv?.images ?? []" :key="st.type" class="px-3 py-2 border rounded-md flex gap-3 items-center">
            <span class="text-xs text-muted-foreground font-mono w-16 uppercase">{{ st.type }}</span>
            <div class="flex flex-1 flex-col gap-0.5">
              <span class="text-xs font-mono">{{ st.image }}</span>
              <span class="text-xs text-muted-foreground font-mono">{{ st.tools.join(' / ') }}</span>
            </div>
            <span v-if="st.ready" class="text-xs text-emerald-600 flex gap-1 items-center dark:text-emerald-500">
              <FaIcon name="i-lucide:circle-check" />{{ $t('database.clients.ready') }}
            </span>
            <FaButton
              v-else-if="canWrite" size="sm" variant="outline" :disabled="!ccEnv?.dockerOk"
              :loading="ccInstalling === st.type" @click="installClients(st.type)"
            >
              {{ $t('database.clients.install') }}
            </FaButton>
          </div>
        </div>
      </div>
      <template #footer>
        <FaButton variant="outline" size="sm" :loading="ccLoading" @click="loadClients(true)">
          {{ $t('common.refresh') }}
        </FaButton>
        <FaButton variant="outline" size="sm" @click="ccOpen = false">
          {{ $t('common.cancel') }}
        </FaButton>
      </template>
    </FaModal>

    <!-- M39：授权矩阵 -->
    <FaModal v-model="privVisible" :title="$t('database.priv.title', { target: `${privUser}@${privHost}` })" :destroy-on-close="true">
      <div class="flex flex-col gap-3">
        <div class="flex gap-2 items-center">
          <span class="text-sm text-muted-foreground">{{ $t('database.database') }}</span>
          <YdSelect v-model="privDB" :options="privDBs" :disabled="privSaving" @update:model-value="loadMatrix" />
          <span class="text-xs text-muted-foreground ml-auto">{{ $t('database.priv.hint') }}</span>
        </div>
        <div class="flex flex-wrap gap-2">
          <FaCheckbox v-for="p in privList" :key="p" :model-value="privChecked.has(p)" :disabled="!privDB || privLoading || privSaving" class="px-2 py-1 border rounded-md hover:bg-accent/50" label-class="text-xs" @update:model-value="setPrivilegeSelected(p, $event === true)">
            {{ p }}
          </FaCheckbox>
        </div>
      </div>
      <template #footer>
        <FaButton variant="outline" :loading="privSaving" :disabled="!privDB || privLoading || !privChecked.size" class="text-destructive!" @click="applyPrivs(false)">
          {{ $t('database.priv.revokeSelected') }}
        </FaButton>
        <FaButton :loading="privSaving" :disabled="!privDB || privLoading || !privChecked.size" @click="applyPrivs(true)">
          {{ $t('database.priv.grantSelected') }}
        </FaButton>
      </template>
    </FaModal>

    <!-- M54-P3 属主分配 -->
    <YdOwnerDialog
      v-model="ownerVisible"
      :title="$t('common.owner.dbTitle', { name: ownerTarget?.name || '' })"
      :current-owner-id="ownerTarget?.ownerId ?? 0"
      @confirm="doSetOwner"
    />
  </div>
</template>

<style scoped>
.database-page {
  container-type: inline-size;
}

.database-instance-grid {
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 19rem), 1fr));
}

@container (min-width: 40rem) {
  .database-stats {
    grid-template-columns: repeat(4, minmax(0, 1fr));
  }
}
</style>

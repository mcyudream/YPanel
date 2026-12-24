import type { AIProvider } from '@/api/modules/ai'
import type { ChatAttachment, ChatContext, ChatMessage, ChatSettings, ChatSnapshot, ChatStart } from '@/api/modules/aiChat'
import { defineStore } from 'pinia'
import { computed, markRaw, reactive, ref, watch } from 'vue'
import aiApi from '@/api/modules/ai'
import { aiChatApi, defaultChatSettings, readChatStream } from '@/api/modules/aiChat'
import { i18n } from '@/locales'
import { useAppAccountStore } from '@/store/modules/app/account'
import { localChatDefaultsKey, validateLocalChatDefaults } from '@/utils/aiChatPreferences'
import { hasChatModel } from '@/utils/aiModelCatalog'
import { createUuid } from '@/utils/uuid'

export interface DraftAttachment {
  key: string
  file?: File
  attachment?: ChatAttachment
  progress: number
  error?: string
  preview?: string
}
export interface ChatEntry {
  id: number
  title: string
  version: number
  runId: string
  cursor: number
  status: string
  messages: ChatMessage[]
  total: number
  hasMore: boolean
  settings: ChatSettings
  context?: ChatContext
  draft: string
  uploads: DraftAttachment[]
  loading: boolean
  sending: boolean
  connected: boolean
  error: string
  notice: string
  revision: number
  request?: ChatStart
}
const errorText = (e: any) => String(e?.message || e)
const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v))

function waitToReattach(ms: number, signal: AbortSignal) {
  return new Promise<void>((resolve) => {
    if (signal.aborted) {
      resolve()
      return
    }
    let timer: ReturnType<typeof setTimeout>
    function finish() {
      clearTimeout(timer)
      signal.removeEventListener('abort', finish)
      resolve()
    }
    timer = setTimeout(finish, ms)
    signal.addEventListener('abort', finish, { once: true })
  })
}

export const useAiChatStore = defineStore('aiChat', () => {
  const account = useAppAccountStore()
  const entries = reactive<Record<number, ChatEntry>>({})
  const providers = ref<AIProvider[]>([])
  const serverDefaults = ref(defaultChatSettings())
  const localDefaults = ref<ChatSettings>()
  const ready = ref(false)
  const hasLocalDefaults = computed(() => !!localDefaults.value)
  const defaults = computed(() => {
    const settings = clone(localDefaults.value ?? serverDefaults.value)
    if (!settings.providerId) {
      const base = serverDefaults.value
      const provider = providers.value.find(p => p.id === base.providerId)
        ?? providers.value.find(p => p.isDefault) ?? providers.value[0]
      if (provider) {
        settings.providerId = provider.id
        settings.model = provider.id === base.providerId ? base.model || provider.model : provider.model
      }
    }
    else if (!settings.model) {
      // Older defaults could leave the model blank to use that provider's own default.
      settings.model = providers.value.find(p => p.id === settings.providerId)?.model ?? ''
    }
    return settings
  })
  const listRevision = ref(0)
  let draftSequence = 0
  let epoch = 0
  let initializing: Promise<void> | undefined
  const viewers = new Map<ChatEntry, number>()
  const connections = new Map<ChatEntry, AbortController>()
  const refreshes = new Map<ChatEntry, Promise<void>>()
  function entry(id: number) {
    return entries[id] ||= { id, title: '', version: 0, runId: '', cursor: 0, status: 'idle', messages: [], total: 0, hasMore: false, settings: clone(defaults.value), draft: '', uploads: [], loading: false, sending: false, connected: false, error: '', notice: '', revision: 0 }
  }
  function create() {
    if (ready.value) {
      reloadLocalDefaults()
    }
    return entry(--draftSequence).id
  }
  function reloadLocalDefaults() {
    const key = account.token && localChatDefaultsKey(account.userId)
    try {
      const raw = key ? localStorage.getItem(key) : null
      localDefaults.value = raw ? validateLocalChatDefaults(JSON.parse(raw)) : undefined
    }
    catch {
      localDefaults.value = undefined
    }
  }
  function writeLocalDefaults(value?: ChatSettings) {
    const key = account.token && localChatDefaultsKey(account.userId)
    if (!key) {
      throw new Error(i18n.global.t('aiAssistant.defaultsAccountUnavailable'))
    }
    try {
      if (value) {
        localStorage.setItem(key, JSON.stringify(value))
      }
      else {
        localStorage.removeItem(key)
      }
    }
    catch {
      throw new Error(i18n.global.t('aiAssistant.defaultsStorageUnavailable'))
    }
    localDefaults.value = value
  }
  function saveLocalDefaults(value: ChatSettings) {
    const settings = validateLocalChatDefaults(value)
    if (!settings) {
      throw new Error(i18n.global.t('aiAssistant.defaultsInvalid'))
    }
    if (settings.providerId && !hasChatModel(providers.value, settings)) {
      throw new Error(i18n.global.t('aiAssistant.modelUnavailable'))
    }
    if (settings.summaryProviderId && !hasChatModel(providers.value, { providerId: settings.summaryProviderId, model: settings.summaryModel })) {
      throw new Error(i18n.global.t('aiAssistant.summaryModelUnavailable'))
    }
    writeLocalDefaults(settings)
  }
  function clearLocalDefaults() {
    writeLocalDefaults()
  }
  async function initialize() {
    if (ready.value) {
      return
    }
    const generation = epoch
    if (initializing) {
      return initializing
    }
    const pending = Promise.all([aiApi.providers(), aiChatApi.defaults()]).then(([ps, settings]) => {
      if (generation !== epoch) {
        return
      }
      providers.value = ps
      serverDefaults.value = settings
      reloadLocalDefaults()
      // Views may mount a blank draft before the catalogue and defaults arrive.
      for (const e of Object.values(entries)) {
        if (e.id < 0 && !e.settings.providerId) {
          e.settings = clone(defaults.value)
        }
      }
      ready.value = true
    }).finally(() => {
      if (initializing === pending) {
        initializing = undefined
      }
    })
    initializing = pending
    return pending
  }
  async function reloadProviders() {
    if (!ready.value) {
      return
    }
    const generation = epoch
    const ps = await aiApi.providers()
    if (generation === epoch) {
      providers.value = ps
    }
  }
  function applySnapshot(e: ChatEntry, s: ChatSnapshot) {
    if (s.version < e.version) {
      return
    }
    if (s.runId === e.runId && s.status === 'running' && s.lastEventId < e.cursor) {
      return
    }
    const tailIDs = new Set((s.messages || []).map(m => m.id))
    const start = e.messages.findIndex(m => tailIDs.has(m.id))
    const prefix = start > 0 ? e.messages.slice(0, start) : []
    e.messages = [...prefix, ...(s.messages || [])].map(m => ({ ...m, steps: m.steps || [], segments: m.segments || [] }))
    Object.assign(e, { id: s.conversationId, title: s.title, version: s.version, runId: s.runId || '', cursor: s.lastEventId || 0, status: s.status, total: s.total, hasMore: s.total > e.messages.length, settings: s.settings, context: s.context })
    e.revision++
  }
  function applyEvent(e: ChatEntry, ev: Record<string, any>) {
    if (ev.sync) {
      applySnapshot(e, ev.sync)
      return
    }
    if (ev.runId !== e.runId) {
      throw new Error('SSE run changed')
    }
    if (ev.eventId <= e.cursor) {
      return
    }
    if (ev.eventId !== e.cursor + 1) {
      throw new Error('SSE cursor gap')
    }
    e.cursor = ev.eventId
    e.error = ''
    const m = e.messages.at(-1)
    if (!m || m.role !== 'assistant') {
      throw new Error('SSE assistant missing')
    }
    const segs = m.segments ||= []
    for (const type of ['text', 'reasoning'] as const) {
      const key = type === 'text' ? 'content' : 'reasoning'
      const chunk = ev[key]
      if (!chunk) {
        continue
      }
      m[key] = (m[key] || '') + chunk
      let tail = segs.at(-1)
      if (tail?.type !== type) {
        tail = { type, text: '' }
        segs.push(tail)
      }
      tail.text = (tail.text || '') + chunk
    }
    if (ev.step?.type === 'tool') {
      const { id, name, detail, module, source, risk, nodeId, nodeName } = ev.step
      segs.push({ type: 'tool', id, name, args: detail, module, source, risk, nodeId, nodeName, status: 'running' })
    }
    if (ev.step_progress) {
      const { id, progress } = ev.step_progress
      const seg = segs.findLast(s => s.type === 'tool' && !s.done && s.id === id)
      if (seg && progress?.phase) {
        const phases = seg.phases ||= seg.progress ? [seg.progress.phase] : []
        if (seg.progress?.phase !== progress.phase && phases.length < 12) {
          phases.push(progress.phase)
        }
        seg.progress = progress
      }
    }
    if (ev.step_result) {
      const r = ev.step_result
      const seg = segs.findLast(s => s.type === 'tool' && s.name === r.name && (!r.id || s.id === r.id))
      if (seg && !seg.done) {
        Object.assign(seg, { durationMs: r.durationMs, view: r.view, summary: r.detail, output: r.output, outputId: r.outputId, status: r.status, done: true })
      }
    }
    if (ev.ask) {
      const seg = [...segs].reverse().find(s => s.type === 'tool' && !s.done)
      if (seg) {
        Object.assign(seg, { askId: ev.ask.id, risk: ev.ask.risk, status: 'waiting' })
      }
    }
    if (ev.ask_result) {
      const seg = segs.find(s => s.askId === ev.ask_result.id)
      if (seg) {
        const { approved, reason } = ev.ask_result
        const statuses: Record<string, string> = { timeout: '已超时', interrupted: '已中断', denied: '已拒绝' }
        Object.assign(seg, { done: !approved, status: approved ? 'running' : statuses[reason] || '已拒绝' })
      }
    }
    if (ev.ask_user) {
      segs.push({ type: 'question', askId: ev.ask_user.id, questions: ev.ask_user.questions, status: 'waiting' })
    }
    if (ev.ask_user_result) {
      const seg = segs.find(s => s.askId === ev.ask_user_result.id)
      if (seg) {
        Object.assign(seg, { done: true, status: ev.ask_user_result.cancelled ? '已取消' : '已回答', summary: ev.ask_user_result.answer })
      }
    }
    if (ev.knowledge) {
      m.knowledge = ev.knowledge
    }
    if (ev.context) {
      e.context = ev.context
    }
    if (ev.compact_error) {
      e.notice = ev.compact_error
    }
    if (ev.error) {
      m.error = true
      m.content += `\n\n${ev.error}`
      segs.push({ type: 'text', text: ev.error })
    }
    if (ev.done) {
      e.status = ev.status || 'done'
      m.pending = false
      m.durationMs = ev.durationMs
      for (const seg of segs) {
        if ((seg.type === 'tool' || seg.type === 'question') && !seg.done) {
          Object.assign(seg, { done: true, status: '已中断' })
        }
      }
      listRevision.value++
    }
    e.revision++
  }
  function connect(e: ChatEntry) {
    if (e.id <= 0 || e.status !== 'running' || !viewers.get(e) || connections.has(e)) {
      return
    }
    const controller = markRaw(new AbortController())
    connections.set(e, controller)
    const generation = epoch
    void (async () => {
      let noProgress = 0
      while (!controller.signal.aborted && e.status === 'running') {
        if (generation !== epoch) {
          break
        }
        const initialRun = e.runId
        const initialCursor = e.cursor
        let queue: Record<string, any>[] = []
        let timer: ReturnType<typeof setTimeout> | undefined
        const streamController = new AbortController()
        const abortStream = () => streamController.abort()
        controller.signal.addEventListener('abort', abortStream, { once: true })
        const flush = () => {
          clearTimeout(timer)
          timer = undefined
          if (controller.signal.aborted || generation !== epoch) {
            queue = []
            return
          }
          for (const ev of queue) {
            try {
              applyEvent(e, ev)
              if (e.status !== 'running') {
                streamController.abort()
                break
              }
            }
            catch {
              streamController.abort()
              break
            }
          }
          queue = []
        }
        try {
          e.connected = true
          await readChatStream(e.id, e.runId, e.cursor, streamController.signal, (ev) => {
            queue.push(ev)
            // Timers flush hidden tabs too; rAF alone would stall background rendering.
            timer ||= setTimeout(flush, 32)
          })
        }
        catch {
          // A cursor gap, terminal abort, or transport failure is resolved below
          // against the server state, not by resubmitting the chat request.
        }
        finally {
          flush()
          controller.signal.removeEventListener('abort', abortStream)
          if (connections.get(e) === controller) {
            e.connected = false
          }
        }
        if (controller.signal.aborted || generation !== epoch || e.status !== 'running') {
          break
        }
        // A clean EOF is also a disconnect if the run never reported a terminal event.
        try {
          const snapshot = await aiChatApi.snapshot(e.id, 0, controller.signal)
          if (controller.signal.aborted || generation !== epoch) {
            break
          }
          applySnapshot(e, snapshot)
        }
        catch {
          // Retain the last confirmed content when the snapshot is also unavailable.
        }
        if (controller.signal.aborted || generation !== epoch) {
          break
        }
        if (e.status !== 'running') {
          e.error = ''
          break
        }
        noProgress = e.runId !== initialRun || e.cursor > initialCursor ? 0 : noProgress + 1
        if (noProgress >= 5) {
          e.error = i18n.global.t('aiAssistant.connectionRetryLimit')
          break
        }
        e.error = i18n.global.t('aiAssistant.connectionLost')
        await waitToReattach(Math.min(8000, 600 * 2 ** noProgress), controller.signal)
      }
    })().finally(() => {
      if (connections.get(e) === controller) {
        connections.delete(e)
        e.connected = false
      }
    })
  }
  async function refresh(e: ChatEntry) {
    if (e.id <= 0) {
      return
    }
    const existing = refreshes.get(e)
    if (existing) {
      return existing
    }
    const generation = epoch
    e.loading = !e.messages.length
    const promise = (async () => {
      try {
        const s = await aiChatApi.snapshot(e.id)
        if (generation !== epoch) {
          return
        }
        if (!connections.has(e)) {
          applySnapshot(e, s)
        }
        e.error = ''
        connect(e)
      }
      catch (err) {
        e.error = errorText(err)
      }
      finally {
        e.loading = false
        refreshes.delete(e)
      }
    })()
    refreshes.set(e, promise)
    return promise
  }
  function observe(e: ChatEntry) {
    viewers.set(e, (viewers.get(e) || 0) + 1)
    void refresh(e)
    return () => {
      const n = (viewers.get(e) || 1) - 1
      if (n > 0) {
        viewers.set(e, n)
      }
      else {
        viewers.delete(e)
        connections.get(e)?.abort()
        connections.delete(e)
      }
    }
  }
  async function send(e: ChatEntry, scene = '/', focus = '') {
    if (e.sending || e.status === 'running' || (!e.draft.trim() && !e.uploads.length)) {
      return e.id
    }
    if (e.uploads.some(u => !u.attachment || u.error)) {
      throw new Error('附件尚未就绪')
    }
    if (ready.value && e.id < 0 && !e.request && !hasChatModel(providers.value, e.settings)) {
      throw new Error(i18n.global.t('aiAssistant.modelUnavailable'))
    }
    const body: ChatStart = { conversationId: Math.max(0, e.id), requestId: createUuid(), version: e.id > 0 ? e.version : undefined, content: e.draft, attachmentIds: e.uploads.map(u => u.attachment!.id), settings: clone(e.settings), scene, focus }
    if (e.request && (e.request.content !== body.content || JSON.stringify(e.request.attachmentIds) !== JSON.stringify(body.attachmentIds))) {
      throw new Error('请先重试上一次发送以确认结果')
    }
    const generation = epoch
    e.sending = true
    e.error = ''
    e.request ||= body
    try {
      const s = await aiChatApi.start(e.request)
      if (generation !== epoch) {
        throw new Error('Account changed during send')
      }
      const oldID = e.id
      applySnapshot(e, s)
      entries[s.conversationId] = e
      // Keep the draft alias until every selecting view has followed its assigned ID.
      if (oldID < 0) {
        entries[oldID] = e
      }
      e.draft = ''
      for (const u of e.uploads) {
        if (u.preview) {
          URL.revokeObjectURL(u.preview)
        }
      }
      e.uploads = []
      e.request = undefined
      listRevision.value++
      connect(e)
      return s.conversationId
    }
    catch (err) {
      e.error = errorText(err)
      if (err && typeof err === 'object' && 'code' in err) {
        e.request = undefined
        await refresh(e)
      }
      throw err
    }
    finally {
      e.sending = false
    }
  }
  async function retryUpload(e: ChatEntry, key: string) {
    const u = e.uploads.find(u => u.key === key)
    if (!u?.file) {
      return
    }
    const generation = epoch
    u.error = undefined
    u.progress = 0
    try {
      const attachment = await aiChatApi.upload(u.file, n => u.progress = n)
      if (generation !== epoch) {
        return
      }
      if (!e.uploads.includes(u)) {
        await aiChatApi.removeAttachment(attachment.id)
        return
      }
      u.attachment = attachment
      u.progress = 100
    }
    catch (err) {
      u.error = errorText(err)
    }
  }
  function upload(e: ChatEntry, files: File[]) {
    for (const file of files.slice(0, Math.max(0, 10 - e.uploads.length))) {
      const item: DraftAttachment = { key: createUuid(), file: markRaw(file), progress: 0, preview: file.type.startsWith('image/') ? URL.createObjectURL(file) : undefined }
      e.uploads.push(item)
      void retryUpload(e, item.key)
    }
  }
  function removeUpload(e: ChatEntry, key: string) {
    const u = e.uploads.find(u => u.key === key)
    if (!u) {
      return
    }
    e.uploads = e.uploads.filter(u => u.key !== key)
    if (u.preview) {
      URL.revokeObjectURL(u.preview)
    }
    if (u.attachment) {
      void aiChatApi.removeAttachment(u.attachment.id).catch(() => {

      })
    }
  }
  async function older(e: ChatEntry) {
    if (!e.hasMore || e.loading) {
      return
    }
    e.loading = true
    try {
      const s = await aiChatApi.snapshot(e.id, e.total - e.messages.length)
      const ids = new Set(e.messages.map(m => m.id))
      e.messages.unshift(...s.messages.filter(m => !ids.has(m.id)))
      e.hasMore = e.messages.length < e.total
    }
    catch (err) {
      e.error = errorText(err)
    }
    finally {
      e.loading = false
    }
  }
  async function stop(e: ChatEntry) {
    try {
      await aiChatApi.stop(e.id, e.runId)
    }
    catch (err) {
      e.error = errorText(err)
    }
  }
  async function saveConversationSettings(e: ChatEntry, value: ChatSettings) {
    const generation = epoch
    const settings = clone(value)
    if (e.id > 0) {
      await aiChatApi.update(e.id, { settings })
    }
    if (generation === epoch) {
      e.settings = settings
      void refresh(e)
    }
  }
  function reset() {
    epoch++
    for (const c of connections.values()) {
      c.abort()
    }
    for (const e of Object.values(entries)) {
      for (const u of e.uploads) {
        if (u.preview) {
          URL.revokeObjectURL(u.preview)
        }
      }
    }
    connections.clear()
    viewers.clear()
    refreshes.clear()
    for (const id of Object.keys(entries)) {
      delete entries[Number(id)]
    }
    providers.value = []
    initializing = undefined
    ready.value = false
    serverDefaults.value = defaultChatSettings()
    localDefaults.value = undefined
  }
  watch(() => account.token, reset, { flush: 'sync' })
  return { entries, providers, defaults, ready, hasLocalDefaults, listRevision, entry, create, initialize, reloadProviders, reloadLocalDefaults, saveLocalDefaults, clearLocalDefaults, saveConversationSettings, observe, refresh, send, upload, retryUpload, removeUpload, older, stop, applySnapshot }
})

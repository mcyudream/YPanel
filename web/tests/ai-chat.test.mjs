// Run with node --experimental-vm-modules --test tests/ai-chat.test.mjs.
import assert from 'node:assert/strict'
import fs from 'node:fs/promises'
// Node's built-in runner keeps these regressions dependency-free.
// eslint-disable-next-line test/no-import-node-test
import test from 'node:test'
import vm from 'node:vm'
import { createPinia, defineStore, setActivePinia } from 'pinia'
import ts from 'typescript'
import * as vue from 'vue'
import * as chatWindow from '../apps/core-arco-design-vue/src/utils/aiContextWindow.ts'
import * as modelCatalog from '../apps/core-arco-design-vue/src/utils/aiModelCatalog.ts'

const { chatModelCapabilities, chatWindowPreview, chatWindowShortcuts } = chatWindow
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms))
const cryptoWithoutUUID = { getRandomValues: crypto.getRandomValues.bind(crypto) }
const uuidV4 = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/
const defaults = () => ({ providerId: 1, model: 'mock', mode: 'confirm', maxRounds: 100, contextLimit: 32768, maxOutputTokens: 4096, autoCompact: true, compactThreshold: 0.8, retainTurns: 4, summaryProviderId: 0, summaryModel: '', systemPrompt: '', skills: [], memory: true, knowledge: true, tools: true })
const snapshot = (id = 1, content = 'base', status = 'running') => ({ conversationId: id, runId: `run-${id}`, title: `chat-${id}`, version: 1, status, lastEventId: 0, total: 2, hasMore: false, messages: [{ id: `u-${id}`, role: 'user', content: 'hi', steps: [] }, { id: `a-${id}`, role: 'assistant', content, pending: status === 'running', steps: [], segments: [{ type: 'text', text: content }] }], settings: defaults(), context: { tokens: 100, limit: 32768, outputReserve: 4096, estimated: true } })
const catalog = [
  { id: 1, name: 'Provider A', model: 'mock', models: 'mock, common', isDefault: true },
  { id: 2, name: 'Provider B', model: 'private-default', models: 'mock,common, common, ' },
]

async function fixture(browserCrypto = crypto, storage = new Map()) {
  setActivePinia(createPinia())
  const account = vue.reactive({ token: 'test-user', userId: 17 })
  const localStorage = {
    getItem: key => storage.get(key) ?? null,
    setItem: (key, value) => storage.set(key, value),
    removeItem: key => storage.delete(key),
  }
  const providerApi = { providers: async () => structuredClone(catalog) }
  const sockets = []
  const snapshots = new Map([[1, snapshot(1)], [2, snapshot(2, 'other', 'done')]])
  let requests = 0
  const api = {
    defaults: async () => defaults(),
    snapshot: async (id) => {
      requests++
      return structuredClone(snapshots.get(id))
    },
    start: async () => snapshot(3, '', 'running'),
    stop: async () => {},
  }
  const read = (id, runId, offset, signal, receive) => new Promise((resolve, reject) => {
    sockets.push({ id, runId, offset, signal, receive, resolve, reject })
    signal.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')), { once: true })
  })
  const context = vm.createContext({ console, setTimeout, clearTimeout, AbortController, crypto: browserCrypto, URL, DOMException, structuredClone, TextEncoder, localStorage })
  const modules = {
    vue,
    'pinia': { defineStore },
    '@/locales': { i18n: { global: { t: key => key } } },
    '@/api/modules/ai': { default: providerApi },
    '@/api/modules/aiChat': {
      aiChatApi: api,
      defaultChatSettings: () => ({ ...defaults(), providerId: 0, model: '', contextLimit: 0 }),
      readChatStream: read,
    },
    '@/store/modules/app/account': { useAppAccountStore: () => account },
    '@/utils/aiModelCatalog': modelCatalog,
    './aiContextWindow': chatWindow,
  }
  const compilerOptions = { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ESNext }
  async function load(file) {
    const source = await fs.readFile(new URL(`../apps/core-arco-design-vue/src/${file}.ts`, import.meta.url), 'utf8')
    return new vm.SourceTextModule(ts.transpileModule(source, { compilerOptions }).outputText, { context, identifier: file })
  }
  const uuidModule = await load('utils/uuid')
  const preferencesModule = await load('utils/aiChatPreferences')
  const module = await load('store/modules/aiChat')
  await module.link(async (name) => {
    if (name === '@/utils/uuid') {
      return uuidModule
    }
    if (name === '@/utils/aiChatPreferences') {
      return preferencesModule
    }
    const values = modules[name]
    assert.ok(values, name)
    return new vm.SyntheticModule(Object.keys(values), function () {
      for (const [k, v] of Object.entries(values)) {
        this.setExport(k, v)
      }
    }, { context })
  })
  await module.evaluate()
  return { store: module.namespace.useAiChatStore(), createUuid: uuidModule.namespace.createUuid, settingsKey: preferencesModule.namespace.localChatDefaultsKey, api, providerApi, sockets, snapshots, account, storage, localStorage, requests: () => requests }
}

test('UUID generation prefers the native API and preserves its receiver', async () => {
  const id = 'b76362cf-9f9d-4c42-8cbb-a06acfe4d7d8'
  const browserCrypto = {
    randomUUID() {
      assert.equal(this, browserCrypto)
      return id
    },
    getRandomValues() {
      assert.fail('native UUID generation should not use the fallback')
    },
  }
  const f = await fixture(browserCrypto)
  assert.equal(f.createUuid(), id)
})

test('UUID generation produces distinct v4 IDs without crypto.randomUUID', async () => {
  const f = await fixture(cryptoWithoutUUID)
  const ids = Array.from({ length: 100 }, () => f.createUuid())
  assert.equal(new Set(ids).size, ids.length)
  for (const id of ids) {
    assert.match(id, uuidV4)
  }
})

test('two views share one stream; completed reopen does not duplicate the answer', async () => {
  const f = await fixture()
  const e = f.store.entry(1)
  const leaveA = f.store.observe(e)
  const leaveB = f.store.observe(e)
  await sleep(10)
  assert.equal(f.sockets.length, 1)
  const socket = f.sockets[0]
  socket.receive({ runId: 'run-1', eventId: 1, content: ' delta' })
  socket.receive({ runId: 'run-1', eventId: 1, content: ' duplicate' })
  await sleep(50)
  assert.equal(e.messages.at(-1).content, 'base delta')
  leaveA()
  assert.equal(socket.signal.aborted, false)
  socket.receive({ runId: 'run-1', eventId: 2, done: true, status: 'done' })
  socket.resolve()
  await sleep(50)
  f.snapshots.set(1, snapshot(1, 'base delta', 'done'))
  leaveB()
  const leaveC = f.store.observe(e)
  await sleep(10)
  assert.equal(e.messages.length, 2)
  assert.equal(e.messages.at(-1).content, 'base delta')
  assert.equal(f.sockets.length, 1)
  leaveC()
})

test('tool phases survive snapshots and refusal remains the terminal call status', async () => {
  const f = await fixture()
  const e = f.store.entry(1)
  const leave = f.store.observe(e)
  await sleep(10)
  let socket = f.sockets[0]
  let eventId = 0
  const emit = ev => socket.receive({ ...ev, runId: 'run-1', eventId: ++eventId })
  emit({ reasoning: 'look' })
  emit({ content: ' now' })
  emit({ step: { type: 'tool', id: 'scan', name: 'get_disk_usage', risk: 'read', nodeId: '5', nodeName: 'fixture' } })
  emit({ step_progress: { id: 'scan', progress: { phase: 'directory' } } })
  emit({ step_progress: { id: 'scan', progress: { phase: 'usage', total: 6, completed: 2 } } })
  await sleep(50)
  const message = e.messages.at(-1)
  const scan = message.segments[3]
  assert.deepEqual(Array.from(message.segments, s => s.type), ['text', 'reasoning', 'text', 'tool'])
  assert.deepEqual(Array.from(scan.phases), ['directory', 'usage'])
  assert.equal(scan.progress.completed, 2)

  const resumed = snapshot(1)
  resumed.lastEventId = eventId
  resumed.messages[1] = JSON.parse(JSON.stringify(message))
  f.snapshots.set(1, resumed)
  socket.resolve()
  for (let i = 0; f.sockets.length < 2 && i < 40; i++) {
    await sleep(30)
  }
  assert.equal(f.sockets.length, 2)
  socket = f.sockets[1]
  assert.equal(socket.offset, eventId)
  emit({ step_progress: { id: 'scan', progress: { phase: 'usage', total: 6, completed: 6 } } })
  emit({ step_result: { id: 'scan', name: 'get_disk_usage', status: '完成', view: { total: 6 } } })
  emit({ step: { type: 'tool', id: 'write', name: 'write_file', risk: 'write' } })
  emit({ ask: { id: 'approval', risk: 'write' } })
  emit({ ask_result: { id: 'approval', reason: 'denied', approved: false } })
  emit({ step_result: { id: 'write', name: 'write_file', status: '完成' } })
  emit({ content: ' done' })
  emit({ done: true, status: 'done' })
  await sleep(55)
  const segs = e.messages.at(-1).segments
  assert.equal(e.status, 'done')
  assert.deepEqual(Array.from(segs[3].phases), ['directory', 'usage'])
  assert.equal(segs[3].progress.completed, 6)
  assert.equal(segs[3].view.total, 6)
  assert.equal(segs[4].status, '已拒绝')
  assert.equal(segs[5].text, ' done')
  leave()
})

test('switching aborts the viewer without stopping the task or mixing drafts', async () => {
  const f = await fixture()
  let stops = 0
  f.api.stop = async () => {
    stops++
  }
  const a = f.store.entry(1)
  const b = f.store.entry(2)
  a.draft = 'draft A'
  b.draft = 'draft B'
  const leave = f.store.observe(a)
  await sleep(10)
  leave()
  const enter = f.store.observe(b)
  await sleep(10)
  f.sockets[0].receive({ runId: 'run-1', eventId: 1, content: 'stale callback' })
  await sleep(50)
  assert.equal(a.messages.at(-1).content, 'base')
  assert.equal(b.messages.at(-1).content, 'other')
  assert.equal(a.draft, 'draft A')
  assert.equal(b.draft, 'draft B')
  assert.equal(stops, 0)
  enter()
})

test('cursor gaps abort promptly and fetch an atomic snapshot', async () => {
  const f = await fixture()
  const e = f.store.entry(1)
  const leave = f.store.observe(e)
  await sleep(10)
  const s = snapshot(1, 'atomic recovery')
  s.lastEventId = 8
  f.snapshots.set(1, s)
  f.sockets[0].receive({ runId: 'run-1', eventId: 8, content: 'gap' })
  await sleep(100)
  assert.equal(f.sockets[0].signal.aborted, true)
  assert.ok(f.requests() >= 2)
  assert.equal(e.messages.at(-1).content, 'atomic recovery')
  assert.equal(e.cursor, 8)
  leave()
})

test('clean SSE EOF while running fetches the terminal snapshot without restarting', async () => {
  const f = await fixture()
  let starts = 0
  f.api.start = async () => {
    starts++
  }
  const e = f.store.entry(1)
  const leave = f.store.observe(e)
  await sleep(10)
  f.snapshots.set(1, snapshot(1, 'saved partial reply', 'error'))
  f.sockets[0].resolve()
  await sleep(80)
  assert.equal(e.status, 'error')
  assert.equal(e.messages.at(-1).content, 'saved partial reply')
  assert.equal(e.error, '')
  assert.equal(f.sockets.length, 1)
  assert.equal(starts, 0)
  leave()
})

test('a terminal event closes the browser subscription without waiting for socket EOF', async () => {
  const f = await fixture()
  const e = f.store.entry(1)
  const leave = f.store.observe(e)
  await sleep(10)
  f.sockets[0].receive({ runId: 'run-1', eventId: 1, content: ' complete', done: true, status: 'done' })
  await sleep(65)
  assert.equal(f.sockets[0].signal.aborted, true)
  assert.equal(e.messages.at(-1).content, 'base complete')
  assert.equal(e.status, 'done')
  assert.equal(e.error, '')
  leave()
})

test('window preview reacts to model changes and preserves manual preferences', () => {
  const providers = [{
    id: 1,
    isDefault: true,
    model: 'wide',
    capabilities: '{"wide":{"contextLimit":262144,"maxOutputTokens":2048},"largest":{"contextLimit":1000000}}',
  }]
  const cfg = { ...defaults(), providerId: 1, model: 'wide', contextLimit: 0 }
  const preview = () => chatWindowPreview(cfg, chatModelCapabilities(providers, cfg))
  assert.equal(preview().limit, 262_144)
  assert.equal(preview().output, 2048)
  cfg.model = 'largest'
  assert.equal(preview().limit, 1_000_000)
  assert.equal(preview().output, 4096)
  cfg.model = 'unknown'
  assert.equal(preview().modelLimit, 0)
  assert.equal(preview().limit, 32_768)
  cfg.contextLimit = 65_536
  cfg.model = 'largest'
  assert.equal(preview().limit, 65_536)
  assert.deepEqual(chatWindowShortcuts.map(p => p.value), [262_144, 1_000_000])
})

test('a model name is scoped to its provider; duplicates within a provider are removed', () => {
  assert.deepEqual(modelCatalog.providerModels(catalog[1]), ['private-default', 'mock', 'common'])
  assert.equal(modelCatalog.hasChatModel(catalog, { providerId: 1, model: 'common' }), true)
  assert.equal(modelCatalog.hasChatModel(catalog, { providerId: 2, model: 'common' }), true)
  assert.equal(modelCatalog.hasChatModel(catalog, { providerId: 1, model: 'private-default' }), false)
  assert.equal(modelCatalog.hasChatModel(catalog, { providerId: 3, model: 'common' }), false)
})

test('saving and clearing local defaults only affects new drafts', async () => {
  const f = await fixture()
  const preInitDraft = f.store.entry(f.store.create())
  await f.store.initialize()
  assert.equal(preInitDraft.settings.model, 'mock')
  preInitDraft.draft = 'existing draft'
  const saved = f.store.entry(2)
  f.store.applySnapshot(saved, f.snapshots.get(2))
  const input = {
    ...defaults(),
    providerId: 2,
    model: 'common',
    mode: 'read_only',
    summaryProviderId: 1,
    summaryModel: 'common',
    contextLimit: 1_000_000,
    temperature: 0,
    skills: ['first'],
    memory: false,
    apiKey: 'not-a-real-key',
    messages: [{ content: 'not a default setting' }],
  }
  f.store.saveLocalDefaults(input)
  const key = f.settingsKey(17)
  const persisted = JSON.parse(f.storage.get(key))
  assert.equal('apiKey' in persisted, false)
  assert.equal('messages' in persisted, false)
  assert.deepEqual(persisted.skills, ['first'])
  input.skills.push('another')
  assert.equal(f.store.hasLocalDefaults, true)
  assert.equal(preInitDraft.settings.providerId, 1)
  assert.equal(preInitDraft.settings.mode, 'confirm')
  assert.equal(preInitDraft.draft, 'existing draft')
  assert.equal(saved.settings.providerId, 1)
  assert.equal(saved.messages.at(-1).content, 'other')
  const newDraft = f.store.entry(f.store.create())
  for (const key of ['providerId', 'model', 'mode', 'summaryProviderId', 'summaryModel', 'contextLimit', 'temperature', 'memory']) {
    assert.equal(newDraft.settings[key], persisted[key])
  }
  await f.store.saveConversationSettings(newDraft, { ...newDraft.settings, model: 'mock', skills: ['only this draft'] })
  assert.equal(newDraft.settings.model, 'mock')
  const nextDraft = f.store.entry(f.store.create())
  assert.equal(nextDraft.settings.model, 'common')
  assert.equal(nextDraft.settings.skills.join(','), 'first')
  f.store.clearLocalDefaults()
  assert.equal(f.store.hasLocalDefaults, false)
  assert.equal(f.storage.has(key), false)
  assert.equal(f.store.entry(f.store.create()).settings.mode, 'confirm')
  assert.equal(nextDraft.settings.mode, 'read_only')
})

test('browser defaults survive reload and are isolated by authenticated user', async () => {
  const f = await fixture()
  await f.store.initialize()
  f.store.saveLocalDefaults({ ...defaults(), model: 'common' })
  const reloaded = await fixture(crypto, f.storage)
  const early = reloaded.store.entry(reloaded.store.create())
  assert.equal(early.settings.providerId, 0)
  await reloaded.store.initialize()
  assert.equal(early.settings.model, 'common')
  reloaded.account.token = ''
  reloaded.account.userId = 0
  assert.equal(reloaded.store.hasLocalDefaults, false)
  assert.deepEqual(Object.keys(reloaded.store.entries), [])
  assert.throws(() => reloaded.store.clearLocalDefaults(), /defaultsAccountUnavailable/)
  reloaded.account.userId = 42
  reloaded.account.token = 'another-fixture-user'
  await reloaded.store.initialize()
  assert.equal(reloaded.store.entry(reloaded.store.create()).settings.model, 'mock')
  reloaded.store.saveLocalDefaults({ ...defaults(), providerId: 2, model: 'private-default' })
  assert.equal(reloaded.storage.size, 2)
  reloaded.account.userId = 17
  reloaded.account.token = 'test-user-new-login'
  await reloaded.store.initialize()
  assert.equal(reloaded.store.entry(reloaded.store.create()).settings.model, 'common')
  reloaded.store.clearLocalDefaults()
  assert.equal(reloaded.storage.has(f.settingsKey(42)), true)
})

test('late catalogue and defaults from a previous login cannot overwrite current drafts', async () => {
  const f = await fixture()
  const original = f.api.defaults
  let resolvePrevious
  f.api.defaults = () => new Promise(resolve => resolvePrevious = resolve)
  const previous = f.store.initialize()
  f.account.token = 'next'
  f.account.userId = 42
  f.api.defaults = original
  const current = f.store.entry(f.store.create())
  await f.store.initialize()
  assert.equal(current.settings.model, 'mock')
  resolvePrevious({ ...defaults(), model: 'common', mode: 'full' })
  await previous
  assert.equal(current.settings.model, 'mock')
  assert.equal(f.store.defaults.mode, 'confirm')
})

test('a legacy empty model inherits only the selected provider default', async () => {
  const f = await fixture()
  f.api.defaults = async () => ({ ...defaults(), providerId: 2, model: '' })
  await f.store.initialize()
  const draft = f.store.entry(f.store.create())
  assert.equal(draft.settings.providerId, 2)
  assert.equal(draft.settings.model, 'private-default')
  f.account.userId = 0
  assert.throws(() => f.store.saveLocalDefaults(draft.settings), /defaultsAccountUnavailable/)
  assert.equal(f.storage.size, 0)
})

test('corrupt, out of range, or inaccessible storage cannot leave partially applied defaults', async () => {
  const f = await fixture()
  const key = f.settingsKey(17)
  f.storage.set(key, '{incomplete')
  await f.store.initialize()
  assert.equal(f.store.hasLocalDefaults, false)
  for (const invalid of [
    { ...defaults(), mode: 'unknown' },
    { ...defaults(), contextLimit: 2048, maxOutputTokens: 2048 },
    { ...defaults(), systemPrompt: '字'.repeat(11000) },
    { ...defaults(), skills: ['first', 2] },
  ]) {
    f.storage.set(key, JSON.stringify(invalid))
    const draft = f.store.entry(f.store.create())
    assert.equal(draft.settings.model, 'mock')
    assert.equal(f.store.hasLocalDefaults, false)
    assert.throws(() => f.store.saveLocalDefaults(invalid), /defaultsInvalid/)
  }
  f.store.saveLocalDefaults({ ...defaults(), model: 'common' })
  const deny = () => {
    throw new DOMException('blocked', 'SecurityError')
  }
  f.localStorage.setItem = deny
  f.localStorage.removeItem = deny
  assert.throws(() => f.store.saveLocalDefaults(defaults()), /defaultsStorageUnavailable/)
  assert.throws(() => f.store.clearLocalDefaults(), /defaultsStorageUnavailable/)
  assert.equal(f.store.defaults.model, 'common')
  assert.equal(JSON.parse(f.storage.get(key)).model, 'common')
  f.localStorage.getItem = deny
  assert.equal(f.store.entry(f.store.create()).settings.model, 'mock')
})

test('an unavailable local model is not silently replaced, even when another provider offers its name', async () => {
  const f = await fixture()
  await f.store.initialize()
  const selected = { ...defaults(), providerId: 2, model: 'common' }
  f.store.saveLocalDefaults(selected)
  f.providerApi.providers = async () => [catalog[0]]
  await f.store.reloadProviders()
  const entry = f.store.entry(f.store.create())
  entry.draft = 'keep the draft'
  let starts = 0
  f.api.start = async () => {
    starts++
    return snapshot(3, '', 'done')
  }
  assert.equal(entry.settings.providerId, 2)
  assert.equal(entry.settings.model, 'common')
  await assert.rejects(f.store.send(entry), /modelUnavailable/)
  assert.throws(() => f.store.saveLocalDefaults(selected), /modelUnavailable/)
  assert.equal(starts, 0)
  assert.equal(entry.draft, 'keep the draft')
  Object.assign(entry.settings, { providerId: 1, model: 'common' })
  await f.store.send(entry)
  assert.equal(starts, 1)
  assert.equal(f.store.defaults.providerId, 2)
})

for (const [name, browserCrypto] of [['native UUID', crypto], ['HTTP crypto', cryptoWithoutUUID]]) {
  test(`failed send retains its draft and idempotency key (${name})`, async () => {
    const f = await fixture(browserCrypto)
    const e = f.store.entry(f.store.create())
    e.draft = 'please keep this'
    const keys = []
    f.api.start = async (body) => {
      keys.push(body.requestId)
      if (keys.length === 1) {
        throw new Error('network')
      }
      return snapshot(3, '', 'done')
    }
    await assert.rejects(f.store.send(e), /network/)
    assert.equal(e.draft, 'please keep this')
    await f.store.send(e)
    assert.match(keys[0], uuidV4)
    assert.equal(keys[0], keys[1])
    assert.equal(e.draft, '')
    assert.equal(e.id, 3)
  })
}

test('attachments upload and send without crypto.randomUUID', async () => {
  const f = await fixture(cryptoWithoutUUID)
  const e = f.store.entry(f.store.create())
  const files = [new File(['first'], 'same.txt', { type: 'text/plain' }), new File(['second'], 'same.txt', { type: 'text/plain' })]
  let uploads = 0
  f.api.upload = async (file, progress) => {
    progress(100)
    return { id: `attachment-${++uploads}`, name: file.name, mime: file.type, size: file.size, kind: 'text' }
  }
  f.store.upload(e, files)
  await sleep(10)
  const keys = e.uploads.map(u => u.key)
  assert.equal(keys.length, 2)
  assert.equal(new Set(keys).size, 2)
  for (const u of e.uploads) {
    assert.match(u.key, uuidV4)
    assert.equal(u.progress, 100)
    assert.ok(u.attachment)
    assert.equal(u.error, undefined)
  }
  e.draft = 'read both attachments'
  f.api.start = async (body) => {
    assert.match(body.requestId, uuidV4)
    assert.ok(!keys.includes(body.requestId))
    assert.equal(body.attachmentIds.join(','), 'attachment-1,attachment-2')
    return snapshot(3, '', 'done')
  }
  await f.store.send(e)
  assert.equal(e.draft, '')
  assert.equal(e.uploads.length, 0)
})

test('logout clears conversations and rejects in-flight data from the old account', async () => {
  const f = await fixture()
  const e = f.store.entry(f.store.create())
  e.draft = 'private'
  let complete
  f.api.start = () => new Promise(resolve => complete = resolve)
  const pending = f.store.send(e)
  f.account.token = ''
  await vue.nextTick()
  complete(snapshot(3, 'previous user data', 'done'))
  await assert.rejects(pending, /Account changed/)
  assert.deepEqual(Object.keys(f.store.entries), [])
})

test('a stale HTTP snapshot cannot overwrite a newer run or rewind its cursor', async () => {
  const f = await fixture()
  const e = f.store.entry(1)
  const latest = snapshot(1, 'latest answer')
  latest.version = 2
  latest.lastEventId = 20
  f.store.applySnapshot(e, latest)
  f.store.applySnapshot(e, snapshot(1, 'old history'))
  const oldCursor = snapshot(1, 'old cursor')
  oldCursor.version = 2
  oldCursor.lastEventId = 8
  f.store.applySnapshot(e, oldCursor)
  assert.equal(e.messages.at(-1).content, 'latest answer')
  assert.equal(e.cursor, 20)
})

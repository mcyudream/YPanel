import assert from 'node:assert/strict'
import { readdir, readFile } from 'node:fs/promises'
// eslint-disable-next-line test/no-import-node-test
import test from 'node:test'
import { toolCatalog, toolSpec } from '../apps/core-arco-design-vue/src/components/YdAiChat/toolCatalog.ts'
import { timeline, toolData } from '../apps/core-arco-design-vue/src/components/YdAiChat/toolResults.ts'

const result = (name, data, args) => ({ type: 'tool', name, done: true, risk: 'read', output: JSON.stringify(data), args: JSON.stringify(args) })
const view = seg => toolData(seg, toolSpec(seg.name, true), true)

test('every built-in tool has a presentation entry', async () => {
  const service = new URL('../../core/internal/service/', import.meta.url)
  const files = (await readdir(service)).filter(name => name.endsWith('.go') && !name.endsWith('_test.go'))
  const defs = await Promise.all(files.map(name => readFile(new URL(name, service), 'utf8')))
  const names = new Set(['load_tools', 'read_attachment'])
  for (const code of defs) {
    for (const [, name] of code.matchAll(/Name:\s*"([a-z_0-9]+)",\s*Module:/g)) {
      names.add(name)
    }
  }
  assert.deepEqual(Object.keys(toolCatalog).sort(), [...names].sort())
})

test('every presentation kind has a renderer and every tool has useful metadata', () => {
  const kinds = new Set(Object.values(toolCatalog).map(spec => spec[1]))
  const renderers = new Set(['action', 'document', 'links', 'overview', 'disk', 'state', 'rank', 'terminal', 'facts', 'log', 'list', 'task', 'files', 'table', 'private', 'cert', 'http', 'trend', 'external'])
  for (const kind of kinds) assert.ok(renderers.has(kind), `missing renderer for ${kind}`)
  for (const [name, [, kind, fields]] of Object.entries(toolCatalog)) {
    assert.equal(typeof name, 'string')
    assert.ok(name.length > 0)
    assert.ok(typeof kind === 'string' && kind.length > 0)
    assert.ok(typeof fields === 'string')
  }
})

test('all registered tools have a visible fallback for a representative result', () => {
  const fixture = {
    action: '已完成',
    document: '正文',
    links: { items: [{ title: '来源', url: 'https://example.com', snippet: '摘要' }] },
    overview: { cpuPercent: 10, memPercent: 20 },
    disk: { total: 100, items: [{ name: 'data', path: '/data', size: 100, isDir: true }] },
    state: { items: [{ name: 'item', status: 'running', enabled: true, online: true }] },
    rank: { items: [{ name: 'item', size: 100, sizeMb: 1 }] },
    terminal: 'exit=0 ok',
    facts: { message: 'ok', status: 'running' },
    log: 'line 1\nline 2',
    list: { items: [{ name: 'item', type: 'demo' }] },
    task: { task: { id: 1 }, status: 'running', log: 'working' },
    files: { entries: [{ name: 'item', path: '/item', size: 1, isDir: false }] },
    table: { columns: ['name'], rows: [['item']] },
    private: {},
    cert: { items: [{ domain: 'example.com', notAfter: '2099-01-01' }] },
    http: 'HTTP 200, 0.1s',
    trend: { items: [{ time: 'now', cpu: 1, mem: 2 }] },
  }
  for (const [name, [, kind]] of Object.entries(toolCatalog)) {
    const value = fixture[kind]
    const seg = { type: 'tool', name, done: true, risk: 'read', output: typeof value === 'string' ? value : JSON.stringify(value) }
    const model = toolData(seg, toolSpec(name, true), true)
    const visible = model.text || model.headline || model.items.length || model.badges.length || model.plot.rows.length || model.columns.length || model.links.length || model.taskId
    assert.ok(visible || name === 'ask_user', `${name} has no visible fallback`)
  }
})

test('disk totals are bytes; large results still plot after raw preview truncation', () => {
  const seg = result('get_disk_usage', null)
  seg.output = '{"items": [{"name":"logs","size":…'
  seg.outputId = 'file-test'
  seg.view = { total: 816245479, items: [{ name: 'logs', size: 816245479, isDir: true, path: '/var/log' }] }
  const model = view(seg)
  assert.equal(model.headline, '778.4 MiB')
  assert.equal(model.total, null)
  assert.deepEqual(model.plot.rows.map(r => [r.label, r.value, r.path]), [['logs', 100, '/var/log']])
})

test('zero GPU load differs from missing GPU or missing metrics', () => {
  const data = { cpuPercent: 0, memPercent: 0, gpu: { devices: [{ name: 'GPU zero', utilization: 0, temperature: 0 }] } }
  const model = view(result('get_overview', data))
  assert.equal(model.plot.rows[2].text, '0% · 0 °C')
  assert.equal(model.plot.rows[3].value, null)
  assert.deepEqual(view(result('get_overview', {})).extras, ['GPU 未上报'])
  assert.deepEqual(view(result('get_overview', { gpu: { devices: [] } })).extras, ['未检测到 GPU'])
})

test('group only adjacent read calls and keep writes, prose and reasoning in place', () => {
  const calls = [
    { type: 'reasoning', text: 'plan' },
    result('get_disk_usage', {}),
    result('get_disk_usage', {}),
    { type: 'text', text: 'then' },
    result('get_disk_usage', {}),
    { ...result('get_disk_usage', {}), risk: 'danger' },
    { type: 'tool', name: 'ask_user' },
    { type: 'question' },
  ]
  assert.deepEqual(timeline(calls).map(g => [g.start, g.calls.length]), [[0, 1], [1, 2], [3, 1], [4, 1], [5, 1], [7, 1]])
})

test('sources link to safe web URLs, and task submission is not a task success', () => {
  const links = view(result('web_search', { items: [{ url: 'https://example.com' }, { url: 'javascript:alert(1)' }, { url: 'https://user:pass@example.com' }] })).links
  assert.deepEqual(links.map(it => it.host), ['example.com'])
  const task = view(result('store_install_app', { task: { id: 5 } }))
  assert.equal(task.taskId, 5)
  assert.equal(task.badges[0].value, '已提交')
})

test('specialized database, security, network and application views keep important fields', () => {
  const redis = view(result('redis_get_key', { name: 'cache', type: 'hash', ttl: 60, length: 2, hash: { a: '1', b: '2' } }))
  assert.deepEqual(redis.columns, ['字段', '值'])
  assert.equal(redis.cells.length, 2)
  const security = view(result('get_network_security', { firewall: { enabled: true, rules: [{ port: 80, proto: 'tcp' }] }, natRules: [], hostsRecords: [{}], dnsRecords: [] }))
  assert.ok(security.items.some(item => item.label === '放行规则' && item.detail === '1 条'))
  const fail2ban = view(result('list_fail2ban', { available: true, jails: [{ name: 'sshd', banned: ['1.2.3.4'], total: 1 }] }))
  assert.equal(fail2ban.items[0].value, '1 个')
  const detail = view(result('store_app_detail', { version: '1.2.3', formFields: [{ envKey: 'DB_HOST', required: true, type: 'text' }], optionalServices: [{ id: 'worker', label: 'Worker' }] }))
  assert.ok(detail.items.some(item => item.label === 'DB_HOST'))
  assert.ok(detail.items.some(item => item.label === '可选组件'))
})

test('task ids are found in nested async results and plain task queries', () => {
  assert.equal(view(result('store_install_app', { message: 'queued', task: { id: 27 } })).taskId, 27)
  assert.equal(view(result('get_task', { id: 28, status: 'running', log: 'working' })).taskId, 28)
  assert.equal(view(result('issue_cert', '签发任务已创建（任务 #29）')).taskId, 29)
})

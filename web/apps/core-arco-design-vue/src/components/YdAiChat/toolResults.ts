import type { toolSpec } from './toolCatalog'
import type { ChatSegment } from '@/api/modules/aiChat'

type Spec = ReturnType<typeof toolSpec>
type Row = Record<string, unknown>
export type Tone = 'good' | 'warn' | 'bad' | 'blue' | 'violet' | 'muted'
export interface Metric {
  label: string
  value: number | null
  text: string
  tone: Tone
  path?: string
}
export interface Plot {
  rows: Metric[]
  max: number
  trend?: { time: string, cpu: number | null, mem: number | null }[]
}
export interface ToolGroup {
  start: number
  segment: ChatSegment
  calls: ChatSegment[]
}
export function timeline(segments: ChatSegment[]) {
  const groups: ToolGroup[] = []
  segments.forEach((segment, start) => {
    if (segment.type === 'tool' && segment.name === 'ask_user' && segments[start + 1]?.type === 'question') {
      return
    }
    const prev = groups.at(-1)
    if (prev && segment.type === 'tool' && segment.risk === 'read' && !segment.askId
      && prev.segment.type === 'tool' && prev.segment.risk === 'read' && !prev.segment.askId
      && segment.name && segment.name === prev.segment.name && segment.source === prev.segment.source) {
      prev.calls.push(segment)
    }
    else {
      groups.push({ start, segment, calls: [segment] })
    }
  })
  return groups
}

export function parse(raw?: string): unknown {
  if (!raw || !/^\s*[[{]/.test(raw)) {
    return undefined
  }
  try {
    return JSON.parse(raw)
  }
  catch {
    return undefined
  }
}

function obj(v: unknown): Row {
  return v && typeof v === 'object' && !Array.isArray(v) ? v as Row : {}
}
function array(v: unknown): unknown[] {
  return Array.isArray(v) ? v : []
}
function field(v: unknown, path: string): unknown {
  return path.split('.').reduce<unknown>((o, k) => obj(o)[k], v)
}
function num(v: unknown) {
  return typeof v === 'number' && Number.isFinite(v) ? v : null
}
function nice(n: number) {
  return Number(n.toFixed(1)).toString()
}
export function size(value: unknown) {
  const n = num(value)
  if (n === null || n < 0) {
    return '—'
  }
  const unit = Math.min(5, Math.floor(Math.log2(Math.max(1, n)) / 10))
  return `${nice(n / 1024 ** unit)} ${['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB'][unit]}`
}
const pct = (n: number | null) => n === null ? '—' : `${nice(n)}%`
const ratio = (a: number | null, b: number | null) => a !== null && b !== null && b > 0 ? a / b * 100 : null
export function display(v: unknown): string {
  if (typeof v === 'number' || typeof v === 'boolean') {
    return String(v)
  }
  if (typeof v === 'string') {
    return v === '******' ? '' : v
  }
  if (Array.isArray(v)) {
    return v.length && typeof v[0] === 'string' ? v.slice(0, 3).join(' · ') : String(v.length)
  }
  return ''
}
export function toolArgs(seg: ChatSegment) {
  const args = obj(parse(seg.args))
  if (Object.keys(args).length === 1 && args.input) {
    return obj(typeof args.input === 'string' ? parse(args.input) : args.input)
  }
  return args
}
export function targetOf(seg: ChatSegment) {
  const args = toolArgs(seg)
  if (seg.name === 'get_disk_usage' || seg.name === 'list_files') {
    return display(args.path) || '/'
  }
  return display(args.path ?? args.project ?? args.name ?? args.unit ?? args.domain ?? args.ref ?? args.module ?? args.database ?? args.dir ?? args.url ?? args.query ?? args.id)
}
export function success(seg: ChatSegment) {
  return seg.done && (!seg.status || ['完成', '成功', 'done', 'success'].includes(seg.status))
}
export function stateTone(v: unknown): Tone {
  if (v === 'down') {
    return 'bad'
  }
  if (/^(?:ok|active|success|true|running|healthy|online|enabled|completed|done|up|正常|成功|运行中)$/i.test(String(v))) {
    return 'good'
  }
  if (/^(?:offline|unhealthy|failed|dead|error|expired|fatal|异常|失败|离线)$/i.test(String(v))) {
    return 'bad'
  }
  if (/^(?:exited|paused|inactive|disabled|stopped|restarting|expiring|false|pending|停止)$/i.test(String(v))) {
    return 'warn'
  }
  return 'muted'
}
export function logTone(line: string): Tone {
  if (/\b(?:error|fatal|panic|failed|failure)\b|失败|错误/i.test(line)) {
    return 'bad'
  }
  if (/\bwarn(?:ing)?\b|警告/i.test(line)) {
    return 'warn'
  }
  return /\b(?:success|done|completed)\b|成功/i.test(line) ? 'good' : 'muted'
}
function safeLink(raw: unknown) {
  try {
    const url = new URL(display(raw))
    if (/^https?:$/.test(url.protocol) && !url.username && !url.password && !url.href.includes('******') && !url.href.includes('已截断')) {
      return { href: url.href, host: url.host }
    }
  }
  catch {}
}

function jsonText(value: unknown, max = 220) {
  const text = typeof value === 'string'
    ? value
    : (() => {
        try {
          return JSON.stringify(value)
        }
        catch {
          return String(value)
        }
      })()
  return text.length > max ? `${text.slice(0, max)}…` : text
}

function sensitiveKeyForDisplay(key: string) {
  return /pass(?:word)?|secret|token|private|credential|api.?key|access.?key/i.test(key)
}

function taskIdFrom(value: unknown, allowPlainId = false, depth = 0): number | null {
  if (depth > 5 || value === null || value === undefined) {
    return null
  }
  const direct = num(value)
  if (direct !== null && direct > 0) {
    return direct
  }
  if (Array.isArray(value)) {
    for (const item of value) {
      const found = taskIdFrom(item, allowPlainId, depth + 1)
      if (found !== null) {
        return found
      }
    }
    return null
  }
  if (typeof value !== 'object') {
    return null
  }
  const record = obj(value)
  for (const key of ['taskId', 'task_id', 'taskID']) {
    const found = num(record[key])
    if (found !== null && found > 0) {
      return found
    }
  }
  for (const key of ['task', 'detail', 'result', 'data']) {
    const found = taskIdFrom(record[key], true, depth + 1)
    if (found !== null) {
      return found
    }
  }
  return allowPlainId ? (num(record.id) ?? null) : null
}

const taskResultTools = new Set([
  'pull_compose_update',
  'store_install_app',
  'store_upgrade_app',
  'uninstall_app',
  'sync_store_sources',
  'src_build_create',
  'create_db_backup',
  'restore_db_backup',
  'nginx_install',
  'upgrade_panel',
  'renew_cert',
  'issue_cert',
  'install_php_extension',
  'get_task',
])

function taskIdForSegment(seg: ChatSegment, raw: unknown, kind: string) {
  if (kind === 'task' || taskResultTools.has(seg.name || '')) {
    const found = taskIdFrom(raw, true)
    if (found !== null) {
      return found
    }
  }
  const explicit = taskIdFrom(raw)
  if (explicit !== null) {
    return explicit
  }
  const match = seg.output?.match(/(?:任务|task(?:\s*id)?)\s*(?:[#:：]\s*)?(\d+)/i)
  return match ? Number(match[1]) : null
}

function tableColumns(name: string, data: Row, rows: unknown[]) {
  const supplied = array(data.columns).map(display).filter(Boolean).slice(0, 12)
  if (supplied.length) {
    return supplied
  }
  const profiles: Record<string, string[]> = {
    list_tables: ['name', 'rows', 'sizeMb', 'kind', 'comment'],
    list_db_columns: ['name', 'dataType', 'nullable', 'key', 'default', 'extra', 'comment'],
  }
  if (profiles[name]) {
    return profiles[name]
  }
  return [...new Set(rows.flatMap(row => Object.keys(obj(row))))].slice(0, 12)
}

function tableCells(rows: unknown[], columns: string[], limit: number) {
  return rows.slice(0, limit).map(row => columns.map((key, i) => {
    const value = Array.isArray(row) ? row[i] : obj(row)[key]
    if (value === null || value === undefined) {
      return value === null ? 'NULL' : '—'
    }
    if (typeof value === 'boolean') {
      return value ? '是' : '否'
    }
    return display(value) || (typeof value === 'object' ? jsonText(value, 160) : '—')
  }))
}

function overview(data: Row, zh: boolean, full: boolean) {
  const rows: Metric[] = []
  const extras: string[] = []
  function add(label: string, n: number | null, sub = '', tone: Tone = 'blue') {
    rows.push({ label, value: n, text: [pct(n), sub].filter(Boolean).join(' · '), tone: n === null ? 'muted' : n >= 95 ? 'bad' : n >= 80 ? 'warn' : tone })
  }
  const cpu = obj(data.cpu_stats)
  if (data.cpu_stats || data.memory_stats) {
    const previous = obj(data.precpu_stats)
    const used = num(obj(cpu.cpu_usage).total_usage)
    const old = num(obj(previous.cpu_usage).total_usage)
    const system = num(cpu.system_cpu_usage)
    const base = num(previous.system_cpu_usage)
    const cores = num(cpu.online_cpus) ?? array(obj(cpu.cpu_usage).percpu_usage).length
    const mem = obj(data.memory_stats)
    add('CPU', used !== null && old !== null && system !== null && base !== null && system > base && used >= old ? (used - old) * 100 / (system - base) : null, cores ? `${cores} ${zh ? '核' : 'cores'}` : '')
    add(zh ? '内存' : 'RAM', ratio(num(mem.usage), num(mem.limit)), size(mem.usage), 'violet')
    for (const iface of Object.values(obj(data.networks)).slice(0, 3)) {
      extras.push(`↓ ${size(obj(iface).rx_bytes)}  ↑ ${size(obj(iface).tx_bytes)}`)
    }
  }
  else {
    add('CPU', num(data.cpuPercent), data.cores ? `${display(data.cores)} ${zh ? '核' : 'cores'}` : '')
    add(zh ? '内存' : 'RAM', num(data.memPercent), num(data.memUsedGB) !== null ? `${nice(Number(data.memUsedGB))} GB` : '', 'violet')
    const gpu = obj(data.gpu)
    if (!Array.isArray(gpu.devices)) {
      extras.push(zh ? 'GPU 未上报' : 'GPU unavailable')
    }
    else if (!gpu.devices.length) {
      extras.push(zh ? '未检测到 GPU' : 'No GPU detected')
    }
    for (const [i, g] of array(gpu.devices).slice(0, full ? 24 : 2).map(obj).entries()) {
      const temperature = num(g.temperature)
      const model = display(g.name) || `GPU ${i + 1}`
      add(model, num(g.utilization), temperature === null ? '— °C' : `${nice(temperature)} °C`, 'good')
      add(zh ? '显存' : 'VRAM', ratio(num(g.memoryUsed), num(g.memoryTotal)), `${size(g.memoryUsed)} / ${size(g.memoryTotal)}`, 'violet')
    }
    const disks = array(data.disks).map(obj).sort((a, b) => (num(b.usagePercent) ?? -1) - (num(a.usagePercent) ?? -1))
    for (const d of disks.slice(0, full ? 24 : 3)) {
      add(display(d.mountpoint), num(d.usagePercent), size(d.used), 'good')
    }
    if (num(data.rxSpeedBps) !== null || num(data.txSpeedBps) !== null) {
      extras.push(`↓ ${size(data.rxSpeedBps)}/s  ↑ ${size(data.txSpeedBps)}/s`)
    }
  }
  return { rows, extras }
}

export function toolData(seg: ChatSegment, spec: Spec, zh: boolean, full = false) {
  const raw = seg.view ?? parse(seg.output)
  const data = obj(raw)
  const args = toolArgs(seg)
  const { kind, fields } = spec
  const name = seg.name
  let collection: unknown = Array.isArray(raw) ? raw : data.items ?? data.entries ?? data.rows ?? data.points ?? data.peers ?? data.jails ?? data.domains ?? data.documents ?? data.docs ?? data.hits ?? data.results
  if (name === 'read_app_env' && Object.keys(obj(collection)).length) {
    collection = Object.keys(obj(collection)).sort().map(key => ({ key }))
  }
  const records = array(collection)
  const rows = records.map(obj)
  const limit = full ? 24 : 5
  const plot: Plot = { rows: [], max: 100 }
  let headline = ''
  let extras: string[] = []
  let text = ''
  const badges: { label: string, value: string, tone: Tone }[] = []
  const items: { label: string, detail: string, value: string, tone: Tone, icon?: string }[] = []
  const links: { href: string, host: string, title: string, snippet: string }[] = []
  let columns: string[] = []
  let cells: string[][] = []
  const taskId: number | null = taskIdForSegment(seg, raw, kind)
  const time = display(data.collectedAt)
  const sampled = time && !time.startsWith('0001') && Number.isFinite(Date.parse(time)) ? new Date(time).toLocaleString(zh ? 'zh-CN' : 'en-US', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }) : ''
  const total = num(data.total ?? data.count) ?? (Array.isArray(collection) ? records.length : null)
  const statusLabel = (value: unknown, key: string) => {
    if (typeof value !== 'boolean') {
      return display(value)
    }
    if (key === 'online') {
      return zh ? (value ? '在线' : '离线') : (value ? 'Online' : 'Offline')
    }
    if (key === 'running') {
      return zh ? (value ? '运行' : '停止') : (value ? 'Running' : 'Stopped')
    }
    if (key === 'enabled') {
      return zh ? (value ? '启用' : '停用') : (value ? 'Enabled' : 'Disabled')
    }
    if (key === 'success' || key === 'ok') {
      return zh ? (value ? '成功' : '失败') : (value ? 'Success' : 'Failed')
    }
    return zh ? (value ? '是' : '否') : (value ? 'Yes' : 'No')
  }
  if (name === 'load_tools') {
    text = seg.output || seg.summary || (zh ? '工具模块已加载' : 'Tool module loaded')
  }
  else if (name === 'get_network_security' && raw) {
    const firewall = obj(data.firewall)
    const rules = array(firewall.rules)
    const natRules = array(data.natRules)
    const hosts = array(data.hostsRecords)
    const dns = array(data.dnsRecords)
    if (typeof firewall.enabled === 'boolean') {
      badges.push({ label: zh ? '防火墙' : 'Firewall', value: statusLabel(firewall.enabled, 'enabled'), tone: firewall.enabled ? 'good' : 'warn' })
    }
    const groups: Array<[string, unknown[], string]> = [
      [zh ? '放行规则' : 'Firewall rules', rules, 'i-lucide:shield-check'],
      [zh ? 'NAT 转发' : 'NAT rules', natRules, 'i-lucide:route'],
      ['Hosts', hosts, 'i-lucide:at-sign'],
      ['DNS', dns, 'i-lucide:globe-2'],
    ]
    for (const [label, values, icon] of groups) {
      items.push({ label, detail: values.length ? (zh ? `${values.length} 条` : `${values.length} items`) : (zh ? '无记录' : 'Empty'), value: '', tone: values.length ? 'blue' : 'muted', icon })
    }
    rules.slice(0, limit).forEach((rule) => {
      const row = obj(rule)
      items.push({ label: display(row.port ?? row.number ?? row.name), detail: [display(row.proto ?? row.protocol), display(row.action ?? row.target)].filter(Boolean).join(' · '), value: '', tone: 'good' })
    })
  }
  else if (name === 'vpn_status' && raw) {
    const status = Object.keys(obj(data.status)).length ? obj(data.status) : data
    for (const [key, label] of [['running', zh ? '运行' : 'Running'], ['installed', zh ? '已安装' : 'Installed'], ['configured', zh ? '已配置' : 'Configured']] as const) {
      if (status[key] !== undefined) {
        badges.push({ label, value: statusLabel(status[key], key), tone: status[key] === true ? 'good' : 'warn' })
      }
    }
    for (const [key, label] of [['networkName', zh ? '网络' : 'Network'], ['virtualIp', zh ? '虚拟 IP' : 'Virtual IP'], ['version', zh ? '版本' : 'Version'], ['peerCount', zh ? '在线节点' : 'Peers']] as const) {
      const value = display(status[key])
      if (value) {
        badges.push({ label, value, tone: key === 'peerCount' ? 'blue' : 'muted' })
      }
    }
    const peers = array(data.peers)
    peers.slice(0, limit).forEach((peer) => {
      const row = obj(peer)
      const label = display(row.name ?? row.id ?? row.hostname ?? peer)
      items.push({ label, detail: [display(row.address ?? row.ip), display(row.latency), display(row.status)].filter(Boolean).join(' · '), value: '', tone: stateTone(row.online ?? row.status), icon: 'i-lucide:radio-tower' })
    })
  }
  else if (name === 'list_fail2ban' && raw) {
    if (data.available === false) {
      badges.push({ label: 'Fail2ban', value: zh ? '未安装或未运行' : 'Unavailable', tone: 'warn' })
    }
    else {
      badges.push({ label: 'Fail2ban', value: zh ? '运行中' : 'Running', tone: 'good' })
    }
    records.slice(0, full ? 24 : limit).forEach((value) => {
      const row = obj(value)
      const banned = array(row.banned)
      const totalBanned = num(row.total) ?? banned.length
      items.push({ label: display(row.name ?? row.jail), detail: banned.length ? banned.slice(0, 3).map(display).join(' · ') : (zh ? '暂无封禁' : 'No bans'), value: `${totalBanned} ${zh ? '个' : ''}`, tone: totalBanned > 0 ? 'bad' : 'good', icon: 'i-lucide:shield-alert' })
    })
  }
  else if (name === 'redis_get_key' && raw) {
    const ttl = num(data.ttl)
    if (data.type !== undefined) {
      badges.push({ label: zh ? '类型' : 'Type', value: display(data.type), tone: 'blue' })
    }
    if (ttl !== null) {
      badges.push({ label: 'TTL', value: ttl < 0 ? (zh ? '永久' : 'Persistent') : `${ttl}s`, tone: ttl === 0 ? 'warn' : 'muted' })
    }
    if (data.length !== undefined) {
      badges.push({ label: zh ? '长度' : 'Length', value: display(data.length), tone: 'violet' })
    }
    if (typeof data.string === 'string' && data.string) {
      text = data.string
    }
    const hash = obj(data.hash)
    if (Object.keys(hash).length) {
      columns = [zh ? '字段' : 'Field', zh ? '值' : 'Value']
      cells = Object.entries(hash).slice(0, full ? 60 : limit).map(([key, value]) => [key, display(value)])
    }
    const listValues = array(data.list ?? data.set)
    if (listValues.length) {
      columns = [zh ? '值' : 'Value']
      cells = listValues.slice(0, full ? 60 : limit).map(value => [display(value)])
    }
    const zset = array(data.zset)
    if (zset.length) {
      columns = [zh ? '成员' : 'Member', zh ? '分数' : 'Score']
      cells = zset.slice(0, full ? 60 : limit).map(value => [display(obj(value).member), display(obj(value).score)])
    }
    const stream = array(data.stream)
    if (stream.length) {
      columns = ['ID', zh ? '字段' : 'Fields']
      cells = stream.slice(0, full ? 60 : limit).map(value => [display(obj(value).id), jsonText(obj(value).fields, 160)])
    }
  }
  else if (name === 'store_app_detail' && raw) {
    const version = display(data.version ?? data.latestVersion)
    if (version) {
      badges.push({ label: zh ? '版本' : 'Version', value: version, tone: 'blue' })
    }
    const fieldsData = array(data.formFields)
    fieldsData.slice(0, full ? 24 : limit).forEach((fieldValue) => {
      const row = obj(fieldValue)
      const label = display(row.envKey ?? row.name ?? row.label)
      items.push({ label, detail: [display(row.type), row.required ? (zh ? '必填' : 'Required') : '', row.random ? (zh ? '自动生成' : 'Generated') : ''].filter(Boolean).join(' · '), value: display(row.default), tone: row.required ? 'warn' : 'muted', icon: 'i-lucide:sliders-horizontal' })
    })
    for (const key of ['middleware', 'optionalServices']) {
      const values = array(data[key])
      if (values.length) {
        items.push({ label: key === 'middleware' ? (zh ? '中间件' : 'Middleware') : (zh ? '可选组件' : 'Optional services'), detail: values.map(value => display(obj(value).label ?? obj(value).id ?? value)).slice(0, 4).join(' · '), value: `${values.length}`, tone: 'violet', icon: 'i-lucide:boxes' })
      }
    }
  }
  else if (kind === 'private') {
    text = zh ? '连接信息已隐藏' : 'Connection details hidden'
  }
  else if (kind === 'disk' && total !== null) {
    headline = size(total)
    for (const row of rows.filter(r => num(r.size) !== null && display(r.name)).sort((a, b) => Number(b.size) - Number(a.size)).slice(0, limit)) {
      const share = ratio(num(row.size), total)
      plot.rows.push({ label: display(row.name), value: share, text: [size(row.size), share === null ? '' : pct(share)].filter(Boolean).join(' · '), tone: plot.rows.length === 0 ? 'blue' : 'violet', path: row.isDir === true && !display(row.path).includes('已截断') ? display(row.path) : undefined })
    }
  }
  else if (kind === 'overview' && raw) {
    const metrics = overview(data, zh, full)
    plot.rows = metrics.rows
    extras = metrics.extras
  }
  else if (kind === 'trend') {
    plot.trend = rows.map(r => ({ time: display(r.time), cpu: num(r.cpu), mem: num(r.mem) }))
    const last = plot.trend.at(-1)
    if (last) {
      badges.push({ label: 'CPU', value: pct(last.cpu), tone: 'blue' }, { label: zh ? '内存' : 'RAM', value: pct(last.mem), tone: 'violet' })
    }
  }
  else if (kind === 'rank' || kind === 'cert') {
    for (const row of rows) {
      const label = display(row.tags) || display(row.name ?? row.domain ?? row.file ?? row.filename ?? row.id)
      let value = num(row.size)
      let formatted = size(row.size)
      let tone: Tone = 'blue'
      if (name === 'list_compose_projects') {
        value = ratio(num(row.running), num(row.total))
        formatted = `${display(row.running) || '—'} / ${display(row.total) || '—'}`
        tone = value === 100 ? 'good' : 'warn'
      }
      else if (num(row.sizeMb) !== null) {
        value = Number(row.sizeMb) * 1024 * 1024
        formatted = size(value)
      }
      else if (name === 'list_processes') {
        value = num(args.sort === 'mem' ? row.mem : row.cpu)
        formatted = `${args.sort === 'mem' ? 'RAM' : 'CPU'} ${pct(value)} · ${size(row.memRss)}`
      }
      else if (kind === 'cert') {
        const expiry = Date.parse(display(row.notAfter))
        value = Number.isFinite(expiry) ? Math.ceil((expiry - Date.now()) / 86400000) : null
        formatted = value === null ? display(row.status) || '—' : value <= 0 ? (zh ? '已过期' : 'Expired') : `${value} ${zh ? '天' : 'days'}`
        tone = value === null ? stateTone(row.status) : value <= 7 ? 'bad' : value <= 30 ? 'warn' : 'good'
      }
      if (label) {
        plot.rows.push({ label: row.pid ? `${label} · ${display(row.pid)}` : label, value, text: formatted, tone })
      }
    }
    if (name !== 'list_processes') {
      plot.rows.sort((a, b) => kind === 'cert' || name === 'list_compose_projects' ? (a.value ?? Infinity) - (b.value ?? Infinity) : (b.value ?? -1) - (a.value ?? -1))
    }
    plot.rows = plot.rows.slice(0, limit)
    if (name !== 'list_compose_projects') {
      plot.max = Math.max(1, ...plot.rows.map(r => r.value ?? 0))
    }
  }
  else if (kind === 'table') {
    const tableRows = name === 'mongo_find_docs' ? records.map(r => typeof r === 'string' ? parse(r) : r) : records
    columns = tableColumns(name || '', data, tableRows)
    cells = tableCells(tableRows, columns, limit)
    if (data.elapsed !== undefined) {
      extras.push(typeof data.elapsed === 'number' ? `${data.elapsed} ms` : display(data.elapsed))
    }
  }
  else if (kind === 'links') {
    for (const row of rows.slice(0, limit)) {
      const link = safeLink(row.url)
      if (link) {
        links.push({ ...link, title: display(row.title), snippet: display(row.snippet) })
      }
    }
  }
  else if (kind === 'state' || kind === 'list' || kind === 'files' || (kind === 'external' && records.length)) {
    const count = new Map<string, { count: number, tone: Tone }>()
    records.forEach((r, i) => {
      const row = rows[i]
      const stateKey = fields[1]
      const state = kind === 'state' ? row[stateKey] ?? row.status ?? row.state : undefined
      let tone = stateTone(state)
      let value = statusLabel(state, stateKey)
      if (kind === 'state' && value) {
        if (state === false && ['online', 'success'].includes(stateKey)) {
          tone = 'bad'
        }
        count.set(value, { count: (count.get(value)?.count ?? 0) + 1, tone })
      }
      const keys = fields.length ? fields : Object.keys(row)
      const label = display(row[keys[0]] ?? row.name ?? row.title ?? row.id ?? row.key ?? row.path ?? row.tableName ?? row.user ?? row.jail ?? r)
      const detail = keys.slice(kind === 'state' ? 2 : 1).map(k => display(row[k])).filter(v => v && v !== label && v !== value).slice(0, 3).join(' · ')
      if (kind === 'files') {
        value = row.isDir ? display(row.modeOct) : size(row.size)
      }
      if (label || detail) {
        items.push({ label: label || detail, detail: kind === 'files' ? display(row.mode) : label ? detail : '', value, tone, icon: kind === 'files' ? (row.isDir ? 'i-lucide:folder' : 'i-lucide:file') : undefined })
      }
    })
    count.forEach((v, label) => badges.push({ label, value: String(v.count), tone: v.tone }))
    if (kind === 'state') {
      const priority = { bad: 0, warn: 1, good: 2, muted: 3, blue: 4, violet: 5 }
      items.sort((a, b) => priority[a.tone] - priority[b.tone])
    }
    items.splice(limit)
    if (data.discoveryError) {
      extras.push(display(data.discoveryError))
    }
  }
  else if (kind === 'task') {
    const task = obj(data.task)
    const detail = obj(data.detail)
    const state = data.status ?? task.status ?? detail.status
    const submitted = name !== 'get_task' && !state && taskId
    if (taskId) {
      headline = `#${taskId}`
    }
    if (state || submitted) {
      const status: Record<string, string> = { running: '运行中', success: '成功', failed: '失败' }
      badges.push({ label: display(data.title ?? task.title ?? detail.title), value: submitted ? (zh ? '已提交' : 'Submitted') : (zh && typeof state === 'string' ? status[state] : undefined) || display(state), tone: submitted || state === 'running' ? 'blue' : stateTone(state) })
    }
    text = [data.error ?? task.error ?? detail.error, data.log ?? data.logText ?? task.log ?? task.logText ?? detail.log ?? detail.logText, data.message]
      .map(display)
      .filter(Boolean)
      .join('\n')
  }
  else if (kind === 'http') {
    const match = seg.output?.match(/HTTP (\d{3}), ([\d.]+)s/)
    if (match) {
      badges.push({ label: 'HTTP', value: match[1], tone: /^[23]/.test(match[1]) ? 'good' : 'bad' })
      extras.push(`${nice(Number(match[2]) * 1000)} ms`)
    }
  }
  else if (kind === 'log' || kind === 'terminal' || kind === 'document') {
    if (name === 'fetch_url') {
      const link = safeLink(data.url ?? args.url)
      if (link) {
        links.push({ ...link, title: link.host, snippet: '' })
      }
    }
    if (kind === 'log' && rows.length) {
      text = rows.map(r => [r.ts, r.node, r.msg ?? r.line].map(display).filter(Boolean).join('  ')).join('\n')
    }
    else {
      text = [data.content, data.stdout, data.stderr, data.output].map(display).filter(Boolean).join('\n') || seg.output || ''
    }
    const exitText = text.match(/^exit=(-?\d+)\b/)?.[1]
    const exit = num(data.exitCode) ?? (exitText === undefined ? null : Number(exitText))
    if (exit !== null) {
      badges.push({ label: zh ? '退出码' : 'Exit', value: String(exit), tone: exit === 0 ? 'good' : 'bad' })
      text = text.replace(/^exit=-?\d+\s*/, '')
    }
  }
  else if (kind === 'action' || kind === 'facts' || kind === 'external') {
    for (const key of (fields.length ? fields : Object.keys(data)).slice(0, 8)) {
      const v = field(data, key) ?? (kind === 'action' ? args[key] : undefined)
      const value = statusLabel(v, key)
      if (value && value !== targetOf(seg)) {
        const tone = key === 'error' || ((key === 'ok' || key === 'success') && v === false) ? 'bad' : stateTone(v)
        badges.push({ label: key, value, tone })
      }
    }
    if (kind === 'action' && !badges.length && !raw && name !== 'load_tools') {
      text = seg.output?.split('\n')[0] || ''
    }
    if (!text && display(data.message)) {
      text = display(data.message)
    }
    if (!text && !badges.length && raw && Object.keys(data).length) {
      const scalar = Object.entries(data).find(([key, value]) => !sensitiveKeyForDisplay(key) && (typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean'))
      if (scalar) {
        text = `${scalar[0]}: ${display(scalar[1])}`
      }
    }
  }
  if (!text && !headline && !items.length && !badges.length && !plot.rows.length && !columns.length && !links.length && name !== 'load_tools') {
    if (!raw && seg.output && !/^\s*[[{]/.test(seg.output)) {
      text = seg.output
    }
    else if (Array.isArray(collection) && !collection.length) {
      text = zh ? '暂无数据' : 'No data'
    }
    else if (!full && (seg.output || seg.outputId || seg.summary)) {
      text = zh ? '查看结果' : 'View result'
    }
  }
  const shown = Math.max(plot.rows.length, items.length, cells.length, links.length)
  return { plot, headline, badges, items, extras, links, text, columns, cells, taskId, sampled, total: kind === 'disk' ? null : total, count: shown }
}

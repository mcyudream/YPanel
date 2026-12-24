import type { ChatSegment } from '@/api/modules/aiChat'
import { nodeDisplayName } from '@/api/modules/node'
import { toolSpec } from './toolCatalog'
import { success, targetOf, toolArgs } from './toolResults'

const icons: Record<string, string> = {
  overview: 'i-lucide:activity',
  disk: 'i-lucide:hard-drive',
  rank: 'i-lucide:bar-chart-3',
  trend: 'i-lucide:trending-up',
  files: 'i-lucide:folder-open',
  log: 'i-lucide:logs',
  terminal: 'i-lucide:terminal',
  links: 'i-lucide:globe',
  state: 'i-lucide:layers',
  task: 'i-lucide:list-checks',
  cert: 'i-lucide:shield-check',
  table: 'i-lucide:table',
  document: 'i-lucide:file-text',
  action: 'i-lucide:zap',
  external: 'i-lucide:plug',
  private: 'i-lucide:lock',
  http: 'i-lucide:radio',
}
export function nodeOf(seg: ChatSegment) {
  // No implicit target on legacy events. Prefer the recorded pairing name to the hostname.
  const arg = !seg.nodeId && !seg.module && !seg.name?.startsWith('mcp_') ? toolArgs(seg).node : undefined
  const id = seg.nodeId || (typeof arg === 'string' ? arg : '')
  return nodeDisplayName({ id, name: seg.nodeName || '' })
}

const phaseNames: Record<string, [string, string]> = {
  directory: ['查看目录中', 'Reading directory'],
  usage: ['统计占用中', 'Measuring usage'],
  cached: ['读取缓存', 'Reading cache'],
  executing: ['执行中', 'Running'],
  filter: ['整理结果中', 'Organizing results'],
  samples: ['整理采样点', 'Preparing samples'],
  rows: ['整理数据行', 'Preparing rows'],
  parse: ['提取网页内容', 'Extracting page content'],
  clone: ['克隆仓库中', 'Cloning repository'],
  build: ['检测构建配置', 'Inspecting build configuration'],
  pull: ['拉取镜像中', 'Pulling image'],
}

export function phaseName(phase: string, zh: boolean) {
  return Object.hasOwn(phaseNames, phase) ? phaseNames[phase][zh ? 0 : 1] : ''
}

export function describeTool(seg: ChatSegment, zh: boolean) {
  const spec = toolSpec(seg.name || '', zh)
  const statuses: Record<string, string> = { 失败: 'Failed', 已拒绝: 'Denied', 锁定: 'Locked', 熔断: 'Blocked', 已超时: 'Timed out', 已中断: 'Interrupted', 无权限: 'Not allowed' }
  const running = phaseName(seg.progress?.phase || '', zh) || (zh ? '执行中' : 'Running')
  const state = seg.done ? (success(seg) ? (zh ? '调用结束' : 'Done') : (!zh && seg.status ? statuses[seg.status] : seg.status) || seg.status) : seg.status === 'waiting' ? (zh ? '待确认' : 'Approval') : running
  const tone = seg.done ? (success(seg) ? 'good' : 'bad') : seg.status === 'waiting' ? 'warn' : 'blue'
  return { ...spec, node: nodeOf(seg), target: targetOf(seg), state, tone, icon: icons[spec.kind] || 'i-lucide:list' }
}

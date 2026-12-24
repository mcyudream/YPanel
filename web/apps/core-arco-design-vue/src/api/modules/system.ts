import api from '../index'

export interface GPUDevice {
  pciAddress: string
  name: string
  driver?: string
  utilization?: number
  memoryTotal?: number
  memoryUsed?: number
  temperature?: number
  power?: number
}

export interface GPUSnapshot {
  collectedAt: string
  devices: GPUDevice[]
}

export interface SystemOverview {
  hostname: string
  os: string
  platform: string
  kernelVersion: string
  arch: string
  uptime: number
  cpu: { logicalCount: number, physicalCount: number, modelName: string, usagePercent: number, perCore: number[] }
  memory: { total: number, used: number, available: number, usagePercent: number }
  swap: { total: number, used: number, available: number, usagePercent: number }
  disks: { mountpoint: string, device?: string, fsType: string, total: number, used: number, free: number, usagePercent: number }[]
  network: { rxTotal: number, txTotal: number, rxSpeedBps: number, txSpeedBps: number }
  load: { load1: number, load5: number, load15: number }
  collectedAt: string
  gpu?: GPUSnapshot
  recentNotifications?: import('./ops').NotificationItem[]
}

export interface MetricSample {
  at: string
  cpuPercent: number
  memPercent: number
  rxSpeedBps: number
  txSpeedBps: number
  load1: number
}

export interface MetricRecord {
  at: string
  nodeId?: string
  cpu: number
  mem: number
  swap?: number
  rxSpeed: number
  txSpeed: number
  load1: number
}

// node 为节点 id（默认 local，core 端 ?node= 路由）
function nodeQ(node?: string) {
  return node && node !== 'local' ? `&node=${encodeURIComponent(node)}` : ''
}

export interface HostEntry { ip: string, hosts: string[] }

// ---- M44 首页聚合 ----
export interface DashboardExpiringCert {
  id: number
  certName: string
  domain: string
  notAfter: string
  daysLeft: number
  status: 'expiring' | 'expired'
}

export interface DashboardNotification {
  id: number
  level: 'info' | 'success' | 'warning' | 'error'
  title: string
  content: string
  read: boolean
  createdAt: string
}

export interface Dashboard {
  sites: number
  databases: number
  containersTotal: number
  containersRunning: number
  images: number
  volumes: number
  networks: number
  certsOK: number
  certsExpiring: number
  certsExpired: number
  cronTasks: number
  nodesTotal: number
  nodesOnline: number
  dockerAvailable: boolean
  expiringCerts: DashboardExpiringCert[]
  recentNotifications: DashboardNotification[]
  collectedAt: string
}

export default {
  hostEntries: async () => {
    const res = await api.get('api/v1/system/hosts', { silent: true })
    return res.data as HostEntry[]
  },
  overview: async (node?: string) => {
    const res = await api.get(`api/v1/system/overview?1=1${nodeQ(node)}`)
    return res.data as SystemOverview
  },
  // 看板显式传 local，和远端节点一样走 NodeScope；单个请求超时不触发全局提示。
  nodeOverview: async (node: string, signal: AbortSignal) => {
    const res = await api.get('api/v1/system/overview', { params: { node }, signal, silent: true, timeout: 5000 })
    return res.data as SystemOverview
  },
  // M44 首页聚合（面板级计数 + local docker + 到期证书 + 最近通知）
  dashboard: async () => {
    const res = await api.get('api/v1/system/dashboard', { silent: true })
    return res.data as Dashboard
  },
  history: async (seconds = 600, node?: string) => {
    const res = await api.get(`api/v1/system/history?seconds=${seconds}${nodeQ(node)}`)
    return res.data as MetricSample[]
  },
  // 历史监控持久化查询（全节点 30 天，60s 粒度）
  historyPersisted: async (seconds = 3600, node?: string) => {
    const res = await api.get(`api/v1/system/history/persisted?seconds=${seconds}${nodeQ(node)}`, { silent: true })
    return res.data as MetricRecord[]
  },
}

import api from '../index'

export interface ProxyRule {
  prefix: string
  target: string
  ws?: boolean
}

export interface SiteItem {
  id: number
  name: string
  type: 'static' | 'proxy'
  domain: string
  domains: string[]
  port: number
  proxyPass: string
  indexFiles: string
  logsEnabled: boolean
  certDomain: string
  certId: number
  certNotAfter: string | null
  groupId: number
  nodeId?: string
  groupName: string
  remark: string
  runDir: string
  isDefault?: boolean
  expireAt?: string | null
  ownerId: number
  enabled: boolean
  onDisk: boolean
  nginxRunning: boolean
  createdAt: string
}

export interface DiscoveredSite {
  file: string
  domain: string
  port: string
  type: 'static' | 'proxy'
  proxyPass: string
  root: string
}

export const siteDiscoveryApi = {
  scan: async () => {
    const res = await api.get('api/v1/sites/scan', { silent: true })
    return res.data as { sites: DiscoveredSite[], containers: { name: string, image: string, ports: string }[] }
  },
  adopt: (data: { file: string, domain: string, type: string, proxyPass?: string }) =>
    api.post('api/v1/sites/adopt', data),
}

export interface SiteWaf {
  denyIps: string[]
  allowIps: string[]
  denyUAs: string[]
  rateEnable: boolean
  rate: number
  burst: number
}

export interface RewriteTemplate {
  name: string
  content: string
}

export interface SiteExtConfig {
  rewriteName: string
  rewriteContent: string
  customLocations: { comment: string, content: string }[]
  errorPage404: string
  cacheEnable: boolean
  cacheDuration: string
}

export const extApi = {
  rewriteTemplates: async () => {
    const res = await api.get('api/v1/sites/rewrite-templates', { silent: true })
    return res.data as RewriteTemplate[]
  },
  getExt: async (id: number) => {
    const res = await api.get(`api/v1/sites/${id}/ext`, { silent: true })
    return res.data as SiteExtConfig
  },
  updateExt: (id: number, ext: SiteExtConfig) => api.put(`api/v1/sites/${id}/ext`, ext),
}

export const wafApi = {
  get: async (id: number) => {
    const res = await api.get(`api/v1/sites/${id}/waf`, { silent: true })
    return res.data as SiteWaf
  },
  update: (id: number, waf: SiteWaf) => api.put(`api/v1/sites/${id}/waf`, waf),
}

export default {
  status: async () => {
    const res = await api.get('api/v1/nginx/status', { silent: true })
    return res.data as { installed: boolean, running: boolean, sites: number, mode?: 'container' | 'host' }
  },
  install: () => api.post('api/v1/nginx/install'),
  adoptHost: async () => {
    const res = await api.post('api/v1/nginx/adopt-host', null, { timeout: 60000 })
    return res.data as { detected: boolean, mode?: string, hint?: string }
  },
  setMode: (mode: 'container' | 'host') => api.put('api/v1/nginx/mode', { mode }),
  getOne: async (id: number | string) => {
    const res = await api.get(`api/v1/sites/${id}/detail`, { silent: true })
    return res.data as SiteItem
  },
  list: async () => {
    const res = await api.get('api/v1/sites', { silent: true })
    return res.data as SiteItem[]
  },
  // 分页列表（M67：不带 page 的 list() 保持全量数组，供下拉等全量场景）
  listPaged: async (q: { page: number, pageSize?: number, keyword?: string, groupId?: number, type?: string, sort?: string, order?: string }) => {
    const p = new URLSearchParams({ page: String(q.page) })
    if (q.pageSize) {
      p.set('pageSize', String(q.pageSize))
    }
    for (const k of ['keyword', 'groupId', 'type', 'sort', 'order'] as const) {
      const v = q[k]
      if (v !== undefined && v !== '') {
        p.set(k, String(v))
      }
    }
    const res = await api.get(`api/v1/sites?${p.toString()}`, { silent: true })
    return res.data as { total: number, page: number, pageSize: number, items: SiteItem[] }
  },
  siteLogs: async (id: number, type = 'access', tail = 200) => {
    const res = await api.get(`api/v1/sites/${id}/logs?type=${type}&tail=${tail}`, { silent: true })
    return (res.data as { content: string }).content
  },
  create: (data: { nodeId?: string, name: string, type: string, domain: string, extraDomains?: string[], port?: number, proxyRules?: ProxyRule[], proxyPass?: string, indexFiles?: string, runtimeId?: number, groupId?: number, remark?: string, runDir?: string }) =>
    api.post('api/v1/sites', data),
  // M54-P3 属主分配（0=公共；仅数据范围不受限账号可操作）
  setOwner: (id: number, ownerId: number) =>
    api.put(`api/v1/sites/${id}/owner`, { ownerId }),
  updateMeta: (id: number, data: { groupId?: number, remark?: string }) => api.put(`api/v1/sites/${id}/meta`, data),
  remove: (id: number, purge: boolean, backups = false) => api.delete(`api/v1/sites/${id}?purge=${purge}&backups=${backups}`),
  enable: (id: number) => api.post(`api/v1/sites/${id}/enable`),
  disable: (id: number) => api.post(`api/v1/sites/${id}/disable`),
  config: async (id: number) => {
    const res = await api.get(`api/v1/sites/${id}/config`, { silent: true })
    return (res.data as { content: string }).content
  },
  updateConfig: (id: number, content: string) => api.put(`api/v1/sites/${id}/config`, { content }),
  issueSelfSigned: (id: number) => api.post(`api/v1/sites/${id}/cert/selfsigned`),
}

// M39：批量操作 / 默认站点 / 到期时间
export const siteBatchApi = {
  batch: (ids: number[], action: 'enable' | 'disable' | 'delete', opts?: { purgeFiles?: boolean, purgeBackups?: boolean }) =>
    api.post('api/v1/sites/batch', { ids, action, ...opts }),
  setDefault: (id: number) => api.post(`api/v1/sites/${id}/default`),
  setExpire: (id: number, expireAt: string | null) => api.put(`api/v1/sites/${id}/expire`, { expireAt }),
}

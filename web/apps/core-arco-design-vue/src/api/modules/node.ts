import api from '../index'

export interface NodeItem {
  id: string
  name: string
  remote: boolean
  addr?: string
  hostname?: string
  os?: string
  arch?: string
  version?: string
  online: boolean
  lastSeenAt?: string
}

export type AgentUpgradeChannel = 'github' | 'gitee' | 'gitlab'

export interface AgentUpgradePlan {
  nodeId: string
  agentVersion: string
  arch: string
  latest?: string
  source?: AgentUpgradeChannel
  updatable: boolean
  reason?: string
  sources: { source: AgentUpgradeChannel, version?: string, updatable: boolean, reason?: string }[]
}

/**
 * 节点身份显示名（全站唯一口径）：name（配对唯一名）优先，缺失回落 id。
 * 禁止用 hostname 作身份 label——hostname 可重复（多台机器常同名），见 docs/exp/frontend.md。
 */
export function nodeDisplayName(n?: Pick<NodeItem, 'id' | 'name'> | null): string {
  if (!n) {
    return ''
  }
  return n.name || n.id
}

export default {
  list: async (options?: { signal?: AbortSignal, timeout?: number }) => {
    const res = await api.get('api/v1/nodes', { silent: true, ...options })
    return res.data as NodeItem[]
  },
  pairingCode: async () => {
    const res = await api.post('api/v1/nodes/pairing-code')
    return res.data as { code: string, expireIn: number }
  },
  remove: (id: string) => api.delete(`api/v1/nodes/${id}`),
  checkAgentUpdate: async (id: string, signal?: AbortSignal) => {
    const res = await api.get('api/v1/nodes/agent-update/check', { params: { node: id }, signal, silent: true, timeout: 25000 })
    return res.data as AgentUpgradePlan
  },
  // 只等待任务入队，实际下载、安装和验证由任务中心跟踪。
  upgradeAgent: async (id: string, source: '' | AgentUpgradeChannel = '') => {
    const res = await api.post(`api/v1/nodes/${encodeURIComponent(id)}/upgrade-agent`, { source }, { silent: true, timeout: 15000 })
    return res.data as { taskId: number }
  },
}

// ---- M43：服务器资产 ----
export interface NodeAsset {
  expireDate: string | null
  monthlyPrice: string
  trafficQuotaGB: number
  assetRemark: string
}

export const nodeAssetApi = {
  update: (id: number | string, data: NodeAsset) => api.put(`api/v1/nodes/${id}/asset`, data),
}

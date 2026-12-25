import type { ScheduleSpec } from './workflow'
import api from '../index'

export interface CronTask {
  id: number
  name: string
  cron: string
  command: string
  type?: string
  payload?: string
  enabled: boolean
  timeoutSecs: number
  lastRunAt?: string | null
  lastSuccess?: boolean | null
  createdAt: string
  nodeId?: string
  schedule?: ScheduleSpec
  scheduleStatus?: string
  nextRunAt?: string
}

export interface CronTaskLog {
  id: number
  taskId: number
  taskName: string
  trigger: string
  startAt: string
  endAt?: string | null
  durationMs: number
  success: boolean
  output: string
  status?: string
  nodeId?: string
}

interface CronTaskInput {
  name: string
  cron?: string
  command: string
  timeoutSecs?: number
  type?: string
  payload?: string
  nodeId?: string
  schedule?: ScheduleSpec
  enabled?: boolean
}

export interface PageResp<T> {
  total: number
  items: T[]
}

export default {
  list: async (page = 1, pageSize = 50) => {
    const res = await api.get(`api/v1/cron/tasks?page=${page}&pageSize=${pageSize}`, { silent: true })
    return res.data as PageResp<CronTask>
  },
  create: (data: CronTaskInput) =>
    api.post('api/v1/cron/tasks', data),
  update: (id: number, data: Partial<CronTaskInput>) =>
    api.put(`api/v1/cron/tasks/${id}`, data),
  remove: (id: number) => api.delete(`api/v1/cron/tasks/${id}`),
  run: (id: number) => api.post(`api/v1/cron/tasks/${id}/run`),
  logs: async (taskId?: number, page = 1, pageSize = 20) => {
    const q = `?page=${page}&pageSize=${pageSize}${taskId ? `&taskId=${taskId}` : ''}`
    const res = await api.get(`api/v1/cron/logs${q}`, { silent: true })
    return res.data as PageResp<CronTaskLog>
  },
}

// B13：脚本库
export interface ScriptItem {
  id: number
  name: string
  content: string
  createdAt: string
}

export const scriptApi = {
  list: async () => {
    const res = await api.get('api/v1/scripts', { silent: true })
    return res.data as ScriptItem[]
  },
  create: (data: { name: string, content: string }) => api.post('api/v1/scripts', data),
  update: (id: number, data: { name?: string, content?: string }) => api.put(`api/v1/scripts/${id}`, data),
  remove: (id: number) => api.delete(`api/v1/scripts/${id}`),
}

// 手动运行脚本（M36）
export const scriptRunApi = {
  run: async (id: number) => {
    const res = await api.post(`api/v1/scripts/${id}/run`)
    return res.data as { success: boolean, output: string }
  },
}

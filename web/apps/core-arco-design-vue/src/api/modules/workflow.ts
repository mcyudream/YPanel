import type { CronTaskLog, PageResp } from './cron'
import api from '../index'

export type ScheduleKind = 'manual' | 'cron' | 'once' | 'idle'

export interface ScheduleSpec {
  kind: ScheduleKind
  cron?: string
  runAt?: string
  timeZone?: string
  idleCpu?: number
  idleMemory?: number
  idleMinutes?: number
}

export type WorkflowStepType = 'check_node' | 'db_backup' | 'site_backup' | 'notify' | 'command' | 'ai_instruction'

export interface WorkflowStep {
  type: WorkflowStepType
  nodeId?: string
  databaseId?: number
  siteName?: string
  title?: string
  message?: string
  command?: string
  timeoutSecs?: number
  providerId?: number
  model?: string
  prompt?: string
  usePreviousOutput?: boolean
}

export interface WorkflowInput {
  name: string
  nodeId: string
  schedule: ScheduleSpec
  steps: WorkflowStep[]
  enabled: boolean
  shared: boolean
  draftId?: string
}

export interface Workflow extends WorkflowInput {
  id: number
  ownerId: number
  canEdit: boolean
  scheduleStatus: string
  nextRunAt?: string
  lastRunAt?: string | null
  lastSuccess?: boolean | null
}

export interface WorkflowRun extends CronTaskLog {
  status: string
  actorId: number
  canCancel: boolean
  steps: { index: number, step: WorkflowStep, status: string, output?: string, error?: string, exitCode?: number, startAt?: string, endAt?: string }[]
}

export default {
  async list(page = 1) {
    const res = await api.get('api/v1/workflows', { params: { page, pageSize: 20 }, silent: true })
    return res.data as PageResp<Workflow>
  },
  async findSavedDraft(draftId: string, signal: AbortSignal) {
    const res = await api.get('api/v1/workflows', { params: { draftId }, signal, silent: true })
    return res.data as Workflow | null
  },
  async get(id: number) {
    const res = await api.get(`api/v1/workflows/${id}`, { silent: true })
    return res.data as Workflow
  },
  async save(data: WorkflowInput, id?: number) {
    const res = id
      ? await api.put(`api/v1/workflows/${id}`, data, { silent: true })
      : await api.post('api/v1/workflows', data, { silent: true })
    return res.data as Workflow
  },
  setEnabled(id: number, enabled: boolean) {
    return api.put(`api/v1/workflows/${id}/enabled`, { enabled }, { silent: true })
  },
  run(id: number) {
    return api.post(`api/v1/workflows/${id}/run`, {}, { silent: true })
  },
  async runs(id: number, page = 1) {
    const res = await api.get(`api/v1/workflows/${id}/runs`, { params: { page, pageSize: 10 }, silent: true })
    return res.data as PageResp<WorkflowRun>
  },
  cancelRun(id: number, runId: number) {
    return api.post(`api/v1/workflows/${id}/runs/${runId}/cancel`, {}, { silent: true })
  },
  remove(id: number) {
    return api.delete(`api/v1/workflows/${id}`, { silent: true })
  },
}

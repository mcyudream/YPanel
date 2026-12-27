import type { ScheduleKind, ScheduleSpec, WorkflowInput, WorkflowStep } from '@/api/modules/workflow'
import { i18n, tr } from '@/locales'

export function newSchedule(kind: ScheduleKind): ScheduleSpec {
  switch (kind) {
    case 'cron': return { kind, cron: '*/5 * * * *', timeZone: '' }
    case 'once': return { kind, runAt: '', timeZone: new Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC' }
    case 'idle': return { kind, idleCpu: 20, idleMemory: 70, idleMinutes: 5 }
    default: return { kind }
  }
}

export function formatScheduleDate(value?: string | null, timeZone?: string) {
  if (!value) {
    return '—'
  }
  const date = new Date(value)
  if (Number.isNaN(+date)) {
    return value
  }
  const locale = i18n.global.locale.value
  const opts: Intl.DateTimeFormatOptions = { hour12: false, year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit' }
  try {
    return date.toLocaleString(locale, timeZone && timeZone !== 'Local' ? { ...opts, timeZone } : opts)
  }
  catch {
    return date.toLocaleString(locale, opts)
  }
}

export function scheduleDescription(schedule: ScheduleSpec) {
  switch (schedule.kind) {
    case 'cron': return [schedule.cron, schedule.timeZone].filter(Boolean).join(' · ')
    case 'once': return [formatScheduleDate(schedule.runAt, schedule.timeZone), schedule.timeZone].filter(Boolean).join(' · ')
    case 'idle': return i18n.global.t('automation.idleSummary', { cpu: schedule.idleCpu ?? 0, memory: schedule.idleMemory ?? 0, minutes: schedule.idleMinutes })
    default: return ''
  }
}

export function scheduleStatus(status: string) {
  return tr(`automation.status.${status}`, status)
}

export function workflowStepTarget(step: WorkflowStep) {
  switch (step.type) {
    case 'check_node':
    case 'command': return step.nodeId === 'local' ? i18n.global.t('components.ydNodeSelect.local') : step.nodeId || ''
    case 'ai_instruction': return step.model || ''
    case 'db_backup': return step.databaseId ? `#${step.databaseId}` : ''
    case 'site_backup': return step.siteName || ''
    case 'notify': return step.title || ''
  }
}

export function cloneWorkflow(data: WorkflowInput): WorkflowInput {
  return {
    name: data.name,
    nodeId: data.nodeId,
    schedule: { ...data.schedule },
    steps: data.steps.map(step => ({ ...step })),
    enabled: data.enabled,
    shared: data.shared,
    draftId: data.draftId,
  }
}

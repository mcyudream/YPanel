<script setup lang="ts">
import type { ChatSegment } from '@/api/modules/aiChat'
import type { WorkflowInput } from '@/api/modules/workflow'
import { useI18n } from 'vue-i18n'
import { useTaskCenterStore } from '@/store/modules/taskCenter'
import ToolChart from './ToolChart.vue'
import { describeTool } from './toolDisplay'
import { logTone, success, toolData } from './toolResults'
import WorkflowDraft from './WorkflowDraft.vue'

const props = defineProps<{ seg: ChatSegment, full?: boolean }>()
const emit = defineEmits<{ drill: [path: string] }>()
const { locale } = useI18n()
const zh = computed(() => locale.value.startsWith('zh'))
const spec = computed(() => describeTool(props.seg, zh.value))
const result = computed(() => toolData(props.seg, spec.value, zh.value, !!props.full))
const workflowDraft = computed(() => {
  if (props.seg.name !== 'draft_workflow' || !props.seg.done || !success(props.seg)) {
    return undefined
  }
  try {
    const response = (props.seg.view ?? JSON.parse(props.seg.output || '{}')) as { workflowDraft?: WorkflowInput }
    const draft = response.workflowDraft
    if (draft?.draftId && draft.schedule?.kind && Array.isArray(draft.steps) && draft.steps.length) {
      return draft
    }
  }
  catch {}
  return undefined
})
const query = ref('')
const lines = computed(() => {
  const all = result.value.text.split('\n')
  if (props.full) {
    return all.filter(s => !query.value || s.toLowerCase().includes(query.value.toLowerCase())).slice(0, 160)
  }
  if (['terminal', 'log', 'task'].includes(spec.value.kind)) {
    return all.filter(Boolean).slice(-4)
  }
  return all.slice(0, 3)
})
const names: Record<string, string> = {
  'name': '名称',
  'version': '版本',
  'state': '状态',
  'image': '镜像',
  'restarts': '重启',
  'exitCode': '退出码',
  'startedAt': '启动时间',
  'enabled': '启用',
  'intervalMin': '间隔 (min)',
  'running': '运行',
  'installed': '安装',
  'error': '错误',
  'ok': '连通',
  'type': '类型',
  'port': '端口',
  'latest': '最新',
  'updatable': '可升级',
  'currentVersion': '当前',
  'latestVersion': '最新',
  'description': '说明',
  'metric': '指标',
  'threshold': '阈值',
  'action': '操作',
  'file': '文件',
  'owner': '所有者',
  'protocol': '协议',
  'firewall.enabled': '防火墙',
  'firewall.rules': '防火墙规则',
  'natRules': '转发',
  'hostsRecords': 'Hosts',
  'dnsRecords': 'DNS',
  'ttl': 'TTL',
  'value': '值',
  'key': '键',
  'status': '状态',
  'language': '语言',
  'framework': '框架',
  'branch': '分支',
  'commit': '提交',
  'extension': '扩展',
  'user': '账号',
  'path': '路径',
  'server': '服务',
  'connected': '已连接',
  'servers': '服务',
  'mode': '权限',
  'lastTaskId': '最近任务',
  'lastResult': '最近结果',
  'length': '长度',
  'string': '内容',
  'sources': '来源数量',
}
const showCount = computed(() => result.value.total !== null && ['state', 'list', 'rank', 'files', 'table', 'cert'].includes(spec.value.kind))
const progress = computed(() => props.seg.progress)
const taskCenter = useTaskCenterStore()
const showSearch = computed(() => props.full && result.value.text && ['terminal', 'log', 'task', 'document'].includes(spec.value.kind))
const paths = computed(() => props.full ? result.value.plot.rows.filter(r => r.path) : [])
</script>

<template>
  <div class="tool-result text-xs leading-relaxed min-w-0 space-y-2">
    <template v-if="!seg.done">
      <div v-if="progress?.total && progress.total > 0" class="flex gap-3 items-center" role="progressbar" :aria-label="spec.state" :aria-valuenow="progress.completed || 0" :aria-valuemax="progress.total">
        <div class="rounded-full bg-muted flex-1 h-1.5 overflow-hidden">
          <div class="rounded-full bg-blue-500 h-full transition-all" :style="{ width: `${Math.min(100, (progress.completed || 0) / progress.total * 100)}%` }" />
        </div>
        <span class="text-muted-foreground tabular-nums">{{ progress.completed || 0 }} / {{ progress.total }} {{ progress.phase === 'usage' ? (zh ? '子目录' : 'folders') : '' }}</span>
      </div>
      <p v-if="progress?.detail" class="text-muted-foreground font-mono line-clamp-2">
        {{ progress.detail }}
      </p>
    </template>
    <p v-else-if="!success(seg)" class="text-destructive break-words line-clamp-3">
      {{ seg.summary || seg.output }}
    </p>
    <WorkflowDraft v-else-if="workflowDraft" :draft="workflowDraft" />
    <p v-else-if="seg.name === 'draft_workflow'" class="text-muted-foreground">
      {{ $t('automation.invalidDraft') }}
    </p>
    <template v-else>
      <div v-if="result.headline || result.badges.length || result.sampled || showCount || result.taskId" class="flex flex-wrap gap-x-3 gap-y-1 items-center">
        <strong v-if="result.headline" class="text-base font-semibold tabular-nums">{{ result.headline }}</strong>
        <span v-for="(b, i) in result.badges" :key="i" class="flex gap-1 min-w-0 items-center" :data-tone="b.tone">
          <span class="rounded-full bg-current shrink-0 size-1.5" />
          <span v-if="b.label" class="text-muted-foreground truncate">{{ zh ? names[b.label] || b.label : b.label }}</span>
          <b class="font-medium truncate tabular-nums" :title="b.value">{{ b.value }}</b>
        </span>
        <span v-if="showCount" class="text-muted-foreground ml-auto tabular-nums">{{ result.count !== result.total ? `${result.count} / ` : '' }}{{ result.total }} {{ zh ? '项' : 'items' }}</span>
        <span v-if="result.sampled" class="text-[11px] text-muted-foreground ml-auto">{{ seg.progress?.phase === 'cached' ? (zh ? '缓存 · ' : 'Cached · ') : '' }}{{ result.sampled }}</span>
        <FaButton v-if="result.taskId && result.taskId > 0" variant="outline" size="sm" class="ml-auto" @click="taskCenter.open(result.taskId)">
          <FaIcon name="i-lucide:logs" />{{ zh ? '任务日志' : 'Task logs' }}
        </FaButton>
      </div>
      <ToolChart v-if="result.plot.rows.length || result.plot.trend?.length" :plot="result.plot" />
      <div v-if="spec.kind === 'state' && result.badges.length" class="rounded-full flex gap-0.5 h-1.5 overflow-hidden">
        <span v-for="(b, i) in result.badges" :key="i" class="bg-current" :data-tone="b.tone" :title="`${b.label} · ${b.value}`" :style="{ flex: b.value }" />
      </div>
      <div v-if="result.items.length" class="space-y-1.5">
        <div v-for="(it, i) in result.items" :key="i" class="flex gap-2 min-w-0 items-center">
          <FaIcon v-if="it.icon" :name="it.icon" class="text-blue-500 shrink-0" />
          <span class="font-medium truncate" :title="it.label">{{ it.label }}</span>
          <span class="text-[11px] text-muted-foreground flex-1 min-w-0 truncate" :title="it.detail">{{ it.detail }}</span>
          <span v-if="it.value" class="shrink-0 max-w-1/3 truncate tabular-nums" :data-tone="it.tone">{{ it.value }}</span>
        </div>
      </div>
      <div v-if="result.columns.length" class="overflow-x-auto">
        <table class="text-left w-full whitespace-nowrap">
          <thead>
            <tr>
              <th v-for="(col, i) in result.columns" :key="i" class="text-muted-foreground font-medium px-2 py-1 border-b">
                {{ col }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(row, i) in result.cells" :key="i" class="even:bg-muted/40">
              <td v-for="(cell, j) in row" :key="j" class="px-2 py-1 max-w-44 truncate" :title="cell">
                {{ cell }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <a v-for="(link, i) in result.links" :key="i" class="block hover:underline" :href="link.href" target="_blank" rel="noopener noreferrer nofollow" :title="link.href">
        <span class="text-blue-500 font-medium">{{ link.title }}</span>
        <span v-if="link.title !== link.host" class="text-muted-foreground ml-2">{{ link.host }}</span>
        <span v-if="full && link.snippet" class="text-muted-foreground block">{{ link.snippet }}</span>
      </a>
      <FaInput v-if="showSearch" v-model="query" :placeholder="$t('common.search')" />
      <div v-if="result.text" class="text-muted-foreground min-w-0 whitespace-pre-wrap break-words" :class="['log', 'terminal', 'task', 'document'].includes(spec.kind) ? 'bg-muted/40 rounded-lg font-mono p-2 overflow-auto max-h-60' : ''">
        <div v-for="(line, i) in lines" :key="i" :class="full ? '' : 'line-clamp-2'" :data-tone="logTone(line)">
          {{ line }}
        </div>
        <span v-if="!lines.length && query">{{ zh ? '无匹配行' : 'No matches' }}</span>
      </div>
      <div v-if="result.extras.length" class="text-[11px] text-muted-foreground flex flex-wrap gap-x-4 tabular-nums">
        <span v-for="(x, i) in result.extras" :key="i">{{ x }}</span>
      </div>
      <div v-if="paths.length" class="flex flex-wrap gap-1">
        <FaButton v-for="r in paths" :key="r.path" variant="outline" size="sm" class="max-w-full" :title="r.path" @click="emit('drill', r.path!)">
          <FaIcon name="i-lucide:folder-search" /><span class="truncate">{{ r.label }}</span>
        </FaButton>
      </div>
    </template>
  </div>
</template>

<style scoped>
.tool-result {
  overflow-wrap: anywhere;
}

.tool-result:empty {
  display: none;
}
</style>

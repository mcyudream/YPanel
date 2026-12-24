<script setup lang="ts">
import type { AiOperationLog, AiToolInfo } from '@/api/modules/ai'
import aiApi from '@/api/modules/ai'
import { RISK_META, toolMetaOf } from '@/components/YdAiChat/toolMeta'
// 系统工具（智能/系统工具，M31 治理化）：
// 模块分组工具表（风险徽标 + 开关）+ AI 操作审计。
// M60：全局「确认模式」卡片移除——写/危险操作确认改由对话发送框的权限档位（四档）决定。
import { i18n, tr } from '@/locales'

defineOptions({
  name: 'AiTools',
})
const toast = useFaToast()
const tools = ref<AiToolInfo[]>([])
const savingName = ref('')
const keyword = ref('')
const descriptionTool = shallowRef<AiToolInfo>()
const descriptionOpen = ref(false)
const descriptionModalId = `ai-tools-description-${useId()}`
const descriptionPortalTarget = shallowRef<HTMLElement>()
let descriptionTrigger: HTMLButtonElement | null = null

provide('fa:modal-container', descriptionPortalTarget)

function openDescription(tool: AiToolInfo, event: MouseEvent) {
  descriptionTool.value = tool
  descriptionTrigger = event.currentTarget as HTMLButtonElement
  descriptionPortalTarget.value = descriptionTrigger.closest<HTMLElement>('.yw-window-body') ?? undefined
  descriptionOpen.value = true
}

function restoreDescriptionFocus() {
  descriptionTrigger?.focus({ preventScroll: true })
  descriptionTrigger = null
}

async function loadTools() {
  try {
    tools.value = await aiApi.tools()
  }
  catch {

  }
}
async function setFlag(t: AiToolInfo, enabled: boolean) {
  savingName.value = t.name
  try {
    tools.value = await aiApi.setToolFlag(t.name, enabled)
    toast.success(i18n.global.t(enabled ? 'ai.tools.enabledTool' : 'ai.tools.disabledTool', { name: t.name }))
  }
  catch (e: any) {
    t.enabled = !enabled
    toast.error(i18n.global.t('ai.tools.operationFailed'), { description: e?.message })
  }
  finally {
    savingName.value = ''
  }
}
// ---- 模块分组（后端已按模块返回，顺序即注册表顺序） ----
const filteredTools = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  if (!kw) {
    return tools.value
  }
  return tools.value.filter(t => t.name.toLowerCase().includes(kw)
    || t.description.toLowerCase().includes(kw)
    || t.moduleTitle.toLowerCase().includes(kw))
})
// ---- 分页（先切片再分组：页内仍按模块分组展示，组头计数用全量口径） ----
const page = ref(1)
const size = ref(20)
const pagedTools = computed(() => filteredTools.value.slice((page.value - 1) * size.value, page.value * size.value))
watch(keyword, () => {
  page.value = 1
})
const moduleTotals = computed(() => {
  const m = new Map<string, number>()
  for (const t of filteredTools.value) {
    m.set(t.module, (m.get(t.module) || 0) + 1)
  }
  return m
})
const grouped = computed(() => {
  const map = new Map<string, AiToolInfo[]>()
  for (const t of pagedTools.value) {
    const key = `${t.moduleTitle}|${t.module}`
    if (!map.has(key)) {
      map.set(key, [])
    }
    map.get(key)!.push(t)
  }
  return [...map.entries()].map(([key, list]) => ({ key, title: key.split('|')[0], module: key.split('|')[1], list }))
})
const enabledCount = computed(() => tools.value.filter(t => t.enabled).length)
const riskCount = computed(() => tools.value.filter(t => t.risk === 'danger').length)
// ---- 操作审计 ----
const logs = ref<AiOperationLog[]>([])
const logTotal = ref(0)
const logPage = ref(1)
const logSize = ref(10)
const logLoading = ref(false)
const ACTION_META: Record<string, {
  text: string
  class: string
}> = {
  executed: { text: '自动执行', class: 'bg-sky-500/10 text-sky-600' },
  approved: { text: '已批准', class: 'bg-emerald-500/10 text-emerald-600' },
  denied: { text: '已拒绝', class: 'bg-red-500/10 text-red-500' },
  timeout: { text: '已超时', class: 'bg-red-500/10 text-red-500' },
}
async function loadLogs() {
  logLoading.value = true
  try {
    const res = await aiApi.operationLogs(logPage.value, logSize.value)
    logs.value = res.items || []
    logTotal.value = res.total || 0
  }
  catch {

  }
  finally {
    logLoading.value = false
  }
}
watch(logPage, loadLogs)
function fmtTime(v: string) {
  return v ? new Date(v).toLocaleString('zh-CN', { hour12: false }) : '-'
}
onMounted(() => {
  loadTools()
  loadLogs()
})
onActivated(() => {
  loadTools()
})
</script>

<template>
  <div>
    <FaPageMain>
      <div class="ai-tools-content space-y-4">
        <!-- 顶部：统计 + 搜索（M60：全局确认模式卡片移除，写/危险确认由对话发送框的权限档位决定） -->
        <div class="flex flex-wrap gap-3 items-center">
          <span class="text-xs text-muted-foreground">{{ $t('ai.tools.modeHint') }}</span>
          <div class="text-xs text-muted-foreground ml-auto">
            {{ $t('ai.tools.totalTools', { n: tools.length }) }} · {{ $t('ai.tools.enabledPrefix') }} <span class="text-foreground font-medium">{{ enabledCount }}</span> {{ $t('ai.tools.enabledSuffix') }} · {{ $t('ai.tools.dangerTools', { n: riskCount }) }}
          </div>
          <FaInput v-model="keyword" :placeholder="$t('ai.tools.searchPlaceholder')" class="max-w-full w-52 max-md:w-full" />
        </div>

        <!-- 工具列表按模块分组 -->
        <div class="border rounded-lg overflow-hidden">
          <div v-if="!grouped.length" class="text-sm text-muted-foreground px-3 py-8 text-center">
            {{ $t('ai.tools.noMatch') }}
          </div>
          <div v-for="g in grouped" :key="g.key">
            <div class="text-xs text-muted-foreground font-medium px-3 py-2 border-b bg-muted/40 flex gap-2 items-center">
              <FaIcon name="i-lucide:layout-grid" class="text-[11px] shrink-0" />
              <span class="min-w-0 truncate" :title="g.title">{{ g.title }}</span>
              <span class="text-[10px] text-muted-foreground/60 font-mono truncate" :title="g.module">{{ g.module }}</span>
              <span class="ml-auto shrink-0 whitespace-nowrap">{{ $t('ai.tools.toolCount', { n: moduleTotals.get(g.module) }) }}</span>
            </div>
            <ul role="list">
              <li v-for="t in g.list" :key="t.name" class="ai-tools-row text-sm px-3 py-2 border-b gap-x-3 gap-y-1 grid transition-colors items-center last:border-b-0 hover:bg-accent/30">
                <div class="flex gap-2.5 min-w-0 items-center">
                  <span class="rounded-lg bg-muted flex shrink-0 size-7 items-center justify-center">
                    <FaIcon :name="toolMetaOf(t.name).icon" class="text-xs text-muted-foreground" />
                  </span>
                  <span class="text-xs font-medium font-mono truncate" :title="t.name">{{ t.name }}</span>
                </div>
                <div class="ai-tools-summary flex gap-1 min-w-0 items-center">
                  <span class="text-muted-foreground flex-1 truncate">{{ t.description }}</span>
                  <FaButton
                    v-if="t.description"
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    class="text-muted-foreground shrink-0 size-7"
                    aria-haspopup="dialog"
                    :aria-label="$t('ai.tools.viewDescription', { name: t.name })"
                    :title="$t('ai.tools.viewDescription', { name: t.name })"
                    @click="openDescription(t, $event)"
                  >
                    <FaIcon name="i-lucide:info" />
                  </FaButton>
                </div>
                <span
                  class="text-[11px] px-2 py-0.5 rounded-full whitespace-nowrap justify-self-center"
                  :class="(RISK_META[t.risk] || RISK_META.read).badgeClass"
                >
                  {{ (RISK_META[t.risk] || RISK_META.read).label }}
                </span>
                <FaSwitch
                  v-model="t.enabled"
                  :aria-label="t.name"
                  :disabled="savingName === t.name"
                  @update:model-value="(v: boolean | undefined) => setFlag(t, v === true)"
                />
              </li>
            </ul>
          </div>
        </div>
        <FaPagination v-model:page="page" v-model:size="size" :total="filteredTools.length" class="ai-tools-pagination" />
      </div>
    </FaPageMain>

    <!-- 操作审计 -->
    <FaPageMain>
      <div class="space-y-3">
        <div class="flex gap-2 items-center">
          <span class="text-sm font-medium">{{ $t('ai.tools.auditTitle') }}</span>
          <span class="text-xs text-muted-foreground">{{ $t('ai.tools.auditDesc') }}</span>
          <FaButton size="icon-sm" variant="ghost" class="ml-auto" @click="loadLogs">
            <FaIcon name="i-lucide:refresh-cw" :class="logLoading ? 'animate-spin' : ''" />
          </FaButton>
        </div>
        <div class="border rounded-lg overflow-x-auto">
          <table class="text-sm w-full">
            <thead>
              <tr class="text-xs text-muted-foreground text-left border-b bg-muted/40">
                <th class="px-3 py-2 w-40">
                  {{ $t('common.time') }}
                </th>
                <th class="px-3 py-2 w-48">
                  {{ $t('ai.tools.colTool') }}
                </th>
                <th class="px-3 py-2 w-24">
                  {{ $t('ai.tools.colRisk') }}
                </th>
                <th class="px-3 py-2 w-24">
                  {{ $t('ai.tools.colAction') }}
                </th>
                <th class="px-3 py-2">
                  {{ $t('ai.tools.colArgsResult') }}
                </th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="!logs.length">
                <td colspan="5" class="text-muted-foreground px-3 py-8 text-center">
                  {{ logLoading ? $t('common.loading') : $t('ai.tools.noLogs') }}
                </td>
              </tr>
              <tr v-for="log in logs" :key="log.id" class="border-b transition-colors last:border-b-0 hover:bg-accent/30">
                <td class="text-xs text-muted-foreground font-mono px-3 py-2">
                  {{ fmtTime(log.createdAt) }}
                </td>
                <td class="px-3 py-2">
                  <div class="text-xs font-medium font-mono truncate" :title="log.tool">
                    {{ log.tool }}
                  </div>
                  <div class="text-[11px] text-muted-foreground">
                    {{ log.module }}
                  </div>
                </td>
                <td class="px-3 py-2">
                  <span class="text-[11px] px-2 py-0.5 rounded-full" :class="(RISK_META[log.risk] || RISK_META.read).badgeClass">
                    {{ (RISK_META[log.risk] || RISK_META.read).label }}
                  </span>
                </td>
                <td class="px-3 py-2">
                  <span
                    class="text-[11px] px-2 py-0.5 rounded-full"
                    :class="(ACTION_META[log.action] || ACTION_META.executed).class"
                  >
                    {{ tr(`ai.tools.actionState.${log.action || 'executed'}`, (ACTION_META[log.action] || ACTION_META.executed).text) }}
                  </span>
                </td>
                <td class="px-3 py-2 max-w-0">
                  <div class="text-[11px] text-muted-foreground font-mono truncate" :title="log.args">
                    {{ log.args || '-' }}
                  </div>
                  <div class="text-[11px] truncate" :class="log.success ? 'text-muted-foreground' : 'text-red-500'" :title="log.result">
                    {{ log.result || (log.success ? $t('common.success') : $t('common.failed')) }}
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <FaPagination v-model:page="logPage" v-model:size="logSize" :total="logTotal" class="ai-tools-pagination" />
      </div>
    </FaPageMain>
    <FaModal
      :id="descriptionModalId"
      v-model="descriptionOpen"
      :title="descriptionTool?.name"
      class="ai-tools-description-modal max-w-2xl!"
      header-class="pr-10 break-all"
      content-class="min-h-0"
      :footer="false"
      open-auto-focus
      @closed="restoreDescriptionFocus"
    >
      <p class="ai-tools-detail text-sm leading-relaxed whitespace-pre-wrap">
        {{ descriptionTool?.description }}
      </p>
    </FaModal>
  </div>
</template>

<style scoped>
.ai-tools-content {
  container: ai-tools / inline-size;
}

.ai-tools-row {
  grid-template-columns: minmax(0, 14rem) minmax(0, 1fr) 4.5rem 2rem;
}

.ai-tools-detail {
  overflow-wrap: anywhere;
}

/* 弹窗挂在窗口内容区，绝对定位以外层窗口为基准。 */
:global(.yw-provider .yw-window-body > .ai-tools-description-modal) {
  position: absolute;
  inset: calc(var(--yw-titlebar-h) + 1rem) 1rem auto;
  width: auto;
  min-height: 0;
  max-height: calc(100% - var(--yw-titlebar-h) - 2rem);
  translate: none;
}

:global(.yw-provider .yw-window-body > [data-modal-id^="ai-tools-description-"]) {
  position: absolute;
  inset: var(--yw-titlebar-h) 0 0;
  min-height: 0;
}

.ai-tools-pagination,
.ai-tools-pagination :deep([data-slot="pagination-content"]) {
  flex-wrap: wrap;
}

@container ai-tools (width < 48rem) {
  .ai-tools-row {
    grid-template-columns: minmax(0, 1fr) 4.5rem 2rem;
  }

  .ai-tools-summary {
    grid-row: 2;
    grid-column: 1 / -1;
  }
}
</style>

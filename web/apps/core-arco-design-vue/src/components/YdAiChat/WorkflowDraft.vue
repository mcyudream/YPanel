<script setup lang="ts">
import type { Workflow, WorkflowInput } from '@/api/modules/workflow'
import { useWebOS } from '@yudream/yudream-webos-vue'
import { useI18n } from 'vue-i18n'
import workflowApi from '@/api/modules/workflow'
import YdWorkflowEditor from '@/components/YdWorkflowEditor/index.vue'
import { scheduleDescription, workflowStepTarget } from '@/utils/schedule'

const props = defineProps<{ draft: WorkflowInput }>()
const { t } = useI18n()
const { auth } = useAppAuth()
const account = useAppAccountStore()
const route = useRoute()
const router = useRouter()
const os = useWebOS()
const editorOpen = ref(false)
const workflow = ref<Workflow>()

watch([() => props.draft.draftId, () => account.userId], ([draftId, userId], _, onCleanup) => {
  editorOpen.value = false
  workflow.value = undefined
  if (!draftId || !userId || !auth('workflow:read')) {
    return
  }
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  workflowApi.findSavedDraft(draftId, controller.signal).then((row) => {
    if (row && !controller.signal.aborted) {
      workflow.value = row
    }
  }).catch(() => {})
}, { immediate: true })

function saved(row: Workflow) {
  workflow.value = row
  useFaToast().success(t('automation.saved'))
}

function open(action: 'edit' | 'runs') {
  if (!workflow.value) {
    return
  }
  const id = workflow.value.id
  if (route.path === '/desktop' && os.registry.get('ai-workflows')) {
    os.wm.open('ai-workflows', { launchOptions: { workflow: id, action } })
  }
  else {
    void router.push({ path: '/ai/workflows', query: { workflow: id, action } })
  }
}
</script>

<template>
  <section class="text-xs space-y-2">
    <div class="flex flex-wrap gap-x-2 gap-y-1 items-center">
      <strong class="text-sm break-words">{{ draft.name }}</strong>
      <span class="text-muted-foreground">{{ t(workflow ? 'automation.saved' : 'automation.draft') }}</span>
    </div>
    <p class="text-muted-foreground break-words">
      {{ t(`automation.kind.${draft.schedule.kind}`) }} <span v-if="scheduleDescription(draft.schedule)">· {{ scheduleDescription(draft.schedule) }}</span>
    </p>
    <ol class="pl-4 list-decimal space-y-1">
      <li v-for="(step, i) in draft.steps" :key="i" class="break-words">
        {{ t(`automation.steps.${step.type}`) }} <span v-if="workflowStepTarget(step)" class="text-muted-foreground">· {{ workflowStepTarget(step) }}</span>
      </li>
    </ol>
    <div class="pt-1 flex flex-wrap gap-2">
      <template v-if="workflow">
        <FaButton v-if="workflow.canEdit" size="sm" variant="outline" @click="open('edit')">
          {{ t('automation.openWorkflow') }}
        </FaButton>
        <FaButton size="sm" variant="ghost" @click="open('runs')">
          {{ t('automation.runLogs') }}
        </FaButton>
      </template>
      <FaButton v-else-if="auth('workflow:write')" size="sm" variant="outline" @click="editorOpen = true">
        {{ t('automation.reviewDraft') }}
      </FaButton>
    </div>
    <YdWorkflowEditor v-if="editorOpen" v-model="editorOpen" :input="draft" @saved="saved" />
  </section>
</template>

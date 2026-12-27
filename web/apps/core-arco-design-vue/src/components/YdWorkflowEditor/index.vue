<script setup lang="ts">
import type { AIProvider } from '@/api/modules/ai'
import type { DbInstance } from '@/api/modules/database'
import type { SiteItem } from '@/api/modules/site'
import type { Workflow, WorkflowInput, WorkflowStep, WorkflowStepType } from '@/api/modules/workflow'
import { useI18n } from 'vue-i18n'
import aiApi from '@/api/modules/ai'
import databaseApi from '@/api/modules/database'
import siteApi from '@/api/modules/site'
import workflowApi from '@/api/modules/workflow'
import YdNodeSelect from '@/components/YdNodeSelect/index.vue'
import YdScheduleFields from '@/components/YdScheduleFields/index.vue'
import { hasChatModel, providerModels } from '@/utils/aiModelCatalog'
import { cloneWorkflow } from '@/utils/schedule'

const props = defineProps<{ input: WorkflowInput, workflowId?: number }>()
const emit = defineEmits<{ saved: [Workflow] }>()
const visible = defineModel<boolean>({ required: true })
const { t } = useI18n()
const account = useAppAccountStore()
const { auth } = useAppAuth()
const canShare = computed(() => auth('workflow:share'))
const form = ref(cloneWorkflow(props.input))
const stepTypes: WorkflowStepType[] = ['command', 'ai_instruction', 'check_node', 'db_backup', 'site_backup', 'notify']
const stepKeys = ref<number[]>([])
let nextKey = 0
const options = computed(() => stepTypes.map(value => ({
  label: t(`automation.steps.${value}`),
  value,
  disabled: (value === 'command' && !auth('terminal:access')) || (value === 'ai_instruction' && !auth('ai:use')),
})))
const addOptions = computed(() => [options.value.map(({ label, value, disabled }) => ({
  label,
  disabled,
  handle: () => addStep(value),
}))])
const databases = ref<DbInstance[]>([])
const sites = ref<SiteItem[]>([])
const providers = ref<AIProvider[]>([])
const loadingProviders = ref(false)
const providerError = ref(false)
const providerOptions = computed(() => providers.value.filter(item => providerModels(item).length).map(item => ({ label: item.name, value: item.id })))
const saving = ref(false)
const error = ref('')
let generation = 0

async function loadProviders() {
  const request = generation
  loadingProviders.value = true
  providerError.value = false
  try {
    const items = await aiApi.providers()
    if (request === generation) {
      providers.value = items
    }
  }
  catch {
    if (request === generation) {
      providerError.value = true
    }
  }
  finally {
    if (request === generation) {
      loadingProviders.value = false
    }
  }
}

watch(visible, (open) => {
  const request = ++generation
  if (!open) {
    return
  }
  form.value = cloneWorkflow(props.input)
  stepKeys.value = form.value.steps.map(() => ++nextKey)
  error.value = ''
  saving.value = false
  providers.value = []
  if (auth('ai:use')) {
    void loadProviders()
  }
  if (auth('db:read')) {
    databaseApi.list().then((items) => {
      if (request === generation) {
        databases.value = items.filter(item => item.id > 0 && ['mysql', 'postgres', 'redis', 'mongo'].includes(item.type))
      }
    }).catch(() => {})
  }
  if (auth('site:read')) {
    siteApi.list().then((items) => {
      if (request === generation) {
        sites.value = items.filter(item => !item.nodeId || item.nodeId === 'local')
      }
    }).catch(() => {})
  }
}, { immediate: true })
watch(() => account.userId, () => {
  visible.value = false
  databases.value = []
  sites.value = []
  providers.value = []
})
onBeforeUnmount(() => {
  generation++
})

function addStep(type: WorkflowStepType) {
  form.value.steps.push({ type })
  stepKeys.value.push(++nextKey)
}

function removeStep(index: number) {
  form.value.steps.splice(index, 1)
  stepKeys.value.splice(index, 1)
  clearFirstStepReference()
}

function moveStep(index: number, delta: number) {
  const to = index + delta
  const [step] = form.value.steps.splice(index, 1)
  const [key] = stepKeys.value.splice(index, 1)
  form.value.steps.splice(to, 0, step!)
  stepKeys.value.splice(to, 0, key!)
  clearFirstStepReference()
}

function clearFirstStepReference() {
  const first = form.value.steps[0]
  if (first?.usePreviousOutput) {
    first.usePreviousOutput = false
  }
}

function modelOptions(providerId?: number) {
  const provider = providers.value.find(item => item.id === providerId)
  return provider ? providerModels(provider) : []
}

function selectProvider(step: WorkflowStep, id: number) {
  step.providerId = id
  step.model = modelOptions(id)[0]
}

function validModel(step: WorkflowStep) {
  return !!step.providerId && !!step.model && hasChatModel(providers.value, { providerId: step.providerId, model: step.model })
}

async function save() {
  if (saving.value) {
    return
  }
  error.value = ''
  const invalidStep = form.value.steps.findIndex(step => (step.type === 'command' && !step.command?.trim())
    || (step.type === 'ai_instruction' && (!step.prompt?.trim() || !validModel(step))))
  if (invalidStep !== -1) {
    error.value = t('automation.incompleteStep', { index: invalidStep + 1 })
    return
  }
  const request = generation
  saving.value = true
  try {
    const saved = await workflowApi.save(cloneWorkflow(form.value), props.workflowId)
    if (request === generation) {
      emit('saved', saved)
      visible.value = false
    }
  }
  catch (e) {
    if (request === generation) {
      error.value = e instanceof Error ? e.message : t('cron.saveFailed')
    }
  }
  finally {
    if (request === generation) {
      saving.value = false
    }
  }
}
</script>

<template>
  <FaModal
    v-model="visible"
    :title="workflowId ? t('automation.openWorkflow') : input.draftId ? t('automation.draft') : t('automation.newWorkflow')"
    :destroy-on-close="true"
    class="max-w-2xl!"
  >
    <form class="space-y-4" @submit.prevent="save">
      <p v-if="input.draftId" class="text-sm text-muted-foreground">
        {{ t('automation.draftReview') }}
      </p>
      <div class="gap-3 grid grid-cols-1 sm:grid-cols-2">
        <label class="space-y-1.5">
          <span class="text-sm font-medium block">{{ t('cron.taskName') }}</span>
          <FaInput v-model="form.name" maxlength="64" required class="w-full!" />
        </label>
        <div class="space-y-1.5">
          <span class="text-sm font-medium block">{{ t('automation.dispatchNode') }}</span>
          <YdNodeSelect v-model="form.nodeId" size="default" button-class="w-full!" :aria-label="t('automation.dispatchNode')" />
        </div>
      </div>
      <YdScheduleFields v-model="form.schedule" manual />
      <div class="space-y-2.5">
        <div class="flex gap-3 items-center justify-between">
          <h3 class="text-sm font-medium">
            {{ t('automation.stepList') }}
          </h3>
          <FaDropdown :items="addOptions">
            <FaButton type="button" size="sm" variant="outline" :disabled="form.steps.length >= 12">
              <FaIcon name="i-lucide:plus" />{{ t('automation.addStep') }}
              <FaIcon name="i-lucide:chevron-down" />
            </FaButton>
          </FaDropdown>
        </div>
        <ol class="space-y-2.5">
          <li v-for="(step, i) in form.steps" :key="stepKeys[i]" class="p-3 border rounded-lg space-y-2.5">
            <div class="flex flex-wrap gap-2 items-center">
              <span class="text-sm text-muted-foreground min-w-5 tabular-nums">{{ i + 1 }}</span>
              <YdSelect :model-value="step.type" :options="options" :aria-label="t('cron.taskType')" @update:model-value="form.steps[i] = { type: $event as WorkflowStepType }" />
              <div class="ml-auto flex gap-1">
                <FaButton type="button" size="icon-sm" variant="ghost" :disabled="i === 0" :title="t('automation.up')" :aria-label="t('automation.up')" @click="moveStep(i, -1)">
                  <FaIcon name="i-lucide:arrow-up" />
                </FaButton>
                <FaButton type="button" size="icon-sm" variant="ghost" :disabled="i === form.steps.length - 1" :title="t('automation.down')" :aria-label="t('automation.down')" @click="moveStep(i, 1)">
                  <FaIcon name="i-lucide:arrow-down" />
                </FaButton>
                <FaButton type="button" size="icon-sm" variant="ghost" :disabled="form.steps.length === 1" :title="t('automation.removeStep')" :aria-label="t('automation.removeStep')" @click="removeStep(i)">
                  <FaIcon name="i-lucide:trash" />
                </FaButton>
              </div>
            </div>
            <div v-if="step.type === 'check_node' || step.type === 'command' || step.type === 'ai_instruction'" class="flex flex-wrap gap-2 items-center">
              <span class="text-xs text-muted-foreground">{{ t('nodes.targetNode') }}</span>
              <YdNodeSelect :model-value="step.nodeId || form.nodeId" :aria-label="t('nodes.targetNode')" @update:model-value="step.nodeId = $event" />
            </div>
            <div v-if="step.type === 'command'" class="space-y-2">
              <label class="block space-y-1.5">
                <span class="text-xs text-muted-foreground block">{{ t('automation.shellCommand') }}</span>
                <FaTextarea v-model="step.command" :rows="4" :maxlength="8192" class="font-mono w-full!" />
              </label>
              <label class="flex flex-wrap gap-2 items-center">
                <span class="text-xs text-muted-foreground">{{ t('automation.commandTimeout') }}</span>
                <FaInput :model-value="step.timeoutSecs ?? 300" type="number" min="1" max="3600" class="w-24!" @update:model-value="step.timeoutSecs = Number($event)" />
              </label>
            </div>
            <div v-else-if="step.type === 'ai_instruction'" class="space-y-2">
              <div class="gap-2 grid grid-cols-1 sm:grid-cols-2">
                <div class="min-w-0 space-y-1.5">
                  <span class="text-xs text-muted-foreground block">{{ t('automation.aiProvider') }}</span>
                  <YdSelect :model-value="step.providerId" :options="providerOptions" :disabled="loadingProviders || !providerOptions.length" :aria-label="t('automation.aiProvider')" :placeholder="loadingProviders ? t('common.loading') : t('automation.aiProvider')" button-class="w-full" @update:model-value="selectProvider(step, Number($event))" />
                </div>
                <div class="min-w-0 space-y-1.5">
                  <span class="text-xs text-muted-foreground block">{{ t('automation.aiModel') }}</span>
                  <YdSelect :model-value="step.model" :options="modelOptions(step.providerId)" :disabled="loadingProviders || !modelOptions(step.providerId).length" :aria-label="t('automation.aiModel')" :placeholder="step.model || t('automation.aiModel')" button-class="w-full" @update:model-value="step.model = String($event)" />
                </div>
              </div>
              <div v-if="providerError" class="text-xs text-destructive flex flex-wrap gap-2 items-center" role="alert">
                {{ t('automation.modelsLoadFailed') }}
                <FaButton type="button" size="sm" variant="outline" @click="loadProviders">
                  {{ t('common.refresh') }}
                </FaButton>
              </div>
              <p v-else-if="!loadingProviders && (step.model || !providerOptions.length) && !validModel(step)" class="text-xs text-muted-foreground" role="status">
                {{ t(providerOptions.length ? 'automation.modelUnavailable' : 'automation.noModels') }}
              </p>
              <label class="block space-y-1.5">
                <span class="text-xs text-muted-foreground block">{{ t('automation.aiPrompt') }}</span>
                <FaTextarea v-model="step.prompt" :rows="4" :maxlength="8192" class="w-full!" />
              </label>
              <label v-if="i > 0" class="text-sm flex flex-wrap gap-2 items-center">
                <FaSwitch v-model="step.usePreviousOutput" />{{ t('automation.usePreviousOutput') }}
              </label>
              <p class="text-xs text-muted-foreground">
                {{ t('automation.aiStepHint') }}
              </p>
            </div>
            <div v-else-if="step.type === 'db_backup'" class="space-y-1.5">
              <span class="text-xs text-muted-foreground block">{{ t('automation.databaseLabel') }}</span>
              <YdSelect
                v-if="databases.length"
                :model-value="step.databaseId"
                :options="databases.map(item => ({ label: item.name, value: item.id }))"
                :placeholder="step.databaseId ? `#${step.databaseId}` : t('automation.chooseDatabase')"
                :aria-label="t('automation.databaseLabel')"
                button-class="w-full"
                @update:model-value="step.databaseId = Number($event)"
              />
              <FaInput v-else v-model="step.databaseId" type="number" min="1" :placeholder="t('cron.instanceIdPh')" :aria-label="t('automation.databaseLabel')" class="w-full!" />
            </div>
            <div v-else-if="step.type === 'site_backup'" class="space-y-1.5">
              <span class="text-xs text-muted-foreground block">{{ t('automation.siteLabel') }}</span>
              <YdSelect
                v-if="sites.length"
                :model-value="step.siteName"
                :options="sites.map(item => ({ label: item.name, value: item.name }))"
                :placeholder="step.siteName || t('automation.chooseSite')"
                :aria-label="t('automation.siteLabel')"
                button-class="w-full"
                @update:model-value="step.siteName = String($event)"
              />
              <FaInput v-else v-model="step.siteName" :placeholder="t('cron.siteNamePh')" :aria-label="t('automation.siteLabel')" class="w-full!" />
            </div>
            <div v-else-if="step.type === 'notify'" class="space-y-2">
              <FaInput v-model="step.title" maxlength="128" :placeholder="t('automation.notificationTitle')" :aria-label="t('automation.notificationTitle')" class="w-full!" />
              <FaTextarea v-model="step.message" :maxlength="500" :placeholder="t('automation.notificationContent')" :aria-label="t('automation.notificationContent')" class="w-full!" />
            </div>
          </li>
        </ol>
      </div>
      <div class="pt-3 border-t flex flex-wrap gap-x-5 gap-y-2 items-center">
        <label class="text-sm flex gap-2 items-center"><FaSwitch v-model="form.enabled" />{{ t('common.enabled') }}</label>
        <label v-if="canShare" class="text-sm flex gap-2 items-center"><FaSwitch v-model="form.shared" />{{ t('automation.shared') }}</label>
        <p v-if="form.shared" class="text-xs text-muted-foreground w-full">
          {{ t('automation.sharedHint') }}
        </p>
      </div>
      <p v-if="error" role="alert" class="text-sm text-destructive break-words">
        {{ error }}
      </p>
    </form>
    <template #footer>
      <FaButton variant="outline" :disabled="saving" @click="visible = false">
        {{ t('common.cancel') }}
      </FaButton>
      <FaButton :loading="saving" :disabled="!form.name.trim() || !form.steps.length || saving" @click="save">
        {{ t('common.save') }}
      </FaButton>
    </template>
  </FaModal>
</template>

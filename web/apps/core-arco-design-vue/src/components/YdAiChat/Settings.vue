<script setup lang="ts">
import type { AISkill } from '@/api/modules/ai'
import type { ChatSettings } from '@/api/modules/aiChat'
import type { ChatEntry } from '@/store/modules/aiChat'
import { useI18n } from 'vue-i18n'
import { skillApi } from '@/api/modules/ai'
import { defaultChatSettings } from '@/api/modules/aiChat'
import { useAiChatStore } from '@/store/modules/aiChat'
import { chatModelCapabilities, chatWindowPreview, chatWindowShortcuts, maxChatWindow, minChatWindow } from '@/utils/aiContextWindow'
import { hasChatModel } from '@/utils/aiModelCatalog'
import ModelSelect from './ModelSelect.vue'
import ModeSelect from './ModeSelect.vue'

const props = defineProps<{
  /** 没有会话时，仅编辑当前账号的本地新会话偏好。 */
  entry?: ChatEntry
}>()
const emit = defineEmits<{
  compact: []
}>()
const visible = defineModel<boolean>({ default: false })
const store = useAiChatStore()
const { t } = useI18n()
const toast = useFaToast()
const isDefault = computed(() => !props.entry)
const modelLabel = computed(() => t(isDefault.value ? 'aiAssistant.defaultModel' : 'aiAssistant.chatModel'))
const form = ref<ChatSettings>(defaultChatSettings())
const skills = ref<AISkill[]>([])
const loading = ref(false)
const saving = ref(false)
const error = ref('')
watch([visible, () => props.entry], async ([open, entry], _, onCleanup) => {
  if (!open) {
    return
  }
  let closed = false
  onCleanup(() => closed = true)
  loading.value = true
  skills.value = []
  error.value = ''
  try {
    await store.initialize()
    if (closed || !store.ready) {
      return
    }
    if (!entry) {
      store.reloadLocalDefaults()
    }
    const initial = entry?.settings ?? store.defaults
    form.value = { ...initial, skills: [...(initial.skills ?? [])] }
    void skillApi.list().then((rows) => {
      if (!closed) {
        skills.value = rows
      }
    }).catch(() => {})
  }
  catch (err) {
    if (!closed) {
      error.value = err instanceof Error ? err.message : String(err)
    }
  }
  finally {
    if (!closed) {
      loading.value = false
    }
  }
})
const capabilities = computed(() => chatModelCapabilities(store.providers, form.value))
const temperatureSupported = computed(() => capabilities.value.temperature === true)
const budget = computed(() => chatWindowPreview(form.value, capabilities.value))
const windowSource = computed(() => {
  if (!budget.value.automatic) {
    return 'aiAssistant.windowCustom'
  }
  return budget.value.modelLimit ? 'aiAssistant.windowFromModel' : 'aiAssistant.windowFallback'
})
const budgetError = computed(() => {
  const { contextLimit, maxOutputTokens } = form.value
  if (contextLimit !== 0 && (!Number.isInteger(contextLimit) || contextLimit < minChatWindow || contextLimit > maxChatWindow)) {
    return 'aiAssistant.windowRange'
  }
  if (budget.value.modelLimit && contextLimit > budget.value.modelLimit) {
    return 'aiAssistant.windowOverModel'
  }
  if (!Number.isInteger(maxOutputTokens) || maxOutputTokens < 128 || maxOutputTokens >= maxChatWindow
    || (contextLimit > 0 && (maxOutputTokens >= contextLimit || (budget.value.modelOutput && maxOutputTokens > budget.value.modelOutput)))) {
    return 'aiAssistant.outputRange'
  }
  return ''
})
const modelError = computed(() => {
  if (!isDefault.value || loading.value || !store.ready) {
    return ''
  }
  if (form.value.providerId && !hasChatModel(store.providers, form.value)) {
    return 'aiAssistant.modelUnavailable'
  }
  if (form.value.summaryProviderId && !hasChatModel(store.providers, { providerId: form.value.summaryProviderId, model: form.value.summaryModel })) {
    return 'aiAssistant.summaryModelUnavailable'
  }
  return ''
})
const canSave = computed(() => store.ready && !loading.value && !saving.value
  && !props.entry?.sending && props.entry?.status !== 'running' && !budgetError.value && !modelError.value)
function skill(name: string, checked: boolean) {
  form.value.skills = checked ? [...form.value.skills, name] : form.value.skills.filter(s => s !== name)
}
async function save() {
  if (!canSave.value) {
    return
  }
  const entry = props.entry
  saving.value = true
  error.value = ''
  try {
    const settings = { ...form.value, skills: [...form.value.skills] }
    if (!temperatureSupported.value) {
      delete settings.temperature
    }
    if (entry) {
      await store.saveConversationSettings(entry, settings)
    }
    else {
      store.saveLocalDefaults(settings)
      toast.success(t('aiAssistant.defaultsSaved'))
    }
    visible.value = false
  }
  catch (err) {
    error.value = err instanceof Error ? err.message : String((err as { message?: string } | null)?.message ?? err)
  }
  finally {
    saving.value = false
  }
}
function resetDefaults() {
  try {
    store.clearLocalDefaults()
    visible.value = false
    toast.success(t('aiAssistant.defaultsCleared'))
  }
  catch (err) {
    error.value = err instanceof Error ? err.message : String(err)
  }
}
</script>

<template>
  <FaModal
    v-model="visible"
    :title="$t(isDefault ? 'aiAssistant.localDefaultsTitle' : 'aiAssistant.settings')"
    class="max-w-3xl! sm:max-h-[80dvh]!"
    content-class="min-h-0!"
    footer-class="shrink-0!"
    :closable="!saving"
    :close-on-press-escape="!saving"
    :close-on-click-overlay="!saving"
  >
    <p v-if="loading" class="text-sm text-muted-foreground" role="status">
      {{ $t('common.loading') }}
    </p>
    <div v-else-if="store.ready" class="text-sm space-y-5">
      <p v-if="isDefault" class="text-xs text-muted-foreground leading-relaxed p-3 border rounded-lg bg-muted/20">
        {{ $t('aiAssistant.localDefaultsHelp') }}
      </p>
      <div class="gap-4 grid grid-cols-1 sm:grid-cols-2">
        <div class="min-w-0 space-y-1.5">
          <p class="text-xs text-muted-foreground">
            {{ modelLabel }}
          </p>
          <ModelSelect :provider-id="form.providerId" :model="form.model" :providers="store.providers" :label="modelLabel" :disabled="saving" @select="value => Object.assign(form, value)" />
        </div>
        <div class="min-w-0 space-y-1.5">
          <p class="text-xs text-muted-foreground">
            {{ $t(isDefault ? 'aiAssistant.defaultApproval' : 'aiAssistant.toolApproval') }}
          </p>
          <ModeSelect v-model="form.mode" :disabled="saving" />
          <p v-if="isDefault" class="text-xs text-muted-foreground">
            {{ $t('aiAssistant.defaultApprovalHelp') }}
          </p>
        </div>
      </div>
      <div class="space-y-2">
        <div class="flex flex-wrap gap-2 items-center">
          <FaButton type="button" size="sm" :variant="budget.automatic ? 'default' : 'outline'" :aria-pressed="budget.automatic" @click="form.contextLimit = 0">
            {{ $t('aiAssistant.windowAuto') }}
          </FaButton>
          <FaButton
            v-for="preset in chatWindowShortcuts" :key="preset.value"
            type="button" size="sm" :variant="form.contextLimit === preset.value ? 'default' : 'outline'"
            :aria-pressed="form.contextLimit === preset.value" :disabled="budget.modelLimit > 0 && preset.value > budget.modelLimit"
            :title="preset.value.toLocaleString()" @click="form.contextLimit = preset.value"
          >
            {{ preset.label }}
          </FaButton>
        </div>
        <label class="block space-y-1.5">
          <span class="text-xs text-muted-foreground">{{ $t('aiAssistant.window') }}</span>
          <FaInput
            :model-value="form.contextLimit || ''" type="number" class="w-full" min="0" :max="maxChatWindow"
            :placeholder="$t('aiAssistant.windowAuto')" :aria-label="$t('aiAssistant.window')"
            @update:model-value="value => form.contextLimit = Number(value ?? 0)"
          />
        </label>
        <p class="text-xs text-muted-foreground">
          {{ $t(windowSource, { tokens: budget.limit.toLocaleString(), reserve: budget.output.toLocaleString() }) }}
        </p>
      </div>
      <div class="gap-4 grid grid-cols-1 sm:grid-cols-2">
        <label v-for="field in (['maxOutputTokens', 'retainTurns', 'maxRounds'] as const)" :key="field" class="space-y-1.5"><span class="text-xs text-muted-foreground">{{ $t(`aiAssistant.${{ maxOutputTokens: 'output', retainTurns: 'retain', maxRounds: 'rounds' }[field]}`) }}</span><FaInput v-model.number="form[field]" type="number" class="w-full" /></label>
      </div>
      <label class="flex gap-3 items-center justify-between"><span>{{ $t('aiAssistant.autoCompact') }}</span><FaSwitch v-model="form.autoCompact" /></label>
      <label class="block space-y-2"><span class="text-xs text-muted-foreground">{{ $t('aiAssistant.threshold') }} · {{ Math.round(form.compactThreshold * 100) }}%</span><input v-model.number="form.compactThreshold" type="range" min="0.5" max="0.95" step="0.05" class="accent-primary w-full block"></label>
      <div class="p-3 border rounded-xl bg-muted/20">
        <div class="text-xs font-medium mb-2">
          {{ $t('aiAssistant.summaryModel') }}
        </div>
        <div class="flex flex-wrap gap-1.5 items-center">
          <ModelSelect
            :provider-id="form.summaryProviderId" :model="form.summaryModel" :providers="store.providers"
            :label="$t('aiAssistant.pickSummaryModel')" :disabled="saving"
            @select="value => { form.summaryProviderId = value.providerId; form.summaryModel = value.model }"
          />
          <FaButton
            size="sm" variant="ghost" :disabled="!form.summaryProviderId || saving"
            @click="form.summaryProviderId = 0; form.summaryModel = ''"
          >
            {{ $t('common.clear') }}
          </FaButton>
        </div>
      </div>
      <label class="block space-y-2"><span class="text-xs text-muted-foreground">{{ $t('aiAssistant.prompt') }}</span><textarea v-model="form.systemPrompt" rows="4" class="p-3 outline-none border rounded-xl bg-background w-full focus:border-primary/50" /></label>
      <label v-if="temperatureSupported" class="block space-y-2"><span class="text-xs text-muted-foreground">{{ $t('aiAssistant.temperature') }}</span><FaInput :model-value="form.temperature ?? ''" type="number" min="0" max="2" step="0.1" @update:model-value="v => form.temperature = v === '' ? undefined : Number(v)" /></label>
      <div class="gap-3 grid grid-cols-1 sm:grid-cols-3">
        <label v-for="field in (['memory', 'knowledge', 'tools'] as const)" :key="field" class="text-xs p-3 border rounded-xl flex gap-2 items-center justify-between"><span>{{ $t(`aiAssistant.${field}`) }}</span><FaSwitch v-model="form[field]" /></label>
      </div>
      <div v-if="skills.length" class="space-y-2">
        <div class="text-xs text-muted-foreground">
          {{ $t('aiAssistant.skills') }}
        </div><label v-for="s in skills.filter(s => s.enabled)" :key="s.name" class="p-3 border rounded-xl flex gap-3 items-center justify-between"><span class="min-w-0"><span>{{ s.name }}</span><span class="text-xs text-muted-foreground mt-1 block">{{ s.description }}</span></span><FaSwitch :model-value="form.skills.includes(s.name)" @update:model-value="v => skill(s.name, !!v)" /></label>
      </div>
      <div v-if="entry" class="p-3 border rounded-xl bg-muted/20 space-y-3">
        <div class="flex items-center justify-between">
          <span class="font-medium">{{ $t('aiAssistant.context') }}</span><FaButton size="sm" variant="outline" :disabled="entry.id <= 0 || entry.status === 'running'" @click="emit('compact')">
            {{ $t('aiAssistant.compact') }}
          </FaButton>
        </div>
        <div v-if="entry.context?.tokens" class="text-xs text-muted-foreground gap-2 grid grid-cols-2">
          <span>{{ $t('aiAssistant.estimated') }}: {{ entry.context.tokens.toLocaleString() }}</span><span>{{ $t('aiAssistant.reserved') }}: {{ entry.context.outputReserve }}</span><span>{{ $t('aiAssistant.system') }}: {{ entry.context.system }}</span><span>{{ $t('aiAssistant.history') }}: {{ entry.context.history }}</span><span>{{ $t('aiAssistant.toolSchemas') }}: {{ entry.context.tools }}</span><span>{{ $t('aiAssistant.attachments') }}: {{ entry.context.attachments }}</span><span v-if="entry.context.inputTokens">{{ $t('aiAssistant.actual') }}: {{ entry.context.inputTokens }} / {{ entry.context.outputTokens }}</span>
        </div>
        <details>
          <summary class="text-xs text-muted-foreground cursor-pointer">
            {{ $t('aiAssistant.summary') }}
          </summary><pre class="text-xs leading-6 mt-2 max-h-64 whitespace-pre-wrap overflow-auto">{{ entry.context?.summary || $t('aiAssistant.noSummary') }}</pre>
        </details>
      </div>
    </div>
    <template #footer>
      <div class="w-full space-y-2">
        <p v-if="error || (!loading && store.ready && (modelError || budgetError))" class="text-xs text-destructive" role="alert">
          {{ error || $t(modelError || budgetError) }}
        </p>
        <div class="flex flex-wrap gap-2 justify-end">
          <FaButton
            v-if="isDefault && store.hasLocalDefaults" variant="ghost" class="mr-auto"
            :disabled="saving || loading" @click="resetDefaults"
          >
            {{ $t('aiAssistant.defaultsReset') }}
          </FaButton>
          <FaButton variant="outline" :disabled="saving" @click="visible = false">
            {{ $t('common.cancel') }}
          </FaButton>
          <FaButton :loading="saving" :disabled="!canSave" @click="save">
            {{ $t('common.save') }}
          </FaButton>
        </div>
      </div>
    </template>
  </FaModal>
</template>

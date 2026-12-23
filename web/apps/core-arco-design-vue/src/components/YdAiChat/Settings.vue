<script setup lang="ts">
import type { AIProvider, AISkill } from '@/api/modules/ai'
import type { ChatEntry } from '@/store/modules/aiChat'
import { skillApi } from '@/api/modules/ai'
import { aiChatApi } from '@/api/modules/aiChat'
import { chatModelCapabilities, chatWindowPreview, chatWindowShortcuts, maxChatWindow, minChatWindow } from '@/utils/aiContextWindow'
import ModelSelect from './ModelSelect.vue'

const props = defineProps<{
  entry: ChatEntry
  providers: AIProvider[]
}>()
const emit = defineEmits<{
  saved: [settings: import('@/api/modules/aiChat').ChatSettings, asDefault: boolean]
  compact: [
  ]
}>()
const visible = defineModel<boolean>({ default: false })
const form = ref(structuredClone(toRaw(props.entry.settings)))
const skills = ref<AISkill[]>([])
const asDefault = ref(false)
const saving = ref(false)
const error = ref('')
watch(visible, async (v) => {
  if (!v) {
    return
  }
  form.value = JSON.parse(JSON.stringify(props.entry.settings))
  error.value = ''
  try {
    skills.value = await skillApi.list()
  }
  catch {

  }
})
const capabilities = computed(() => chatModelCapabilities(props.providers, form.value))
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
function skill(name: string, checked: boolean) {
  form.value.skills = checked ? [...form.value.skills, name] : form.value.skills.filter(s => s !== name)
}
async function save() {
  if (budgetError.value || saving.value) {
    return
  }
  saving.value = true
  try {
    if (!temperatureSupported.value) {
      delete form.value.temperature
    }
    if (props.entry.id > 0) {
      await aiChatApi.update(props.entry.id, { settings: form.value })
    }
    if (asDefault.value) {
      await aiChatApi.saveDefaults(form.value)
    }
    visible.value = false
    emit('saved', JSON.parse(JSON.stringify(form.value)), asDefault.value)
  }
  catch (e: any) {
    error.value = String(e?.message || e)
  }
  finally {
    saving.value = false
  }
}
</script>

<template>
  <FaModal
    v-model="visible"
    :title="$t('aiAssistant.settings')"
    class="max-w-3xl! sm:max-h-[80dvh]!"
    content-class="min-h-0!"
    footer-class="shrink-0!"
    :closable="!saving"
    :close-on-press-escape="!saving"
    :close-on-click-overlay="!saving"
  >
    <div class="text-sm space-y-5">
      <ModelSelect v-model:provider-id="form.providerId" v-model:model="form.model" :providers="providers" />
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
        <ModelSelect v-model:provider-id="form.summaryProviderId" v-model:model="form.summaryModel" :providers="providers" />
        <FaButton
          size="sm" variant="ghost" @click="form.summaryProviderId = 0;
                                            form.summaryModel = ''"
        >
          {{ $t('common.clear') }}
        </FaButton>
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
      <div class="p-3 border rounded-xl bg-muted/20 space-y-3">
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
      <label class="text-xs flex gap-3 items-center justify-between"><span>{{ $t('aiAssistant.saveDefault') }}</span><FaSwitch v-model="asDefault" /></label>
    </div>
    <template #footer>
      <div class="w-full space-y-2">
        <p v-if="error || budgetError" class="text-xs text-destructive" role="alert">
          {{ error || $t(budgetError) }}
        </p>
        <div class="flex gap-2 justify-end">
          <FaButton variant="outline" :disabled="saving" @click="visible = false">
            {{ $t('common.cancel') }}
          </FaButton>
          <FaButton :loading="saving" :disabled="saving || entry.status === 'running' || !!budgetError" @click="save">
            {{ $t('common.save') }}
          </FaButton>
        </div>
      </div>
    </template>
  </FaModal>
</template>

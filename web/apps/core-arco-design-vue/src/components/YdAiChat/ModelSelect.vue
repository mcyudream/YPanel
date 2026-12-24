<script setup lang="ts">
import type { AIProvider } from '@/api/modules/ai'
import type { ChatSettings } from '@/api/modules/aiChat'
import { computed, nextTick, ref, watch } from 'vue'
import { providerModels } from '@/utils/aiModelCatalog'

const props = defineProps<{
  providers: AIProvider[]
  providerId: number
  model: string
  disabled?: boolean
  /** 裸形态：分段工具条内 ghost 触发器 */
  bare?: boolean
  label?: string
}>()
const emit = defineEmits<{
  select: [selection: Pick<ChatSettings, 'providerId' | 'model'>]
}>()
const open = ref(false)
const providerId = ref<number>()
const query = ref('')
const panel = ref<HTMLElement>()
const list = ref<HTMLElement>()
const groups = computed(() => props.providers.map(provider => ({
  id: provider.id,
  name: provider.name || `#${provider.id}`,
  models: providerModels(provider),
})).filter(group => group.models.length))
const selectedProvider = computed(() => props.providers.find(p => p.id === props.providerId)?.name || `#${props.providerId}`)
const selectedLabel = computed(() => {
  if (!props.bare) {
    return `${selectedProvider.value} · ${props.model}`
  }
  const shared = groups.value.some(group => group.id !== props.providerId && group.models.includes(props.model))
  return shared ? `${props.model} · ${selectedProvider.value}` : props.model
})
const active = computed(() => groups.value.find(group => group.id === providerId.value))
const visibleModels = computed(() => {
  const search = query.value.trim().toLowerCase()
  return active.value?.models.filter(model => model.toLowerCase().includes(search)) ?? []
})

watch(open, (value) => {
  if (value) {
    providerId.value = undefined
    query.value = ''
  }
})
watch(panel, element => element?.querySelector('button')?.focus({ preventScroll: true }), { flush: 'post' })
watch(query, () => {
  if (list.value) {
    list.value.scrollTop = 0
  }
})

async function enterProvider(id: number, event: MouseEvent) {
  providerId.value = id
  query.value = ''
  await nextTick()
  // Keyboard navigation can immediately type; tapping a provider doesn't summon the keyboard.
  panel.value?.querySelector<HTMLElement>(event.detail ? 'button' : 'input')?.focus({ preventScroll: true })
}
async function back() {
  const previousId = providerId.value
  providerId.value = undefined
  query.value = ''
  await nextTick()
  panel.value?.querySelector<HTMLElement>(`[data-provider-id="${previousId}"]`)?.focus()
}
function choose(model: string) {
  if (active.value) {
    emit('select', { providerId: active.value.id, model })
    open.value = false
  }
}
</script>

<template>
  <FaPopover
    v-model:open="open"
    align="start"
    :side="bare ? 'top' : 'bottom'"
    :collision-padding="8"
    class="p-0! max-w-[calc(100vw-1rem)]! min-w-0! w-[22rem]!"
  >
    <FaButton
      type="button" size="sm" :variant="bare ? 'ghost' : 'outline'"
      :disabled="disabled || !groups.length"
      :title="model ? `${selectedProvider} · ${model}` : label || $t('components.ydAiChat.selectModel')"
      :aria-label="model ? `${label || $t('components.ydAiChat.selectModel')}: ${selectedProvider} · ${model}` : label || $t('components.ydAiChat.selectModel')"
      class="yd-ai-model-trigger font-normal flex gap-1.5 max-w-full min-w-0"
      :class="bare ? 'yd-ai-model-trigger--bare max-w-44! text-xs' : 'justify-between w-full sm:max-w-xs sm:w-auto'"
    >
      <FaIcon v-if="bare" name="i-lucide:cpu" class="yd-ai-model-icon shrink-0" />
      <span class="yd-ai-model-label truncate" :class="model ? 'font-mono' : 'text-muted-foreground'">
        {{ model ? selectedLabel : label || $t('components.ydAiChat.selectModel') }}
      </span>
      <FaIcon name="i-lucide:chevron-down" class="yd-ai-model-label text-xs text-muted-foreground shrink-0" />
    </FaButton>
    <template #panel>
      <div ref="panel" class="yd-ai-model-panel flex flex-col min-h-0">
        <div v-if="active" class="p-2 border-b shrink-0 space-y-2">
          <div class="flex gap-2 min-w-0 items-center">
            <FaButton type="button" size="icon-sm" variant="ghost" :aria-label="$t('aiAssistant.modelBack')" @click="back">
              <FaIcon name="i-lucide:arrow-left" />
            </FaButton>
            <h3 class="text-sm font-medium min-w-0 truncate" :title="active.name">
              {{ active.name }}
            </h3>
          </div>
          <FaInput v-model="query" type="search" class="w-full!" :placeholder="$t('aiAssistant.modelSearch')" :aria-label="$t('aiAssistant.modelSearch')" />
        </div>
        <h3 v-else class="text-xs text-muted-foreground px-3 py-2 border-b shrink-0">
          {{ $t('aiAssistant.modelProviders') }}
        </h3>
        <div :key="active?.id ?? 'providers'" ref="list" class="p-1 overscroll-contain min-h-0 overflow-y-auto">
          <template v-if="active">
            <FaButton
              v-for="item in visibleModels" :key="item" type="button" size="sm" variant="ghost"
              class="font-normal flex gap-2 w-full justify-between"
              :title="item" :aria-current="active.id === props.providerId && item === model ? 'true' : undefined" @click="choose(item)"
            >
              <span class="font-mono truncate">{{ item }}</span>
              <FaIcon v-if="active.id === props.providerId && item === model" name="i-lucide:check" class="text-primary shrink-0" />
            </FaButton>
            <p v-if="!visibleModels.length" class="text-sm text-muted-foreground px-3 py-2" role="status">
              {{ $t('aiAssistant.modelNoResults') }}
            </p>
          </template>
          <template v-else>
            <FaButton
              v-for="group in groups" :key="group.id" type="button" size="sm" variant="ghost"
              :data-provider-id="group.id" :aria-current="group.id === props.providerId ? 'true' : undefined"
              class="font-normal flex gap-2 w-full justify-between" :title="group.name" @click="enterProvider(group.id, $event)"
            >
              <span class="text-start flex-1 truncate">{{ group.name }}</span>
              <span class="text-xs text-muted-foreground tabular-nums">{{ group.models.length }}</span>
              <FaIcon name="i-lucide:chevron-right" class="text-muted-foreground shrink-0" />
            </FaButton>
          </template>
        </div>
      </div>
    </template>
  </FaPopover>
</template>

<style scoped>
.yd-ai-model-panel {
  max-height: min(24rem, var(--reka-popover-content-available-height, 55dvh));
}

.yd-ai-model-icon {
  display: none;
}

@media (width < 768px) {
  .yd-ai-model-trigger--bare {
    justify-content: center;
    width: 2rem;
    padding-inline: 0;
  }

  .yd-ai-model-icon {
    display: block;
  }

  .yd-ai-model-trigger--bare .yd-ai-model-label {
    display: none;
  }
}
</style>

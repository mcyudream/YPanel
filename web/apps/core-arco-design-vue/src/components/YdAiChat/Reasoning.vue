<script setup lang="ts">
// YdAiReasoning：深度思考折叠块（流式展开，完成后可折叠，对齐参考图"深度思考"块）。
import { ref, watch } from 'vue'

const props = withDefaults(defineProps<{
  reasoning: string
  streaming?: boolean
}>(), {
  streaming: false,
})

const expanded = ref(props.streaming)

// 流式进行中保持展开；结束后自动折叠
watch(() => props.streaming, (v) => {
  if (!v) {
    expanded.value = false
  }
})
</script>

<template>
  <div class="border-violet-400/40 border-l-2 overflow-hidden">
    <button
      type="button"
      class="text-xs text-muted-foreground px-2.5 py-1.5 flex gap-1.5 w-full cursor-pointer transition-colors items-center hover:bg-accent/40"
      @click="expanded = !expanded"
    >
      <FaIcon name="i-lucide:brain" class="text-violet-500" />
      <span class="font-medium">{{ $t('aiAssistant.reasoningSummary') }}</span>
      <span v-if="streaming" class="flex gap-1 items-center">
        · <span class="animate-pulse">{{ $t('components.ydAiChat.thinking') }}</span>
      </span>

      <FaIcon
        :name="expanded ? 'i-lucide:chevron-up' : 'i-lucide:chevron-down'"
        class="text-[11px] ml-auto"
      />
    </button>
    <div
      v-show="expanded"
      class="text-xs text-muted-foreground leading-relaxed px-2.5 py-2 max-h-60 whitespace-pre-wrap overflow-y-auto"
    >
      {{ reasoning || $t('components.ydAiChat.emptyContent') }}
    </div>
  </div>
</template>

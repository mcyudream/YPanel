<script setup lang="ts">
import ChatWindow from '@/components/YdAiChat/ChatWindow.vue'
import Panel from '@/components/YdAiChat/Panel.vue'
import eventBus from '@/utils/eventBus'

const route = useRoute()
const router = useRouter()
const open = ref(false)
const panel = ref<InstanceType<typeof Panel>>()
const floatConversation = ref<number>()
function show() {
  open.value = true
}
onMounted(() => eventBus.on('global-ai-open', show))
onBeforeUnmount(() => eventBus.off('global-ai-open', show))

function close() {
  floatConversation.value = panel.value?.conversationId
  open.value = false
}
function expand() {
  const id = panel.value?.conversationId
  close()
  void router.push({ path: '/ai/chat', query: id ? { conversation: id } : {} })
}
</script>

<template>
  <FaButton v-if="!open && !route.path.startsWith('/ai/chat')" size="icon" class="yd-ai-float-trigger rounded-full size-12 shadow-lg bottom-6 right-6 fixed z-1600" :title="$t('components.ydAiChat.assistantTitle')" @click="show">
    <FaIcon name="i-ri:sparkling-2-line" />
  </FaButton>
  <ChatWindow v-if="open" :title="$t('components.ydAiChat.assistantTitle')" :width="560" :height="760" :expand-only="true" @close="close" @expand="expand">
    <Panel ref="panel" compact :initial-id="floatConversation" :scene="route.path" />
  </ChatWindow>
</template>

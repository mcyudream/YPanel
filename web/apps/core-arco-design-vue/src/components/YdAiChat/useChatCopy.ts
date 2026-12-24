import { useI18n } from 'vue-i18n'
import { copyText } from '@/utils/clipboard'

export function useChatCopy() {
  const { t } = useI18n()
  const toast = useFaToast()
  const copied = ref<string | number>()
  let timer: ReturnType<typeof setTimeout> | undefined
  async function copy(value: string, key: string | number = 'body') {
    const success = await copyText(value)
    clearTimeout(timer)
    copied.value = undefined
    if (success) {
      copied.value = key
      toast.success(t('common.copied'))
      timer = setTimeout(() => {
        copied.value = undefined
      }, 1800)
    }
    else {
      toast.error(t('components.ydJsonViewer.copyFailed'))
    }
  }
  onBeforeUnmount(() => clearTimeout(timer))
  return { copied, copy }
}

<script setup lang="ts">
import type * as Monaco from 'monaco-editor'
import YdCodeEditor from '@/components/YdCodeEditor/index.vue'
import { i18n } from '@/locales'
import { loadMonaco } from '@/utils/monacoLoader'

// SQL 编辑器：monaco sql 高亮 + 表/字段补全 + Ctrl+Enter 执行。
const props = defineProps<{
  readOnly?: boolean
  initialValue?: string
}>()

const emit = defineEmits<{
  run: []
}>()

const model = shallowRef<Monaco.editor.ITextModel | null>(null)

const hints = { tables: [] as string[], columns: [] as string[], views: [] as string[] }
let provider: Monaco.IDisposable | undefined
let disposed = false

async function init() {
  const m = await loadMonaco()
  if (disposed) {
    return
  }
  model.value = m.editor.createModel(props.initialValue ?? '', 'sql')
  provider = m.languages.registerCompletionItemProvider('sql', {
    provideCompletionItems(editorModel, position) {
      if (editorModel !== model.value) {
        return
      }
      const word = editorModel.getWordUntilPosition(position)
      const range = new m.Range(position.lineNumber, word.startColumn, position.lineNumber, word.endColumn)
      const mk = (label: string, kind: Monaco.languages.CompletionItemKind, detail: string): Monaco.languages.CompletionItem => ({
        label,
        kind,
        detail,
        insertText: label,
        range,
      })
      const items: Monaco.languages.CompletionItem[] = []
      for (const t of hints.tables) {
        items.push(mk(t, m.languages.CompletionItemKind.Class, i18n.global.t('dbadmin.editor.hintTable')))
      }
      for (const t of hints.views) {
        items.push(mk(t, m.languages.CompletionItemKind.Interface, i18n.global.t('dbadmin.editor.hintView')))
      }
      for (const c of hints.columns) {
        items.push(mk(c, m.languages.CompletionItemKind.Field, i18n.global.t('dbadmin.editor.hintColumn')))
      }
      return { suggestions: items }
    },
  })
}

function setHints(tables: string[], views: string[], columns: string[]) {
  hints.tables = tables
  hints.views = views
  hints.columns = columns
}

function onReady(ed: Monaco.editor.IStandaloneCodeEditor) {
  loadMonaco().then((m) => {
    ed.addCommand(m.KeyMod.CtrlCmd | m.KeyCode.Enter, () => {
      emit('run')
    })
  })
}

onMounted(() => {
  init()
})

function getValue() {
  return model.value?.getValue() ?? ''
}

function setValue(text: string) {
  model.value?.setValue(text)
}

onBeforeUnmount(() => {
  disposed = true
  provider?.dispose()
  model.value?.dispose()
  model.value = null
})

defineExpose({ getValue, setValue, setHints })
</script>

<template>
  <div class="size-full min-h-0 relative">
    <YdCodeEditor
      v-if="model"
      :model="model"
      :read-only="props.readOnly"
      :minimap="false"
      :font-size="13"
      @ready="onReady"
    />
    <div
      v-else
      class="text-sm text-muted-foreground flex size-full items-center justify-center"
    >
      {{ $t('dbadmin.editor.loading') }}
    </div>
  </div>
</template>

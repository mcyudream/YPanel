<script setup lang="ts">
import type * as Monaco from 'monaco-editor'
import YdCodeEditor from '@/components/YdCodeEditor/index.vue'
import { i18n } from '@/locales'
import { loadMonaco } from '@/utils/monacoLoader'

// SQL 编辑器：monaco sql 高亮 + 表/字段补全 + Ctrl+Enter 执行。
const props = defineProps<{
  readOnly?: boolean
}>()
const emit = defineEmits<{
  run: []
}>()

const sql = defineModel<string>({ default: '' })

const model = shallowRef<Monaco.editor.ITextModel | null>(null)

const hints = { tables: [] as string[], columns: [] as string[], views: [] as string[] }
let provider: Monaco.IDisposable | undefined
let textListener: Monaco.IDisposable | undefined
let editor: Monaco.editor.IStandaloneCodeEditor | undefined
let disposed = false

async function init() {
  const m = await loadMonaco()
  if (disposed) {
    return
  }
  model.value = m.editor.createModel(sql.value, 'sql')
  textListener = model.value.onDidChangeContent(() => {
    sql.value = model.value?.getValue() ?? ''
  })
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
  editor = ed
  loadMonaco().then((m) => {
    if (disposed) {
      return
    }
    ed.addCommand(m.KeyMod.CtrlCmd | m.KeyCode.Enter, () => {
      emit('run')
    })
  })
}

onMounted(() => {
  init()
})

function getQuery() {
  const selection = editor?.getSelection()
  return (selection && model.value?.getValueInRange(selection).trim()) || sql.value.trim()
}

watch(sql, (text) => {
  const current = model.value
  if (current && current.getValue() !== text) {
    current.setValue(text)
  }
})

onBeforeUnmount(() => {
  disposed = true
  textListener?.dispose()
  provider?.dispose()
  model.value?.dispose()
  model.value = null
})

defineExpose({ getQuery, setHints })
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

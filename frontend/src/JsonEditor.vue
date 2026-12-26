<script setup lang="ts">
import { shallowRef } from 'vue'
import { Codemirror } from 'vue-codemirror'
import { EditorView, keymap } from '@codemirror/view'
import { EditorState, Prec } from '@codemirror/state'
import { indentWithTab, undo, redo } from '@codemirror/commands'
import { openSearchPanel } from '@codemirror/search'
import { linter, lintGutter } from '@codemirror/lint'
import type { CompletionContext } from '@codemirror/autocomplete'
import { json, jsonLanguage, jsonParseLinter } from '@codemirror/lang-json'
import { indentUnit, syntaxHighlighting } from '@codemirror/language'
import { oneDarkHighlightStyle } from '@codemirror/theme-one-dark'
import { builtinHints } from './configDefaults'
import { formatJSON } from './jsonFormat'
import { useNotify } from './notices'

const props = defineProps<{ kind: 'server' | 'client'; readonly?: boolean }>()
const emit = defineEmits<{ save: [] }>()
const value = defineModel<string>({ required: true })
const notify = useNotify()
const view = shallowRef<EditorView>()
function completeVariable(context: CompletionContext) {
  const match = context.matchBefore(/&[A-Za-z0-9_]*/)
  if (!match && !context.explicit) return null
  const options = Object.entries(builtinHints[props.kind]).map(([label, info]) => ({ label, type: 'variable', info }))
  return { from: match?.from ?? context.pos, options, validFor: /&[A-Z0-9_]*/ }
}
function format(editor: EditorView) {
  const source = editor.state.doc.toString()
  try {
    const formatted = formatJSON(source)
    if (source !== formatted) editor.dispatch({ changes: { from: 0, to: source.length, insert: formatted }, userEvent: 'input.format' })
  } catch {
    notify('Исправьте ошибки JSON перед форматированием', true)
  }
  return true
}
function command(action: 'find' | 'format' | 'undo' | 'redo') {
  if (!view.value) return
  view.value.focus()
  const commands = { find: openSearchPanel, format, undo, redo }
  commands[action](view.value)
}
defineExpose({ command })

const extensions = [
  json(), syntaxHighlighting(oneDarkHighlightStyle), EditorView.lineWrapping, indentUnit.of('  '),
  EditorState.phrases.of({ Find: 'Поиск', Replace: 'Замена', next: 'Далее', previous: 'Назад', all: 'Все',
    replace: 'Заменить', 'replace all': 'Заменить все', 'match case': 'Регистр', regexp: 'Регулярное выражение',
    'by word': 'Слово целиком', close: 'Закрыть', 'Go to line': 'Перейти к строке' }),
  props.readonly ? EditorState.readOnly.of(true) : [
    jsonLanguage.data.of({ autocomplete: completeVariable }), linter(jsonParseLinter()), lintGutter(),
    Prec.high(keymap.of([indentWithTab, { key: 'Mod-s', run: () => { emit('save'); return true } },
      { key: 'Shift-Alt-f', run: format }])),
  ],
  EditorView.contentAttributes.of({ 'aria-label': props.readonly ? 'Собранный JSON' : 'Исходный JSON' }),
  EditorView.theme({
    '&': { backgroundColor: 'var(--field)', color: '#e5e5e5' },
    '.cm-scroller': { overflow: 'auto' },
    '.cm-activeLine, .cm-activeLineGutter': { backgroundColor: '#ffffff08' },
    '.cm-cursor': { borderLeftColor: 'var(--accent)' },
  }, { dark: true }),
]
</script>
<template>
  <div class="json-editor"><Codemirror v-model="value" :extensions="extensions" :tab-size="2" @ready="view = $event.view" /></div>
</template>

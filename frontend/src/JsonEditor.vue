<script setup lang="ts">
import { Codemirror } from 'vue-codemirror'
import { EditorView } from 'codemirror'
import type { CompletionContext } from '@codemirror/autocomplete'
import { builtinHints } from './configDefaults'
import { json, jsonLanguage } from '@codemirror/lang-json'
import { syntaxHighlighting } from '@codemirror/language'
import { oneDarkHighlightStyle } from '@codemirror/theme-one-dark'

const props = defineProps<{ kind: 'server' | 'client' }>()
function completeVariable(context: CompletionContext) {
  const match = context.matchBefore(/[$&][A-Za-z0-9_]*/)
  if (!match && !context.explicit) return null
  const prefix = match?.text[0] ?? '&'
  const options = Object.entries(builtinHints[props.kind]).map(([token, info]) => ({
    label: prefix + token.slice(1), type: 'variable', info,
  }))
  if (prefix === '$' && props.kind === 'client') {
    options.push(...options.map(option => ({ ...option, label: option.label.replace('$', '$USER_') })))
  }
  return { from: match?.from ?? context.pos, options, validFor: /[$&][A-Z0-9_]*/ }
}
const value = defineModel<string>({ required: true })
const extensions = [
  json(), jsonLanguage.data.of({ autocomplete: completeVariable }), syntaxHighlighting(oneDarkHighlightStyle), EditorView.lineWrapping,
  EditorView.contentAttributes.of({ 'aria-label': 'Исходный JSON' }),
  EditorView.theme({
    '&': { backgroundColor: '#141414', color: '#e5e5e5' },
    '.cm-scroller': { overflow: 'auto' },
    '.cm-activeLine, .cm-activeLineGutter': { backgroundColor: '#ffffff08' },
    '.cm-cursor': { borderLeftColor: '#fafafa' },
  }, { dark: true }),
]
</script>
<template>
  <div class="json-editor"><Codemirror v-model="value" :extensions="extensions" :tab-size="2" /></div>
</template>

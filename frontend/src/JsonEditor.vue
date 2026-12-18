<script setup lang="ts">
import { Codemirror } from 'vue-codemirror'
import { EditorView } from 'codemirror'
import { json } from '@codemirror/lang-json'
import { syntaxHighlighting } from '@codemirror/language'
import { oneDarkHighlightStyle } from '@codemirror/theme-one-dark'

const value = defineModel<string>({ required: true })
const extensions = [
  json(), syntaxHighlighting(oneDarkHighlightStyle), EditorView.lineWrapping,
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

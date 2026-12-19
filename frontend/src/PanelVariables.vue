<script setup lang="ts">
import Textarea from 'primevue/textarea'
import Button from 'primevue/button'
import InputText from 'primevue/inputtext'
import { systemNames as system } from './configDefaults'
import ConfigHints from './ConfigHints.vue'
import { api } from './api'
import Notice from './Notice.vue'
import { computed, onMounted, ref } from 'vue'
import { Plus, Save, Trash2 } from 'lucide-vue-next'

const props = defineProps<{ node: string; source: string; localPreview?: boolean }>()
const emit = defineEmits<{ saved: [] }>()
type Variable = { name: string; value: string }
const rows = ref<Variable[]>([])
const loaded = ref(false), busy = ref(false), error = ref(''), notice = ref('')
const newName = ref('')
let original: Record<string, unknown> = {}
const baseline = ref('[]')
const dirty = computed(() => baseline.value !== JSON.stringify(rows.value))
defineExpose({ dirty, busy })
const required = computed(() => [...new Set([...props.source.matchAll(/[$&]([A-Z][A-Z0-9_]{0,63})/g)].map(match => match[1]).filter(name => !system.has(name)))].sort())
const fields = computed(() => {
  const result = [...rows.value]
  for (const name of required.value) {
    if (!result.some(row => row.name === name)) {
      // Missing fields remain drafts until explicitly saved.
      result.push({ name, value: '' })
    }
  }
  return result.sort((a, b) => a.name.localeCompare(b.name))
})
function edit(row: Variable, value: string) {
  const existing = rows.value.find(item => item.name === row.name)
  if (existing) existing.value = value
  else rows.value.push({ ...row, value })
}
function add() {
  const name = newName.value.replace(/^[$&]/, '').trim().toUpperCase()
  if (!/^[A-Z][A-Z0-9_]{0,63}$/.test(name) || system.has(name)) { error.value = 'Недопустимое имя переменной'; return }
  if (!rows.value.some(row => row.name === name)) rows.value.push({ name, value: '' })
  newName.value = ''
}
async function load() {
  busy.value = true
  try {
    const result = await api<{ body: string }>('/variables', 'GET', undefined, props.node)
    const values = JSON.parse(result.body) as Record<string, unknown>
    original = values
    rows.value = Object.entries(values).map(([name, value]) => ({
      name,
      value: value == null ? '' : typeof value === 'object' ? JSON.stringify(value) : String(value),
    }))
    baseline.value = JSON.stringify(rows.value)
    loaded.value = true
  } catch (cause) { error.value = cause instanceof Error ? cause.message : 'Узел недоступен' }
  finally { busy.value = false }
}
async function save() {
  if (busy.value) return
  busy.value = true; error.value = ''; notice.value = ''
  try {
    const values: Record<string, unknown> = {}
    for (const row of rows.value) {
      const previous = original[row.name]
      const text = previous == null ? '' : typeof previous === 'object' ? JSON.stringify(previous) : String(previous)
      values[row.name] = previous !== undefined && text === row.value ? previous : row.value
    }
    await api('/variables', 'PUT', { body: JSON.stringify(values) }, props.node)
    baseline.value = JSON.stringify(rows.value)
    original = values
    notice.value = 'Переменные сохранены'
    emit('saved')
  } catch (cause) { error.value = cause instanceof Error ? cause.message : 'Не удалось сохранить настройки' }
  finally { busy.value = false }
}
onMounted(load)
</script>

<template>
  <ConfigHints :kind="localPreview ? 'client' : 'server'" />
  <section class="panel card config-settings">
    <h2>{{ localPreview ? 'Переменные этой панели' : 'Переменные' }}</h2>
    <Notice :text="error" error />
    <Notice :text="notice" />
    <form v-if="loaded" @submit.prevent="save">
      <div class="variable-add">
        <InputText v-model="newName" aria-label="Имя новой переменной" placeholder="CUSTOM" :disabled="busy" @keydown.enter.prevent="add" />
        <Button type="button" class="secondary" :disabled="busy || !newName.trim()" aria-label="Добавить переменную" @click="add"><Plus :size="16" /></Button>
      </div>
      <div v-for="row in fields" :key="row.name" class="variable-row">
        <div class="variable-row-header">
          <label :for="'variable-' + row.name"><code>{{ '$' + row.name }}</code><span v-if="required.includes(row.name)" class="subtle"> *</span></label>
          <Button v-if="!required.includes(row.name)" type="button" class="icon-button" :disabled="busy" :aria-label="'Удалить ' + row.name" @click="rows = rows.filter(item => item.name !== row.name)"><Trash2 :size="14" /></Button>
        </div>
        <div class="variable-value">
          <Textarea :id="'variable-' + row.name" :model-value="row.value" :disabled="busy" :rows="Math.min(12, row.value.split('\n').length)" spellcheck="false" placeholder="Не задано" @update:model-value="edit(row, $event ?? '')" />
        </div>
      </div>
      <Button type="submit" class="secondary" :disabled="busy || !dirty"><Save :size="16" /> Сохранить переменные</Button>
    </form>
    <Button v-else class="secondary" :disabled="busy" @click="load">Загрузить</Button>
  </section>
</template>




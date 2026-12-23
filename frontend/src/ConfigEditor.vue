<script setup lang="ts">
import { useConfirmation } from './confirm'
import Button from 'primevue/button'
import InputText from 'primevue/inputtext'
import Select from 'primevue/select'
import { computed, defineAsyncComponent, onMounted, ref, watch } from 'vue'
import { ArrowDownToLine, ArrowLeft, Braces, Copy, CopyPlus, Plus, ListIndentIncrease, Redo2, Search, Undo2, Maximize2, Minimize2, RotateCcw, Save, Trash2, Upload } from 'lucide-vue-next'
import { useFileDialog } from '@vueuse/core'
import { useDraft } from './drafts'
import { api, renderConfig } from './api'
import { useNotify } from './notices'
import XrayStatsHint from './XrayStatsHint.vue'
import ConfigHints from './ConfigHints.vue'
import { defaultConfig } from './configDefaults'
import ConfigLibrary from './ConfigLibrary.vue'
import { xrayStates } from './providerQuota'

const ask = useConfirmation()
const notify = useNotify()

const JsonEditor = defineAsyncComponent(() => import('./JsonEditor.vue'))
type Template = { id: string; name: string; kind: 'client' | 'server'; body: string }
const props = defineProps<{
  client: boolean; node: string; templates: Template[]; users: { id: string; name: string }[]
  runtime?: string; runtimeError?: string; refresh: () => Promise<void>
}>()
const kind = props.client ? 'client' : 'server'
const busy = ref(false), ready = ref(false), expanded = ref(false)
const user = ref(''), output = ref(''), name = ref(''), body = ref('')
const saved = ref<Template>()
const sourceEditor = ref<InstanceType<typeof JsonEditor>>()
const preview = ref<InstanceType<typeof JsonEditor>>()
const libraryMode = ref(false)
const named = computed(() => props.client || libraryMode.value)
const assigned = ref('')
const serverTemplates = ref<Template[]>([])
const selectedServer = ref('')
const clients = computed(() => props.templates.filter(t => t.kind === 'client'))
const dirty = computed(() => saved.value && (saved.value.body !== body.value || saved.value.name !== name.value))
const canSave = computed(() => !busy.value && (dirty.value || !saved.value?.id) && (!named.value || !!name.value.trim()))
const appliesOnSave = computed(() => !named.value || (libraryMode.value && !!assigned.value && selectedServer.value === assigned.value))
const assignedName = computed(() => serverTemplates.value.find(item => item.id === assigned.value)?.name || assigned.value)
useDraft(() => !!dirty.value)
async function canLeave() {
  return !busy.value && (!dirty.value || await ask('Отбросить несохранённые изменения?'))
}
defineExpose({ canLeave })
watch(() => props.users, users => {
  if (!users.some(item => item.id === user.value)) user.value = users[0]?.id ?? ''
}, { immediate: true })
watch([body, user], () => { output.value = '' })
watch(() => props.runtimeError, message => { if (message) notify(message, true) }, { immediate: true })
const address = ref('')
async function load(item?: Template) {
  if (dirty.value && !await ask('Отбросить изменения конфига?')) return
  openTemplate(item)
}
function openTemplate(item?: Template) {
  saved.value = item ?? { id: '', name: '', kind, body: defaultConfig(kind, address.value) }
  name.value = saved.value.name
  body.value = saved.value.body
  output.value = ''
  ready.value = true
}

watch(clients, list => {
  if (!props.client || busy.value || dirty.value) return
  const updated = list.find(item => item.id === saved.value?.id)
  if (!updated && saved.value?.id) openTemplate(list[0])
  else if (updated && (updated.body !== body.value || updated.name !== name.value)) load(updated)
})

async function run(task: () => Promise<void>) {
  if (busy.value) return
  busy.value = true
  try { await task() }
  catch (cause) { notify(cause instanceof Error ? cause.message : 'Не удалось выполнить запрос', true) }
  finally { busy.value = false }
}
async function readServer() {
  const [current, assignment, state] = await Promise.all([
    api<{ body: string; api_address: string }>('/xray-config', 'GET', undefined, props.node),
    api<{ template_id: string }>('/assignment', 'GET', undefined, props.node),
    api<{ templates: Template[] }>('/state', 'GET', undefined, props.node),
  ])
  address.value = current.api_address ?? ''
  assigned.value = selectedServer.value = assignment.template_id
  serverTemplates.value = state.templates.filter(item => item.kind === 'server')
  const source = serverTemplates.value.find(item => item.id === assigned.value)
  libraryMode.value = props.node === 'local' && !!source && !source.id.startsWith('xray-')
  openTemplate(source ?? (current.body ? { id: 'xray', name: '', kind, body: current.body } : undefined))
}
function init() {
  if (props.client) return load(clients.value[0])
  return run(readServer)
}
async function selectServer(id: string) {
  if (!await canLeave()) return
  const template = serverTemplates.value.find(item => item.id === id)
  selectedServer.value = id
  libraryMode.value = props.node === 'local' && !!template && !id.startsWith('xray-')
  openTemplate(template)
}
async function assign(id: string) {
  if (!await ask(id ? 'Применить выбранный конфиг Xray? Соединения могут прерваться.' : 'Снять назначение и остановить Xray на этом узле?', id ? 'Применить' : 'Снять')) return
  await run(async () => {
    await api('/assignment', 'PUT', { template_id: id }, props.node)
    await readServer()
    notify(id ? 'Конфиг назначен' : 'Назначение снято')
  })
}
async function newServerTemplate() {
  if (!await canLeave()) return
  libraryMode.value = true
  selectedServer.value = ''
  openTemplate()
}
async function duplicate() {
  if (dirty.value && !await ask('Перенести несохранённые изменения в новую копию?', 'Создать копию')) return
  const text = body.value
  const title = name.value
  libraryMode.value = !props.client
  selectedServer.value = ''
  openTemplate()
  name.value = title ? title.slice(0, 112) + ' (копия)' : 'Копия Xray'
  body.value = text
}
onMounted(init)
function save() {
  if (!canSave.value) return
  return run(async () => {
    if (named.value) {
      const item = await api<Template>('/templates', 'POST', { id: saved.value?.id, name: name.value.trim(), kind, body: body.value })
      saved.value = item
      name.value = item.name
      if (libraryMode.value) {
        serverTemplates.value = [...serverTemplates.value.filter(t => t.id !== item.id), item]
        selectedServer.value = item.id
      }
      await props.refresh()
      notify('Конфиг сохранён')
    } else {
      const source = body.value
      await api('/xray-config', 'PUT', { body: source }, props.node)
      await readServer()
      notify('Конфиг Xray сохранён на сервере')
    }
  })
}
async function deleteConfig() {
  const item = saved.value
  if (!props.client || !item?.id) return
  const warning = dirty.value ? ' Несохранённые изменения будут потеряны.' : ''
  if (!await ask(`Удалить «${item.name}» из библиотеки и всех подписок?${warning}`)) return
  return run(async () => {
    await api('/templates/' + encodeURIComponent(item.id), 'DELETE')
    const index = clients.value.findIndex(t => t.id === item.id)
    const remaining = clients.value.filter(t => t.id !== item.id)
    openTemplate(remaining[index] ?? remaining.at(-1))
    notify('Конфиг удалён')
    await props.refresh()
  })
}
function render() {
  return run(async () => {
    const source = body.value
    const id = user.value
    const result = await renderConfig({ kind, body: source, user_id: props.client ? id : '' }, props.node)
    if (source === body.value && id === user.value) output.value = result
  })
}
function download() {
  const url = URL.createObjectURL(new Blob([output.value || body.value], { type: 'application/json' }))
  const link = document.createElement('a')
  link.href = url
  link.download = (name.value || kind) + '.json'
  link.click()
  URL.revokeObjectURL(url)
}
async function copy() {
  try { await navigator.clipboard.writeText(output.value || body.value); notify('JSON скопирован') }
  catch { notify('Не удалось скопировать JSON', true) }
}
async function useDefault() {
  if (await ask('Заменить текст редактора шаблоном VLESS + TCP + REALITY + Vision? Изменения вступят в силу после сохранения.')) {
    body.value = defaultConfig(kind, address.value)
  }
}
const picker = useFileDialog({ accept: '.json,application/json', multiple: false, reset: true })
picker.onChange(async files => {
  const file = files?.[0]
  if (!file || (dirty.value && !await ask('Заменить изменения содержимым файла?'))) return
  return run(async () => {
    if (file.size > 2 * 1024 * 1024) throw new Error('Файл больше 2 МиБ')
    body.value = await file.text()
    if (named.value && !name.value) name.value = file.name.replace(/\.json$/i, '').slice(0, 120)
  })
})
</script>

<template>
  <div class="workspace">
    <section class="panel editor-panel" :class="{ 'editor-expanded': expanded }" @keydown.esc="expanded = false">
      <div v-if="!ready" class="empty">
        <span v-if="busy">Загрузка…</span>
        <Button v-else class="secondary" @click="init">Повторить загрузку</Button>
      </div>
      <template v-else>
        <header class="template-toolbar">
          <Button v-if="output" class="secondary" @click="output = ''"><ArrowLeft :size="16" />К исходнику</Button>
          <InputText v-else-if="named" v-model="name" maxlength="120" placeholder="Название конфига" aria-label="Название конфига" :disabled="busy" />
          <span v-else class="subtle">Xray / {{ xrayStates[runtime || ''] || 'Проверка…' }}</span>
          <div class="editor-actions">
            <Button class="icon-button" title="Поиск (Ctrl+F)" aria-label="Поиск" @click="(output ? preview : sourceEditor)?.command('find')"><Search :size="16" /></Button>
            <template v-if="!output">
              <Button class="icon-button" title="Отменить (Ctrl+Z)" aria-label="Отменить" :disabled="busy" @click="sourceEditor?.command('undo')"><Undo2 :size="16" /></Button>
              <Button class="icon-button" title="Повторить (Ctrl+Shift+Z)" aria-label="Повторить" :disabled="busy" @click="sourceEditor?.command('redo')"><Redo2 :size="16" /></Button>
              <Button class="icon-button" title="Форматировать (Alt+Shift+F)" aria-label="Форматировать" :disabled="busy" @click="sourceEditor?.command('format')"><ListIndentIncrease :size="16" /></Button>
              <Button v-if="client || node === 'local'" class="icon-button" title="Создать копию" aria-label="Создать копию" :disabled="busy" @click="duplicate"><CopyPlus :size="16" /></Button>
            </template>
            <Button class="icon-button" title="Копировать JSON" aria-label="Копировать JSON" @click="copy"><Copy :size="16" /></Button>
            <Button class="icon-button" title="Скачать JSON" aria-label="Скачать JSON" @click="download"><ArrowDownToLine :size="16" /></Button>
            <Button v-if="!output" class="icon-button" title="Импортировать JSON" aria-label="Импортировать JSON"
              :disabled="busy" @click="picker.open()"><Upload :size="16" /></Button>
            <Button v-if="!output" class="icon-button" title="Вставить шаблон VLESS + TCP + REALITY + Vision"
              aria-label="Вставить стандартный шаблон" :disabled="busy" @click="useDefault"><RotateCcw :size="16" /></Button>
            <Button v-if="client && saved?.id && !output" class="icon-button user-delete" title="Удалить конфиг"
              aria-label="Удалить конфиг" :disabled="busy" @click="deleteConfig"><Trash2 :size="16" /></Button>
            <Button class="icon-button" :aria-label="expanded ? 'Свернуть редактор' : 'Развернуть редактор'" :aria-pressed="expanded" @click="expanded = !expanded">
              <Minimize2 v-if="expanded" :size="16" /><Maximize2 v-else :size="16" />
            </Button>
          </div>
        </header>
        <div v-show="!output" class="editor-source" :inert="busy">
          <JsonEditor ref="sourceEditor" :kind="kind" :key="saved?.id" v-model="body" @save="save" />
        </div>
        <JsonEditor v-if="output" ref="preview" class="editor-source" :kind="kind" readonly :model-value="output" />
        <footer v-if="!output" class="editor-footer">
          <Select v-if="client" v-model="user" aria-label="Пользователь для сборки" :disabled="busy || !users.length"
            :options="users" option-label="name" option-value="id" placeholder="Нет активных пользователей"
            :filter="users.length > 8" filter-placeholder="Поиск пользователя" checkmark />
          <span v-else class="subtle">{{ dirty ? 'Есть изменения' : '' }}</span>
          <div class="editor-actions">
            <Button class="secondary" :disabled="busy || (client && !user)" @click="render"><Braces :size="16" />Собрать</Button>
            <Button class="primary" :disabled="!canSave" @click="save">
              <Save :size="16" />{{ appliesOnSave ? 'Сохранить и применить' : 'Сохранить' }}
            </Button>
          </div>
        </footer>
      </template>
    </section>
    <aside class="config-sidebar">
      <section v-if="client" class="panel card">
        <ConfigLibrary :templates="templates" :selected="saved?.id || ''" :busy="busy" @select="load" @create="load()" :refresh="refresh" />
      </section>
      <section v-if="!client && ready" class="panel card server-configs">
        <h2>Конфиги узла</h2>
        <Select :filter="serverTemplates.length > 8" filter-placeholder="Поиск конфига" :model-value="selectedServer" :options="serverTemplates" option-label="name" option-value="id"
          :disabled="busy" aria-label="Конфиг узла" placeholder="Новый конфиг" @update:model-value="selectServer" />
        <span class="subtle">{{ assigned ? 'Назначен: ' + assignedName : 'Нет назначения' }}</span>
        <div class="editor-actions">
          <Button v-if="node === 'local'" class="icon-button" title="Новый серверный шаблон" aria-label="Новый серверный шаблон" :disabled="busy" @click="newServerTemplate"><Plus :size="16" /></Button>
          <Button v-if="selectedServer && selectedServer !== assigned" class="secondary" :disabled="busy || dirty" @click="assign(selectedServer)">Назначить</Button>
          <Button v-if="assigned" class="secondary" :disabled="busy || dirty" @click="assign('')">Снять назначение</Button>
        </div>
      </section>
      <ConfigHints :kind="kind" />
      <XrayStatsHint v-if="!client" :address="address" />
    </aside>
  </div>
</template>

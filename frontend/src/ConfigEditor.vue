<script setup lang="ts">
import Button from 'primevue/button'
import InputText from 'primevue/inputtext'
import Select from 'primevue/select'
import { computed, defineAsyncComponent, onMounted, ref, watch } from 'vue'
import { ArrowDownToLine, ArrowLeft, Braces, Copy, Maximize2, Minimize2, Save, Trash2, Upload } from 'lucide-vue-next'
import { api } from './api'
import { useNotify } from './notices'
import ConfigLibrary from './ConfigLibrary.vue'
import PanelVariables from './PanelVariables.vue'
import { xrayStates } from './providerQuota'

const notify = useNotify()

const JsonEditor = defineAsyncComponent(() => import('./JsonEditor.vue'))
type Template = { id: string; name: string; kind: 'client' | 'server'; body: string }
const props = defineProps<{
  client: boolean; node: string; templates: Template[]; users: { id: string; name: string }[]
  runtime?: string; runtimeError?: string; refresh: () => Promise<void>
}>()
const variables = ref<InstanceType<typeof PanelVariables>>()
const kind = props.client ? 'client' : 'server'
const busy = ref(false), ready = ref(false), expanded = ref(false)
const user = ref(''), output = ref(''), name = ref(''), body = ref('')
const saved = ref<Template>()
const clients = computed(() => props.templates.filter(t => t.kind === 'client'))
const dirty = computed(() => saved.value && (saved.value.body !== body.value || saved.value.name !== name.value))
const unsaved = computed(() => dirty.value || variables.value?.dirty)
function canLeave() {
  return !busy.value && !variables.value?.busy && (!unsaved.value || window.confirm('Отбросить несохранённые изменения?'))
}
defineExpose({ canLeave })
watch(() => props.users, users => {
  if (!users.some(item => item.id === user.value)) user.value = users[0]?.id ?? ''
}, { immediate: true })
watch([body, user], () => { output.value = '' })
watch(() => props.runtimeError, message => { if (message) notify(message, true) }, { immediate: true })
const samples = {
  client: JSON.stringify({ outbounds: [
    { tag: 'main', protocol: 'vless', settings: { vnext: [{ address: 'vpn.example.com', port: 443, users: [{ id: '&UUID', encryption: 'none' }] }] } },
    { tag: 'limited', protocol: 'vless', settings: { vnext: [{ address: 'limited.example.com', port: 443, users: [{ id: '&UUID_LIMITED', encryption: 'none' }] }] } },
  ] }, null, 2),
  server: JSON.stringify({ inbounds: [
    { tag: 'main', listen: '127.0.0.1', port: 10001, protocol: 'vless', settings: { clients: '&CLIENTS_MAIN', decryption: 'none' } },
    { tag: 'limited', listen: '127.0.0.1', port: 10002, protocol: 'vless', settings: { clients: '&CLIENTS_LIMITED', decryption: 'none' } },
  ], outbounds: [{ protocol: 'freedom', tag: 'direct' }] }, null, 2),
}
function load(item?: Template) {
  if (dirty.value && !window.confirm('Отбросить изменения конфига?')) return
  openTemplate(item)
}
function openTemplate(item?: Template) {
  saved.value = item ?? { id: '', name: '', kind, body: samples[kind] }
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
function init() {
  if (props.client) return load(clients.value[0])
  return run(async () => {
    const current = await api<{ body: string }>('/xray-config', 'GET', undefined, props.node)
    load(current.body ? { id: 'xray', name: '', kind, body: current.body } : undefined)
  })
}
onMounted(init)
function save() {
  return run(async () => {
    if (props.client) {
      const item = await api<Template>('/templates', 'POST', { id: saved.value?.id, name: name.value.trim(), kind, body: body.value })
      saved.value = item
      name.value = item.name
      await props.refresh()
      notify('Конфиг сохранён')
    } else {
      const source = body.value
      await api('/xray-config', 'PUT', { body: source }, props.node)
      saved.value = { id: 'xray', name: '', kind, body: source }
      notify('Конфиг Xray сохранён на сервере')
    }
  })
}
function deleteConfig() {
  const item = saved.value
  if (!props.client || !item?.id) return
  const warning = dirty.value ? ' Несохранённые изменения будут потеряны.' : ''
  if (!window.confirm(`Удалить «${item.name}» из библиотеки и всех подписок?${warning}`)) return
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
    const result = await api('/render', 'POST', { kind, body: source, user_id: props.client ? id : '' }, props.node)
    if (source === body.value && id === user.value) output.value = JSON.stringify(result, null, 2)
  })
}
function download() {
  const url = URL.createObjectURL(new Blob([output.value + '\n'], { type: 'application/json' }))
  const link = document.createElement('a')
  link.href = url
  link.download = (name.value || kind) + '.json'
  link.click()
  URL.revokeObjectURL(url)
}
async function copy() {
  try { await navigator.clipboard.writeText(output.value); notify('JSON скопирован') }
  catch { notify('Не удалось скопировать JSON', true) }
}
function importConfig(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || (dirty.value && !window.confirm('Заменить изменения содержимым файла?'))) return
  return run(async () => {
    if (file.size > 2 * 1024 * 1024) throw new Error('Файл больше 2 МиБ')
    body.value = await file.text()
    if (props.client && !name.value) name.value = file.name.replace(/\.json$/i, '').slice(0, 120)
  })
}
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
          <InputText v-else-if="client" v-model="name" maxlength="120" placeholder="Название конфига" aria-label="Название конфига" :disabled="busy" />
          <span v-else class="subtle">Xray / {{ xrayStates[runtime || ''] || 'Проверка…' }}</span>
          <div class="editor-actions">
            <template v-if="output">
              <Button class="icon-button" title="Копировать JSON" aria-label="Копировать JSON" @click="copy"><Copy :size="16" /></Button>
              <Button class="icon-button" title="Скачать JSON" aria-label="Скачать JSON" @click="download"><ArrowDownToLine :size="16" /></Button>
            </template>
            <label v-else class="icon-button" title="Импортировать JSON">
              <Upload :size="16" /><span class="sr-only">Импортировать JSON</span>
              <input class="sr-only" type="file" accept=".json,application/json" :disabled="busy" @change="importConfig">
            </label>
            <Button v-if="client && saved?.id && !output" class="icon-button user-delete" title="Удалить конфиг"
              aria-label="Удалить конфиг" :disabled="busy" @click="deleteConfig"><Trash2 :size="16" /></Button>
            <Button class="icon-button" :aria-label="expanded ? 'Свернуть редактор' : 'Развернуть редактор'" :aria-pressed="expanded" @click="expanded = !expanded">
              <Minimize2 v-if="expanded" :size="16" /><Maximize2 v-else :size="16" />
            </Button>
          </div>
        </header>
        <div v-show="!output" class="editor-source" :inert="busy">
          <JsonEditor :key="saved?.id" v-model="body" />
        </div>
        <pre v-if="output" class="built-json" tabindex="0" aria-label="Собранный JSON">{{ output }}</pre>
        <footer v-if="!output" class="editor-footer">
          <Select v-if="client" v-model="user" aria-label="Пользователь для сборки" :disabled="busy || !users.length"
            :options="users" option-label="name" option-value="id" placeholder="Нет активных пользователей"
            :filter="users.length > 8" filter-placeholder="Поиск пользователя" checkmark />
          <span v-else class="subtle">{{ dirty ? 'Есть изменения' : '' }}</span>
          <div class="editor-actions">
            <Button class="secondary" :disabled="busy || (client && !user) || variables?.dirty || variables?.busy" @click="render"><Braces :size="16" />Собрать</Button>
            <Button class="primary" :disabled="busy || (!dirty && !!saved?.id) || (client ? !name.trim() : variables?.dirty || variables?.busy)" @click="save">
              <Save :size="16" />{{ client ? 'Сохранить' : 'Сохранить и применить' }}
            </Button>
          </div>
        </footer>
      </template>
    </section>
    <aside class="config-sidebar">
      <section v-if="client" class="panel card">
        <ConfigLibrary :templates="templates" :selected="saved?.id || ''" :busy="busy" @select="load" @create="load()" :refresh="refresh" />
      </section>
      <PanelVariables ref="variables" :node="node" :source="body" :local-preview="client" @saved="output = ''" />
    </aside>
  </div>
</template>

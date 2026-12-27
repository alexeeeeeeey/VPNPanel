<script setup lang="ts">
import { useConfirmation } from './confirm'
import Button from 'primevue/button'
import Menu from 'primevue/menu'
import NameInput from './NameInput.vue'
import { encodeRequest, fitName, nameTooLong, requestLimit } from './validation'
import Select from 'primevue/select'
import { computed, defineAsyncComponent, onMounted, ref, watch } from 'vue'
import { ArrowDownToLine, ArrowLeft, Braces, Copy, CopyPlus, ListIndentIncrease, Redo2, Search, Ellipsis, Undo2, Maximize2, Minimize2, RotateCcw, Save, Trash2, Upload } from 'lucide-vue-next'
import { useFileDialog, useMediaQuery } from '@vueuse/core'
import { useDraft } from './drafts'
import { api, renderConfig } from './api'
import { useNotify } from './notices'
import ConfigHints from './ConfigHints.vue'
import { defaultConfig, missingFields } from './configDefaults'
import ConfigLibrary from './ConfigLibrary.vue'
import { xrayStates } from './providerQuota'

const ask = useConfirmation()
const notify = useNotify()

const JsonEditor = defineAsyncComponent(() => import('./JsonEditor.vue'))
type Template = { id: string; name: string; kind: 'client' | 'server'; body: string }
const props = defineProps<{
  client: boolean; node: string; templates: Template[]; users: { id: string; name: string }[]
  removed?: boolean; managed?: boolean; runtime?: string; runtimeError?: string; refresh: () => Promise<void>
}>()
const kind = props.client ? 'client' : 'server'
const busy = ref(false), ready = ref(false), expanded = ref(false)
const user = ref(''), output = ref(''), name = ref(''), body = ref('')
const saved = ref<Template>()
const sourceEditor = ref<InstanceType<typeof JsonEditor>>()
const preview = ref<InstanceType<typeof JsonEditor>>()
const clients = computed(() => props.templates.filter(t => t.kind === 'client'))
const dirty = computed(() => saved.value && (saved.value.body !== body.value || saved.value.name !== name.value))
const missing = computed(() => missingFields(kind, body.value))
const apply = computed(() => !props.client && props.managed && props.runtime !== 'disabled' && props.runtime !== 'quota_exceeded')
const canSave = computed(() => !busy.value && !props.removed && !missing.value.length &&
  (dirty.value || !saved.value?.id) && (!props.client || (!!name.value.trim() && !nameTooLong(name.value))))
useDraft(() => !!dirty.value)
async function canLeave() {
  return !busy.value && (!dirty.value || await ask('Отбросить несохранённые изменения?'))
}
defineExpose({ canLeave, dirty, busy })
watch(() => props.users, users => {
  if (!props.client) return
  if (!users.some(item => item.id === user.value)) user.value = users[0]?.id ?? ''
}, { immediate: true })
watch([body, user], () => { output.value = '' })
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
function init() {
  if (props.client) return load(clients.value[0])
  return run(async () => {
    const current = await api<{ body: string; api_address: string }>('/xray-config', 'GET', undefined, props.node)
    address.value = current.api_address ?? ''
    openTemplate(current.body ? { id: 'xray', name: '', kind, body: current.body } : undefined)
  })
}
async function duplicate() {
  if (dirty.value && !await ask('Перенести несохранённые изменения в новую копию?', 'Создать копию')) return
  const text = body.value
  const title = name.value
  openTemplate()
  name.value = title ? fitName(title, ' (копия)') : 'Копия конфига'
  body.value = text
}
onMounted(init)
function savePayload(source: string, title: string) {
  return props.client ? { id: saved.value?.id, name: title.trim(), kind, body: source } : { body: source }
}
function save() {
  if (!canSave.value) return
  return run(async () => {
    if (props.client) {
      const item = await api<Template>('/templates', 'POST', savePayload(body.value, name.value))
      saved.value = item
      name.value = item.name
      await props.refresh()
      notify('Конфиг сохранён')
    } else {
      const source = body.value
      await api('/xray-config', 'PUT', savePayload(source, ''), props.node)
      saved.value = { id: 'xray', name: '', kind, body: source }
      notify(apply.value ? 'Конфиг сохранён. Дождитесь проверки Xray на сервере' : 'Конфиг Xray сохранён на сервере')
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
  if (props.removed) return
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
    if (file.size > requestLimit) throw new Error('Файл больше 2 МиБ')
    const source = await file.text()
    const title = props.client && !name.value ? fitName(file.name.replace(/\.json$/i, '')) : name.value
    encodeRequest(savePayload(source, title))
    body.value = source
    name.value = title
  })
})

const compact = useMediaQuery('(max-width: 550px)')
const menu = ref<InstanceType<typeof Menu>>()
const fileActions = computed(() => [
  { label: 'Создать копию', image: CopyPlus, command: duplicate, show: props.client, disabled: busy.value },
  { label: 'Скачать JSON', image: ArrowDownToLine, command: download, show: true, disabled: false },
  { label: 'Импортировать JSON', image: Upload, command: () => picker.open(), show: true, disabled: busy.value },
  { label: 'Вставить стандартный шаблон', image: RotateCcw, command: useDefault, show: true, disabled: busy.value },
  { label: 'Удалить конфиг', image: Trash2, command: deleteConfig, show: props.client && saved.value?.id, disabled: busy.value },
].filter(item => item.show))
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
          <NameInput v-else-if="client" v-model="name" placeholder="Название конфига" aria-label="Название конфига" :disabled="busy" />
          <span v-else-if="removed" class="subtle">Сервер удалён</span>
          <span v-else class="subtle">Xray / {{ xrayStates[runtime || ''] || 'Проверка…' }}</span>
          <div class="editor-actions">
            <Button class="icon-button" title="Поиск (Ctrl+F)" aria-label="Поиск" @click="(output ? preview : sourceEditor)?.command('find')"><Search :size="16" /></Button>
            <template v-if="!output">
              <Button class="icon-button" title="Отменить (Ctrl+Z)" aria-label="Отменить" :disabled="busy" @click="sourceEditor?.command('undo')"><Undo2 :size="16" /></Button>
              <Button class="icon-button" title="Повторить (Ctrl+Shift+Z)" aria-label="Повторить" :disabled="busy" @click="sourceEditor?.command('redo')"><Redo2 :size="16" /></Button>
              <Button class="icon-button" title="Форматировать (Alt+Shift+F)" aria-label="Форматировать" :disabled="busy" @click="sourceEditor?.command('format')"><ListIndentIncrease :size="16" /></Button>
            </template>
            <Button class="icon-button" title="Копировать JSON" aria-label="Копировать JSON" @click="copy"><Copy :size="16" /></Button>
            <Button v-if="output" class="icon-button" title="Скачать JSON" aria-label="Скачать JSON" @click="download"><ArrowDownToLine :size="16" /></Button>
            <template v-else-if="compact">
              <Button class="icon-button" title="Другие действия" aria-label="Другие действия" aria-haspopup="menu"
                aria-controls="editor-menu" @click="menu?.toggle($event)"><Ellipsis :size="18" /></Button>
              <Menu ref="menu" id="editor-menu" popup :model="fileActions" aria-label="Действия с конфигом">
                <template #itemicon="{ item }"><component :is="item.image" :size="16" /></template>
              </Menu>
            </template>
            <template v-else>
              <Button v-for="action in fileActions" :key="action.label" class="icon-button" :class="{ 'user-delete': action.command === deleteConfig }"
                :title="action.label" :aria-label="action.label" :disabled="action.disabled" @click="action.command()">
                <component :is="action.image" :size="16" />
              </Button>
            </template>
            <Button class="icon-button" :aria-label="expanded ? 'Свернуть редактор' : 'Развернуть редактор'" :aria-pressed="expanded" @click="expanded = !expanded">
              <Minimize2 v-if="expanded" :size="16" /><Maximize2 v-else :size="16" />
            </Button>
          </div>
        </header>
        <p v-if="removed" class="editor-message failed" role="alert">Подключение удалено. Скачайте черновик перед выбором другого сервера.</p>
        <p v-else-if="runtimeError" class="editor-message runtime-error failed" role="alert">{{ runtimeError }}</p>
        <p v-if="!output && missing.length" class="editor-message" role="status">Заполните {{ missing.join(', ') }}</p>
        <div v-show="!output" class="editor-source" :inert="busy">
          <JsonEditor ref="sourceEditor" :kind="kind" :key="client ? saved?.id : 'xray'" v-model="body" @save="save" />
        </div>
        <JsonEditor v-if="output" ref="preview" class="editor-source" :kind="kind" readonly :model-value="output" />
        <footer v-if="!output" class="editor-footer">
          <Select v-if="client" v-model="user" aria-label="Пользователь для сборки" :disabled="busy || !users.length"
            :options="users" option-label="name" option-value="id" placeholder="Нет активных пользователей"
            :filter="users.length > 8" filter-placeholder="Поиск пользователя" checkmark />
          <span v-else class="subtle">{{ dirty ? 'Есть изменения' : '' }}</span>
          <div class="editor-actions">
            <Button class="secondary" :disabled="busy || removed || (client && !user)" @click="render"><Braces :size="16" />Собрать</Button>
            <Button class="primary" :disabled="!canSave" @click="save">
              <Save :size="16" />{{ apply ? 'Сохранить и применить' : 'Сохранить' }}
            </Button>
          </div>
        </footer>
      </template>
    </section>
    <aside class="config-sidebar">
      <section v-if="client" class="panel card">
        <ConfigLibrary :templates="templates" :selected="saved?.id || ''" :busy="busy" @select="load" @create="load()" :refresh="refresh" />
      </section>
      <ConfigHints :kind="kind" :address="address" />
    </aside>
  </div>
</template>

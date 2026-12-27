<script setup lang="ts">
import NameInput from './NameInput.vue'
import { nameTooLong } from './validation'
import { useConfirmation } from './confirm'
import { mergeDraft } from './mergeDraft'
import { useDraft } from './drafts'
import Button from 'primevue/button'
import InputText from 'primevue/inputtext'
import SearchField from './SearchField.vue'
import FormDialog from './FormDialog.vue'
import { useNotify } from './notices'
import { computed, reactive, ref, watch } from 'vue'
import { ChevronRight, Crown, Plus, Save, Undo2 } from 'lucide-vue-next'

const ask = useConfirmation()
const notify = useNotify()

type Server = { id: string; name: string; url: string; managed: boolean; checked?: number; sync_error?: string }
const props = defineProps<{
  role: string
  servers: Server[]
  states: Record<string, { online: boolean; status?: { hostname: string; version: string; node_name: string; node_id: string } }>
}>()
const emit = defineEmits<{ changed: [] }>()
const name = ref('')
const url = ref('')
const uuid = ref('')
const code = ref('')
const manual = ref(false)
const adding = ref(false)
const busy = ref(false)
const query = ref('')
type ConnectionFields = Pick<Server, 'name' | 'url'>
type Draft = ConnectionFields & { code: string; conflicts: Set<keyof ConnectionFields> }
const drafts = reactive<Record<string, Draft>>({})
watch(() => props.servers, (servers, previous) => {
  for (const { id, name, url } of servers) {
    const value = drafts[id]
    if (!value) continue
    const old = previous.find(item => item.id === id)
    if (old) mergeDraft<ConnectionFields>(value, old, { name, url }, value.conflicts)
  }
  for (const id of Object.keys(drafts)) {
    if (!servers.some(item => item.id === id)) delete drafts[id]
  }
})
function conflict(server: Server) {
  const value = draft(server)
  return [...value.conflicts].some(key => value[key] !== server[key])
}
const search = computed(() => query.value.trim().toLowerCase())
function matches(server: Server) {
  return (server.name + ' ' + server.url).toLowerCase().includes(search.value)
}
const visible = computed(() => props.servers.filter(matches))
function discard(server: Server) { delete drafts[server.id] }
function draft(server: Server) {
  return drafts[server.id] ??= { name: server.name, url: server.url, code: '', conflicts: new Set<keyof ConnectionFields>() }
}
function dirty(server: Server) {
  const value = draft(server)
  return value.name !== server.name || value.url !== server.url || !!value.code
}
useDraft(() => !!(adding.value && (name.value || url.value || uuid.value || code.value)) ||
  props.servers.some(server => !!drafts[server.id] && dirty(server)))

function status(id: string) {
  return props.states[id]?.online == null ? 'Проверка' : props.states[id]?.online ? 'В сети' : 'Нет связи'
}
function closeAdd() {
  adding.value = false
  manual.value = false
  name.value = ''; url.value = ''; uuid.value = ''; code.value = ''
}
async function submit(method: 'POST' | 'PUT' | 'DELETE', target: string, data?: object, action?: 'promote') {
  if (busy.value) return
  busy.value = true
  try {
    const promote = action === 'promote'
    const path = 'api/nodes' + (target ? '/' + encodeURIComponent(target) : '') + (action ? '/' + action : '')
    const response = await fetch(new URL(path, document.baseURI), {
      method,
      signal: AbortSignal.timeout(promote ? 60000 : 15000),
      headers: { 'Content-Type': 'application/json', 'X-Panel-Request': '1' },
      body: data ? JSON.stringify(data) : undefined,
    })
    if (!response.ok) throw new Error((await response.json()).error)
    if (promote) {
      notify('Передача управления началась')
    } else if (method === 'POST') {
      closeAdd()
      query.value = ''
      notify('Сервер добавлен')
    } else if (method === 'PUT') {
      delete drafts[target]
      notify('Изменения сохранены')
    } else {
      delete drafts[target]
      notify('Подключение удалено')
    }
    emit('changed')
  } catch (cause) {
    notify(cause instanceof Error ? cause.message : 'Ошибка связи с панелью', true)
  } finally {
    busy.value = false
  }
}
async function saveConnection(server?: Server) {
  if (server && conflict(server) && !await ask('Перезаписать изменения на сервере своими правками?', 'Перезаписать')) return
  const source = server ? draft(server) : { name: name.value, url: url.value, code: manual.value ? '' : code.value }
  const values = { name: source.name, url: source.url, code: source.code, id: server ? undefined : uuid.value }
  if (!values.code && nameTooLong(values.name)) return
  if (values.code) {
    let address: string
    try {
      const raw = atob(values.code.replaceAll('-', '+').replaceAll('_', '/'))
      const decoded = new TextDecoder().decode(Uint8Array.from(raw, c => c.charCodeAt(0)))
      address = new URL(JSON.parse(decoded).url).href
    } catch {
      notify('Некорректная строка подключения', true)
      return
    }
    const warning = server ? 'Имя и адрес будут взяты из строки подключения. ' : ''
    if (!await ask(warning + 'Отправлять данные кластера на ' + address + '?')) return
  }
  void submit(server ? 'PUT' : 'POST', server?.id ?? '', values)
}
async function transfer(server: Server) {
  if (await ask('Передать управление серверу «' + server.name + '»? Эта панель станет обычным узлом.')) {
    void submit('POST', server.id, undefined, 'promote')
  }
}
async function remove(server: Server) {
  if (!busy.value && await ask('Удалить подключение «' + server.name + '»?')) void submit('DELETE', server.id)
}
</script>

<template>
  <p v-if="role === 'standalone'" class="subtle">Чтобы подключить серверы, назначьте эту панель головной в <RouterLink class="text-link" to="/settings">настройках</RouterLink>.</p>
  <div v-if="role === 'leader'" class="search-actions">
    <SearchField v-model="query" label="Поиск серверов" placeholder="Имя или адрес" />
    <Button class="primary" type="button" aria-label="Добавить сервер" title="Добавить сервер" :disabled="busy" @click="adding = true"><Plus :size="16" />Добавить</Button>
  </div>
  <FormDialog v-if="adding" title="Добавить сервер" :busy="busy" @close="closeAdd">
    <form class="dialog-fields" @submit.prevent="saveConnection()">
      <template v-if="manual">
        <label>Имя узла<NameInput v-model.trim="name" :disabled="busy" /></label>
        <label>URL панели<InputText v-model.trim="url" type="url" required :disabled="busy" placeholder="https://node.example.com/panel" /></label>
        <label>UUID узла<InputText v-model.trim="uuid" required :disabled="busy" /></label>
      </template>
      <label v-else>Строка подключения<InputText v-model.trim="code" autocomplete="off" required :disabled="busy" /></label>
      <div class="dialog-actions">
        <Button class="secondary" type="button" :disabled="busy" @click="manual = !manual">{{ manual ? 'По строке' : 'Вручную' }}</Button>
        <Button type="submit" class="primary" :disabled="busy || (manual && nameTooLong(name))"><Plus :size="16" /> Добавить</Button>
      </div>
    </form>
  </FormDialog>
  <section v-if="role === 'leader'" class="panel server-list" aria-label="Список серверов">
    <p v-if="!visible.length" class="card subtle" role="status">{{ servers.length ? 'Серверы не найдены' : 'Нет подключённых серверов' }}</p>
    <details v-for="server in visible" :key="server.id" name="servers" class="user-entry">
      <summary class="server-summary">
        <ChevronRight :size="16" />
        <span class="user-identity"><strong>{{ server.name }}</strong><small>{{ server.url }}</small></span>
        <span class="status-pill" :class="{ running: !server.sync_error && states[server.id]?.online, error: server.sync_error }" :title="server.sync_error || (server.checked ? new Date(server.checked * 1000).toLocaleString() : '')">{{ server.sync_error ? 'Ошибка синхронизации' : server.checked && Date.now() / 1000 - server.checked < 45 && states[server.id]?.online ? 'Синхронизирован' : status(server.id) }}</span>
      </summary>
      <form class="card user-fields user-edit" @submit.prevent="saveConnection(server)">
        <p v-if="conflict(server)" class="full failed" role="alert">Те же поля изменились на сервере. Отмените правки, чтобы загрузить текущие значения.</p>
        <span v-if="server.sync_error" class="full failed">{{ server.sync_error }}</span>
        <label>Имя узла<NameInput v-model.trim="draft(server).name" :disabled="busy || !server.managed" /></label>
        <label>URL панели<InputText v-model.trim="draft(server).url" type="url" required :disabled="busy || !server.managed" /></label>
        <label class="full">Новая строка подключения<InputText v-model.trim="draft(server).code" autocomplete="off" :disabled="busy || !server.managed" /></label>
        <div v-if="server.managed" class="uuid-actions">
          <Button class="icon-button" type="button" aria-label="Сделать головным" title="Сделать головным" :disabled="busy || dirty(server)" @click="transfer(server)"><Crown :size="16" /></Button>
          <Button class="secondary user-delete" type="button" :disabled="busy" @click="remove(server)">Удалить</Button>
          <Button v-if="dirty(server)" class="icon-button" type="button" aria-label="Отменить правки" title="Отменить правки" :disabled="busy" @click="discard(server)"><Undo2 :size="16" /></Button>
          <Button type="submit" v-if="dirty(server)" class="primary" :disabled="busy || nameTooLong(draft(server).name)"><Save :size="16" /> Сохранить</Button>
        </div>
      </form>
    </details>
  </section>
</template>

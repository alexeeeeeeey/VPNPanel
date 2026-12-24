<script setup lang="ts">
import { useConfirmation } from './confirm'
import { useDraft } from './drafts'
import Button from 'primevue/button'
import InputText from 'primevue/inputtext'
import FormDialog from './FormDialog.vue'
import { useNotify } from './notices'
import { computed, reactive, ref, watch } from 'vue'
import { ChevronRight, Crown, Plus, Save, Undo2 } from 'lucide-vue-next'

const ask = useConfirmation()
const notify = useNotify()

type Server = { id: string; name: string; url: string; managed: boolean; checked?: number; sync_error?: string }
const props = defineProps<{
  role: string
  leaderPublic: string
  connection: string
  servers: Server[]
  self: { id: string; name: string; url: string }
  states: Record<string, { online: boolean; status?: { hostname: string; version: string; node_name: string; node_id: string } }>
}>()
const emit = defineEmits<{ changed: [] }>()
const name = ref('')
const url = ref('')
const uuid = ref('')
const trusted = ref('')
const code = ref('')
const manual = ref(false)
const adding = ref(false)
const busy = ref(false)
const query = ref('')
const drafts = reactive<Record<string, { name: string; url: string; code: string }>>({})
watch(() => props.servers, (servers, previous) => {
  for (const server of servers) {
    if (previous.find(item => item.id === server.id)?.url !== server.url || previous.find(item => item.id === server.id)?.name !== server.name) {
      delete drafts[server.id]
    }
  }
})
const search = computed(() => query.value.trim().toLowerCase())
function matches(server: Server) {
  return (server.name + ' ' + server.url).toLowerCase().includes(search.value)
}
const visible = computed(() => props.servers.filter(matches))
const own = computed<Server>(() => ({ ...props.self, id: 'local', managed: true }))
watch(() => props.self, (current, previous) => {
  if (current.name !== previous.name || current.url !== previous.url) delete drafts.local
})

function discard(server: Server) { delete drafts[server.id] }
function draft(server: Server) {
  return drafts[server.id] ??= { name: server.name, url: server.url, code: '' }
}
function dirty(server: Server) {
  const value = draft(server)
  return value.name !== server.name || value.url !== server.url || !!value.code
}
useDraft(() => !!trusted.value || !!(adding.value && (name.value || url.value || uuid.value || code.value)) ||
  [own.value, ...props.servers].some(server => !!drafts[server.id] && dirty(server)))

function status(id: string) {
  return props.states[id]?.online == null ? 'Проверка' : props.states[id]?.online ? 'В сети' : 'Нет связи'
}
function closeAdd() {
  adding.value = false
  manual.value = false
  name.value = ''; url.value = ''; uuid.value = ''; code.value = ''
}
async function submit(method: 'POST' | 'PUT' | 'DELETE', target: string, data?: object, action?: 'trust' | 'leader' | 'promote') {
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
    if (action === 'trust' || action === 'leader') {
      trusted.value = ''
      notify(action === 'trust' ? 'Ключ сохранён' : 'Головная панель назначена')
    } else if (promote) {
      notify('Передача управления началась')
    } else if (method === 'POST') {
      closeAdd()
      query.value = ''
      notify('Сервер добавлен')
    } else if (method === 'PUT') {
      const value = drafts[target]
      if (value) { value.code = '' }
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
  const values = server ? { ...draft(server) } : { name: name.value, url: url.value, id: uuid.value, code: manual.value ? '' : code.value }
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
    if (!await ask('Проверьте адрес узла. Отправлять данные кластера на ' + address + '?')) return
  }
  void submit(server ? 'PUT' : 'POST', server?.id ?? '', values)
}
async function configure(action: 'trust' | 'leader') {
  const message = action === 'leader' ? 'Назначить эту панель головной?' :
    'Доверять этой панели? При первой синхронизации она заменит локальных пользователей и клиентские шаблоны.'
  if (await ask(message)) void submit('POST', 'local', { leader_public: trusted.value }, action)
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
  <form v-if="role === 'standalone'" class="card user-fields user-edit" @submit.prevent="configure('trust')">
    <label>Публичный ключ головной панели<InputText v-model.trim="trusted" :placeholder="leaderPublic || 'Ed25519 в Base64'" required :disabled="busy" /></label>
    <div class="uuid-actions">
      <Button v-if="!leaderPublic && !trusted" type="button" class="secondary" :disabled="busy" @click="configure('leader')"><Crown :size="16" /> Сделать головной</Button>
      <Button v-else type="submit" class="primary" :disabled="busy || !trusted"><Save :size="16" /> Сохранить ключ</Button>
    </div>
    <label v-if="connection">Строка подключения<InputText :model-value="connection" readonly @focus="($event.target as HTMLInputElement).select()" /></label>
    <small v-else-if="leaderPublic">Сохраните URL панели в карточке узла, чтобы получить строку подключения.</small>
  </form>
  <label v-else-if="leaderPublic">Публичный ключ головной панели<InputText :model-value="leaderPublic" readonly @focus="($event.target as HTMLInputElement).select()" /></label>
  <div v-if="role === 'leader'" class="search-actions">
    <label class="user-search"><span class="sr-only">Поиск серверов</span><InputText v-model="query" type="search" placeholder="Поиск по имени или адресу" /></label>
    <Button class="icon-button" type="button" aria-label="Добавить сервер" title="Добавить сервер" :disabled="busy" @click="adding = true"><Plus :size="16" /></Button>
  </div>
  <FormDialog v-if="adding" title="Добавить сервер" :busy="busy" @close="closeAdd">
    <form class="dialog-fields" @submit.prevent="saveConnection()">
      <template v-if="manual">
        <label>Имя узла<InputText v-model.trim="name" maxlength="120" required :disabled="busy" /></label>
        <label>URL панели<InputText v-model.trim="url" type="url" required :disabled="busy" placeholder="https://node.example.com/panel" /></label>
        <label>UUID узла<InputText v-model.trim="uuid" required :disabled="busy" /></label>
      </template>
      <label v-else>Строка подключения<InputText v-model.trim="code" autocomplete="off" required :disabled="busy" /></label>
      <div class="dialog-actions">
        <Button class="secondary" type="button" :disabled="busy" @click="manual = !manual">{{ manual ? 'По строке' : 'Вручную' }}</Button>
        <Button type="submit" class="primary" :disabled="busy"><Plus :size="16" /> Добавить</Button>
      </div>
    </form>
  </FormDialog>
  <section class="panel server-list" aria-label="Список серверов">
    <p v-if="!matches(own) && !visible.length" class="card subtle" role="status">Серверы не найдены</p>
    <details v-if="matches(own)" name="servers" class="user-entry">
      <summary class="server-summary">
        <ChevronRight :size="16" />
        <span class="user-identity"><strong>{{ self.name }}</strong><small>{{ role === 'leader' ? 'Головной узел' : 'Этот узел' }}</small></span>
        <span class="status-pill" :class="{ running: states.local?.online }">{{ status('local') }}</span>
      </summary>
      <form class="card user-fields user-edit" @submit.prevent="submit('PUT', 'local', { name: draft(own).name, url: draft(own).url })">
        <label>Имя узла<InputText v-model.trim="draft(own).name" maxlength="120" required :disabled="busy" /></label>
        <label>URL панели<InputText v-model.trim="draft(own).url" type="url" :disabled="busy" /></label>
        <label class="node-uuid">UUID узла<InputText :model-value="self.id" readonly /></label>
        <div v-if="dirty(own)" class="uuid-actions">
          <Button class="icon-button" type="button" aria-label="Отменить правки" title="Отменить правки" :disabled="busy" @click="discard(own)"><Undo2 :size="16" /></Button>
          <Button type="submit" class="primary" :disabled="busy"><Save :size="16" /> Сохранить</Button>
        </div>
      </form>
    </details>
    <details v-for="server in visible" :key="server.id" name="servers" class="user-entry">
      <summary class="server-summary">
        <ChevronRight :size="16" />
        <span class="user-identity"><strong>{{ server.name }}</strong><small>{{ server.url }}</small></span>
        <span class="status-pill" :class="{ running: !server.sync_error && states[server.id]?.online, error: server.sync_error }" :title="server.sync_error || (server.checked ? new Date(server.checked * 1000).toLocaleString() : '')">{{ server.sync_error ? 'Ошибка синхронизации' : server.checked && Date.now() / 1000 - server.checked < 45 && states[server.id]?.online ? 'Синхронизирован' : status(server.id) }}</span>
      </summary>
      <form class="card user-fields user-edit" @submit.prevent="saveConnection(server)">
        <label>Имя узла<InputText v-model.trim="draft(server).name" maxlength="120" required :disabled="busy || !server.managed" /></label>
        <label>URL панели<InputText v-model.trim="draft(server).url" type="url" required :disabled="busy || !server.managed" /></label>
        <label>Новая строка подключения<InputText v-model.trim="draft(server).code" autocomplete="off" :disabled="busy || !server.managed" /></label>
        <div v-if="server.managed" class="uuid-actions">
          <Button class="icon-button" type="button" aria-label="Сделать головным" title="Сделать головным" :disabled="busy || dirty(server)" @click="transfer(server)"><Crown :size="16" /></Button>
          <Button class="secondary user-delete" type="button" :disabled="busy" @click="remove(server)">Удалить</Button>
          <Button v-if="dirty(server)" class="icon-button" type="button" aria-label="Отменить правки" title="Отменить правки" :disabled="busy" @click="discard(server)"><Undo2 :size="16" /></Button>
          <Button type="submit" v-if="dirty(server)" class="primary" :disabled="busy"><Save :size="16" /> Сохранить</Button>
        </div>
      </form>
    </details>
  </section>
</template>

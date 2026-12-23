<script setup lang="ts">
import { useConfirmation } from './confirm'
import { useDraft } from './drafts'
import Password from 'primevue/password'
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
  servers: Server[]
  self: { id: string; name: string; url: string }
  states: Record<string, { online: boolean; status?: { hostname: string; version: string; node_name: string; node_id: string } }>
}>()
const emit = defineEmits<{ changed: [] }>()
const id = ref('')
const url = ref('')
const key = ref('')
const code = ref('')
const manual = ref(false)
const adding = ref(false)
const busy = ref(false)
const query = ref('')
const drafts = reactive<Record<string, { name: string; url: string; key: string; code: string }>>({})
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
  return drafts[server.id] ??= { name: server.name, url: server.url, key: '', code: '' }
}
function dirty(server: Server) {
  const value = draft(server)
  return value.name !== server.name || value.url !== server.url || !!value.key || !!value.code
}
useDraft(() => !!(adding.value && (id.value || url.value || key.value || code.value)) ||
  [own.value, ...props.servers].some(server => !!drafts[server.id] && dirty(server)))

function status(id: string) {
  return props.states[id]?.online == null ? 'Проверка' : props.states[id]?.online ? 'В сети' : 'Нет связи'
}
function closeAdd() {
  adding.value = false
  manual.value = false
  id.value = ''; url.value = ''; key.value = ''; code.value = ''
}
async function submit(method: 'POST' | 'PUT' | 'DELETE', target: string, data?: object, promote = false) {
  if (busy.value) return
  busy.value = true
  try {
    const path = 'api/nodes' + (target ? '/' + encodeURIComponent(target) : '') + (promote ? '/promote' : '')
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
      const value = drafts[target]
      if (value) { value.key = ''; value.code = '' }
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
async function transfer(server: Server) {
  if (await ask('Передать управление серверу «' + server.name + '»? Он получит ключи всех узлов. Эта панель станет обычным узлом.')) {
    void submit('POST', server.id, undefined, true)
  }
}
async function remove(server: Server) {
  if (!busy.value && await ask('Удалить подключение «' + server.name + '»?')) void submit('DELETE', server.id)
}
</script>

<template>
  <div class="search-actions">
    <label class="user-search"><span class="sr-only">Поиск серверов</span><InputText v-model="query" type="search" placeholder="Поиск по имени или адресу" /></label>
    <Button class="icon-button" type="button" aria-label="Добавить сервер" title="Добавить сервер" :disabled="busy" @click="adding = true"><Plus :size="16" /></Button>
  </div>
  <FormDialog v-if="adding" title="Добавить сервер" :busy="busy" @close="closeAdd">
    <form class="dialog-fields" @submit.prevent="submit('POST', '', manual ? { name: id, url, key } : { code })">
      <template v-if="manual">
        <label>Имя узла<InputText v-model.trim="id" maxlength="120" required :disabled="busy" /></label>
        <label>URL панели<InputText v-model.trim="url" type="url" required :disabled="busy" placeholder="https://node.example.com/panel" /></label>
        <label>API-ключ<Password v-model="key" required toggle-mask :feedback="false" autocomplete="off" :disabled="busy" /></label>
      </template>
      <label v-else>Строка подключения<Password v-model.trim="code" toggle-mask :feedback="false" autocomplete="off" required :disabled="busy" /></label>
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
        <span class="user-identity"><strong>{{ self.name }}</strong><small>Головной узел</small></span>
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
      <form class="card user-fields user-edit" @submit.prevent="submit('PUT', server.id, draft(server))">
        <label>Имя узла<InputText v-model.trim="draft(server).name" maxlength="120" required :disabled="busy || !server.managed" /></label>
        <label>URL панели<InputText v-model.trim="draft(server).url" type="url" required :disabled="busy || !server.managed" /></label>
        <label>API-ключ<Password v-model="draft(server).key" toggle-mask :feedback="false" autocomplete="off" placeholder="Сохранённый ключ" :disabled="busy || !server.managed" /></label>
        <label>Новая строка подключения<Password v-model.trim="draft(server).code" toggle-mask :feedback="false" autocomplete="off" :disabled="busy || !server.managed" /></label>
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

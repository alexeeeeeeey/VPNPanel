<script setup lang="ts">
import InputNumber from 'primevue/inputnumber'
import { useConfirmation } from './confirm'
import Button from 'primevue/button'
import InputText from 'primevue/inputtext'
import ToggleSwitch from 'primevue/toggleswitch'
import Select from 'primevue/select'
import Notice from './Notice.vue'
import { computed, defineAsyncComponent, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ArrowDownToLine, ArrowDown, ArrowUp, CalendarDays, CaseSensitive, RotateCcw, Trash2, Server, ChevronRight, Plus, RefreshCw, Users } from 'lucide-vue-next'
import { useDraftGuard } from './drafts'
import { useRoute } from 'vue-router'
import { api } from './api'
import FormDialog from './FormDialog.vue'
import NodeMetrics from './NodeMetrics.vue'
import ProviderQuota from './ProviderQuota.vue'
import { xrayStates, type ProviderQuota as Quota, type QuotaSettings } from './providerQuota'
import UsageHistory from './UsageHistory.vue'
import SubIdField from './SubIdField.vue'

const ConfigEditor = defineAsyncComponent(() => import('./ConfigEditor.vue'))
const Servers = defineAsyncComponent(() => import('./Servers.vue'))
const Subscriptions = defineAsyncComponent(() => import('./Subscriptions.vue'))
const ExpiryField = defineAsyncComponent(() => import('./ExpiryField.vue'))
const UserFields = defineAsyncComponent(() => import('./UserFields.vue'))
const UserActivity = defineAsyncComponent(() => import('./UserActivity.vue'))
const NodeLogs = defineAsyncComponent(() => import('./NodeLogs.vue'))

type User = { id: string; name: string; uuid: string; limited_uuid: string; enabled: boolean; sub_id: string; expires_at: number; created_at: number; limited_bytes: number; limited_used_bytes?: number | null; total_main: number; total_limited: number; quota_limited: number; last_seen_at: number; subscription_last_seen_at: number; device_count: number; unknown_client_count: number }
type Template = { id: string; name: string; kind: 'client' | 'server'; body: string }
const ask = useConfirmation()
const users = ref<User[]>([]), templates = ref<Template[]>([])
const configUsers = ref<User[]>([])
const role = ref('')
const readOnly = computed(() => role.value === 'worker' || role.value === 'transferring')
const nodes = ref(['local'])
const inventoryItems = ref<{ id: string; name: string; url: string; managed: boolean }[]>([])
const leaderPublic = ref('')
const connection = ref('')
const selfNode = ref({ id: '', name: 'Этот узел', url: '' })
const trafficNodes = computed(() => [selfNode.value, ...inventoryItems.value].filter(node => node.id))
const selectedNode = ref(localStorage.getItem('vpnpanel.node') || 'local')
const inventoryError = ref('')
const nodeStates = ref<Record<string, { online: boolean; status?: NodeStatus; history: MetricSample[] }>>({})
const now = ref(Date.now())
const openUsers = ref(new Set<string>())
const editedUsers = ref(new Set<string>())
function markEdited(id: string, dirty: boolean) {
  if (dirty) editedUsers.value.add(id)
  else editedUsers.value.delete(id)
}
function userToggle(id: string, event: Event) {
  if ((event.target as HTMLDetailsElement).open) openUsers.value.add(id)
  else openUsers.value.delete(id)
}
const isExpired = (user: User) => user.expires_at > 0 && user.expires_at * 1000 <= now.value
const userSearch = ref('')
const userSort = ref<'name' | 'days'>('name')
const sortDescending = ref(false)
const sortLabel = computed(() => userSort.value === 'name' ? 'По имени. Переключить на срок' : 'По сроку. Переключить на имя')
const directionLabel = computed(() => sortDescending.value ? 'По убыванию. Сортировать по возрастанию' : 'По возрастанию. Сортировать по убыванию')
const nameOrder = new Intl.Collator('ru', { numeric: true, sensitivity: 'base' })
const sortedUsers = computed(() => {
  return [...users.value].sort((a, b) => {
    if (userSort.value === 'days') {
      // No-expiry users stay at the end in either direction.
      if (!a.expires_at && b.expires_at) return 1
      if (a.expires_at && !b.expires_at) return -1
      const difference = a.expires_at - b.expires_at
      if (difference) return sortDescending.value ? -difference : difference
    }
    const difference = nameOrder.compare(a.name, b.name) || a.id.localeCompare(b.id)
    return sortDescending.value ? -difference : difference
  })
})
const visibleUsers = computed(() => {
  const query = userSearch.value.trim().toLocaleLowerCase('ru')
  return new Set(sortedUsers.value.filter(user => !query || user.name.toLocaleLowerCase('ru').includes(query) || user.sub_id.toLowerCase().includes(query)).map(user => user.id))
})
function timeLeft(user: User) {
  if (!user.expires_at) return 'Без срока'
  const days = Math.max(0, Math.ceil((user.expires_at * 1000 - now.value) / 86_400_000))
  return days + ' дн.'
}
const userDate = new Intl.DateTimeFormat('ru-RU', { dateStyle: 'short', timeStyle: 'short', hourCycle: 'h23' })
const trafficSize = (bytes: number) => new Intl.NumberFormat('ru-RU', { maximumSignificantDigits: 3 }).format(bytes / 1024 ** 3) + ' ГиБ'
const route = useRoute()
const tab = computed(() => route.name as 'overview' | 'logs' | 'configs' | 'clients' | 'users' | 'subscriptions' | 'servers')
type NodeStatus = { provider_quota?: Quota; xray_state: string; xray_enabled?: boolean; node_id: string; node_name: string; hostname: string; interfaces: { name: string; addresses: string[] }[]; disk_free: number; disk_total: number; sampled_at: number; rx: number | null; tx: number | null; cores: number; version: string; uptime: number; cpu: number | null; memory: number | null; memory_total: number }
const node = computed(() => nodeStates.value[selectedNode.value]?.status)
const editor = ref<InstanceType<typeof ConfigEditor>>()
const loaded = ref(false)
const addingUser = ref(false)
const newLimit = ref<number | null>(null)
const runtimeError = ref('')
useDraftGuard(() => addingUser.value && !!(userName.value || newSubID.value || newExpiry.value || newLimit.value))
watch(tab, () => {
  closeAddUser()
  openUsers.value.clear()
  editedUsers.value.clear()
  runtimeError.value = ''
})
function nodeLabel(id: string) {
  return id === 'local' ? selfNode.value.name : inventoryItems.value.find(item => item.id === id)?.name || id
}
const serverOptions = computed(() => nodes.value.map(value => ({ value, label: nodeLabel(value) })))
const online = computed(() => nodeStates.value[selectedNode.value]?.online)
const checkingUpdate = ref(false)
type UpdateStatus = { current: string; latest: string; available: boolean; installable: boolean; updating: boolean; error: string; last_checked: number }
const updates = ref<Record<string, UpdateStatus>>({})
const selectedUpdate = computed(() => updates.value[selectedNode.value])
async function checkUpdate() {
  const target = selectedNode.value
  checkingUpdate.value = true
  error.value = ''
  notice.value = ''
  try {
    const update = await api<UpdateStatus>('/update', 'GET', undefined, target)
    updates.value[target] = update
    if (target !== selectedNode.value) return
    notice.value = update.available ? 'Доступна версия ' + update.latest : update.latest ? 'Установлена актуальная версия' : 'Опубликованных релизов пока нет'
  } catch (cause) {
    if (target === selectedNode.value) error.value = cause instanceof Error ? cause.message : 'Не удалось проверить обновления'
  } finally {
    checkingUpdate.value = false
  }
}
async function installUpdate() {
  const target = selectedNode.value
  try {
    error.value = ''
    updates.value[target] = await api<UpdateStatus>('/update', 'POST', undefined, target)
    if (updates.value[target].error) throw new Error(updates.value[target].error)
    notice.value = 'Обновление запущено. Узел перезапустится после загрузки новой версии.'
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : 'Не удалось запустить обновление'
  }
}
type MetricSample = Pick<NodeStatus, 'sampled_at' | 'cpu' | 'memory' | 'rx' | 'tx'>
const samplesHistory = computed(() => nodeStates.value[selectedNode.value]?.history ?? [])
let metricsTimer: ReturnType<typeof setTimeout>
let disposed = false
const switching = ref(false)
async function setXray(enabled: boolean) {
  const target = selectedNode.value
  if (switching.value || !online.value) return
  if (!enabled && node.value?.xray_state === 'running' && !await ask('Остановить Xray на ' + nodeLabel(target) + '? Активные подключения прервутся.')) return
  switching.value = true
  error.value = ''
  try {
    const result = await api<{ enabled: boolean }>('/runtime', 'PUT', { enabled }, target)
    const current = nodeStates.value[target]?.status
    if (current) current.xray_enabled = result.enabled
  } catch (cause) {
    if (selectedNode.value === target) error.value = cause instanceof Error ? cause.message : 'Не удалось переключить Xray'
  } finally { switching.value = false }
}
async function saveQuota(settings: QuotaSettings) {
  const target = selectedNode.value
  const quota = await api<Quota>('/provider-quota', 'PUT', settings, target)
  const status = nodeStates.value[target]?.status
  if (status) status.provider_quota = quota
}
async function pollStatus() {
  now.value = Date.now()
  await Promise.all(nodes.value.map(async id => {
    try {
      const before = nodeStates.value[id]?.status?.provider_quota
      const enabled = nodeStates.value[id]?.status?.xray_enabled
      const { history, ...status } = await api<NodeStatus & { history: MetricSample[] }>('/status', 'GET', undefined, id)
      const current = nodeStates.value[id]?.status?.provider_quota
      if (current && current !== before) status.provider_quota = current
      const currentEnabled = nodeStates.value[id]?.status?.xray_enabled
      if (currentEnabled !== enabled) status.xray_enabled = currentEnabled
      const previousVersion = nodeStates.value[id]?.status?.version
      nodeStates.value[id] = { online: true, status, history: history ?? [] }
      if (id === 'local' && previousVersion && previousVersion !== status.version) {
        window.location.reload()
        return
      }
      try {
        const state = await api<UpdateStatus>('/update-status', 'GET', undefined, id)
        if (id === selectedNode.value && state.error && state.error !== updates.value[id]?.error) {
          error.value = state.error
          notice.value = ''
        }
        updates.value[id] = state
      } catch { /* Older nodes may not expose installation status yet. */ }
    } catch {
      nodeStates.value[id] = { ...nodeStates.value[id], online: false, history: nodeStates.value[id]?.history ?? [] }
    }
  }))
  if (!disposed && !busy.value) {
    try {
      await refreshInventory()
      if (!busy.value && !readOnly.value) await refresh()
      if (tab.value === 'configs') {
        const target = selectedNode.value
        const runtime = await api<{error?:string}>('/runtime','GET',undefined,target)
        if (target === selectedNode.value) runtimeError.value = runtime.error || ''
      }
    } catch { /* Keep the last received state while the panel is unreachable. */ }
  }
  if (!disposed) metricsTimer = setTimeout(pollStatus, 4000)
}
const uptime = computed(() => {
  const seconds = node.value?.uptime
  if (seconds == null) return '-'
  return seconds < 60 ? seconds + ' с' : Math.floor(seconds / 3600) + ' ч ' + Math.floor(seconds % 3600 / 60) + ' мин'
})
const userName = ref(''), error = ref(''), notice = ref(''), busy = ref(false)
const newSubID = ref('')
const newExpiry = ref(0)
async function saveUser(u: User, changes: { name?: string; sub_id?: string; expires_at?: number; reset_main?: boolean; reset_limited?: boolean; limited_bytes?: number }) {
  await run(async () => {
    await api('/users/' + u.id, 'PATCH', changes)
    await refresh()
    notice.value = 'Пользователь обновлён'
  })
}
const activeUsers = computed(() => configUsers.value.filter(u => u.enabled && !isExpired(u)))
const clientUsers = computed(() => users.value.filter(u => u.enabled && !isExpired(u)))
async function run(action: () => Promise<void>) {
  busy.value = true; error.value = ''; notice.value = ''
  try { await action() } catch (e) { error.value = e instanceof Error ? e.message : String(e) }
  finally { busy.value = false }
}
type State = {users: User[]; templates: Template[]}
let generation = 0
async function refresh() {
  const request = ++generation
  const state = await api<State>('/state')
  if (request !== generation || disposed) return
  users.value = state.users
  templates.value = state.templates
  loaded.value = true
  const id = selectedNode.value
  if (id === 'local') configUsers.value = state.users
  else if (tab.value === 'overview') {
    const remote = await api<State>('/state', 'GET', undefined, id)
    if (request === generation && selectedNode.value === id) configUsers.value = remote.users
  }
}
async function selectNode(id: string, force = false) {
  if (busy.value || (!force && id === selectedNode.value) || await editor.value?.canLeave() === false) return
  selectedNode.value = id
  localStorage.setItem('vpnpanel.node', id)
  configUsers.value = []
  runtimeError.value = ''
  await run(refresh)
}
function closeAddUser() {
  addingUser.value = false
  userName.value = ''; newSubID.value = ''; newExpiry.value = 0; newLimit.value = null
}
async function addUser() { await run(async () => {
  await api('/users', 'POST', { name: userName.value.trim(), sub_id: newSubID.value, expires_at: newExpiry.value, limited_bytes: Math.round(Number(newLimit.value) * 1024 ** 3) })
  closeAddUser()
  userSearch.value = ''
  await refresh()
  notice.value = 'Пользователь добавлен'
}) }
async function toggle(u: User) { await run(async () => {
  await api('/users/' + u.id, 'PATCH', { enabled: !u.enabled }); await refresh()
}) }
async function resetUserUUIDs(u: User, target: 'MAIN' | 'LIMITED' | 'both' = 'both') {
  const label = target === 'both' ? 'оба UUID' : 'UUID ' + target
  if (busy.value || !await ask('Заменить ' + label + ' у пользователя «' + u.name + '»? Старые ключи перестанут работать.', 'Заменить')) return
  await saveUser(u, { reset_main: target !== 'LIMITED', reset_limited: target !== 'MAIN' })
}
async function deleteUser(u: User) {
  if (busy.value || !await ask('Удалить пользователя «' + u.name + '»? Его ссылка подписки перестанет работать.')) return
  await run(async () => {
    await api('/users/' + u.id, 'DELETE')
    await refresh()
    notice.value = 'Пользователь удалён'
  })
}
async function refreshInventory() {
  try {
    const inventory = await api<{ role: string; leader_public: string; connection: string; nodes: string[]; items: typeof inventoryItems.value; self: typeof selfNode.value; error: string }>('/nodes')
    role.value = inventory.role
    leaderPublic.value = inventory.leader_public
    connection.value = inventory.connection
    nodes.value = inventory.nodes
    inventoryItems.value = inventory.items ?? []
    selfNode.value = inventory.self
    inventoryError.value = inventory.error
  } catch {
    inventoryError.value = 'Не удалось загрузить список серверов'
  }
}
async function inventoryChanged() {
  await refreshInventory()
  if (!nodes.value.includes(selectedNode.value)) await selectNode('local')
}
onMounted(async () => {
  await refreshInventory()
  if (disposed) return
  const id = nodes.value.includes(selectedNode.value) ? selectedNode.value : 'local'
  await selectNode(id, true)
  if (!disposed) void pollStatus()
})
onBeforeUnmount(() => { disposed = true; clearTimeout(metricsTimer) })
</script>

<template>

      <div v-if="readOnly" class="content">
        <h1>{{ selfNode.name }}</h1>
        <p role="status">{{ role === 'worker' ? 'Обычный узел. Управление доступно на головном сервере.' : 'Идёт передача управления. Изменения временно заблокированы.' }}</p>
        <NodeLogs v-if="tab === 'logs' && loaded" node="local" />
      </div>
      <div v-else-if="role" class="content">
        <header class="page-header">
          <h1>{{ { overview: 'Обзор', logs: 'Логи', configs: 'Конфиг Xray', clients: 'Пользовательские конфиги', users: 'Пользователи', subscriptions: 'Подписки', servers: 'Серверы' }[tab] }}</h1>
          <Select v-if="tab === 'configs' || tab === 'logs'" class="config-server" :model-value="selectedNode" :options="serverOptions"
            option-label="label" option-value="value" aria-label="Сервер Xray" :disabled="busy" checkmark
            :filter="nodes.length > 8" filter-placeholder="Поиск сервера" @update:model-value="selectNode" />
          <div v-if="tab === 'overview'" class="update-actions">
            <Button v-if="selectedUpdate?.available || selectedUpdate?.updating" class="secondary"
              :disabled="!online || !selectedUpdate?.installable || selectedUpdate?.updating || checkingUpdate"
              :title="selectedUpdate?.installable ? '' : 'Автоматическая установка доступна на Linux'" @click="installUpdate">
              <ArrowDownToLine :size="16" /> {{ selectedUpdate?.updating ? 'Обновляем…' : 'Обновить до ' + selectedUpdate?.latest }}
            </Button>
            <Button class="secondary check-update" title="Проверить обновления" aria-label="Проверить обновления"
              :aria-busy="checkingUpdate" :disabled="!online || checkingUpdate || selectedUpdate?.updating" @click="checkUpdate">
              <RefreshCw :size="16" /><span>Проверить обновления</span>
            </Button>
          </div>
        </header>
        <section v-if="tab === 'overview'" class="panel card node-picker" aria-label="Выбор сервера">
          <h2>Серверы</h2>

          <div class="node-options">
            <button v-for="id in nodes" :key="id" type="button" class="node-option"
              :aria-pressed="id === selectedNode" :disabled="busy || checkingUpdate" @click="selectNode(id)">
              <Server :size="18" />
              <span class="node-label">
                <strong>{{ nodeLabel(id) }}</strong>
                <small>{{ nodeStates[id]?.status?.hostname || '-' }}</small>
              </span>
              <span class="node-mini" :class="{ 'is-online': nodeStates[id]?.online, 'is-offline': nodeStates[id]?.online === false }">
                <i />{{ nodeStates[id]?.online == null ? 'Проверка' : nodeStates[id]?.online ? 'В сети' : 'Нет связи' }}
              </span>
            </button>
          </div>
        </section>
        <Notice :text="inventoryError" error />
        <Notice :text="error" error /><Notice :text="notice" />
        <NodeLogs v-if="tab === 'logs' && loaded" :key="selectedNode" :node="selectedNode" />
        <Subscriptions v-if="tab === 'subscriptions'" :users="users.filter(u => !isExpired(u))" />
        <Servers v-if="tab === 'servers'" :role="role" :leader-public="leaderPublic" :connection="connection" :servers="inventoryItems" :self="selfNode" :states="nodeStates" @changed="inventoryChanged" />
        <template v-if="tab === 'overview'">
          <section class="panel card node-summary">
            <div class="section-header">
              <h2><Server :size="19" /> {{ node?.hostname || 'Локальный узел' }}</h2>
              <span class="status-pill" :class="{ running: online, error: online === false }"><i />{{ online == null ? 'Проверка' : online ? 'В сети' : 'Недоступен' }}</span>
            </div>
            <dl>
              <div><dt>VPNPanel</dt><dd>{{ node?.version || '-' }}</dd></div>
              <div>
                <dt>Xray</dt>
                <dd class="xray-control">
                  <ToggleSwitch v-if="node?.provider_quota?.managed && node.xray_enabled !== undefined"
                    :model-value="node.xray_enabled" :disabled="!online || switching" aria-label="Включить Xray"
                    @update:model-value="setXray" />
                  {{ node && online ? xrayStates[node.xray_state] || 'Нет данных' : '-' }}
                </dd>
              </div>
              <div><dt>Время работы панели</dt><dd>{{ uptime }}</dd></div>
              <div><dt>Хранилище панели</dt><dd>{{ node?.disk_total ? ((node.disk_total - node.disk_free) / 1024 ** 3).toFixed(1) + ' / ' + (node.disk_total / 1024 ** 3).toFixed(1) + ' ГиБ' : '-' }}</dd></div>
              <div><dt>Логические ЦП</dt><dd>{{ node?.cores ?? '-' }}</dd></div>
              <div><dt>Активные пользователи</dt><dd>{{ activeUsers.length }} / {{ configUsers.length }}</dd></div>
            </dl>
            <dl v-if="node?.interfaces?.length" class="interface-list" aria-label="IP-адреса интерфейсов">
              <div v-for="iface in node.interfaces" :key="iface.name">
                <dt>{{ iface.name }}</dt>
                <dd v-for="address in iface.addresses" :key="address"><code>{{ address }}</code></dd>
              </div>
            </dl>
          </section>
          <ProviderQuota v-if="node?.provider_quota" :key="selectedNode" :quota="node.provider_quota" :online="!!online" :save="saveQuota" />
          <NodeMetrics :samples="samplesHistory" :online="online" :memory-total="node?.memory_total ?? 0" />
          <UsageHistory class="panel traffic" :nodes="trafficNodes" />
        </template>
        <ConfigEditor v-if="loaded && (tab === 'configs' || tab === 'clients')"
          ref="editor" :key="tab === 'clients' ? 'clients' : 'xray-' + selectedNode"
          :client="tab === 'clients'" :node="tab === 'clients' ? 'local' : selectedNode"
          :templates="templates" :users="clientUsers" :runtime="node?.xray_state"
          :runtime-error="tab === 'configs' ? runtimeError : ''" :refresh="() => run(refresh)" />
        <template v-if="tab === 'users'">
          <FormDialog v-if="addingUser" title="Добавить пользователя" :busy="busy" @close="closeAddUser">
            <form class="dialog-fields" @submit.prevent="addUser">
              <label>Имя<InputText v-model="userName" maxlength="120" required :disabled="busy" /></label>
              <SubIdField v-model="newSubID" :disabled="busy" />
              <label>Квота в месяц, ГиБ<InputNumber v-model="newLimit" locale="ru-RU" :use-grouping="false" :max-fraction-digits="12" :min="0" :max="Number.MAX_SAFE_INTEGER / 1024 ** 3" placeholder="Без лимита" :disabled="busy" /></label>
              <ExpiryField v-model="newExpiry" :disabled="busy" />
              <div class="dialog-actions"><Button type="submit" class="primary" :disabled="busy || !userName.trim()"><Plus :size="16" />Добавить</Button></div>
            </form>
          </FormDialog>
          <div class="search-actions">
            <label class="user-search"><span class="sr-only">Поиск пользователей</span><InputText v-model="userSearch" type="search" placeholder="Поиск по имени или Sub ID" /></label>
            <Button class="icon-button" aria-label="Добавить пользователя" title="Добавить пользователя" :disabled="busy" @click="addingUser = true"><Plus :size="16" /></Button>
            <Button class="icon-button" :title="sortLabel" :aria-label="sortLabel" @click="userSort = userSort === 'name' ? 'days' : 'name'">
              <CaseSensitive v-if="userSort === 'name'" :size="18" /><CalendarDays v-else :size="16" />
            </Button>
            <Button class="icon-button" :aria-label="directionLabel" :title="directionLabel" @click="sortDescending = !sortDescending">
              <ArrowDown v-if="sortDescending" :size="16" /><ArrowUp v-else :size="16" />
            </Button>
            <span class="subtle">{{ visibleUsers.size }} / {{ users.length }}</span>
          </div>
          <section class="panel users-panel">
            <div v-if="!visibleUsers.size" class="empty"><Users :size="32" /><h2>{{ users.length ? 'Ничего не найдено' : 'Пока никого нет' }}</h2></div>
            <details v-for="u in sortedUsers" v-show="visibleUsers.has(u.id)" :key="u.id" name="users" class="user-entry" @toggle="userToggle(u.id, $event)">
              <summary class="user-summary">
                <ChevronRight :size="16" />
                <span class="user-identity">
                  <strong>{{ u.name }}</strong>
                  <small>{{ u.created_at ? 'Создан ' + userDate.format(u.created_at * 1000) : 'Дата создания неизвестна' }}<template v-if="u.device_count || u.unknown_client_count">, {{ u.device_count }} HWID<template v-if="u.unknown_client_count"> + {{ u.unknown_client_count }} без HWID</template></template></small>
                </span>
                <span class="subtle user-time-left">{{ timeLeft(u) }}</span>
                <span class="user-traffic">
                  <span v-if="u.limited_used_bytes != null" class="subtle">
                    {{ trafficSize(u.limited_used_bytes) }} расход, {{ u.limited_bytes ? trafficSize(Math.max(0, u.limited_bytes - u.limited_used_bytes)) + ' остаток' : 'Без лимита' }}
                  </span>
                  <span v-else class="subtle">Нет данных, {{ u.limited_bytes ? trafficSize(u.limited_bytes) + ' лимит' : 'Без лимита' }}</span>
                  <span class="traffic-meter" :class="{ 'traffic-meter-unknown': u.limited_used_bytes == null || !u.limited_bytes }"
                    role="meter" aria-label="Расход лимита LIMITED" aria-valuemin="0" :aria-valuemax="u.limited_bytes"
                    :aria-valuenow="u.limited_used_bytes == null ? undefined : Math.min(u.limited_used_bytes, u.limited_bytes)"
                    :aria-valuetext="u.limited_used_bytes == null ? 'Нет данных' : undefined">
                    <span v-if="u.limited_used_bytes != null && u.limited_bytes" :style="{ width: Math.min(100, 100 * u.limited_used_bytes / u.limited_bytes) + '%' }" />
                  </span>
                </span>
                <span class="user-header-actions">
                  <span class="user-state">{{ !u.enabled ? 'Отключён' : isExpired(u) ? 'Срок истёк' : 'Активен' }}</span>
                  <ToggleSwitch :model-value="u.enabled" :aria-label="'Доступ пользователя ' + u.name"
                    :disabled="busy" @click.stop @keydown.stop @update:model-value="toggle(u)" />
                </span>
              </summary>
              <UserFields v-if="openUsers.has(u.id) || editedUsers.has(u.id)" @dirty="markEdited(u.id, $event)"
                :name="u.name" :sub-id="u.sub_id" :expires-at="u.expires_at" :limited-bytes="u.limited_bytes" :main="u.uuid" :limited="u.limited_uuid" :busy="busy" @save="saveUser(u, $event)" @reset="resetUserUUIDs(u, $event)">
                <Button class="secondary" type="button" title="Сбросить оба UUID" aria-label="Сбросить оба UUID" :disabled="busy" @click="resetUserUUIDs(u)">
                  <RotateCcw :size="16" /><span class="action-text">Сбросить оба UUID</span>
                </Button>
                <Button class="icon-button user-delete" type="button" title="Удалить пользователя" :aria-label="'Удалить пользователя ' + u.name"
                  :disabled="busy" @click="deleteUser(u)"><Trash2 :size="16" /></Button>
              </UserFields>
              <UserActivity :nodes="trafficNodes" v-if="openUsers.has(u.id)" :user="u.id" :name="u.name" :limit="u.limited_bytes" />
            </details>
          </section>
        </template>
      </div>
</template>

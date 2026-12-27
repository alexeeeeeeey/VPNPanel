<script setup lang="ts">
import { useConfirmation } from './confirm'
import Button from 'primevue/button'
import ToggleSwitch from 'primevue/toggleswitch'
import Select from 'primevue/select'
import Notice from './Notice.vue'
import { computed, defineAsyncComponent, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ArrowDownToLine, Server, RefreshCw } from 'lucide-vue-next'
import { formatBytes } from './traffic'
import type { User } from './UserList.vue'
import { useDraftGuard } from './drafts'
import { useRoute } from 'vue-router'
import { api } from './api'
import NodeMetrics from './NodeMetrics.vue'
import ProviderQuota from './ProviderQuota.vue'
import { xrayStates, type ProviderQuota as Quota, type QuotaSettings } from './providerQuota'
import UsageHistory from './UsageHistory.vue'
const UserList = defineAsyncComponent(() => import('./UserList.vue'))
const Settings = defineAsyncComponent(() => import('./Settings.vue'))
const ConfigEditor = defineAsyncComponent(() => import('./ConfigEditor.vue'))
const Servers = defineAsyncComponent(() => import('./Servers.vue'))
const NodeLogs = defineAsyncComponent(() => import('./NodeLogs.vue'))

type Template = { id: string; name: string; kind: 'client' | 'server'; body: string }
const ask = useConfirmation()
const users = ref<User[]>([]), templates = ref<Template[]>([])
const configUsers = ref<User[]>([])
const role = ref('')
const readOnly = computed(() => role.value === 'worker' || role.value === 'transferring')
const nodes = ref(['local'])
const inventoryItems = ref<{ id: string; name: string; url: string; managed: boolean; update_pending: boolean }[]>([])
const leaderPublic = ref('')
const connection = ref('')
const selfNode = ref({ id: '', name: 'Этот узел', url: '' })
const trafficNodes = computed(() => [selfNode.value, ...inventoryItems.value].filter(node => node.id))
const selectedNode = ref(localStorage.getItem('vpnpanel.node') || 'local')
const inventoryError = ref('')
let inventoryGeneration = 0
const nodeStates = ref<Record<string, { online: boolean; status?: NodeStatus; history: MetricSample[] }>>({})
const now = ref(Date.now())
const isExpired = (user: User) => user.expires_at > 0 && user.expires_at * 1000 <= now.value
const route = useRoute()
const tab = computed(() => route.name as 'overview' | 'logs' | 'configs' | 'clients' | 'users' | 'servers' | 'settings')
type NodeStatus = { provider_quota?: Quota; xray_state: string; xray_error?: string; xray_enabled?: boolean; node_id: string; node_name: string; hostname: string; interfaces: { name: string; addresses: string[] }[]; disk_free: number; disk_total: number; sampled_at: number; rx: number | null; tx: number | null; cores: number; version: string; uptime: number; cpu: number | null; memory: number | null; memory_total: number }
const node = computed(() => nodeStates.value[selectedNode.value]?.status)
const editor = ref<InstanceType<typeof ConfigEditor>>()
const loaded = ref(false)
const stateError = ref('')
const needsState = computed(() => ['users', 'clients', 'overview'].includes(tab.value))
const removed = computed(() => !!role.value && !nodes.value.includes(selectedNode.value))
function checkSelection() {
  if (!removed.value) return
  if (tab.value === 'configs' && (editor.value?.dirty || editor.value?.busy)) return
  setSelectedNode('local')
}
watch(() => editor.value?.dirty || editor.value?.busy, checkSelection)
useDraftGuard()
watch(tab, () => {
  checkSelection()
  if (needsState.value && !readOnly.value && !busy.value) void run(refresh)
})
function nodeLabel(id: string) {
  return id === 'local' ? selfNode.value.name : inventoryItems.value.find(item => item.id === id)?.name || id
}
const serverOptions = computed(() => nodes.value.map(value => ({ value, label: nodeLabel(value) })))
const online = computed(() => nodeStates.value[selectedNode.value]?.online)
const checkingUpdate = ref(false)
type UpdateStatus = { current: string; latest: string; available: boolean; installable: boolean; updating: boolean; error: string; last_checked: number }
const updates = ref<Record<string, UpdateStatus>>({})
const leaderUpdate = computed(() => updates.value.local)
const startingUpdate = ref(false)
const updateBusy = computed(() => checkingUpdate.value || startingUpdate.value || leaderUpdate.value?.updating)
const pending = computed(() => new Set(inventoryItems.value.filter(item => item.update_pending).map(item => item.id)))
const updateTarget = computed(() => {
  const local = leaderUpdate.value
  if (!local) return ''
  if (local.available || local.updating) return local.latest
  // A node that joined after the last rollout can be aligned without restarting the leader.
  const release = /^v\d+\.\d+\.\d+$/
  if (!release.test(local.current)) return ''
  const behind = inventoryItems.value.some(item => {
    const version = nodeStates.value[item.id]?.status?.version
    return !item.update_pending && version && release.test(version) && version.localeCompare(local.current, 'en', { numeric: true }) < 0
  })
  return behind ? local.current : ''
})
function updateLabel(id: string) {
  const status = updates.value[id]
  if (status?.updating) return 'Обновляется'
  if (!pending.value.has(id) || (status && status.current === leaderUpdate.value?.current)) return ''
  if (status && !status.installable) return 'Обновить вручную'
  if (status?.error) return 'Сбой обновления'
  return 'В очереди'
}
async function checkUpdate() {
  if (updateBusy.value || role.value !== 'leader') return
  checkingUpdate.value = true
  error.value = ''
  notice.value = ''
  try {
    const update = await api<UpdateStatus>('/update')
    updates.value.local = update
    notice.value = update.available ? 'Доступна версия ' + update.latest : update.latest ? 'На головной панели актуальная версия' : 'Опубликованных релизов пока нет'
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : 'Не удалось проверить обновления'
  } finally {
    checkingUpdate.value = false
  }
}
async function installUpdate() {
  const version = updateTarget.value
  if (!version || updateBusy.value || role.value !== 'leader') return
  const align = version === leaderUpdate.value?.current
  const scope = align ? 'отстающие узлы' : nodes.value.length > 1 ? 'головную панель и все подключённые узлы' : 'головную панель'
  const warning = nodes.value.length > 1 ? ' Узлы без связи получат обновление при синхронизации.' : ''
  if (!await ask('Обновить ' + scope + ' до ' + version + '? При перезапуске прервутся VPN-соединения.' + warning, 'Обновить')) return
  if (role.value !== 'leader' || selectedNode.value !== 'local' || updateBusy.value) return
  startingUpdate.value = true
  try {
    error.value = ''
    notice.value = ''
    updates.value.local = await api<UpdateStatus>('/update', 'POST', { version })
    notice.value = align ? 'Узлы получат обновление при синхронизации'
      : nodes.value.length > 1 ? 'После перезапуска головной панели обновятся остальные узлы' : 'Головная панель обновляется'
    await refreshInventory()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : 'Не удалось запустить обновление'
  } finally {
    startingUpdate.value = false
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
      if (id === selectedNode.value && status.xray_error === undefined && (tab.value === 'configs' || tab.value === 'overview')) {
        // Older nodes only include startup errors in the runtime response.
        const runtime = await api<{ error?: string }>('/runtime', 'GET', undefined, id).catch(() => undefined)
        status.xray_error = runtime?.error
      }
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
        const beforeUpdate = updates.value[id]
        const state = await api<UpdateStatus>('/update-status', 'GET', undefined, id)
        if (updates.value[id] !== beforeUpdate) return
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
      if (!busy.value && !readOnly.value && needsState.value) await refresh()
    } catch { /* Keep the last received state while the panel is unreachable. */ }
  }
  if (!disposed) metricsTimer = setTimeout(pollStatus, 4000)
}
const uptime = computed(() => {
  const seconds = node.value?.uptime
  if (seconds == null) return '-'
  return seconds < 60 ? seconds + ' с' : Math.floor(seconds / 3600) + ' ч ' + Math.floor(seconds % 3600 / 60) + ' мин'
})
const error = ref(''), notice = ref(''), busy = ref(false)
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
  let state: State
  try {
    state = await api<State>('/state')
  } catch (cause) {
    if (request === generation) stateError.value = loaded.value ? 'Данные могли устареть' : 'Не удалось загрузить данные'
    if (needsState.value) throw cause
    return
  }
  if (request !== generation || disposed) return
  stateError.value = ''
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
function setSelectedNode(id: string) {
  selectedNode.value = id
  localStorage.setItem('vpnpanel.node', id)
  configUsers.value = []
}
async function selectNode(id: string, force = false) {
  if (busy.value || (!force && id === selectedNode.value) || await editor.value?.canLeave() === false) return
  if (!nodes.value.includes(id)) return
  setSelectedNode(id)
  if (needsState.value && !readOnly.value && role.value) await run(refresh)
}
async function refreshInventory() {
  const request = ++inventoryGeneration
  try {
    const inventory = await api<{ role: string; leader_public: string; connection: string; nodes: string[]; items: typeof inventoryItems.value; self: typeof selfNode.value; error: string }>('/nodes')
    if (request !== inventoryGeneration || disposed) return
    role.value = inventory.role
    leaderPublic.value = inventory.leader_public
    connection.value = inventory.connection
    nodes.value = inventory.nodes
    checkSelection()
    inventoryItems.value = inventory.items ?? []
    selfNode.value = inventory.self
    inventoryError.value = inventory.error
  } catch {
    if (request !== inventoryGeneration || disposed) return
    inventoryError.value = 'Не удалось загрузить список серверов'
  }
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

      <div v-if="!role" class="panel empty" role="status">
        {{ inventoryError || 'Загрузка панели…' }}
        <Button v-if="inventoryError" class="secondary" @click="refreshInventory">Повторить</Button>
      </div>
      <div v-else-if="readOnly" class="content readonly-node">
        <h1>{{ selfNode.name }}</h1>
        <p role="status">{{ role === 'worker' ? 'Обычный узел. Управление доступно на головном сервере.' : 'Идёт передача управления. Изменения временно заблокированы.' }}</p>
        <NodeLogs v-if="tab === 'logs'" node="local" />
        <RouterLink v-else class="text-link" to="/logs">Открыть логи узла</RouterLink>
      </div>
      <div v-else class="content">
        <header class="page-header">
          <h1>{{ { overview: 'Обзор', logs: 'Логи', configs: 'Конфиг Xray', clients: 'Конфиги клиентов', settings: 'Настройки', users: 'Пользователи', servers: 'Серверы' }[tab] }}</h1>
          <Select v-if="tab === 'logs'" class="config-server" :model-value="selectedNode" :options="serverOptions"
            option-label="label" option-value="value" aria-label="Сервер Xray" :disabled="busy" checkmark
            :filter="nodes.length > 8" filter-placeholder="Поиск сервера" @update:model-value="selectNode" />
          <div v-if="tab === 'overview' && role === 'leader' && selectedNode === 'local'" class="update-actions">
            <Button v-if="updateTarget" class="secondary" :aria-busy="startingUpdate || leaderUpdate?.updating"
              :disabled="!online || updateBusy || (!leaderUpdate?.installable && updateTarget !== leaderUpdate?.current)"
              :title="leaderUpdate?.installable ? '' : 'Установка доступна на Linux'" @click="installUpdate">
              <ArrowDownToLine :size="16" />{{ startingUpdate || leaderUpdate?.updating ? 'Обновляем…' : (nodes.length > 1 ? 'Обновить узлы до ' : 'Обновить до ') + updateTarget }}
            </Button>
            <Button class="secondary check-update" title="Проверить обновления" aria-label="Проверить обновления"
              :aria-busy="checkingUpdate" :disabled="!online || updateBusy" @click="checkUpdate">
              <RefreshCw :size="16" /><span>Проверить обновления</span>
            </Button>
          </div>
        </header>
        <section v-if="tab === 'overview' || tab === 'configs'" class="panel card node-picker" aria-label="Выбор сервера">
          <h2>Серверы</h2>

          <div class="node-options">
            <button v-for="id in nodes" :key="id" type="button" class="node-option"
              :aria-pressed="id === selectedNode" :disabled="busy || checkingUpdate" @click="selectNode(id)">
              <Server :size="18" />
              <span class="node-label">
                <strong>{{ nodeLabel(id) }}</strong>
                <small v-if="tab === 'overview' && updateLabel(id)" :title="updates[id]?.error || updateLabel(id)"
                  :class="{ failed: !!updates[id]?.error }">{{ updateLabel(id) }}</small>
                <small v-else>{{ nodeStates[id]?.status?.hostname || '-' }}</small>
              </span>
              <span class="node-mini" :class="{ 'is-online': nodeStates[id]?.online, 'is-offline': nodeStates[id]?.online === false }">
                <i />{{ nodeStates[id]?.online == null ? 'Проверка' : nodeStates[id]?.online ? 'В сети' : 'Нет связи' }}
              </span>
            </button>
          </div>
        </section>
        <p v-if="inventoryError" role="alert" class="failed">{{ inventoryError }}</p>
        <div v-if="stateError && needsState" class="load-error" role="alert">
          {{ stateError }}<Button class="secondary" :disabled="busy" @click="run(refresh)">Повторить</Button>
        </div>
        <p v-else-if="!loaded && needsState && tab !== 'overview'" role="status">Загрузка…</p>
        <Notice v-if="!stateError" :text="error" error /><Notice :text="notice" />
        <NodeLogs v-if="tab === 'logs'" :key="selectedNode" :node="selectedNode" />
        <Settings v-if="tab === 'settings'" :role="role" :leader-public="leaderPublic" :connection="connection" :self="selfNode" :refresh="refreshInventory" />
        <Servers v-if="tab === 'servers'" :role="role" :servers="inventoryItems" :states="nodeStates" @changed="refreshInventory" />
        <template v-if="tab === 'overview'">
          <p v-if="updates[selectedNode]?.error" class="failed update-error" role="alert">{{ updates[selectedNode].error }}</p>
          <section class="panel card node-summary">
            <div class="section-header">
              <h2><Server :size="19" /> {{ node?.hostname || nodeLabel(selectedNode) }}</h2>
              <span class="status-pill" :class="{ running: online, error: online === false }"><i />{{ online == null ? 'Проверка' : online ? 'В сети' : 'Недоступен' }}</span>
            </div>
            <dl v-if="node || online !== false">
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
              <div><dt>Хранилище панели</dt><dd>{{ node?.disk_total ? formatBytes(node.disk_total - node.disk_free) + ' / ' + formatBytes(node.disk_total) : '-' }}</dd></div>
              <div><dt>Логические ЦП</dt><dd>{{ node?.cores ?? '-' }}</dd></div>
              <div><dt>Активные пользователи</dt><dd>{{ online && loaded ? activeUsers.length + ' / ' + configUsers.length : '-' }}</dd></div>
            </dl>
            <p v-if="online && node?.xray_error" class="failed runtime-error" role="alert">{{ node.xray_error }}</p>
            <dl v-if="node?.interfaces?.length" class="interface-list" aria-label="IP-адреса интерфейсов">
              <div v-for="iface in node.interfaces" :key="iface.name">
                <dt>{{ iface.name }}</dt>
                <dd v-for="address in iface.addresses" :key="address"><code>{{ address }}</code></dd>
              </div>
            </dl>
          </section>
          <ProviderQuota v-if="node?.provider_quota" :key="selectedNode" :quota="node.provider_quota" :online="!!online" :save="saveQuota" />
          <p v-if="online === false && !node" role="status" class="subtle unavailable">Метрики узла недоступны</p>
          <NodeMetrics v-else :samples="samplesHistory" :online="online" :memory-total="node?.memory_total ?? 0" />
          <UsageHistory class="panel traffic" :nodes="trafficNodes" />
        </template>
        <ConfigEditor v-if="tab === 'configs' || (tab === 'clients' && loaded)"
          ref="editor" :key="tab === 'clients' ? 'clients' : 'xray-' + selectedNode"
          :client="tab === 'clients'" :node="tab === 'clients' ? 'local' : selectedNode"
          :templates="templates" :users="clientUsers" :runtime="node?.xray_state"
          :removed="tab === 'configs' && removed" :managed="node?.provider_quota?.managed"
          :runtime-error="tab === 'configs' && online ? node?.xray_error : ''" :refresh="() => run(refresh)" />
        <UserList v-if="tab === 'users' && loaded" :users="users" :now="now" :nodes="trafficNodes" :refresh="refresh" />
      </div>
</template>

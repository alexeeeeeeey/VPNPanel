<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useEventListener } from '@vueuse/core'
import { ArrowDown, ArrowUp, ChevronRight, Gauge, Link2, Plus, Trash2, Users } from 'lucide-vue-next'
import Button from 'primevue/button'
import UserQuota from './UserQuota.vue'
import NameInput from './NameInput.vue'
import { nameTooLong } from './validation'
import Select from 'primevue/select'
import ToggleSwitch from 'primevue/toggleswitch'
import { api } from './api'
import { useConfirmation } from './confirm'
import { useDraft } from './drafts'
import { useNotify } from './notices'
import { formatBytes } from './traffic'
import { isLocalSubscription, subscriptionBase, type SubscriptionState } from './subscription'
import FormDialog from './FormDialog.vue'
import SearchField from './SearchField.vue'
import SubIdField from './SubIdField.vue'
import ExpiryField from './ExpiryField.vue'
import UserFields from './UserFields.vue'
import UserActivity from './UserActivity.vue'

export type User = {
  id: string
  name: string
  uuid: string
  limited_uuid: string
  enabled: boolean
  sub_id: string
  expires_at: number
  created_at: number
  limited_bytes: number
  limited_used_bytes: number | null
  last_seen_at: number
}

const props = defineProps<{ users: User[]; now: number; nodes: { id: string; name: string }[]; refresh: () => Promise<void> }>()
const ask = useConfirmation()
const notify = useNotify()
const busy = ref(false)
const addingUser = ref(false)
const userName = ref('')
const newLimit = ref(0)
const newSubID = ref('')
const newExpiry = ref(0)
const error = ref('')
useDraft(() => addingUser.value && !!(userName.value || newSubID.value || newExpiry.value || newLimit.value))
const openUser = ref('')
const editedUsers = ref(new Set<string>())
function markEdited(id: string, dirty: boolean) {
  if (dirty) editedUsers.value.add(id)
  else editedUsers.value.delete(id)
}
const search = ref('')
const filter = ref('all')
type SortKey = 'name' | 'expires_at' | 'limited_used_bytes' | 'last_seen_at' | 'created_at'
const sort = ref<SortKey>('expires_at')
const descending = ref(false)
const sortOptions: { label: string; value: SortKey }[] = [
  { label: 'По имени', value: 'name' },
  { label: 'По сроку', value: 'expires_at' },
  { label: 'По расходу', value: 'limited_used_bytes' },
  { label: 'По активности', value: 'last_seen_at' },
  { label: 'По созданию', value: 'created_at' },
]
const nameOrder = new Intl.Collator('ru', { numeric: true, sensitivity: 'base' })
const date = new Intl.DateTimeFormat('ru-RU', { dateStyle: 'short', timeStyle: 'short', hourCycle: 'h23' })
const expired = (u: User) => u.expires_at > 0 && u.expires_at * 1000 <= props.now
const active = (u: User) => u.enabled && !expired(u)
const exhausted = (u: User) => u.limited_bytes > 0 && (u.limited_used_bytes ?? 0) >= u.limited_bytes

const linkBase = ref('')
const localLink = computed(() => isLocalSubscription(linkBase.value))
const linkError = ref(false)
const loadingLink = ref(false)
const manualLink = ref('')
async function loadSubscription() {
  if (loadingLink.value) return
  loadingLink.value = true
  try {
    linkBase.value = subscriptionBase(await api<SubscriptionState>('/subscription'), location.hostname)
    linkError.value = false
  } catch {
    linkBase.value = ''
    linkError.value = true
  } finally { loadingLink.value = false }
}
onMounted(loadSubscription)
useEventListener(window, 'focus', loadSubscription)

function linkLabel(user: User) {
  if (!user.enabled) return 'Пользователь отключён'
  if (expired(user)) return 'Срок доступа истёк'
  if (loadingLink.value) return 'Проверка выдачи подписок'
  if (!linkBase.value) return linkError.value ? 'Настройки подписок недоступны' : 'Выдача подписок выключена'
  return localLink.value ? 'Копировать локальную ссылку подписки' : 'Копировать ссылку подписки'
}
async function copySubscription(user: User) {
  if (!active(user) || !linkBase.value || loadingLink.value) return
  const link = linkBase.value + '/' + user.sub_id
  if (localLink.value && !await ask('Эта ссылка работает только на сервере подписок. Скопировать локальную ссылку?', 'Скопировать')) return
  try {
    await navigator.clipboard.writeText(link)
    notify('Ссылка подписки скопирована')
  } catch {
    manualLink.value = link
  }
}

const filters = [
  { value: 'all', label: 'Все', matches: () => true },
  { value: 'active', label: 'Активны', matches: active },
  { value: 'disabled', label: 'Отключены', matches: (u: User) => !u.enabled },
  { value: 'expired', label: 'Срок истёк', matches: expired },
  { value: 'exhausted', label: 'Квота исчерпана', matches: exhausted },
]
const matching = computed(() => {
  const query = search.value.trim().toLowerCase()
  if (!query) return props.users
  return props.users.filter(u => [u.name, u.sub_id, u.uuid, u.limited_uuid].some(value => value.toLowerCase().includes(query)))
})
const groups = computed(() => filters.map(f => ({ ...f, users: matching.value.filter(f.matches) })))
const visible = computed(() => new Set(groups.value.find(f => f.value === filter.value)?.users.map(u => u.id)))
const sortedUsers = computed(() => {
  const direction = descending.value ? -1 : 1
  const key = sort.value
  const missing = (n: number | null | undefined) => n == null || (key !== 'limited_used_bytes' && !n)
  return props.users.filter(u => visible.value.has(u.id) || editedUsers.value.has(u.id) || openUser.value === u.id).sort((a, b) => {
    if (key !== 'name') {
      const first = a[key], second = b[key]
      if (missing(first) !== missing(second)) return missing(first) ? 1 : -1
      if (first != null && second != null && first !== second) return direction * (first - second)
    }
    return direction * (nameOrder.compare(a.name, b.name) || a.id.localeCompare(b.id))
  })
})
const directionLabel = computed(() => descending.value ? 'Сортировать по возрастанию' : 'Сортировать по убыванию')
function timeLeft(user: User) {
  if (!user.expires_at) return 'Без срока'
  if (expired(user)) return new Date(user.expires_at * 1000).toLocaleDateString('ru-RU', { day: '2-digit', month: '2-digit', year: '2-digit' })
  const hours = (user.expires_at * 1000 - props.now) / 3600000
  return hours < 24 ? Math.ceil(hours) + ' ч' : Math.ceil(hours / 24) + ' дн.'
}

function resetFilters() {
  filter.value = 'all'
  search.value = ''
}
function closeAddUser() {
  addingUser.value = false
  userName.value = ''
  newSubID.value = ''
  newExpiry.value = 0
  newLimit.value = 0
  error.value = ''
}

async function change(request: () => Promise<unknown>, message: string, onSaved?: () => void) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await request()
    onSaved?.()
    notify(message)
    await props.refresh().catch(() => notify('Изменения сохранены. Не удалось обновить список', true))
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : 'Не удалось сохранить изменения'
    if (!addingUser.value) notify(error.value, true)
  } finally { busy.value = false }
}
function addUser() {
  if (nameTooLong(userName.value)) return
  const fields = { name: userName.value.trim(), sub_id: newSubID.value, expires_at: newExpiry.value, limited_bytes: newLimit.value }
  return change(() => api('/users', 'POST', fields), 'Пользователь добавлен', () => {
    closeAddUser()
    resetFilters()
  })
}
function saveUser(user: User, changes: object) {
  return change(() => api('/users/' + user.id, 'PATCH', changes), 'Пользователь обновлён')
}
async function replaceKey(u: User, key: 'MAIN' | 'LIMITED') {
  if (await ask('Заменить UUID ' + key + ' у пользователя «' + u.name + '»? Старый ключ перестанет работать.', 'Заменить')) {
    await saveUser(u, key === 'MAIN' ? { reset_main: true } : { reset_limited: true })
  }
}
async function resetUsage(u: User) {
  const message = 'Сбросить расход LIMITED за текущий месяц у «' + u.name + '»? Квота, UUID и история сохранятся. Данные, полученные от узлов позже, войдут в новый расход.'
  if (await ask(message, 'Сбросить расход')) {
    await change(() => api('/users/' + u.id + '/reset-limited', 'POST'), 'Расход LIMITED сброшен')
  }
}
async function deleteUser(u: User) {
  if (await ask('Удалить пользователя «' + u.name + '»? Его ссылка подписки перестанет работать.', 'Удалить')) {
    await change(() => api('/users/' + u.id, 'DELETE'), 'Пользователь удалён')
  }
}
</script>

<template>
  <FormDialog v-if="manualLink" title="Ссылка подписки" @close="manualLink = ''">
    <label>Скопируйте ссылку вручную
      <input readonly autofocus :value="manualLink" @focus="($event.target as HTMLInputElement).select()" />
    </label>
  </FormDialog>
  <FormDialog v-if="addingUser" title="Добавить пользователя" :busy="busy" @close="closeAddUser">
    <form class="dialog-fields" @submit.prevent="addUser">
      <label>Имя<NameInput autofocus v-model="userName" :disabled="busy" /></label>
      <SubIdField v-model="newSubID" :disabled="busy" />
      <UserQuota v-model="newLimit" :disabled="busy" />
      <ExpiryField v-model="newExpiry" :disabled="busy" />
      <span v-if="error" role="alert" class="failed">{{ error }}</span>
      <div class="dialog-actions"><Button type="submit" class="primary" :disabled="busy || !userName.trim() || nameTooLong(userName)"><Plus :size="16" />Добавить</Button></div>
    </form>
  </FormDialog>
  <div class="user-toolbar">
    <SearchField v-model="search" label="Поиск пользователей" placeholder="Имя, Sub ID или UUID" />
    <Select v-model="sort" aria-label="Сортировка" :options="sortOptions" option-label="label" option-value="value" />
    <Button class="icon-button" :title="directionLabel" :aria-label="directionLabel" @click="descending = !descending">
      <ArrowDown v-if="descending" :size="16" /><ArrowUp v-else :size="16" />
    </Button>
    <Button class="primary" aria-label="Добавить пользователя" :disabled="busy" @click="error = ''; addingUser = true"><Plus :size="16" />Добавить</Button>
  </div>
  <div v-if="users.length" class="user-filters" role="group" aria-label="Состояние пользователя">
    <button v-for="group in groups" :key="group.value" type="button" :aria-pressed="filter === group.value" @click="filter = group.value">
      {{ group.label }} <span>{{ group.users.length }}</span>
    </button>
  </div>
  <section class="panel users-panel" aria-label="Список пользователей" :aria-busy="busy">
    <div v-if="users.length && localLink" class="link-status subtle" role="status">
      Ссылки работают только на сервере подписок. Укажите публичный URL в <RouterLink class="text-link" to="/settings">настройках</RouterLink>.
    </div>
    <div v-else-if="users.length && !linkBase && (!loadingLink || linkError)" class="link-status subtle" role="status">
      <template v-if="linkError">
        Не удалось загрузить настройки подписок.
        <button class="text-link" type="button" :disabled="loadingLink" @click="loadSubscription">Повторить</button>
      </template>
      <template v-else>
        Выдача подписок выключена. <RouterLink class="text-link" to="/settings">Настройки</RouterLink>
      </template>
    </div>
    <div v-if="!visible.size" class="empty" role="status">
      <Users :size="28" /><h2>{{ users.length ? 'Ничего не найдено' : 'Пока нет пользователей' }}</h2>
      <button v-if="users.length" class="text-link" type="button" @click="resetFilters">Сбросить фильтры</button>
    </div>
    <div v-else class="user-columns" aria-hidden="true">
      <span>Пользователь</span><span>Срок</span><span>Расход LIMITED</span><span>Доступ</span><span>Ссылка</span>
    </div>
    <details v-for="u in sortedUsers" v-show="visible.has(u.id)" :key="u.id" class="user-entry" :open="openUser === u.id">
      <summary class="user-summary" @click.prevent="openUser = openUser === u.id ? '' : u.id">
        <ChevronRight :size="16" />
        <span class="user-identity">
          <strong :title="u.name">{{ u.name }}</strong>
        </span>
        <span class="user-time-left" :class="{ failed: expired(u) }" :title="u.expires_at ? date.format(u.expires_at * 1000) : ''">{{ timeLeft(u) }}</span>
        <span class="user-traffic" :class="{ exhausted: exhausted(u) }">
          <span class="usage-value">
            <span>{{ u.limited_used_bytes == null ? 'Нет данных' : formatBytes(u.limited_used_bytes) }}</span>
            <span>{{ u.limited_bytes ? (u.limited_used_bytes == null ? 'Лимит ' : 'из ') + formatBytes(u.limited_bytes) : 'Без лимита' }}</span>
          </span>
          <span v-if="u.limited_bytes && u.limited_used_bytes != null" class="traffic-meter" role="meter" aria-label="Расход лимита LIMITED"
            :aria-valuemin="0" :aria-valuemax="u.limited_bytes" :aria-valuenow="Math.min(u.limited_used_bytes, u.limited_bytes)"
            :aria-valuetext="formatBytes(u.limited_used_bytes) + ' из ' + formatBytes(u.limited_bytes)">
            <span :style="{ width: Math.min(100, 100 * u.limited_used_bytes / u.limited_bytes) + '%' }" />
          </span>
        </span>
        <span class="user-header-actions">
          <span class="user-state" :class="{ 'is-active': active(u) }">{{ !u.enabled ? 'Отключён' : expired(u) ? 'Срок истёк' : 'Активен' }}</span>
          <ToggleSwitch :model-value="u.enabled" :aria-label="'Доступ пользователя ' + u.name"
            :disabled="busy" @click.stop @keydown.stop @update:model-value="saveUser(u, { enabled: $event })" />
        </span>
        <Button type="button" class="icon-button user-link" :aria-label="linkLabel(u) + ', ' + u.name"
          :title="linkLabel(u)" :disabled="busy || loadingLink || !active(u) || !linkBase"
          @keydown.stop @click.stop.prevent="copySubscription(u)"><Link2 :size="17" /></Button>
      </summary>
      <UserFields v-if="openUser === u.id || editedUsers.has(u.id)" :name="u.name" :sub-id="u.sub_id" :expires-at="u.expires_at"
        :limited-bytes="u.limited_bytes" :main="u.uuid" :limited="u.limited_uuid" :busy="busy"
        @dirty="markEdited(u.id, $event)" @save="saveUser(u, $event)" @reset="replaceKey(u, $event)">
        <template #info><span v-if="u.created_at" class="subtle">Создан {{ date.format(u.created_at * 1000) }}</span></template>
        <template #usage>
          <span v-if="u.limited_bytes && u.limited_used_bytes != null" :class="{ failed: exhausted(u) }">{{ exhausted(u) ? 'Квота исчерпана' : 'Осталось ' + formatBytes(u.limited_bytes - u.limited_used_bytes) }}</span>
          <span v-else>{{ u.limited_used_bytes == null ? 'Нет данных' : 'Расход ' + formatBytes(u.limited_used_bytes) }}</span>
          <Button class="secondary reset-usage" type="button" title="Сбросить расход LIMITED" aria-label="Сбросить расход LIMITED" :disabled="busy || !u.limited_used_bytes" @click="resetUsage(u)">
            <Gauge :size="16" /><span>Сбросить расход</span>
          </Button>
        </template>
        <Button class="icon-button user-delete" type="button" title="Удалить пользователя" :aria-label="'Удалить пользователя ' + u.name" :disabled="busy" @click="deleteUser(u)"><Trash2 :size="16" /></Button>
      </UserFields>
      <UserActivity v-if="openUser === u.id && visible.has(u.id)" :nodes="nodes" :user="u.id" :name="u.name" :limit="u.limited_bytes" :used="u.limited_used_bytes" />
    </details>
  </section>
</template>

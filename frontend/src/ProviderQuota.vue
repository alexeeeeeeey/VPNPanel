<script setup lang="ts">
import { computed, ref } from 'vue'
import { RotateCcw, Settings2 } from 'lucide-vue-next'
import type { ProviderQuota, QuotaSettings } from './providerQuota'

const props = defineProps<{
  quota: ProviderQuota
  online: boolean
  save: (settings: QuotaSettings) => Promise<void>
}>()
const directions = { both: 'RX + TX', rx: 'Входящий (RX)', tx: 'Исходящий (TX)' }
const GB = 1e9
const TB = 1e12
const editing = ref(false)
const busy = ref(false)
const error = ref('')
const unit = ref(GB)
const limit = ref(0)
const used = ref<number | ''>('')
const direction = ref<QuotaSettings['direction']>('both')
const iface = ref('')
const day = ref(0)
const interfaces = computed(() => [...new Set([...(props.quota.interfaces ?? []), iface.value].filter(Boolean))])
const since = computed(() => new Date(props.quota.since * 1000).toLocaleString('ru-RU', {
  timeZone: 'Europe/Moscow', dateStyle: 'short', timeStyle: 'short',
}))
const number = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 3 })
function volume(bytes: number) {
  if (bytes >= TB) return number.format(bytes / TB) + ' ТБ'
  if (bytes >= GB) return number.format(bytes / GB) + ' ГБ'
  return number.format(bytes / 1e6) + ' МБ'
}
function edit() {
  const q = props.quota
  unit.value = q.limit_bytes >= TB ? TB : GB
  limit.value = q.limit_bytes / unit.value
  used.value = ''
  iface.value = q.interface
  direction.value = q.direction
  day.value = q.reset_day
  error.value = ''
  editing.value = true
}
function changeUnit(event: Event) {
  const next = Number((event.target as HTMLSelectElement).value)
  limit.value = limit.value * unit.value / next
  if (used.value !== '') used.value = used.value * unit.value / next
  unit.value = next
}
async function submit() {
  if (!props.online || busy.value) return
  const settings: QuotaSettings = {
    limit_bytes: Math.round(limit.value * unit.value),
    direction: direction.value,
    interface: iface.value,
    reset_day: day.value,
  }
  if (used.value !== '') settings.used_bytes = Math.round(used.value * unit.value)
  busy.value = true
  error.value = ''
  try {
    await props.save(settings)
    editing.value = false
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Не удалось сохранить лимит'
  } finally { busy.value = false }
}
</script>

<template>
  <section class="panel card provider" aria-label="Трафик провайдера">
    <div class="summary">
      <h2>Трафик провайдера</h2>
      <strong>{{ volume(quota.used_bytes) }} / {{ quota.limit_bytes ? volume(quota.limit_bytes) : 'без лимита' }}</strong>
      <button v-if="!editing" type="button" class="icon-button" aria-label="Настроить лимит провайдера" title="Настроить лимит провайдера" :disabled="!online" @click="edit"><Settings2 :size="16" /></button>
    </div>
    <progress v-if="quota.limit_bytes" :max="quota.limit_bytes" :value="quota.used_bytes" aria-label="Расход трафика провайдера" />
    <div class="meta subtle">
      <span>{{ quota.interface || 'Все интерфейсы' }}, {{ directions[quota.direction] }}</span>
      <span v-if="quota.since">С {{ since }} МСК</span>
      <span>{{ quota.reset_day ? 'Сброс ' + quota.reset_day + '-го числа' : 'Ручной сброс' }}</span>
      <span v-if="quota.limit_bytes && !quota.blocked">Осталось {{ volume(Math.max(0, quota.limit_bytes - quota.used_bytes)) }}</span>
    </div>
    <div v-if="!online" class="warning">Узел недоступен. Показан последний замер.</div>
    <div v-if="quota.blocked" class="warning">Лимит исчерпан. {{ quota.managed ? 'Запуск Xray приостановлен.' : 'Панель не управляет внешним Xray.' }}</div>
    <div v-if="quota.error" role="alert" class="warning">{{ quota.error }}</div>
    <form v-if="editing" @submit.prevent="submit">
      <fieldset :disabled="busy || !online">
        <label>Единицы
          <select :value="unit" @change="changeUnit"><option :value="GB">ГБ</option><option :value="TB">ТБ</option></select>
        </label>
        <label>Лимит (0 без лимита)
          <input v-model.number="limit" type="number" step="any" min="0" :max="Number.MAX_SAFE_INTEGER / unit" required>
        </label>
        <label>Задать расход
          <span class="adjust">
            <input v-model.number="used" type="number" step="any" min="0" :max="Number.MAX_SAFE_INTEGER / unit" placeholder="Не менять">
            <button type="button" class="icon-button" aria-label="Обнулить расход при сохранении" title="Обнулить расход при сохранении" @click="used = 0"><RotateCcw :size="16" /></button>
          </span>
        </label>
        <label>Интерфейс
          <select v-model="iface"><option value="">Все интерфейсы</option><option v-for="name in interfaces" :key="name" :value="name">{{ name }}</option></select>
        </label>
        <label>Учитывать
          <select v-model="direction"><option v-for="(label, key) in directions" :key="key" :value="key">{{ label }}</option></select>
        </label>
        <label>Сброс по Москве
          <select v-model="day"><option :value="0">Вручную</option><option v-for="d in 31" :key="d" :value="d">{{ d }}-го числа</option></select>
        </label>
      </fieldset>
      <p>Учитывается весь трафик выбранных интерфейсов, включая трафик вне VPN. Чтобы избежать двойного учёта, выберите внешний интерфейс.</p>
      <p>{{ quota.managed ? 'При достижении лимита панель остановит Xray и возобновит работу, когда расход снова будет ниже лимита.' : 'Внешний Xray панель остановить не сможет.' }}</p>
      <div v-if="error" role="alert" class="warning">{{ error }}</div>
      <div class="actions">
        <button type="button" class="secondary" :disabled="busy" @click="editing = false">Отмена</button>
        <button class="primary" :disabled="busy || !online">Сохранить</button>
      </div>
    </form>
  </section>
</template>

<style scoped>
.provider { margin-bottom: 16px; padding: 16px; font-size: 14px; font-variant-numeric: tabular-nums; }
.summary, .meta, .adjust, .actions { display: flex; align-items: center; gap: 8px; }
.summary, .meta { flex-wrap: wrap; }
.summary h2 { margin: 0 auto 0 0; font-size: 15px; }
.summary strong { font-weight: 600; }
.icon-button { padding: 8px; }
progress { display: block; width: 100%; height: 8px; margin-top: 8px; accent-color: #83aedb; }
.meta { margin-top: 8px; column-gap: 16px; }
.warning { margin-top: 8px; color: var(--error); }
fieldset { display: grid; grid-template-columns: repeat(auto-fit,minmax(min(160px,100%),1fr)); gap: 12px; margin: 16px 0 12px; }
label, input { min-width: 0; }
.adjust { align-items: end; }
.actions { justify-content: flex-end; margin-top: 12px; }
</style>

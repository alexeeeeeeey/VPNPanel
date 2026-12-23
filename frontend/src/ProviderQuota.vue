<script setup lang="ts">
import InputNumber from 'primevue/inputnumber'
import Button from 'primevue/button'
import ProgressBar from 'primevue/progressbar'
import Select from 'primevue/select'
import { computed, ref, watch } from 'vue'
import { RotateCcw, Pencil } from 'lucide-vue-next'
import FormDialog from './FormDialog.vue'
import { useNotify } from './notices'
import type { ProviderQuota, QuotaSettings } from './providerQuota'

const notify = useNotify()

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
watch(() => props.quota.error, message => { if (message) notify(message, true) }, { immediate: true })
const unit = ref(GB)
const limit = ref<number | null>(0)
const used = ref<number | null>(null)
const direction = ref<QuotaSettings['direction']>('both')
const iface = ref('')
const day = ref(0)
const interfaces = computed(() => [...new Set([...(props.quota.interfaces ?? []), iface.value].filter(Boolean))])
const units = [{ label: 'ГБ', value: GB }, { label: 'ТБ', value: TB }]
const interfaceOptions = computed(() => [{ label: 'Все интерфейсы', value: '' }, ...interfaces.value.map(value => ({ label: value, value }))])
const directionOptions = Object.entries(directions).map(([value, label]) => ({ value, label }))
const days = [{ label: 'Вручную', value: 0 }, ...Array.from({ length: 31 }, (_, i) => ({ label: (i + 1) + '-го числа', value: i + 1 }))]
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
  used.value = null
  iface.value = q.interface
  direction.value = q.direction
  day.value = q.reset_day
  editing.value = true
}
function changeUnit(next: number) {
  if (limit.value != null) limit.value = limit.value * unit.value / next
  if (used.value != null) used.value = used.value * unit.value / next
  unit.value = next
}
async function submit() {
  if (!props.online || busy.value || limit.value == null) return
  const settings: QuotaSettings = {
    limit_bytes: Math.round(limit.value * unit.value),
    direction: direction.value,
    interface: iface.value,
    reset_day: day.value,
  }
  if (used.value != null) settings.used_bytes = Math.round(used.value * unit.value)
  busy.value = true
  try {
    await props.save(settings)
    editing.value = false
    notify('Настройки трафика сохранены')
  } catch (e) {
    notify(e instanceof Error ? e.message : 'Не удалось сохранить лимит', true)
  } finally { busy.value = false }
}
</script>

<template>
  <section class="panel card provider" aria-label="Трафик провайдера">
    <div class="summary">
      <h2>Трафик провайдера</h2>
      <strong>{{ volume(quota.used_bytes) }} / {{ quota.limit_bytes ? volume(quota.limit_bytes) : 'без лимита' }}</strong>
      <Button type="button" class="icon-button" aria-label="Редактировать трафик провайдера" title="Редактировать трафик провайдера" :disabled="!online" @click="edit"><Pencil :size="16" /></Button>
    </div>
    <ProgressBar v-if="quota.limit_bytes" :value="Math.min(100, 100 * quota.used_bytes / quota.limit_bytes)" :show-value="false" aria-label="Расход трафика провайдера" />
    <div class="meta subtle">
      <span>{{ quota.interface || 'Все интерфейсы' }}, {{ directions[quota.direction] }}</span>
      <span v-if="quota.since">С {{ since }} МСК</span>
      <span>{{ quota.reset_day ? 'Сброс ' + quota.reset_day + '-го числа' : 'Ручной сброс' }}</span>
      <span v-if="quota.limit_bytes && !quota.blocked">Осталось {{ volume(Math.max(0, quota.limit_bytes - quota.used_bytes)) }}</span>
      <span v-if="!online" class="warning">Узел недоступен</span>
      <span v-if="quota.blocked" class="warning">{{ quota.managed ? 'Лимит исчерпан, Xray приостановлен' : 'Лимит исчерпан, Xray вне управления панели' }}</span>
      <span v-if="quota.error" class="warning" :title="quota.error">Ошибка учёта</span>
    </div>
    <FormDialog v-if="editing" title="Трафик провайдера" :busy="busy" @close="editing = false">
      <form class="dialog-fields" @submit.prevent="submit">
        <div class="adjust">
          <label>Лимит (0 без лимита)
            <InputNumber v-model="limit" locale="ru-RU" :use-grouping="false" :max-fraction-digits="12" :min="0" :max="Number.MAX_SAFE_INTEGER / unit" required :disabled="busy || !online" />
          </label>
          <Select :model-value="unit" aria-label="Единицы трафика" :disabled="busy || !online" :options="units"
            option-label="label" option-value="value" @update:model-value="changeUnit" checkmark />
        </div>
        <div class="adjust">
          <label>Расход, {{ unit === TB ? 'ТБ' : 'ГБ' }}
            <InputNumber v-model="used" locale="ru-RU" :use-grouping="false" :max-fraction-digits="12" :min="0" :max="Number.MAX_SAFE_INTEGER / unit" :placeholder="'Не менять (' + volume(quota.used_bytes) + ')'" :disabled="busy || !online" />
          </label>
          <Button type="button" class="icon-button" aria-label="Обнулить расход при сохранении" title="Обнулить расход при сохранении" :disabled="busy || !online" @click="used = 0"><RotateCcw :size="16" /></Button>
        </div>
        <label>Сетевой интерфейс
          <Select v-model="iface" aria-label="Сетевой интерфейс" :disabled="busy || !online" :options="interfaceOptions" option-label="label" option-value="value" checkmark />
        </label>
        <label>Учитывать трафик
          <Select v-model="direction" aria-label="Учитывать трафик" :disabled="busy || !online" :options="directionOptions" option-label="label" option-value="value" checkmark />
        </label>
        <label>Сброс по Москве
          <Select v-model="day" aria-label="Сброс по Москве" :disabled="busy || !online" :options="days" option-label="label" option-value="value" checkmark />
        </label>
        <div class="dialog-actions">
          <Button type="button" class="secondary" :disabled="busy" @click="editing = false">Отмена</Button>
          <Button type="submit" class="primary" :disabled="busy || !online">Сохранить</Button>
        </div>
      </form>
    </FormDialog>
  </section>
</template>

<style scoped>
.provider { margin-bottom: 16px; font-variant-numeric: tabular-nums; }
.summary, .meta, .adjust { display: flex; align-items: center; gap: 8px; }
.summary, .meta { flex-wrap: wrap; }
.summary h2 { margin: 0 auto 0 0; }
.summary strong { font-weight: 600; }
.p-progressbar { height: 8px; margin-top: 8px; --p-progressbar-value-background: #83aedb; }
.meta { margin-top: 8px; column-gap: 16px; }
.warning { color: var(--error); }
.adjust { align-items: end; }
.adjust label { min-width: 0; flex: 1; }
.adjust .p-select { width: 84px; }
</style>

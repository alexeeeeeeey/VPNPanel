<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import InputNumber from 'primevue/inputnumber'
import Select from 'primevue/select'
import { userGB } from './traffic'

const props = defineProps<{ disabled: boolean; initial?: number }>()
const bytes = defineModel<number>({ required: true })
const units = [
  { label: 'ГБ', value: userGB },
  { label: 'МБ', value: 1024 ** 2 },
  { label: 'КБ', value: 1024 },
  { label: 'Б', value: 1 },
]
const unit = ref(userGB)
watch([bytes, () => props.initial], ([limit, initial]) => {
  if (limit === initial) unit.value = limit ? units.find(item => item.value <= limit)?.value ?? 1 : userGB
}, { immediate: true })
const amount = computed({
  get: () => bytes.value ? bytes.value / unit.value : null,
  set: (value: number | null) => { bytes.value = Math.round(Number(value) * unit.value) },
})
function setUnit(next: number) {
  const value = amount.value
  unit.value = next
  amount.value = value
}
</script>

<template>
  <div class="quota-input">
    <label>Квота в месяц
      <InputNumber v-model="amount" locale="ru-RU" :use-grouping="false" :max-fraction-digits="unit === 1 ? 0 : 1"
        :min="0" :max="Number.MAX_SAFE_INTEGER / unit" placeholder="Без лимита" :disabled="disabled" />
    </label>
    <Select :model-value="unit" aria-label="Единицы квоты" :options="units" option-label="label" option-value="value"
      :disabled="disabled" @update:model-value="setUnit" />
  </div>
</template>

<style scoped>
.quota-input { display: grid; grid-template-columns: minmax(0, 1fr) 76px; gap: 8px; align-items: end; }
</style>

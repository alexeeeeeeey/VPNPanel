<script setup lang="ts">
import Button from 'primevue/button'
import DatePicker from 'primevue/datepicker'
import { computed } from 'vue'

const expiresAt = defineModel<number>({ required: true })
defineProps<{ disabled?: boolean }>()
const date = computed({
  get: () => expiresAt.value ? new Date(expiresAt.value * 1000) : null,
  set: (value: Date | null | undefined) => {
    expiresAt.value = value ? Math.floor(value.getTime() / 1000) : 0
  },
})

function extend(months: number) {
  const next = new Date(Math.max(Date.now(), expiresAt.value * 1000))
  const day = next.getDate()
  next.setMonth(next.getMonth() + months + 1, 0)
  next.setDate(Math.min(day, next.getDate()))
  next.setHours(0, 0, 0, 0)
  date.value = next
}
</script>

<template>
  <fieldset class="expiry-field" :disabled="disabled">
    <div class="expiry-inputs">
      <label>Действует до
        <DatePicker v-model="date" show-time hour-format="24" show-icon icon-display="input" show-button-bar
          date-format="dd.mm.yy" placeholder="Без срока" :disabled="disabled" />
      </label>
      <div class="expiry-actions">
        <Button class="secondary" type="button" :aria-pressed="!date" :disabled="!date" @click="date = null">Без срока</Button>
        <Button class="secondary" type="button" @click="extend(1)">+ месяц</Button>
        <Button class="secondary" type="button" @click="extend(3)">+ квартал</Button>
      </div>
    </div>
  </fieldset>
</template>

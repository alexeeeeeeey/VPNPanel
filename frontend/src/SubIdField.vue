<script setup lang="ts">
import Button from 'primevue/button'
import InputText from 'primevue/inputtext'
import { Dices } from 'lucide-vue-next'

const value = defineModel<string>({ required: true })
defineProps<{ original?: string; disabled?: boolean }>()

function generate() {
  const alphabet = 'abcdefghijklmnopqrstuvwxyz0123456789'
  const bytes = new Uint8Array(24)
  let id = ''
  while (id.length < 16) {
    crypto.getRandomValues(bytes)
    for (const byte of bytes) {
      // Only accept complete multiples of 36 for a uniform distribution.
      if (byte < 252) id += alphabet[byte % alphabet.length]
      if (id.length === 16) break
    }
  }
  value.value = id
}
</script>

<template>
  <div class="sub-id-field">
    <label>Sub ID
      <InputText v-model="value" maxlength="16" :pattern="value === original ? undefined : '[a-z0-9]{16}'"
        autocapitalize="none" spellcheck="false" title="16 символов из a-z и 0-9" :required="original !== undefined"
        :placeholder="original === undefined ? 'Автоматически' : ''" :disabled="disabled" />
    </label>
    <Button class="icon-button" type="button" aria-label="Сгенерировать Sub ID" title="Сгенерировать Sub ID"
      :disabled="disabled" @click="generate"><Dices :size="17" /></Button>
  </div>
</template>

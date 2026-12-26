<script setup lang="ts">
import { ref } from 'vue'
import { Copy } from 'lucide-vue-next'
import Button from 'primevue/button'
import { useNotify } from './notices'

const props = defineProps<{ label: string; value: string }>()
const input = ref<HTMLInputElement>()
const notify = useNotify()

async function copy() {
  try {
    await navigator.clipboard.writeText(props.value)
    notify('Скопировано')
  } catch {
    input.value?.select()
    notify('Скопируйте выделенный текст вручную', true)
  }
}
</script>

<template>
  <div class="sub-id-field">
    <label>{{ label }}<input ref="input" readonly :value="value" @focus="input?.select()" /></label>
    <Button class="icon-button" type="button" :aria-label="'Копировать ' + label" :title="'Копировать ' + label" @click="copy">
      <Copy :size="16" />
    </Button>
    <slot />
  </div>
</template>

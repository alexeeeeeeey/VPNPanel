<script setup lang="ts">
import { computed } from 'vue'
import Button from 'primevue/button'
import { Copy } from 'lucide-vue-next'
import { statsConfig } from './configDefaults'
import { useNotify } from './notices'

const props = defineProps<{ address: string }>()
const stats = computed(() => JSON.stringify(statsConfig(props.address), null, 2))
const notify = useNotify()
async function copyStats() {
  try {
    await navigator.clipboard.writeText(stats.value)
    notify('Настройки статистики скопированы')
  } catch { notify('Не удалось скопировать настройки', true) }
}
</script>

<template>
  <section class="panel card config-hints">
    <details>
      <summary>Статистика Xray API</summary>
      <p>Объедините эти поля с корнем конфига. Оставьте email клиентов из встроенных переменных для учёта трафика и IP.</p>
      <p v-if="!address">Для сбора запустите панель с <b>-xray-api 127.0.0.1:10085</b>.</p>
      <pre>{{ stats }}</pre>
      <Button class="secondary" @click="copyStats"><Copy :size="16" />Копировать JSON</Button>
    </details>
  </section>
</template>

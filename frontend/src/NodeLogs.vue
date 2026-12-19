<script setup lang="ts">
import { computed, ref } from 'vue'
import { useTimeoutPoll } from '@vueuse/core'
import Button from 'primevue/button'
import InputText from 'primevue/inputtext'
import Select from 'primevue/select'
import { Pause, Play } from 'lucide-vue-next'
import { api } from './api'
import Notice from './Notice.vue'

const props = defineProps<{ node: string }>()
type Entry = { at: number; source: string; message: string }
type Logs = { entries: Entry[]; usage: { last_poll: number; error: string; online_error: string } }
const data = ref<Logs>()
const error = ref('')
const query = ref('')
const source = ref('Все')
const time = new Intl.DateTimeFormat('ru-RU', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit' })
const entries = computed(() => {
  const search = query.value.trim().toLowerCase()
  return data.value?.entries.filter(row => (source.value === 'Все' || row.source === source.value) &&
    row.message.toLowerCase().includes(search)) ?? []
})
let fetching = false
const { isActive, resume, pause } = useTimeoutPoll(async () => {
  if (fetching) return
  fetching = true
  try {
    const logs = await api<Logs>('/logs', 'GET', undefined, props.node)
    if (!isActive.value) return
    data.value = logs
    error.value = ''
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : 'Не удалось прочитать логи'
  } finally { fetching = false }
}, 4000, { immediateCallback: true })
</script>

<template>
  <section class="panel card node-logs">
    <Notice :text="error" error />
    <div class="log-tools">
      <InputText v-model="query" type="search" placeholder="Поиск по логам" aria-label="Поиск по логам" />
      <Select v-model="source" :options="['Все', 'VPNPanel', 'Xray']" aria-label="Источник" />
      <Button class="icon-button" :aria-label="isActive ? 'Приостановить' : 'Продолжить'" :title="isActive ? 'Приостановить' : 'Продолжить'" @click="isActive ? pause() : resume()">
        <Pause v-if="isActive" :size="16" /><Play v-else :size="16" />
      </Button>
    </div>
    <p v-if="error">Нет связи с журналом. Данные могут устареть.</p>
    <template v-else-if="data">
      <p v-if="data.usage.error || data.usage.online_error" class="warning">Xray API: {{ data.usage.error || data.usage.online_error }}</p>
      <p v-else-if="data.usage.last_poll">Статистика Xray получена {{ time.format(data.usage.last_poll * 1000) }}</p>
    </template>
    <div v-if="entries.length" class="log-list">
      <div v-for="(row, index) in entries" :key="index">
        <time>{{ time.format(row.at) }}</time><span>{{ row.source }}</span><code>{{ row.message }}</code>
      </div>
    </div>
    <p v-else-if="!error">{{ data ? 'Нет записей' : 'Загрузка…' }}</p>
  </section>
</template>

<style scoped>
.node-logs { display: grid; gap: 16px; }
.log-tools, .log-list > div { display: grid; align-items: center; gap: 8px; grid-template-columns: minmax(0, 1fr) 136px auto; }
.log-list > div { grid-template-columns: 132px 80px minmax(0,1fr); align-items: baseline; padding: 8px 0; border-top: 1px solid var(--edge); font-size: 13px; }
time, span { color: var(--muted); font-variant-numeric: tabular-nums; }
code { white-space: pre-wrap; overflow-wrap: anywhere; font: 13px/1.5 var(--mono); }
@media (max-width: 690px) {
  .log-list > div { grid-template-columns: 1fr auto; }
  code { grid-column: 1 / -1; }
  .log-tools { grid-template-columns: 1fr auto; }
  .log-tools input { grid-column: 1 / -1; }
}
</style>

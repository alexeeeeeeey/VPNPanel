<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { ZoomOut } from 'lucide-vue-next'
import uPlot from 'uplot'
import 'uplot/dist/uPlot.min.css'

type Sample = [mainUp: number, mainDown: number, limitedUp: number, limitedDown: number]
type History = { start: number; step: number; points: Sample[]; nodes: string[] }
const props = defineProps<{ nodes: { id: string; name: string }[]; user?: string }>()
const period = ref('31d')
const server = ref('')
const account = ref('all')
const direction = ref('both')
const history = shallowRef<History>()
const error = ref('')
const servers = computed(() => {
  const names = new Map(props.nodes.map(n => [n.id, n.name || n.id.slice(0, 8)]))
  for (const id of [...(history.value?.nodes ?? []), server.value]) {
    if (id && !names.has(id)) names.set(id, id.slice(0, 8))
  }
  return names
})

watch([period, server, () => props.user], (_, __, cleanup) => {
  const url = new URL('api/traffic', document.baseURI)
  url.searchParams.set('period', period.value)
  if (server.value) url.searchParams.set('node', server.value)
  if (props.user) url.searchParams.set('user', props.user)
  const controller = new AbortController()
  let timer: ReturnType<typeof setTimeout>
  cleanup(() => { controller.abort(); clearTimeout(timer) })
  history.value = undefined
  error.value = ''
  async function load() {
    try {
      const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(10000)])
      const response = await fetch(url, { signal })
      if (!response.ok) throw new Error()
      const result: History = await response.json()
      if (controller.signal.aborted) return
      history.value = result
      error.value = ''
    } catch {
      if (controller.signal.aborted) return
      error.value = history.value ? 'Не удалось обновить график' : 'История трафика недоступна'
    }
    timer = setTimeout(load, 60000)
  }
  load()
}, { immediate: true })

const data = computed<[number[], number[]]>(() => {
  const h = history.value
  if (!h) return [[], []]
  const times = h.points.map((_, i) => h.start + i * h.step)
  const values = h.points.map(([mainUp, mainDown, limitedUp, limitedDown]) => {
    let bytes = 0
    if (direction.value !== 'down') {
      if (account.value !== 'limited') bytes += mainUp
      if (account.value !== 'main') bytes += limitedUp
    }
    if (direction.value !== 'up') {
      if (account.value !== 'limited') bytes += mainDown
      if (account.value !== 'main') bytes += limitedDown
    }
    return bytes
  })
  return [times, values]
})
const total = computed(() => data.value[1].reduce((sum, n) => sum + n, 0))
const number = new Intl.NumberFormat('ru', { maximumFractionDigits: 2 })
function bytes(n: number) {
  const units = ['Б', 'КиБ', 'МиБ', 'ГиБ', 'ТиБ', 'ПиБ']
  const unit = Math.min(units.length - 1, Math.floor(Math.log2(n || 1) / 10))
  return number.format(n / 1024 ** unit) + ' ' + units[unit]
}
const dateOptions = { timeZone: 'Europe/Moscow', day: '2-digit', month: '2-digit' } as const
const day = new Intl.DateTimeFormat('ru', dateOptions)
const hour = new Intl.DateTimeFormat('ru', { ...dateOptions, hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
const fullDate = new Intl.DateTimeFormat('ru', { ...dateOptions, year: 'numeric' })
const daily = computed(() => history.value?.step === 86400)
const target = ref<HTMLDivElement>()
const zoomed = ref(false)
const cursor = ref<number | null>(null)
const readout = computed(() => {
  const i = cursor.value
  if (i == null || data.value[0][i] == null) return daily.value ? 'По дням, МСК' : 'По часам, МСК'
  const time = (daily.value ? fullDate : hour).format(data.value[0][i] * 1000)
  return time + ' МСК — ' + bytes(data.value[1][i])
})

let plot: uPlot | undefined
let observer: ResizeObserver
function resetZoom() {
  const h = history.value
  if (!plot || !h) return
  plot.setScale('x', { min: h.start - h.step / 2, max: h.start + (h.points.length - 0.5) * h.step })
  zoomed.value = false
}
function draw() {
  if (!plot) return
  cursor.value = null
  const { min, max } = plot.scales.x
  if (!history.value) {
    zoomed.value = false
    plot.setData([[], []])
    return
  }
  const keepZoom = zoomed.value && min != null && max != null && max >= data.value[0][0]
  plot.setData(data.value, false)
  if (keepZoom) plot.setScale('x', { min, max })
  else resetZoom()
}

onMounted(() => {
  const el = target.value!
  const axis = { stroke: '#a3a3a3', grid: { stroke: '#393939' }, ticks: { show: false } }
  plot = new uPlot({
    width: Math.max(1, el.clientWidth), height: 196,
    legend: { show: false },
    cursor: { drag: { x: true, y: false, dist: 8 }, y: false },
    hooks: {
      setCursor: [u => { cursor.value = u.cursor.idx ?? null }],
      setSelect: [u => { if (u.select.width > 0) zoomed.value = true }],
    },
    series: [{}, {
      label: 'Трафик', fill: '#83aedb', width: 0,
      paths: uPlot.paths.bars!({ size: [0.85, 48, 1] }),
      points: { show: false },
    }],
    scales: { x: { time: false }, y: { range: (_, __, max) => [0, Math.max(4, max * 1.08)] } },
    axes: [{
      ...axis, space: 88, size: 32,
      splits: (u, _, min, max) => {
        const step = history.value?.step ?? 3600
        const gaps = Math.max(1, Math.floor(u.bbox.width / uPlot.pxRatio / 88))
        const unit = (max - min) / gaps >= 86400 ? 86400 : step
        const interval = Math.max(1, Math.ceil((max - min) / unit / gaps)) * unit
        const first = Math.ceil((min + 10800) / interval) * interval - 10800
        const ticks = []
        for (let t = first; t <= max; t += interval) ticks.push(t)
        return ticks
      },
      values: (_, ticks) => ticks.map(t => (daily.value || ticks[1] - ticks[0] >= 86400 ? day : hour).format(t * 1000)),
    }, {
      ...axis, size: 84,
      splits: (_, __, ___, max) => [0, max / 4, max / 2, max * 0.75, max],
      values: (_, ticks) => ticks.map(n => bytes(Math.round(n))),
    }],
  }, data.value, el)
  observer = new ResizeObserver(() => plot?.setSize({ width: Math.max(1, el.clientWidth), height: 196 }))
  observer.observe(el)
  draw()
})
watch(data, draw)
onBeforeUnmount(() => { observer.disconnect(); plot?.destroy() })
</script>

<template>
  <section class="usage-history">
    <div class="history-heading">
      <h2>{{ user ? 'Расход трафика' : 'Трафик пользователей' }}</h2>
      <strong v-if="history">{{ bytes(total) }}</strong>
    </div>
    <div class="history-filters">
      <select v-model="period" aria-label="Период расхода">
        <option value="24h">24 часа</option><option value="7d">7 дней</option>
        <option value="31d">31 день</option><option value="365d">365 дней</option>
      </select>
      <select v-model="server" aria-label="Сервер трафика">
        <option value="">Все серверы</option>
        <option v-for="[id, name] in servers" :key="id" :value="id">{{ name }}</option>
      </select>
      <select v-model="account" aria-label="Учётная запись">
        <option value="all">Все учётки</option><option value="main">MAIN</option><option value="limited">LIMITED</option>
      </select>
      <select v-model="direction" aria-label="Направление трафика пользователя">
        <option value="both">Суммарный</option><option value="down">Входящий</option><option value="up">Исходящий</option>
      </select>
      <button v-if="zoomed" class="secondary" type="button" aria-label="Сбросить масштаб" title="Сбросить масштаб" @click="resetZoom"><ZoomOut :size="16" /></button>
    </div>
    <div class="history-reading">
      <span>{{ readout }}</span>
      <span v-if="error" role="alert">{{ error }}</span>
      <span v-else-if="!history">Загрузка…</span>
      <span v-else-if="!total">Нет записанного трафика</span>
      <span v-else-if="!zoomed">Выделите интервал для увеличения</span>
    </div>
    <div ref="target" class="chart" role="img" :aria-label="'Трафик за период ' + bytes(total)" />
  </section>
</template>

<style scoped>
.usage-history { min-width: 0; font-variant-numeric: tabular-nums; }
.user-activity .usage-history { margin-top: 20px; border-top: 1px solid var(--edge); padding-top: 16px; }
.history-heading, .history-filters, .history-reading { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.history-heading, .history-reading { justify-content: space-between; }
.history-heading h2, .history-heading strong { margin: 0; font-size: 15px; font-weight: 600; }
.history-filters { margin: 12px 0; }
.history-filters select, .history-filters button { min-width: 0; width: auto; max-width: 100%; margin: 0; height: 32px; border: 1px solid var(--edge); border-radius: 8px; padding: 0 8px; font-size: 13px; color: var(--accent); background: var(--surface); }
.history-reading { font-size: 12px; color: var(--muted); }
.history-reading [role="alert"] { color: var(--error); }
</style>

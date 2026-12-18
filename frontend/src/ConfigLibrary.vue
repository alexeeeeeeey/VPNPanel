<script setup lang="ts">
import Button from 'primevue/button'
import { computed, ref, shallowRef } from 'vue'
import { useDraggable, useEventListener, useRafFn } from '@vueuse/core'
import { FileJson, GripVertical, Plus } from 'lucide-vue-next'
import { useNotify } from './notices'
import { api } from './api'
import { dropIndex } from './configOrder'

type Template = { id: string; name: string; kind: 'client' | 'server'; body: string }
const props = defineProps<{ templates: Template[]; selected: string; busy: boolean; refresh: () => Promise<void> }>()
const emit = defineEmits<{ select: [template: Template]; create: [] }>()
const notify = useNotify()
const list = ref<HTMLElement>()
const saving = ref(false)
const snapshot = shallowRef<Template[]>()
const items = computed(() => snapshot.value ?? props.templates.filter(t => t.kind === 'client'))
const drag = shallowRef<{ id: number; from: number; start: number; centers: number[]; step: number }>()
const target = ref(-1)
const offset = ref(0)
let pointerY = 0
let moved = false

async function move(from: number, to: number) {
  const next = [...items.value]
  if (saving.value || from === to || !next[from] || !next[to]) return
  next.splice(to, 0, next.splice(from, 1)[0])
  snapshot.value = next
  saving.value = true
  try {
    await api('/template-order', 'PUT', { kind: 'client', ids: next.map(item => item.id) })
  } catch (cause) {
    notify(cause instanceof Error ? cause.message : 'Не удалось сохранить порядок', true)
  } finally {
    try { await props.refresh() }
    finally { snapshot.value = undefined; saving.value = false; moved = false }
  }
}

function position(y: number) {
  const state = drag.value, el = list.value
  if (!state || !el) return
  const rect = el.getBoundingClientRect()
  const delta = y - rect.top + el.scrollTop - state.start
  if (!moved && Math.abs(delta) < 4) return
  moved = true
  const origin = state.centers[state.from]
  offset.value = Math.max(state.centers[0] - origin, Math.min(delta, state.centers[state.centers.length - 1] - origin))
  target.value = dropIndex(state.centers, y, rect.top, rect.bottom, el.scrollTop)
}
const scroll = useRafFn(() => {
  const el = list.value
  if (!el || !drag.value || !moved) return
  const bounds = el.getBoundingClientRect()
  const distance = pointerY < bounds.top + 24 ? pointerY - bounds.top - 24
    : pointerY > bounds.bottom - 24 ? pointerY - bounds.bottom + 24 : 0
  if (!distance) return
  el.scrollTop += Math.sign(distance) * Math.min(16, Math.ceil(Math.abs(distance) / 3))
  position(pointerY)
}, { immediate: false })

function finish(cancel = false) {
  const state = drag.value
  if (!state) return
  scroll.pause()
  drag.value = undefined
  if (cancel || target.value === state.from) snapshot.value = undefined
  else void move(state.from, target.value)
}
useDraggable(list, {
  axis: 'y', preventDefault: true,
  onStart(_, event) {
    const el = list.value
    const origin = event.target as Element
    if (event.pointerType !== 'mouse' && !origin.closest('.template-grip')) return false
    const row = origin.closest<HTMLElement>('.template-item')
    if (!el || !row || !event.isPrimary || props.busy || saving.value || drag.value || items.value.length < 2) return false
    const rows = Array.from(el.querySelectorAll<HTMLElement>('.template-item'))
    const from = rows.indexOf(row)
    if (from < 0) return false
    const top = el.getBoundingClientRect().top - el.scrollTop
    const centers = rows.map(row => row.getBoundingClientRect().top - top + row.offsetHeight / 2)
    row.setPointerCapture(event.pointerId)
    moved = false
    pointerY = event.clientY
    target.value = from
    offset.value = 0
    snapshot.value = [...items.value]
    drag.value = { id: event.pointerId, from, start: pointerY - top, centers, step: centers[1] - centers[0] }
    scroll.resume()
  },
  onMove(_, event) {
    if (event.pointerId !== drag.value?.id) return
    pointerY = event.clientY
    position(pointerY)
  },
  onEnd(_, event) {
    if (!drag.value || event.pointerId !== drag.value.id) return
    if (event.type === 'pointercancel') return finish(true)
    position(event.clientY)
    finish()
  },
})
useEventListener(window, 'pointerdown', () => { if (!drag.value) moved = false }, { capture: true })
useEventListener(window, 'keydown', e => { if (e.key === 'Escape') finish(true) })
useEventListener(window, 'blur', () => finish())
function translate(index: number) {
  const state = drag.value
  if (!state) return
  if (index === state.from) return 'translateY(' + offset.value + 'px)'
  if (index > state.from && index <= target.value) return 'translateY(-' + state.step + 'px)'
  if (index < state.from && index >= target.value) return 'translateY(' + state.step + 'px)'
}
</script>

<template>
  <div class="section-header">
    <h2>Порядок выдачи</h2>
    <Button type="button" class="icon-button" aria-label="Новый конфиг" :disabled="busy || saving || !!drag" @click="emit('create')"><Plus :size="16" /></Button>
  </div>
  <p v-if="!items.length" class="hint">Нет конфигов</p>
  <div ref="list" class="config-list" :aria-busy="saving" :class="{ sorting: drag }" @lostpointercapture="finish()">
    <button v-for="(item, index) in items" :key="item.id" type="button" class="template-item"
      :class="{ 'template-selected': item.id === selected, 'template-dragging': drag?.from === index }"
      :style="{ transform: translate(index) }" :aria-pressed="item.id === selected" :disabled="busy || saving"
      :title="item.name" @click="(!$event.detail || !moved) && emit('select', item)"
      @keydown.alt.up.prevent="move(index, index - 1)" @keydown.alt.down.prevent="move(index, index + 1)">
      <FileJson :size="16" />
      <span class="template-description">{{ item.name }}</span>
      <span class="template-grip" title="Перетащить или Alt + ↑ / ↓" @click.stop><GripVertical :size="16" /></span>
    </button>
  </div>
</template>

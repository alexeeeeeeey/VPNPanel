<script setup lang="ts">
import Button from 'primevue/button'
import Draggable from 'vuedraggable'
import { computed, ref, shallowRef } from 'vue'
import { FileJson, GripVertical, Plus } from 'lucide-vue-next'
import { useNotify } from './notices'
import { api } from './api'

type Template = { id: string; name: string; kind: 'client' | 'server'; body: string }
const props = defineProps<{ templates: Template[]; selected: string; busy: boolean; refresh: () => Promise<void> }>()
const emit = defineEmits<{ select: [template: Template]; create: [] }>()
const notify = useNotify()
const saving = ref(false)
const snapshot = shallowRef<Template[]>()
const items = computed(() => snapshot.value ?? props.templates.filter(t => t.kind === 'client'))

async function reorder(next: Template[]) {
  if (saving.value || props.busy) return
  snapshot.value = next
  saving.value = true
  try {
    await api('/template-order', 'PUT', { kind: 'client', ids: next.map(item => item.id) })
  } catch (cause) {
    notify(cause instanceof Error ? cause.message : 'Не удалось сохранить порядок', true)
  } finally {
    try { await props.refresh() }
    finally { snapshot.value = undefined; saving.value = false }
  }
}

function move(from: number, to: number) {
  const next = [...items.value]
  if (!next[to]) return
  next.splice(to, 0, next.splice(from, 1)[0])
  void reorder(next)
}
</script>

<template>
  <div class="section-header">
    <h2>Порядок выдачи</h2>
    <Button type="button" class="icon-button" aria-label="Новый конфиг" title="Новый конфиг" :disabled="busy || saving" @click="emit('create')"><Plus :size="16" /></Button>
  </div>
  <Draggable class="config-list" :model-value="items" item-key="id" handle=".template-grip"
    :disabled="busy || saving" :aria-busy="saving" ghost-class="template-dragging" @update:model-value="reorder">
    <template #item="{ element, index }">
      <button type="button" class="template-item" :class="{ 'template-selected': element.id === selected }"
        :aria-pressed="element.id === selected" :disabled="busy || saving" :title="element.name"
        @click="emit('select', element)" aria-keyshortcuts="Alt+ArrowUp Alt+ArrowDown"
        @keydown.alt.up.prevent="move(index, index - 1)" @keydown.alt.down.prevent="move(index, index + 1)">
        <FileJson :size="16" />
        <span class="template-description">{{ element.name }}</span>
        <span class="template-grip" title="Перетащить или Alt + ↑ / ↓" @click.stop><GripVertical :size="16" /></span>
      </button>
    </template>
  </Draggable>
</template>

<script setup lang="ts">
import UserQuota from './UserQuota.vue'
import CopyField from './CopyField.vue'
import { useDraft } from './drafts'
import Button from 'primevue/button'
import NameInput from './NameInput.vue'
import { nameTooLong } from './validation'
import { computed, reactive, watch } from 'vue'
import { mergeDraft } from './mergeDraft'
import { useConfirmation } from './confirm'
import { RotateCcw, Save, Undo2 } from 'lucide-vue-next'
import SubIdField from './SubIdField.vue'
import ExpiryField from './ExpiryField.vue'

const props = defineProps<{ name: string; subId: string; expiresAt: number; limitedBytes: number; main: string; limited: string; busy: boolean }>()
type Changes = { name?: string; sub_id?: string; expires_at?: number; limited_bytes?: number }
const ask = useConfirmation()
const emit = defineEmits<{ save: [changes: Changes]; dirty: [value: boolean]; reset: [target: 'MAIN' | 'LIMITED'] }>()
const fields = computed(() => ({
  name: props.name, sub_id: props.subId, expires_at: props.expiresAt, limited_bytes: props.limitedBytes,
}))
const draft = reactive({ ...fields.value })
const conflicts = reactive(new Set<keyof Changes>())
watch(fields, (next, previous) => mergeDraft(draft, previous, next, conflicts))
const changed = computed(() => (Object.keys(fields.value) as (keyof Changes)[]).filter(key => draft[key] !== fields.value[key]))
const dirty = computed(() => changed.value.length > 0)
const conflict = computed(() => changed.value.some(key => conflicts.has(key)))

useDraft(() => dirty.value)
watch(dirty, value => emit('dirty', value))

function discard() {
  Object.assign(draft, fields.value)
  conflicts.clear()
}

async function save() {
  if (props.busy || !dirty.value || nameTooLong(draft.name)) return
  if (conflict.value && !await ask('Перезаписать изменения на сервере своими правками?', 'Перезаписать')) return
  emit('save', Object.fromEntries(changed.value.map(key => [key, draft[key]])))
}
</script>

<template>
  <form class="card user-fields user-edit" @submit.prevent="save">
    <div class="section-header full">
      <div class="user-heading">
        <h2>Параметры</h2>
        <slot name="info" />
      </div>
      <slot />
    </div>
    <p v-if="conflict" class="full failed" role="alert">Те же поля изменились на сервере. Отмените правки, чтобы загрузить текущие значения.</p>
    <label>Имя<NameInput v-model.trim="draft.name" :disabled="busy" /></label>
    <SubIdField v-model="draft.sub_id" :original="props.subId" :disabled="busy" />
    <div class="user-quota">
      <UserQuota v-model="draft.limited_bytes" :initial="limitedBytes" :disabled="busy" />
      <div class="quota-actions subtle"><slot name="usage" /></div>
    </div>
    <ExpiryField v-model="draft.expires_at" :disabled="busy" />
    <div class="uuid-fields full">
      <CopyField v-for="target in (['MAIN', 'LIMITED'] as const)" :key="target" :label="'UUID ' + target" :value="target === 'MAIN' ? main : limited">
        <Button class="icon-button" type="button" :disabled="busy" :title="'Сбросить UUID ' + target"
          :aria-label="'Сбросить UUID ' + target" @click="emit('reset', target)"><RotateCcw :size="16" /></Button>
      </CopyField>
    </div>
    <div v-if="dirty" class="user-actions full">
      <Button type="button" class="icon-button" title="Отменить правки" aria-label="Отменить правки" :disabled="busy" @click="discard"><Undo2 :size="16" /></Button>
      <Button type="submit" class="primary" :disabled="busy || !draft.name || nameTooLong(draft.name) || !draft.sub_id"><Save :size="16" />Сохранить</Button>
    </div>
  </form>
</template>

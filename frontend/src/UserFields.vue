<script setup lang="ts">
import UserQuota from './UserQuota.vue'
import CopyField from './CopyField.vue'
import { useDraft } from './drafts'
import Button from 'primevue/button'
import InputText from 'primevue/inputtext'
import { computed, ref, watch } from 'vue'
import { RotateCcw, Save, Undo2 } from 'lucide-vue-next'
import SubIdField from './SubIdField.vue'
import ExpiryField from './ExpiryField.vue'

const props = defineProps<{ name: string; subId: string; expiresAt: number; limitedBytes: number; main: string; limited: string; busy: boolean }>()
type Changes = { name?: string; sub_id?: string; expires_at?: number; limited_bytes?: number }
const name = ref(props.name)
watch(() => props.name, value => { name.value = value })
const emit = defineEmits<{ save: [changes: Changes]; dirty: [value: boolean]; reset: [target: 'MAIN' | 'LIMITED'] }>()
const limitBytes = ref(props.limitedBytes)
watch(() => props.limitedBytes, value => { limitBytes.value = value })

const subId = ref(props.subId)
const expiry = ref(props.expiresAt)
watch(() => props.subId, value => { subId.value = value })
watch(() => props.expiresAt, value => { expiry.value = value })

const dirty = computed(() => name.value !== props.name || subId.value !== props.subId || expiry.value !== props.expiresAt || limitBytes.value !== props.limitedBytes)

useDraft(() => dirty.value)
watch(dirty, value => emit('dirty', value))

function discard() {
  name.value = props.name
  subId.value = props.subId
  expiry.value = props.expiresAt
  limitBytes.value = props.limitedBytes
}

function save() {
  if (props.busy || !dirty.value) return
  const changes: Changes = {}
  if (name.value !== props.name) changes.name = name.value
  if (subId.value !== props.subId) changes.sub_id = subId.value
  if (expiry.value !== props.expiresAt) changes.expires_at = expiry.value
  if (limitBytes.value !== props.limitedBytes) changes.limited_bytes = limitBytes.value
  emit('save', changes)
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
    <label>Имя<InputText v-model.trim="name" maxlength="120" required :disabled="busy" /></label>
    <SubIdField v-model="subId" :original="props.subId" :disabled="busy" />
    <div class="user-quota">
      <UserQuota v-model="limitBytes" :initial="limitedBytes" :disabled="busy" />
      <div class="quota-actions subtle"><slot name="usage" /></div>
    </div>
    <ExpiryField v-model="expiry" :disabled="busy" />
    <div class="uuid-fields full">
      <CopyField v-for="target in (['MAIN', 'LIMITED'] as const)" :key="target" :label="'UUID ' + target" :value="target === 'MAIN' ? main : limited">
        <Button class="icon-button" type="button" :disabled="busy" :title="'Сбросить UUID ' + target"
          :aria-label="'Сбросить UUID ' + target" @click="emit('reset', target)"><RotateCcw :size="16" /></Button>
      </CopyField>
    </div>
    <div v-if="dirty" class="user-actions full">
      <Button type="button" class="icon-button" title="Отменить правки" aria-label="Отменить правки" :disabled="busy" @click="discard"><Undo2 :size="16" /></Button>
      <Button type="submit" class="primary" :disabled="busy || !name || !subId"><Save :size="16" />Сохранить</Button>
    </div>
  </form>
</template>

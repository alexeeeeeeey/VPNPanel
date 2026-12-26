<script setup lang="ts">
import UserQuota from './UserQuota.vue'
import CopyField from './CopyField.vue'
import { useDraft } from './drafts'
import Button from 'primevue/button'
import InputText from 'primevue/inputtext'
import { computed, ref, watch } from 'vue'
import { ChevronDown, KeyRound, RotateCcw, Save, Undo2 } from 'lucide-vue-next'
import SubIdField from './SubIdField.vue'
import ExpiryField from './ExpiryField.vue'

const props = defineProps<{ name: string; subId: string; expiresAt: number; limitedBytes: number; main: string; limited: string; busy: boolean }>()
type Changes = { name?: string; sub_id?: string; expires_at?: number; limited_bytes?: number }
const showKeys = ref(false)
const name = ref(props.name)
watch(() => props.name, value => { name.value = value })
const emit = defineEmits<{ save: [changes: Changes]; dirty: [value: boolean]; reset: [target: 'MAIN' | 'LIMITED' | 'both'] }>()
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
      <h2>Параметры</h2>
      <span class="subtle"><slot name="info" /></span>
    </div>
    <label>Имя<InputText v-model.trim="name" maxlength="120" required :disabled="busy" /></label>
    <SubIdField v-model="subId" :original="props.subId" :disabled="busy" />
    <div class="user-quota">
      <UserQuota v-model="limitBytes" :initial="limitedBytes" :disabled="busy" />
      <div class="quota-actions subtle"><slot name="usage" /></div>
    </div>
    <ExpiryField v-model="expiry" :disabled="busy" />
    <div class="user-controls full">
      <Button class="secondary user-keys" type="button" :aria-expanded="showKeys" @click="showKeys = !showKeys">
        <KeyRound :size="16" />Ключи UUID<ChevronDown :size="14" />
      </Button>
      <div class="user-actions">
        <Button v-if="dirty" type="button" class="icon-button" title="Отменить правки" aria-label="Отменить правки" :disabled="busy" @click="discard"><Undo2 :size="16" /></Button>
        <Button type="submit" v-if="dirty" class="primary" aria-label="Сохранить" title="Сохранить" :disabled="busy"><Save :size="16" /><span class="action-text">Сохранить</span></Button>
        <slot />
      </div>
    </div>
    <div v-if="showKeys" class="user-uuids full">
      <div class="uuid-fields">
        <CopyField v-for="target in (['MAIN', 'LIMITED'] as const)" :key="target" :label="target" :value="target === 'MAIN' ? main : limited">
          <Button class="icon-button" type="button" :disabled="busy" :title="'Сбросить UUID ' + target"
            :aria-label="'Сбросить UUID ' + target" @click="emit('reset', target)"><RotateCcw :size="16" /></Button>
        </CopyField>
      </div>
      <Button class="secondary" type="button" :disabled="busy" @click="emit('reset', 'both')"><RotateCcw :size="16" />Сбросить оба UUID</Button>
    </div>
  </form>
</template>

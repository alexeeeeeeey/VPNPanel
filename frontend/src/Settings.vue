<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { Crown, Save, Undo2 } from 'lucide-vue-next'
import Button from 'primevue/button'
import InputText from 'primevue/inputtext'
import { api } from './api'
import { useConfirmation } from './confirm'
import { useDraft } from './drafts'
import { useNotify } from './notices'
import CopyField from './CopyField.vue'
import Subscriptions from './Subscriptions.vue'

const props = defineProps<{
  self: { id: string; name: string; url: string }
  role: string
  leaderPublic: string
  connection: string
  refresh: () => Promise<void>
}>()
const notify = useNotify()
const ask = useConfirmation()
const service = ref<{ listen: string; base_path: string; xray_api: string }>()
const serviceError = ref('')
const saved = ref(props.self)
const draft = ref({ ...saved.value })
const trusted = ref('')
const busy = ref(false)
const error = ref('')
const dirty = () => draft.value.name !== saved.value.name || draft.value.url !== saved.value.url
useDraft(() => dirty() || !!trusted.value)

function discard() {
  saved.value = props.self
  draft.value = { ...saved.value }
}
watch(() => props.self, () => { if (!dirty()) discard() })

async function load() {
  serviceError.value = ''
  try { service.value = await api('/settings') }
  catch { serviceError.value = 'Не удалось прочитать параметры службы' }
}
onMounted(load)

async function save(action: 'panel' | 'trust' | 'leader') {
  if (busy.value) return
  if (action === 'leader' && !await ask('Назначить эту панель головной?', 'Назначить')) return
  if (action === 'trust' && !await ask('Доверять этой панели? При первой синхронизации она заменит локальных пользователей и клиентские шаблоны.', 'Доверять')) return
  busy.value = true
  error.value = ''
  try {
    if (action === 'panel') {
      const { name, url } = draft.value
      await api('/nodes/local', 'PUT', { name, url })
      saved.value = { ...draft.value }
      notify('Адрес и имя панели сохранены')
    } else {
      await api('/nodes/local/' + action, 'POST', { leader_public: trusted.value })
      trusted.value = ''
      notify(action === 'trust' ? 'Ключ сохранён' : 'Головная панель назначена')
    }
    await props.refresh()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : 'Не удалось сохранить изменения'
  } finally { busy.value = false }
}
</script>

<template>
  <div class="settings">
    <section class="panel card">
      <div class="section-header">
        <h2>Панель</h2>
        <span class="subtle">{{ role === 'leader' ? 'Головной узел' : 'Автономный узел' }}</span>
      </div>
      <form class="settings-grid" @submit.prevent="save('panel')">
        <label>Имя узла<InputText v-model.trim="draft.name" maxlength="120" required :disabled="busy" /></label>
        <label>Публичный URL панели<InputText v-model.trim="draft.url" type="url" placeholder="https://node.example.com/panel" :disabled="busy" /></label>
        <div v-if="dirty()" class="uuid-actions">
          <Button class="icon-button" type="button" aria-label="Отменить правки" title="Отменить правки" :disabled="busy" @click="discard"><Undo2 :size="16" /></Button>
          <Button type="submit" class="primary" :disabled="busy || !draft.name"><Save :size="16" />Сохранить</Button>
        </div>
      </form>
      <dl v-if="service" class="service">
        <div><dt>Адрес и порт панели</dt><dd>{{ service.listen }}</dd></div>
        <div><dt>Базовый путь</dt><dd>{{ service.base_path || '/' }}</dd></div>
        <div><dt>API Xray</dt><dd>{{ service.xray_api || 'Отключён' }}</dd></div>
      </dl>
      <p v-if="service">Адрес прослушивания, путь и API Xray задаются при запуске службы.</p>
      <div v-else-if="serviceError" role="alert" class="section-header">
        {{ serviceError }}<Button class="secondary" @click="load">Повторить</Button>
      </div>
    </section>
    <section class="panel card">
      <h2>Подключение к кластеру</h2>
      <div class="settings-grid">
        <CopyField label="UUID узла" :value="self.id" />
        <CopyField v-if="leaderPublic" label="Публичный ключ головной панели" :value="leaderPublic" />
        <CopyField v-if="connection" class="full" label="Строка подключения" :value="connection" />
      </div>
      <form v-if="role === 'standalone'" class="settings-grid" @submit.prevent="save('trust')">
        <label>{{ leaderPublic ? 'Новый публичный ключ' : 'Публичный ключ головной панели' }}
          <InputText v-model.trim="trusted" placeholder="Ed25519 в Base64" required :disabled="busy" />
        </label>
        <div class="editor-actions">
          <Button v-if="!leaderPublic && !trusted" type="button" class="secondary" :disabled="busy" @click="save('leader')"><Crown :size="16" />Сделать головной</Button>
          <Button v-else type="submit" class="primary" :disabled="busy || !trusted"><Save :size="16" />Сохранить ключ</Button>
        </div>
        <p v-if="leaderPublic && !connection" class="full">Сохраните публичный URL панели, чтобы получить строку подключения.</p>
      </form>
    </section>
    <div v-if="error" role="alert" class="failed">{{ error }}</div>
    <Subscriptions />
  </div>
</template>

<style scoped>
.settings { display: grid; gap: 16px; }
.settings-grid { margin-top: 12px; }
.service { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(160px, 100%), 1fr)); gap: 12px; border-top: 1px solid var(--edge); margin-top: 16px; padding-top: 16px; }
dt { color: var(--muted); font-size: 13px; }
dd { font: 14px/1.5 var(--mono); overflow-wrap: anywhere; margin-top: 4px; }
</style>

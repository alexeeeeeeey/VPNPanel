<script setup lang="ts">
import InputNumber from 'primevue/inputnumber'
import { api } from './api'
import { useDraft } from './drafts'
import Button from 'primevue/button'
import InputText from 'primevue/inputtext'
import ToggleSwitch from 'primevue/toggleswitch'
import { useNotify } from './notices'
import { computed, onMounted, ref } from 'vue'
import { Save, Undo2 } from 'lucide-vue-next'

const notify = useNotify()

const form = ref({ enabled: false, ip: '127.0.0.1', port: 9090, path: '/sub', public_url: '', title: '', description: '', support: '', website: '', interval: 0 })
const saved = ref<typeof form.value>()
const dirty = computed(() => !!saved.value && JSON.stringify(form.value) !== JSON.stringify(saved.value))
useDraft(() => dirty.value)
const running = ref(false)
const busy = ref(false)
const error = ref('')

async function sync(save = false) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    if (save) await api('/subscription', 'PUT', form.value)
    const state = await api<{ settings: typeof form.value; running: boolean; error?: string }>('/subscription')
    form.value = { ...state.settings }
    saved.value = state.settings
    running.value = state.running
    if (state.error) error.value = state.error
    else if (save) notify('Настройки сохранены')
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : 'Настройки недоступны'
  } finally {
    busy.value = false
  }
}

onMounted(() => sync())
</script>

<template>
  <section class="panel card subscriptions">
    <div class="section-header">
      <h2>Выдача подписок</h2>
      <span v-if="saved" class="status-pill" :class="{ running }"><i />{{ running ? 'Работает' : 'Остановлена' }}</span>
    </div>
    <p v-if="error" role="alert" class="failed">{{ error }}</p>
    <p v-if="!saved && busy" role="status">Загрузка настроек…</p>
    <Button v-else-if="!saved" type="button" class="secondary" @click="sync()">Повторить загрузку</Button>
    <form v-else @submit.prevent="sync(true)">
      <section class="subscription-fields settings-grid" :inert="busy">
        <label class="subscription-toggle full"><ToggleSwitch v-model="form.enabled" aria-label="Включить выдачу" /> Включить выдачу</label>
        <label>IP прослушивания<InputText v-model.trim="form.ip" required placeholder="127.0.0.1" /></label>
        <label>Порт<InputNumber v-model="form.port" :min="1" :max="65535" :use-grouping="false" required /></label>
        <label>Путь<InputText v-model.trim="form.path" required placeholder="/sub" /></label>
        <label>Публичный URL<InputText v-model.trim="form.public_url" type="url" placeholder="https://vpn.example.com/sub" /></label>
      </section>
      <section class="subscription-fields settings-grid" :inert="busy">
        <h2 class="full">Профиль Happ</h2>
        <label>Название<InputText v-model.trim="form.title" maxlength="25" /></label>
        <label>Интервал обновления, ч<InputNumber v-model="form.interval" :min="0" :max="8760" :use-grouping="false" required /></label>
        <label class="full">Описание<textarea v-model="form.description" rows="3" maxlength="200" /></label>
        <label>Ссылка поддержки<InputText v-model.trim="form.support" type="url" placeholder="https://t.me/…" /></label>
        <label>Сайт профиля<InputText v-model.trim="form.website" type="url" /></label>
      </section>
      <div class="editor-actions">
        <Button v-if="dirty && saved" type="button" class="icon-button" title="Отменить правки" aria-label="Отменить правки"
          :disabled="busy" @click="form = { ...saved }"><Undo2 :size="16" /></Button>
        <Button class="primary" type="submit" :disabled="busy || (!dirty && !error)"><Save :size="16" /> Сохранить</Button>
      </div>
    </form>
  </section>
</template>

<script setup lang="ts">
import Button from 'primevue/button'
import InputText from 'primevue/inputtext'
import ToggleSwitch from 'primevue/toggleswitch'
import Select from 'primevue/select'
import { useNotify } from './notices'
import { computed, onMounted, ref } from 'vue'
import { Copy, Save } from 'lucide-vue-next'

const notify = useNotify()

const props = defineProps<{
  users: { id: string; name: string; enabled: boolean; sub_id: string }[]
}>()

const form = ref({ enabled: false, ip: '127.0.0.1', port: 9090, path: '/sub', public_url: '', title: '', description: '', support: '', website: '', interval: 0 })
const saved = ref<typeof form.value>()
const running = ref(false)
const busy = ref(false)
const user = ref('')
const enabledUsers = computed(() => props.users.filter(item => item.enabled))
const link = computed(() => {
  const settings = saved.value
  if (!settings || !running.value || !props.users.some(item => item.enabled && item.sub_id === user.value)) return ''
  if (settings.public_url) return settings.public_url.replace(/\/+$/, '') + '/' + user.value
  const ip = settings.ip === '0.0.0.0' || settings.ip === '::' ? location.hostname : settings.ip
  const host = ip.includes(':') && !ip.startsWith('[') ? '[' + ip + ']' : ip
  return 'http://' + host + ':' + settings.port + settings.path + '/' + user.value
})

async function sync(save = false) {
  busy.value = true
  try {
    if (save) {
      const result = await fetch(new URL('api/subscription', document.baseURI), {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json', 'X-Panel-Request': '1' },
        body: JSON.stringify(form.value),
      })
      if (!result.ok) throw new Error((await result.json()).error)
    }
    const result = await fetch(new URL('api/subscription', document.baseURI))
    if (!result.ok) throw new Error('Не удалось загрузить настройки')
    const state = await result.json()
    form.value = { ...state.settings }
    saved.value = state.settings
    running.value = state.running
    if (state.error) notify(state.error, true)
    else if (save) notify('Настройки сохранены')
  } catch (cause) {
    notify(cause instanceof Error ? cause.message : 'Не удалось сохранить настройки', true)
  } finally {
    busy.value = false
  }
}

async function copy() {
  try {
    await navigator.clipboard.writeText(link.value)
    notify('Ссылка скопирована')
  } catch {
    notify('Выделите и скопируйте ссылку вручную', true)
  }
}
onMounted(() => sync())
</script>

<template>
  <section class="panel card subscriptions">
  <form @submit.prevent="sync(true)">
    <section class="subscription-fields">
      <div class="section-header"><h2>Выдача</h2><span class="status-pill" :class="{ running }"><i />{{ running ? 'Работает' : 'Остановлена' }}</span></div>
      <label class="subscription-toggle"><ToggleSwitch v-model="form.enabled" aria-label="Включить выдачу" /> Включить выдачу</label>
      <label>IP прослушивания<InputText v-model.trim="form.ip" required placeholder="127.0.0.1" /></label>
      <label>Порт<input v-model.number="form.port" type="number" min="1" max="65535" required></label>
      <label>Путь<InputText v-model.trim="form.path" required placeholder="/sub" /></label>
      <label>Публичный URL<InputText v-model.trim="form.public_url" type="url" placeholder="https://vpn.example.com/sub" /></label>
    </section>
    <section class="subscription-fields">
      <h2>Профиль Happ</h2>
      <label>Название<InputText v-model.trim="form.title" maxlength="25" /></label>
      <label>Описание<InputText v-model.trim="form.description" maxlength="200" /></label>
      <label>Ссылка поддержки<InputText v-model.trim="form.support" type="url" placeholder="https://t.me/…" /></label>
      <label>Сайт профиля<InputText v-model.trim="form.website" type="url" /></label>
      <label>Интервал обновления, ч<input v-model.number="form.interval" type="number" min="0" max="8760" required></label>
    </section>
    <div><Button class="primary" type="submit" :disabled="busy"><Save :size="16" /> Сохранить</Button></div>
  </form>
  <section v-if="running" class="subscription-fields subscription-link">
    <h2>Ссылка пользователя</h2>
    <Select v-model="user" aria-label="Пользователь" placeholder="Выберите пользователя" :options="enabledUsers"
      option-label="name" option-value="sub_id" :filter="enabledUsers.length > 8" filter-placeholder="Поиск пользователя" checkmark />
    <div v-if="link" class="subscription-copy">
      <InputText :model-value="link" aria-label="Ссылка подписки" readonly />
      <Button class="secondary" @click="copy"><Copy :size="16" /> Копировать</Button>
    </div>
  </section>
  </section>
</template>



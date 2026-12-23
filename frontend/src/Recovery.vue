<script setup lang="ts">
import { ref } from 'vue'
import { useFileDialog, useIntervalFn } from '@vueuse/core'
import { useConfirmation } from './confirm'
import FormDialog from './FormDialog.vue'
import { ChevronRight, Download, Pin, RefreshCw } from 'lucide-vue-next'
import Button from 'primevue/button'
import { api } from './api'
import { useNotify } from './notices'

defineProps<{ writable: boolean; node: string }>()
type Archive = { ID: string; Received: number; Expires: number; Size: number; Pinned: boolean }
type Info = { archives: Archive[]; fingerprint: string; hours: number; issue?: string; copies: number; total: number }
const info = ref<Info>()
const notify = useNotify()
const busy = ref(false)
const date = (stamp: number) => new Date(stamp * 1000).toLocaleString('ru-RU')
const ask = useConfirmation()
const warning = ref('')
const picker = useFileDialog({ multiple: false, reset: true })
let action: 'key' | 'pin' | 'restore'
function choose(kind: typeof action) {
  action = kind
  picker.open({ accept: { key: '.public', pin: '.pin', restore: '.vpn' }[kind] })
}
async function refresh() {
  try { info.value = await api<Info>('/recovery') }
  catch { notify('Не удалось получить список резервных копий', true) }
}
picker.onChange(async files => {
  const file = files?.[0]
  if (!file) return
  busy.value = true
  try {
    if (action === 'restore') {
      if (!file.name.endsWith('.vpn') || file.size > 8 * 1024 ** 2) throw new Error('Выберите пакет restore.vpn до 8 МиБ')
      const magic = 'VPNPANEL-RESTORE-1\n'
      if (await file.slice(0, magic.length).text() !== magic) throw new Error('Выберите пакет restore.vpn, подготовленный командой recovery prepare')
      if (!await ask('Сделать этот узел головным и заменить пользователей, подключения и настройки данными из пакета?', 'Восстановить')) return
      const response = await fetch(new URL('api/recovery/restore', document.baseURI), {
        method: 'POST', headers: { 'X-Panel-Request': '1' }, body: file,
      })
      const result = await response.json()
      if (!response.ok) throw new Error(result.error)
      if (result.warning) warning.value = result.warning
      else reload()
      return
    }
    if (file.size > 8192) throw new Error('Некорректный файл')
    const data = JSON.parse(await file.text())
    if (action === 'key') {
      if (typeof data.Encrypt !== 'string' || typeof data.Verify !== 'string') throw new Error('Выберите публичный файл owner.public')
      await api('/recovery/key', 'POST', { Encrypt: data.Encrypt, Verify: data.Verify, Authorization: data.Authorization })
      notify('Публичный ключ зарегистрирован')
    } else {
      if (typeof data.ID !== 'string' || typeof data.Signature !== 'string') throw new Error('Выберите подписанный файл archive.pin')
      await api('/recovery/pin', 'POST', { ID: data.ID, Signature: data.Signature })
      notify('Копия закреплена на этом узле')
    }
    await refresh()
  } catch (e) { notify(e instanceof Error ? e.message : 'Ошибка загрузки', true) }
  finally { busy.value = false }
})
function reload() { window.location.reload() }
useIntervalFn(refresh, 15000, { immediateCallback: true })
</script>

<template>
  <FormDialog v-if="warning" title="Управление восстановлено" @close="reload">
    <p>{{ warning }}</p>
    <Button class="primary" @click="reload">Обновить панель</Button>
  </FormDialog>
  <details v-if="info" class="panel user-entry">
    <summary class="server-summary">
      <ChevronRight :size="16" />
      <span class="user-identity"><strong>Резервные копии</strong>
        <small>{{ !info.fingerprint ? 'Ключ не настроен' : info.archives.length ? 'Последняя получена ' + date(info.archives[0].Received) : 'Ожидание первой копии' }}</small>
      </span>
      <span>{{ info.archives.length }}</span>
    </summary>
    <div class="card dialog-fields user-edit">
      <p v-if="info.issue" role="alert">{{ info.issue }}</p>
      <template v-if="!info.fingerprint">
        <p v-if="writable">Выполните <code>vpnpanel recovery keygen</code> на личном устройстве. Сохраните owner.key офлайн и загрузите только owner.public.</p>
        <p v-else>Дождитесь настройки публичного ключа на головной панели.</p>
      </template>
      <template v-else>
        <p>Узел <code>{{ node }}</code><br>Отпечаток ключа <code>{{ info.fingerprint }}</code></p>
        <p v-if="writable">Проверка изменений каждые {{ info.hours }} ч. В копию входят пользователи, серверы, шаблоны и настройки подписки. Статистика исключена.</p>
        <p v-if="info.total">Последнюю копию подтвердили {{ info.copies }} из {{ info.total }} узлов.</p>
        <div v-for="archive in info.archives" :key="archive.ID" class="section-header">
          <span class="user-identity">
            <strong>{{ date(archive.Received) }}</strong>
            <small>{{ Math.ceil(archive.Size / 1024) }} КиБ, {{ archive.Pinned ? 'закреплена' : 'хранить минимум до ' + date(archive.Expires) }}</small>
          </span>
          <a :href="'api/recovery/files/' + archive.ID" download :aria-label="'Скачать копию за ' + date(archive.Received)" title="Скачать зашифрованную копию"><Download :size="18" /></a>
        </div>
        <p>Для восстановления скачайте копию и <a href="api/recovery/target" download>файл получателя</a>. На личном устройстве выполните <code>vpnpanel recovery prepare -dump ИМЯ_КОПИИ</code>. Загрузите полученный restore.vpn.</p>
      </template>
      <div class="uuid-actions">
        <Button class="icon-button" aria-label="Обновить список" title="Обновить список" :disabled="busy" @click="refresh"><RefreshCw :size="16" /></Button>
        <Button v-if="writable" class="secondary" :disabled="busy" @click="choose('key')">{{ info.fingerprint ? 'Сменить ключ' : 'Загрузить owner.public' }}</Button>
        <Button v-if="info.archives.length" class="icon-button" aria-label="Загрузить подпись закрепления" title="Загрузить archive.pin" :disabled="busy" @click="choose('pin')"><Pin :size="16" /></Button>
        <Button v-if="info.fingerprint" class="secondary" :disabled="busy" @click="choose('restore')">Восстановить</Button>
      </div>
    </div>
  </details>
</template>
<style scoped>
code { overflow-wrap: anywhere; }
a { color: inherit; }
</style>

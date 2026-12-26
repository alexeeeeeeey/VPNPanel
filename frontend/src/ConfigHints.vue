<script setup lang="ts">
import { computed } from 'vue'
import Button from 'primevue/button'
import { ChevronRight, Copy } from 'lucide-vue-next'
import { builtinHints, geoBase, statsConfig } from './configDefaults'
import { useNotify } from './notices'

const props = defineProps<{ kind: 'server' | 'client'; address: string }>()
const placeholders = {
  server: {
    INBOUND_IP: 'Адрес сервера для входящих подключений на порту 443.',
    OUTBOUND_IP: 'Адрес сервера для выхода в интернет.',
    SNI_DOMAIN: 'Домен для SelfSNI на 127.0.0.1:9443.',
    PRIVATE_KEY: 'Закрытый ключ REALITY.',
    SHORT_ID: 'Короткий идентификатор REALITY.',
  },
  client: {
    PROFILE_NAME: 'Название профиля в приложении.',
    SERVER_ADDRESS: 'Входной IP или домен сервера.',
    SNI_DOMAIN: 'Домен SNI из конфига сервера.',
    PUBLIC_KEY: 'Публичный ключ REALITY сервера.',
    SHORT_ID: 'Один из коротких идентификаторов сервера.',
  },
}

const stats = computed(() => JSON.stringify(statsConfig(props.address), null, 2))
const notify = useNotify()
async function copyStats() {
  try {
    await navigator.clipboard.writeText(stats.value)
    notify('Настройки статистики скопированы')
  } catch { notify('Не удалось скопировать настройки', true) }
}
</script>

<template>
  <section class="panel config-hints" aria-label="Подсказки">
    <details>
      <summary><ChevronRight :size="16" />Плейсхолдеры</summary>
      <dl>
        <template v-for="(hint, key) in placeholders[kind]" :key="key">
          <dt><code>{{ key }}</code></dt>
          <dd>{{ hint }}</dd>
        </template>
      </dl>
    </details>
    <details>
      <summary><ChevronRight :size="16" />Встроенные переменные</summary>
      <div>
        <p>Панель подставит значения при сборке. Укажите метку в кавычках в поле <code>{{ kind === 'server' ? 'clients' : 'id' }}</code>.</p>
        <dl>
          <template v-for="(hint, marker) in builtinHints[kind]" :key="marker">
            <dt><code>"{{ marker }}"</code></dt>
            <dd>{{ hint }}</dd>
          </template>
        </dl>
      </div>
    </details>
    <details v-if="kind === 'server'">
      <summary><ChevronRight :size="16" />Статистика Xray API</summary>
      <div>
        <p>Добавьте <code>api</code>, <code>stats</code> и <code>policy</code> в корень конфига. Оставьте API на loopback.</p>
        <p>StatsService собирает статистику. HandlerService позволяет добавлять клиентов VLESS без перезапуска.</p>
        <p v-if="!address">Запустите панель с <code>-xray-api 127.0.0.1:10085</code>.</p>
        <pre>{{ stats }}</pre>
        <Button type="button" class="secondary" @click="copyStats"><Copy :size="16" />Копировать JSON</Button>
      </div>
    </details>
    <details>
      <summary><ChevronRight :size="16" />Геоданные Happ</summary>
      <div class="geo-links">
        <a v-for="file in ['geoip.dat', 'geosite.dat']" :key="file" class="text-link" :href="geoBase + '/' + file">{{ file }}</a>
      </div>
    </details>
  </section>
</template>

<style scoped>
.config-hints { overflow: hidden; min-width: 0; overflow-wrap: anywhere; }
details + details { border-top: 1px solid var(--edge); }
summary { display: flex; align-items: center; gap: 8px; padding: 13px 14px; cursor: pointer; list-style: none; font-weight: 500; }
summary::-webkit-details-marker { display: none; }
summary svg { flex: none; color: var(--muted); }
summary:hover { background: var(--hover); }
summary:focus-visible { outline-offset: -3px; }
details[open] summary svg { transform: rotate(90deg); color: var(--accent); }
details > :is(dl, div) { padding: 0 14px 14px; color: var(--muted); font-size: 13px; line-height: 1.5; }
dd { margin: 2px 0 0; }
dd + dt, p + p, p + dl { margin-top: 10px; }
code, pre { font: 13px/1.5 var(--mono); color: var(--text); }
pre { margin: 12px 0; padding: 10px; background: var(--field); border-radius: 6px; white-space: pre-wrap; }
.secondary { width: 100%; }
.geo-links { display: flex; gap: 16px; flex-wrap: wrap; }
</style>

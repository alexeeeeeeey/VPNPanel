<script setup lang="ts">
import { builtinHints, geoBase } from './configDefaults'

defineProps<{ kind: 'server' | 'client' }>()
</script>

<template>
  <section class="panel card config-hints">
    <template v-if="kind === 'server'">
      <p><b>INBOUND_IP</b> принимает подключения на порту 443. <b>OUTBOUND_IP</b> задаёт исходный адрес для выхода в интернет. Оба адреса должны быть назначены серверу.</p>
      <p>Замените SNI_DOMAIN, PRIVATE_KEY и SHORT_ID. SelfSNI на 127.0.0.1:9443.</p>
    </template>
    <p v-else>Укажите входной IP или его домен в SERVER_ADDRESS. Замените PROFILE_NAME, SNI_DOMAIN, PUBLIC_KEY и SHORT_ID. Домен и Short ID должны совпадать с серверными.</p>
    <p>Geo из профиля Happ <a :href="geoBase + '/geoip.dat'">geoip.dat</a> и <a :href="geoBase + '/geosite.dat'">geosite.dat</a></p>
    <details>
      <summary>Встроенные переменные</summary>
      <p v-for="(hint, marker) in builtinHints[kind]" :key="marker"><code>"{{ marker }}"</code>{{ hint }}</p>
      <p v-if="kind === 'client'">Вставьте метку в поле <b>id</b>.</p>
    </details>
  </section>
</template>

<script setup lang="ts">
import { builtinHints } from './configDefaults'

defineProps<{ kind: 'server' | 'client' }>()
</script>

<template>
  <section class="panel card config-hints">
    <details>
      <summary>Встроенные переменные</summary>
      <p v-for="(hint, marker) in builtinHints[kind]" :key="marker"><code>"{{ marker }}"</code>{{ hint }}</p>
      <p v-if="kind === 'client'">Вставьте метку в поле <b>id</b>. В строках также работают $UUID, $UUID_LIMITED, $USER_UUID и $USER_UUID_LIMITED.</p>
    </details>
  </section>
</template>

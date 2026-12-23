<script setup lang="ts">
import { builtinHints } from './configDefaults'

defineProps<{ kind: 'server' | 'client' }>()
</script>

<template>
  <section class="panel card config-hints">
    <details>
      <summary>Встроенные переменные</summary>
      <p v-for="(hint, marker) in builtinHints[kind]" :key="marker"><code>"{{ marker }}"</code>{{ hint }}</p>
      <p v-if="kind === 'client'">Вставьте метку в поле <b>id</b>.</p>
    </details>
  </section>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { Search, X } from 'lucide-vue-next'

defineProps<{ label: string; placeholder?: string }>()
const value = defineModel<string>({ required: true })
const input = ref<HTMLInputElement>()

function clear() {
  value.value = ''
  input.value?.focus()
}
</script>

<template>
  <div class="search-field">
    <Search :size="16" aria-hidden="true" />
    <input ref="input" v-model="value" type="search" :aria-label="label" :placeholder="placeholder || label"
      autocomplete="off" @keydown.esc.prevent="clear" />
    <button v-if="value" type="button" class="clear-search" aria-label="Очистить поиск" title="Очистить поиск" @click="clear">
      <X :size="16" />
    </button>
  </div>
</template>

<style scoped>
.search-field { position: relative; display: flex; align-items: center; flex: 1; min-width: 0; color: var(--muted); }
.search-field > svg { position: absolute; left: 12px; pointer-events: none; }
.search-field input[type=search] { width: 100%; padding-inline: 36px; }
input::-webkit-search-cancel-button { display: none; }
.clear-search { position: absolute; right: 4px; display: grid; place-items: center; width: 28px; height: 28px; border-radius: 6px; transition: background-color .14s, color .14s; }
.clear-search:hover, .clear-search:focus-visible { background: var(--selected); color: white; }
</style>

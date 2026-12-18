<script setup lang="ts">
import Dialog from 'primevue/dialog'

defineProps<{ title: string; busy?: boolean }>()
defineEmits<{ close: [] }>()
</script>

<template>
  <Dialog visible modal class="form-dialog" :header="title" :draggable="false"
    :closable="!busy" :close-on-escape="!busy" :dismissable-mask="!busy"
    @update:visible="!$event && !busy && $emit('close')">
    <slot />
  </Dialog>
</template>

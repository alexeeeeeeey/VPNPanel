<script setup lang="ts">
import { computed } from 'vue'
import InputText from 'primevue/inputtext'
import { nameTooLong } from './validation'

defineOptions({ inheritAttrs: false })
const name = defineModel<string>({ required: true })
const invalid = computed(() => nameTooLong(name.value))
</script>

<template>
  <InputText v-model="name" v-bind="$attrs" required :invalid="invalid" :aria-invalid="invalid" />
  <small v-if="invalid" class="failed" role="alert">Имя должно занимать не больше 120 байт в UTF-8</small>
</template>

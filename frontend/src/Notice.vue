<script setup lang="ts">
import { watch } from 'vue'
import { useNotify } from './notices'

const notify = useNotify()

const props = defineProps<{ text: string; error?: boolean }>()
watch(() => props.text, text => { if (text) notify(text, props.error) }, { immediate: true })
</script>

<template></template>

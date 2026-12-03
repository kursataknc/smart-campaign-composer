<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ model: string }>()
const demo = computed(() => props.model === 'demo')
</script>

<template>
  <span class="badge" :class="{ demo }" data-test="mode">{{ demo ? 'Demo mode (mock LLM, no API key)' : `Claude: ${model}` }}</span>
</template>

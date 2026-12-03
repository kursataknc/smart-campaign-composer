<script setup lang="ts">
import { computed } from 'vue'
import { checkEstimate } from '../lib/template'

// "N / limit" in code points, with {{first_name}} counted at its fallback length (see lib/template.ts). It never cuts the text; over the limit it says by
// how much, in words, so the state does not depend on colour.
const props = defineProps<{ text: string; limit: number }>()
const r = computed(() => checkEstimate(props.text, props.limit))
</script>

<template>
  <span class="counter" :data-state="r.ok ? 'ok' : 'over'">{{ r.count }} / {{ limit }}<template v-if="!r.ok"> — {{ r.over }} over the limit</template></span>
</template>

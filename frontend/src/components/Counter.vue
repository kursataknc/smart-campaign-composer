<script setup lang="ts">
import { computed } from 'vue'
import { checkEstimate, FIRST_NAME_FALLBACK_RUNES } from '../lib/template'

// "N / limit" in code points, with {{first_name}} counted as `names` long. It
// never cuts the text. Over the limit even with the fallback name it says by how
// much; over only with the longest name it warns, because the audience may have
// changed and the server decides. Both are in words, not only in colour.
const props = defineProps<{ text: string; limit: number; names: number }>()
const r = computed(() => checkEstimate(props.text, props.limit, props.names))
const state = computed(() => {
  if (r.value.ok) return 'ok'
  return checkEstimate(props.text, props.limit, FIRST_NAME_FALLBACK_RUNES).ok ? 'warn' : 'over'
})
</script>

<template>
  <span class="counter" :data-state="state">{{ r.count }} / {{ limit }}<template v-if="state === 'over'"> — {{ r.over }} over the limit</template><template v-else-if="state === 'warn'"> — may not fit the longest name</template></span>
</template>

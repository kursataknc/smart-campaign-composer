<script setup lang="ts">
import { computed } from 'vue'

// Shows copy exactly as typed, with {{variables}} marked. Everything is plain
// text interpolation: nothing in `text` is ever interpreted as markup.
const props = defineProps<{ text: string }>()
const parts = computed(() => props.text.split(/(\{\{[^{}]*\}\})/).filter((p) => p !== '').map((p) => ({ v: /^\{\{[^{}]*\}\}$/.test(p), p })))
</script>

<template>
  <span class="tpl"><template v-for="(x, i) in parts" :key="i"><span v-if="x.v" class="var">{{ x.p }}</span><template v-else>{{ x.p }}</template></template></span>
</template>

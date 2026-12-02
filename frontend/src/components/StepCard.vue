<script setup lang="ts">
import { nextTick, onMounted, ref, useId, watch } from 'vue'

const props = defineProps<{ n: number; title: string; state: 'active' | 'done' | 'todo'; focusOnMount?: boolean }>()
const id = useId()
const heading = ref<HTMLElement | null>(null)

// Focus follows the flow: when a step becomes the active one its heading takes
// focus, so keyboard and screen-reader users land where the page moved to. It
// does not fire on first render, which would steal focus on page load.
watch(
  () => props.state,
  async (now, before) => {
    if (now === 'active' && before !== 'active') {
      await nextTick()
      heading.value?.focus()
    }
  },
)

// A step that appears because the user just completed the previous one (the
// delivery step after approval) takes focus when it is created.
onMounted(() => {
  if (props.focusOnMount && props.state === 'active') heading.value?.focus()
})
</script>

<template>
  <section class="card" :data-state="state" :aria-labelledby="id">
    <h2 :id="id" ref="heading" tabindex="-1"><span class="n" aria-hidden="true">{{ n }}</span>{{ title }}</h2>
    <slot />
  </section>
</template>

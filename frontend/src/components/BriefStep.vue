<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import { messageFor } from '../api/errors'
import { LIMITS, runeCount } from '../lib/runes'
import { briefProblem, type BriefProblem } from '../lib/template'
import { useCampaignStore } from '../stores/campaign'

const emit = defineEmits<{ created: [id: string] }>()

// The sample brief of the case (docs/CASE.md); the demo model answers it with a
// non-trivial audience.
const EXAMPLE = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

const store = useCampaignStore()
const uid = useId()
const brief = ref('')
const textarea = ref<HTMLTextAreaElement | null>(null)
const alertBox = ref<HTMLElement | null>(null)

const creating = computed(() => store.state.phase === 'creating')
const error = computed(() => (store.state.phase === 'empty' ? store.state.error : undefined))
const reason = computed(() => (store.state.phase === 'empty' ? store.state.reason : undefined))
const problem = computed<BriefProblem | null>(() => briefProblem(brief.value))
const count = computed(() => runeCount(brief.value))
// A blank field is not an error until the user typed something.
const shown = computed(() => (problem.value && (brief.value !== '' || problem.value !== 'empty') ? problem.value : null))
const problemText = computed(() => {
  switch (shown.value) {
    case 'empty':
      return 'The brief is empty. Describe the campaign you want.'
    case 'too_long':
      return `The brief is ${count.value} characters; the limit is ${LIMITS.brief}. Shorten it.`
    case 'control':
      return 'The brief contains control characters. Remove them (new lines and tabs are fine).'
    default:
      return ''
  }
})

function useExample() {
  brief.value = EXAMPLE
  void nextTick(() => textarea.value?.focus())
}

async function submit() {
  if (problem.value || creating.value) return
  const id = await store.create(brief.value)
  if (id) emit('created', id)
}

watch(error, async (e) => {
  if (e) {
    await nextTick()
    alertBox.value?.focus()
  }
})
</script>

<template>
  <form class="narrow" :aria-busy="creating ? 'true' : 'false'" novalidate @submit.prevent="submit">
    <label :for="`${uid}-brief`">Campaign brief</label>
    <p :id="`${uid}-hint`" class="muted">Describe who should get the message and what it should say. English or Turkish.</p>
    <textarea
      :id="`${uid}-brief`"
      ref="textarea"
      v-model="brief"
      :disabled="creating"
      :aria-invalid="shown ? 'true' : 'false'"
      :aria-describedby="[`${uid}-hint`, `${uid}-count`, shown ? `${uid}-problem` : ''].filter(Boolean).join(' ')"
    />
    <p :id="`${uid}-count`" class="muted" data-test="brief-count">{{ count }} / {{ LIMITS.brief }}</p>
    <p v-if="shown" :id="`${uid}-problem`" class="notice warn" data-test="brief-problem">{{ problemText }}</p>
    <div v-if="error" ref="alertBox" class="notice error" role="alert" tabindex="-1">
      {{ messageFor(error) }}
      <p v-if="reason" data-test="reason">The model's explanation: {{ reason }}</p>
    </div>
    <div class="row">
      <button class="primary" type="submit" :disabled="creating || problem !== null">{{ creating ? 'Creating draft…' : 'Create campaign' }}</button>
      <button v-if="!creating" type="button" data-test="example" @click="useExample">Use the example brief</button>
      <button v-else type="button" data-test="cancel" @click="store.cancelCreate()">Cancel</button>
    </div>
    <p v-if="creating" class="muted" role="status">Building the audience can take up to a minute. Nothing is sent to anyone: this only creates a draft.</p>
  </form>
</template>

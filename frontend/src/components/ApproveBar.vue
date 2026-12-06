<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { canApprove, type FlowState } from '../flow/machine'
import { describeLocal, inputBounds, localInputToDate, scheduleProblem, wallTimeNote } from '../lib/schedule'

const props = defineProps<{ state: FlowState; dirty: boolean }>()
const emit = defineEmits<{ approve: [o: { sendAt: string | null }] }>()
const id = useId()

// The send time is typed in the browser's local zone; what leaves this
// component is one UTC instant (or null: send now).
const mode = ref<'now' | 'later'>('now')
const value = ref('')

const picked = computed(() => (mode.value === 'later' ? localInputToDate(value.value) : null))
// `new Date()` is read when the pick changes: the limits are a courtesy, the
// server checks again when the request arrives.
const problem = computed(() => (mode.value === 'later' ? scheduleProblem(picked.value, new Date()) : null))
const bounds = computed(() => (mode.value === 'later' ? inputBounds(new Date()) : null))
const described = computed(() => (picked.value ? describeLocal(picked.value) : null))
const wallNote = computed(() => (picked.value ? wallTimeNote(value.value, picked.value) : null))

const verdict = computed(() => canApprove(props.state, { dirty: props.dirty, scheduleProblem: problem.value }))
const busy = computed(() => props.state.phase === 'approving')
const label = computed(() => (busy.value ? 'Approving…' : mode.value === 'later' ? 'Approve and schedule' : 'Approve and send'))
// The picker is part of the approval: it is read only while one is in flight.
const locked = computed(() => props.state.phase !== 'review')

function approve(): void {
  emit('approve', { sendAt: picked.value ? picked.value.toISOString() : null })
}
</script>

<template>
  <div>
    <fieldset class="when" :disabled="locked">
      <legend>When to send</legend>
      <label class="inline"><input v-model="mode" type="radio" value="now" data-test="mode-now" :name="`${id}-mode`" /> Send now</label>
      <label class="inline"><input v-model="mode" type="radio" value="later" data-test="mode-later" :name="`${id}-mode`" /> Schedule for later</label>
      <template v-if="mode === 'later'">
        <label :for="`${id}-at`">Send at (your local time)</label>
        <input :id="`${id}-at`" v-model="value" type="datetime-local" data-test="send-at" :min="bounds?.min" :max="bounds?.max" :aria-describedby="`${id}-zone`" :aria-invalid="problem !== null && value !== ''" />
        <div :id="`${id}-zone`" data-test="zone-note" class="muted">
          <template v-if="described">
            Sends on {{ described.local }} in your time zone, {{ described.zone }} ({{ described.offset }}), which is <span class="nowrap">{{ described.utc }}</span>.
          </template>
          <template v-else>Times are in your local time zone. The server stores and sends them as UTC.</template>
        </div>
        <p v-if="wallNote" class="notice warn" data-test="wall-note">{{ wallNote }}</p>
      </template>
    </fieldset>
    <div class="row">
      <button class="primary" type="button" data-test="approve" :disabled="!verdict.ok" :aria-describedby="`${id}-reason`" @click="approve">{{ label }}</button>
      <p :id="`${id}-reason`" class="muted" data-test="approve-reason">
        <template v-if="verdict.reason">{{ verdict.reason }}</template>
        <template v-else-if="mode === 'later'">Approving queues the messages now. They are sent at the time above, unless you cancel before sending starts. Consent is checked again when each one is sent.</template>
        <template v-else>Approving queues the messages for the mock provider. No real person is contacted.</template>
      </p>
    </div>
  </div>
</template>

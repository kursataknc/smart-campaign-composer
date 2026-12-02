<script setup lang="ts">
import { computed, useId } from 'vue'
import { canApprove, type FlowState } from '../flow/machine'

const props = defineProps<{ state: FlowState; dirty: boolean }>()
defineEmits<{ approve: [] }>()
const id = useId()
const verdict = computed(() => canApprove(props.state, { dirty: props.dirty }))
const busy = computed(() => props.state.phase === 'approving')
</script>

<template>
  <div class="row">
    <button class="primary" type="button" data-test="approve" :disabled="!verdict.ok" :aria-describedby="`${id}-reason`" @click="$emit('approve')">{{ busy ? 'Approving…' : 'Approve and send' }}</button>
    <p :id="`${id}-reason`" class="muted" data-test="approve-reason">
      <template v-if="verdict.reason">{{ verdict.reason }}</template>
      <template v-else>Approving queues the messages for the mock provider. No real person is contacted.</template>
    </p>
  </div>
</template>

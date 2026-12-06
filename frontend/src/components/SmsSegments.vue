<script setup lang="ts">
import { computed } from 'vue'
import { smsEstimate, type SmsSize } from '../lib/sms'

// An estimate of how the SMS would be sent (ADR-0010). Information only: it
// closes nothing, and it is not a live region, so typing is not narrated.
const props = defineProps<{ text: string; names: number }>()
const estimate = computed(() => smsEstimate(props.text, props.names))
const say = (s: SmsSize) => `${s.encoding}, ${s.segments} ${s.segments === 1 ? 'segment' : 'segments'}`
</script>

<template>
  <p class="muted" data-test="sms-segments">Estimate: {{ say(estimate.plain) }}.<template v-if="estimate.wide">{{ ' ' }}{{ say(estimate.wide) }} if the name has a letter outside GSM-7 (such as ş or ğ).</template></p>
</template>

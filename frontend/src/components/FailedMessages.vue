<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ApiError, messageFor } from '../api/errors'
import type { FailedMessage } from '../api/types'
import { apiClient, useCampaignStore } from '../stores/campaign'

// The failed messages of a completed campaign and the button that sends them
// again. It is mounted only while the campaign is completed, so every round of
// sending reads a fresh list.
const props = defineProps<{ campaignId: string }>()
const emit = defineEmits<{ resend: [o: { round: number; confirmAmbiguous: boolean }] }>()
const store = useCampaignStore()

const rows = ref<FailedMessage[]>([])
const next = ref<number | null>(null)
const ambiguous = ref(0)
const round = ref(0)
const maxRounds = ref(3)
const confirmed = ref(false)
const loading = ref(false)
const error = ref<string | null>(null)

async function load(): Promise<void> {
  if (loading.value) return
  loading.value = true
  error.value = null
  try {
    const page = await apiClient().failedMessages(props.campaignId, next.value ?? undefined)
    rows.value = [...rows.value, ...page.messages]
    next.value = page.next_after
    ambiguous.value = page.ambiguous
    round.value = page.retry_round
    maxRounds.value = page.max_retry_rounds
  } catch (e) {
    error.value = e instanceof ApiError ? e.code : 'bad_response'
  } finally {
    loading.value = false
  }
}
onMounted(load)

// The server refused the resend because what this page shows is not what the
// campaign is now: read the list again, from the start, and ask again.
const reread = new Set(['retry_round_stale', 'retry_limit_reached', 'retry_confirmation_required'])
watch(
  () => store.resendError,
  (code) => {
    if (!code || !reread.has(code)) return
    rows.value = []
    next.value = null
    confirmed.value = false
    void load()
  },
)

const exhausted = computed(() => round.value >= maxRounds.value)
const blocked = computed(() => store.resending || exhausted.value || (ambiguous.value > 0 && !confirmed.value))
function resend(): void {
  if (blocked.value) return
  emit('resend', { round: round.value, confirmAmbiguous: confirmed.value })
}

const unsure = 'No clear answer from the provider; it may have been delivered'
const reasons: Record<string, string> = {
  permanent: 'Rejected by the provider',
  invalid_message: 'Not sent: the recipient or the message is not valid (for example no phone number)',
  transient: 'Provider error',
  rate_limited: 'Provider rate limit',
  error: 'Send error',
  ambiguous: unsure,
  timeout_ambiguous: unsure,
  transport_ambiguous: unsure,
  lease_expired: 'The sender stopped mid-send; it may have been delivered',
}
const reason = (code: string) => (Object.hasOwn(reasons, code) ? reasons[code]! : 'The send failed')
</script>

<template>
  <section class="failed" aria-labelledby="failed-title">
    <h3 id="failed-title">Failed messages</h3>
    <p v-if="ambiguous > 0" class="notice warn" data-test="ambiguous">
      {{ ambiguous }} of them may already have been delivered. Resending uses the same key, so a provider that still remembers it will not send them twice. A provider that has forgotten the key will: these people may then receive the message twice, and nothing here can prevent that.
    </p>
    <p class="muted">Resending tries every failed message again. Consent is checked again before each send.</p>
    <p v-if="exhausted" class="notice error" data-test="rounds-used">This campaign has used all {{ maxRounds }} resend rounds.</p>
    <p v-else class="muted" data-test="rounds">Resend round {{ round + 1 }} of {{ maxRounds }}.</p>
    <label v-if="ambiguous > 0 && !exhausted" class="check">
      <input v-model="confirmed" type="checkbox" data-test="confirm-ambiguous" />
      I understand that {{ ambiguous }} of these people may receive the message twice, and I want to resend anyway.
    </label>
    <p v-if="store.resendError" class="notice error" role="alert" data-test="resend-error">{{ messageFor(store.resendError) }}</p>
    <div class="row">
      <button type="button" data-test="resend" :disabled="blocked" @click="resend">{{ store.resending ? 'Resending…' : 'Resend failed messages' }}</button>
    </div>
    <p v-if="error" class="notice error" data-test="failed-error">The list could not be read. {{ messageFor(error) }}</p>
    <div v-if="rows.length" class="scroll" tabindex="0" role="region" aria-label="Failed messages and why">
    <table class="counts">
      <caption class="sr-only">Failed messages and why</caption>
      <thead>
        <tr>
          <th scope="col">Channel</th>
          <th scope="col">User</th>
          <th scope="col">Reason</th>
          <th scope="col">HTTP</th>
          <th scope="col">Tries</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="m in rows" :key="m.id" data-test="failed-row">
          <th scope="row">{{ m.channel === 'sms' ? 'SMS' : 'Email' }}</th>
          <td>{{ m.user_id }} </td>
          <td>{{ reason(m.outcome) }} </td>
          <td>{{ m.http_status ?? '–' }} </td>
          <td>{{ m.tries }}</td>
        </tr>
      </tbody>
    </table>
    </div>
    <div v-if="next !== null || error" class="row">
      <button type="button" data-test="failed-more" :disabled="loading" @click="load">{{ error ? 'Read the list again' : 'Show more' }}</button>
    </div>
  </section>
</template>

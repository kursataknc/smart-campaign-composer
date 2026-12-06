<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import type { Counts } from '../api/types'
import { messageFor } from '../api/errors'
import { describeLocal } from '../lib/schedule'
import { statusLabels } from '../lib/status'
import { useAnnounceStore } from '../stores/announce'
import { useCampaignStore } from '../stores/campaign'
import { useLiveStore } from '../stores/live'
import FailedMessages from './FailedMessages.vue'

const campaignStore = useCampaignStore()
const live = useLiveStore()
const announce = useAnnounceStore()

const campaign = computed(() => campaignStore.campaign)
const approval = computed(() => campaign.value?.approval ?? null)
const snap = computed(() => live.snapshot)

const zero: Counts = { queued: 0, sending: 0, sent: 0, failed: 0, skipped: 0 }
const sms = computed(() => snap.value?.sms ?? zero)
const email = computed(() => snap.value?.email ?? zero)
const total = computed(() => snap.value?.total ?? (approval.value ? approval.value.queued.sms + approval.value.queued.email : 0))
const done = computed(() => sms.value.sent + sms.value.failed + sms.value.skipped + email.value.sent + email.value.failed + email.value.skipped)
const failed = computed(() => sms.value.failed + email.value.failed)
const percent = computed(() => (total.value > 0 ? Math.min(100, Math.round((done.value / total.value) * 100)) : 0))

// A campaign this page just cancelled is cancelled, whatever the last snapshot
// (taken before the cancel) still says.
const status = computed(() => (campaign.value?.status === 'cancelled' ? 'cancelled' : (snap.value?.status ?? campaign.value?.status ?? 'approved')))
const statusText = computed(() => statusLabels[status.value])

// Scheduled sending (ADR-0012): the time is shown in the person's own zone and
// in UTC. Cancel exists while the campaign is approved and nothing was claimed:
// the campaign store's own status must agree, so a cancel that came too late
// removes the button at once instead of at the next snapshot.
const sendAt = computed(() => (approval.value?.send_at ? new Date(approval.value.send_at) : null))
const sendAtText = computed(() => (sendAt.value ? describeLocal(sendAt.value) : null))
const pending = computed(() => status.value === 'approved' && campaign.value?.status === 'approved' && sendAt.value !== null)
const upcoming = computed(() => pending.value && sendAt.value !== null && sendAt.value.getTime() > Date.now())
const confirming = ref(false)
const cancelButton = ref<HTMLButtonElement | null>(null)
const keepButton = ref<HTMLButtonElement | null>(null)
async function askCancel(): Promise<void> {
  confirming.value = true
  await nextTick()
  keepButton.value?.focus() // the safe answer is the one under the keyboard
}
async function keep(): Promise<void> {
  confirming.value = false
  await nextTick()
  cancelButton.value?.focus()
}
async function confirmCancel(): Promise<void> {
  const changed = await campaignStore.cancel()
  confirming.value = false
  await nextTick()
  // Cancelled (or too late): the button is gone, keep the keyboard user here.
  // A failure leaves the button: put focus back on it to try again.
  if (changed) statusLine.value?.focus()
  else cancelButton.value?.focus()
}

const statusLine = ref<HTMLElement | null>(null)
async function resend(o: { round: number; confirmAmbiguous: boolean }): Promise<void> {
  const id = campaign.value?.id
  if (!id || !(await campaignStore.resendFailed(o))) return
  live.restart(id)
  await nextTick()
  statusLine.value?.focus() // the button is gone: keep the keyboard user here
}

const warningText: Record<string, string> = {
  all_recipients_skipped: 'Every recipient was skipped, so nothing was or will be delivered (consent withdrawn or the text was over a limit for all of them).',
  audience_changed: 'The audience changed between your preview and the approval; the approved size is what was queued.',
}
const notices = computed(() => {
  const out: string[] = []
  for (const w of snap.value?.warnings ?? []) out.push(warningText[w] ?? w)
  const n = approval.value?.skipped_over_limit ?? 0
  if (n > 0) out.push(`${n} recipients were skipped at approval because their personalised text was over a length limit.`)
  for (const w of approval.value?.warnings ?? []) if (!(snap.value?.warnings ?? []).includes(w)) out.push(warningText[w] ?? w)
  return out
})

watch(
  () => campaign.value?.id,
  (id) => {
    if (id) live.connect(id)
  },
  { immediate: true },
)
onBeforeUnmount(() => live.close())

// One announcement per status change (not per counter tick).
watch(
  () => snap.value?.status,
  (s) => {
    if (!s) return
    if (s === 'cancelled') return announce.say('The campaign was cancelled. Nothing was sent.')
    announce.say(`${statusText.value}: ${done.value} of ${total.value} done.` + (s === 'completed' ? ` ${sms.value.sent + email.value.sent} sent, ${failed.value} failed.` : ''))
  },
)

const rows = computed(() => [
  { key: 'sms', label: 'SMS', c: sms.value },
  { key: 'email', label: 'Email', c: email.value },
])
const cols = ['queued', 'sending', 'sent', 'failed', 'skipped'] as const
</script>

<template>
  <div class="narrow">
    <p ref="statusLine" tabindex="-1" data-test="status-line">
      Status: <strong data-test="status">{{ statusText }}</strong>
    </p>
    <div v-if="pending" class="notice" data-test="schedule-box">
      <p v-if="upcoming && sendAtText" data-test="scheduled">
        <strong data-mark="Scheduled:">{{ sendAtText.local }}</strong> in your time zone, {{ sendAtText.zone }} ({{ sendAtText.offset }}), which is <span class="nowrap">{{ sendAtText.utc }}</span>. Nothing is sent before then.
      </p>
      <p v-else data-test="waiting">The send time has passed. The campaign is waiting to start; the first message goes out as soon as the sender picks it up.</p>
      <div v-if="!confirming" class="row">
        <button ref="cancelButton" type="button" data-test="cancel" @click="askCancel">Cancel scheduled send</button>
      </div>
      <div v-else class="row" role="group" aria-label="Confirm cancelling" data-test="cancel-confirm">
        <p>Cancel this campaign? {{ total }} {{ total === 1 ? 'message' : 'messages' }} will not be sent. This cannot be undone.</p>
        <button ref="keepButton" type="button" data-test="cancel-keep" :disabled="campaignStore.cancelling" @click="keep">Keep it scheduled</button>
        <button type="button" data-test="cancel-yes" :disabled="campaignStore.cancelling" @click="confirmCancel">{{ campaignStore.cancelling ? 'Cancelling…' : 'Yes, cancel it' }}</button>
      </div>
    </div>
    <p v-if="campaignStore.cancelError" class="notice error" role="alert" data-test="cancel-error">{{ messageFor(campaignStore.cancelError) }}</p>
    <p v-if="status === 'cancelled'" class="notice ok" data-test="cancelled-note"><strong data-mark="Cancelled:">Cancelled.</strong> Nothing was sent: the queued messages were skipped.</p>
    <p v-if="live.phase === 'connecting'" class="muted" data-test="connection">Connecting to live status…</p>
    <p v-else-if="live.phase === 'reconnecting'" class="notice warn" data-test="connection">Reconnecting… the numbers below are the last ones received.</p>
    <div v-else-if="live.phase === 'lost'" class="notice error" role="alert" data-test="lost">
      Connection lost. The numbers below may be out of date.
      <div class="row"><button type="button" data-test="live-retry" @click="live.retry()">Retry</button></div>
    </div>
    <p v-else-if="live.phase === 'notfound'" class="notice error" role="alert" data-test="live-notfound">This campaign no longer exists.</p>

    <div class="bar-wrap">
      <div class="bar" role="progressbar" aria-label="Delivery progress" aria-valuemin="0" :aria-valuemax="total" :aria-valuenow="done" :aria-valuetext="`${done} of ${total} messages done`">
        <span :style="{ width: percent + '%' }" />
      </div>
      <p class="muted" data-test="progress-text">{{ done }} of {{ total }} messages done ({{ percent }}%)</p>
    </div>

    <div class="scroll" tabindex="0" role="region" aria-label="Messages by channel and status">
    <table class="counts">
      <caption class="sr-only">Messages by channel and status</caption>
      <thead>
        <tr>
          <th scope="col">Channel</th>
          <th v-for="c in cols" :key="c" scope="col">{{ c[0]!.toUpperCase() + c.slice(1) }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="r in rows" :key="r.key">
          <th scope="row">{{ r.label }}</th>
          <td v-for="c in cols" :key="c" :data-test="`${r.key}-${c}`">{{ r.c[c] }}</td>
        </tr>
      </tbody>
    </table>
    </div>

    <p v-if="failed > 0" class="notice error" data-test="failed-note"><strong data-mark="Failed:">{{ failed }} {{ failed === 1 ? 'message' : 'messages' }}</strong> could not be sent after all retries.</p>
    <FailedMessages v-if="failed > 0 && status === 'completed' && campaign" :key="campaign.id" :campaign-id="campaign.id" @resend="resend" />
    <div v-if="notices.length" class="notice warn" data-test="notices">
      <p v-for="(n, i) in notices" :key="i">{{ n }}</p>
    </div>
  </div>
</template>

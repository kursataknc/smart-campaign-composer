<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import type { Counts } from '../api/types'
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

const status = computed(() => snap.value?.status ?? campaign.value?.status ?? 'approved')
const statusText = computed(() => statusLabels[status.value])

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

    <p v-if="failed > 0" class="notice error" data-test="failed-note"><strong data-mark="Failed:">{{ failed }} {{ failed === 1 ? 'message' : 'messages' }} failed</strong> after all retries.</p>
    <FailedMessages v-if="failed > 0 && status === 'completed' && campaign" :key="campaign.id" :campaign-id="campaign.id" @resend="resend" />
    <div v-if="notices.length" class="notice warn" data-test="notices">
      <p v-for="(n, i) in notices" :key="i">{{ n }}</p>
    </div>
  </div>
</template>

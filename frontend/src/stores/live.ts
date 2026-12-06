import { defineStore } from 'pinia'
import { ref, shallowRef } from 'vue'
import { ApiError } from '../api/errors'
import type { CampaignStatus, Counts, Progress } from '../api/types'
import { apiClient } from './campaign'

// The EventSource seam: tests hand in a fake.
export interface EventSourceLike {
  readonly readyState: number
  addEventListener(name: string, fn: (e: Event) => void): void
  close(): void
}
let factory: (url: string) => EventSourceLike = (url) => new EventSource(url)
export function setEventSourceFactory(f: (url: string) => EventSourceLike): void {
  factory = f
}

const CLOSED = 2
const statuses: CampaignStatus[] = ['draft', 'approved', 'sending', 'completed', 'cancelled']

function counts(v: unknown): Counts | null {
  if (typeof v !== 'object' || v === null) return null
  const o = v as Record<string, unknown>
  const keys = ['queued', 'sending', 'sent', 'failed', 'skipped'] as const
  if (!keys.every((k) => typeof o[k] === 'number')) return null
  return { queued: o.queued as number, sending: o.sending as number, sent: o.sent as number, failed: o.failed as number, skipped: o.skipped as number }
}

// parseProgress validates a `status` event; anything mis-shaped is ignored, so
// a half-understood event never replaces the last good snapshot.
export function parseProgress(data: string): Progress | null {
  let v: unknown
  try {
    v = JSON.parse(data)
  } catch {
    return null
  }
  if (typeof v !== 'object' || v === null) return null
  const o = v as Record<string, unknown>
  const sms = counts(o.sms)
  const email = counts(o.email)
  if (!sms || !email || typeof o.total !== 'number' || typeof o.status !== 'string' || !statuses.includes(o.status as CampaignStatus)) return null
  const warnings = Array.isArray(o.warnings) ? o.warnings.filter((w): w is string => typeof w === 'string') : []
  return { status: o.status as CampaignStatus, total: o.total, sms, email, warnings }
}

export type LivePhase = 'idle' | 'connecting' | 'live' | 'reconnecting' | 'lost' | 'completed' | 'notfound'

// Live delivery status over EventSource. Each `status` event is a complete
// snapshot, so a reconnect needs no replay. The source is closed by us as soon
// as a `completed` snapshot arrives: the server hangs up after it, and an open
// EventSource would otherwise reconnect forever.
export const useLiveStore = defineStore('live', () => {
  const phase = ref<LivePhase>('idle')
  const snapshot = ref<Progress | null>(null)
  const current = shallowRef<EventSourceLike | null>(null)
  let id = ''

  function close(): void {
    current.value?.close()
    current.value = null
  }

  function connect(campaignId: string): void {
    close()
    // The same campaign keeps its last numbers while it reconnects (a Retry must
    // not send the bar backwards); another campaign never shows them.
    if (id !== campaignId) snapshot.value = null
    id = campaignId
    phase.value = 'connecting'
    const es = factory(`/api/campaigns/${encodeURIComponent(campaignId)}/events`)
    current.value = es
    const mine = () => current.value === es // events of a replaced or closed source are ignored
    es.addEventListener('open', () => {
      if (mine() && phase.value !== 'completed') phase.value = 'live'
    })
    es.addEventListener('status', (e) => {
      if (!mine()) return
      const p = parseProgress((e as MessageEvent).data as string)
      if (!p) return
      snapshot.value = p
      if (p.status === 'completed' || (p.status === 'cancelled' && p.sms.queued + p.sms.sending + p.email.queued + p.email.sending === 0)) { // the server hangs up after either (a cancel whose rows are not skipped yet is not final)
        phase.value = 'completed'
        close()
      } else phase.value = 'live'
    })
    es.addEventListener('error', () => {
      if (!mine()) return
      if (es.readyState === CLOSED) void reconcile(es)
      else phase.value = 'reconnecting' // the browser retries by itself
    })
  }

  // The browser gave up. EventSource exposes no status code, so ask the API.
  async function reconcile(es: EventSourceLike): Promise<void> {
    try {
      await apiClient().getCampaign(id)
      if (current.value === es) phase.value = 'lost'
    } catch (e) {
      if (current.value !== es) return
      phase.value = e instanceof ApiError && e.status === 404 ? 'notfound' : 'lost'
    }
  }

  function retry(): void {
    if (id) connect(id)
  }

  // restart follows a campaign that was reopened: its old numbers say
  // "completed", so they are dropped rather than shown while reconnecting.
  function restart(campaignId: string): void {
    snapshot.value = null
    connect(campaignId)
  }

  return { phase, snapshot, connect, close, retry, restart }
})

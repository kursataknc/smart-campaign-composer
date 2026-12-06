import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { createClient, type Client } from '../api/client'
import { ApiError } from '../api/errors'
import type { Campaign, ContentFields } from '../api/types'
import { canApprove, transition, type FlowEvent, type FlowState } from '../flow/machine'
import { clearLastCampaignId, setLastCampaignId } from '../lib/storage'

// The network seam: tests replace the client, the app uses the real one.
let client: Client | undefined
export function setClient(c: Client | undefined): void {
  client = c
}
export function apiClient(): Client {
  return api()
}
function api(): Client {
  return (client ??= createClient())
}

function codeOf(e: unknown): string {
  return e instanceof ApiError ? e.code : 'bad_response'
}

function isAbort(e: unknown): boolean {
  return e instanceof DOMException && e.name === 'AbortError'
}

// Thin wrapper over the pure state machine: it performs the requests and turns
// their outcomes into events. It holds no policy of its own; every "may I?" is
// answered by `transition` and `canApprove`.
export const useCampaignStore = defineStore('campaign', () => {
  const state = ref<FlowState>({ phase: 'empty' })
  // The campaign the flow is about, whatever phase it is in.
  const campaign = computed(() => ('campaign' in state.value ? (state.value.campaign ?? null) : null))
  // Bumped whenever the page moves to another campaign (create, restore, reset).
  // An answer that arrives for an older epoch belongs to a campaign the user left
  // and is dropped, so it can never replace or approve the one now on screen.
  let epoch = 0
  const freshId = ref<string | null>(null)
  let createAbort: AbortController | null = null
  let streamAbort: AbortController | null = null

  function dispatch(e: FlowEvent): void {
    state.value = transition(state.value, e)
  }

  async function create(brief: string): Promise<string | null> {
    if (state.value.phase !== 'empty') return null
    dispatch({ type: 'create-start' })
    const my = ++epoch
    const ac = (createAbort = new AbortController())
    try {
      const c = await api().createCampaign(brief, ac.signal)
      if (my !== epoch) return null
      dispatch({ type: 'created', campaign: c })
      setLastCampaignId(c.id)
      freshId.value = c.id
      return c.id
    } catch (e) {
      if (my !== epoch) return null
      if (isAbort(e)) dispatch({ type: 'reset' })
      else dispatch({ type: 'create-failed', code: codeOf(e), reason: e instanceof ApiError ? e.reason : undefined })
      return null
    } finally {
      if (createAbort === ac) createAbort = null
    }
  }

  function cancelCreate(): void {
    createAbort?.abort()
  }

  async function restore(id: string): Promise<void> {
    resendError.value = null
    cancelError.value = null
    dispatch({ type: 'restore-start' })
    const my = ++epoch
    try {
      const c = await api().getCampaign(id)
      if (my !== epoch) return
      dispatch({ type: 'restored', campaign: c })
    } catch (e) {
      if (my !== epoch) return
      const status = e instanceof ApiError ? e.status : 0
      if (status === 404) clearLastCampaignId()
      dispatch({ type: 'restore-failed', code: codeOf(e), status })
    }
  }

  // reload re-reads the stored campaign, e.g. after content_changed.
  async function reload(): Promise<void> {
    const s = state.value
    if (s.phase !== 'stale' && s.phase !== 'failed') return
    const id = s.campaign?.id
    if (!id) return
    const my = epoch
    try {
      const c = await api().getCampaign(id)
      if (my !== epoch) return
      dispatch({ type: 'restored', campaign: c })
    } catch (e) {
      if (my !== epoch) return
      dispatch({ type: 'restore-failed', code: codeOf(e), status: e instanceof ApiError ? e.status : 0 })
    }
  }

  async function generate(): Promise<void> {
    const s = state.value
    if (s.phase !== 'audience') return
    dispatch({ type: 'generate' })
    const ac = (streamAbort = new AbortController())
    try {
      for await (const ev of api().streamContent(s.campaign.id, ac.signal)) {
        switch (ev.kind) {
          case 'preview':
            dispatch({ type: 'preview', draft: ev.draft })
            break
          case 'retry':
            dispatch({ type: 'retry' })
            break
          case 'final':
            dispatch({ type: 'final', content: ev.content, repaired: ev.repaired })
            break
          case 'error':
            dispatch({ type: 'stream-error', code: ev.code })
            break
        }
      }
      dispatch(ac.signal.aborted ? { type: 'stream-aborted' } : { type: 'stream-ended' })
    } catch (e) {
      dispatch(isAbort(e) ? { type: 'stream-aborted' } : { type: 'stream-error', code: codeOf(e) })
    } finally {
      if (streamAbort === ac) streamAbort = null
    }
  }

  function abortGenerate(): void {
    streamAbort?.abort()
  }

  async function save(fields: ContentFields): Promise<void> {
    const s = state.value
    if (s.phase !== 'review') return
    dispatch({ type: 'save-start' })
    const my = epoch
    try {
      const c = await api().editContent(s.campaign.id, fields)
      if (my !== epoch) return
      dispatch({ type: 'saved', content: c })
    } catch (e) {
      if (my !== epoch) return
      dispatch({ type: 'save-failed', code: codeOf(e) })
    }
  }

  // approve is guarded here, in one place: it only proceeds from a state the
  // machine allows, and marks `approving` before the first await, so a second
  // call (a double click) finds the state closed and sends nothing.
  async function approve(o: { sendAt?: string | null } = {}): Promise<void> {
    const s = state.value
    if (s.phase !== 'review' || !canApprove(s).ok) return
    dispatch({ type: 'approve-start' })
    const my = epoch
    try {
      const c = o.sendAt ? await api().approve(s.campaign.id, s.content.revision, o.sendAt) : await api().approve(s.campaign.id, s.content.revision)
      if (my !== epoch) return
      dispatch({ type: 'approved', campaign: c })
    } catch (e) {
      if (my !== epoch) return
      if (e instanceof ApiError && e.code === 'invalid_state') {
        // Not a draft any more (approved in another tab): show what it is now.
        await restore(s.campaign.id)
        return
      }
      dispatch({ type: 'approve-failed', code: codeOf(e) })
    }
  }

  // The campaign a resend is in flight for (not a flag: leaving for another
  // campaign must not close that one's button).
  const resendingId = ref<string | null>(null)
  const resending = computed(() => resendingId.value !== null && resendingId.value === campaign.value?.id)
  const resendError = ref<string | null>(null)

  // resendFailed reports whether the delivery status must be read again: after
  // a resend, or when the campaign turns out not to be completed any more.
  async function resendFailed(o: { round: number; confirmAmbiguous: boolean }): Promise<boolean> {
    const s = state.value
    if (s.phase !== 'approved' || resending.value) return false
    const id = s.campaign.id
    resendingId.value = id // before the first await: a second click sends nothing
    resendError.value = null
    const my = epoch
    try {
      let c: Campaign
      try {
        c = (await api().retryFailed(id, { round: o.round, confirm_ambiguous: o.confirmAmbiguous })).campaign
      } catch (e) {
        if (!(e instanceof ApiError) || e.code !== 'invalid_state') throw e
        c = await api().getCampaign(id) // resent elsewhere: show what it is now
      }
      if (my !== epoch) return false
      dispatch({ type: 'resent', campaign: c })
      return true
    } catch (e) {
      if (my === epoch) resendError.value = codeOf(e)
      return false
    } finally {
      if (resendingId.value === id) resendingId.value = null
    }
  }

  // The campaign a cancel is in flight for, like resendingId.
  const cancellingId = ref<string | null>(null)
  const cancelling = computed(() => cancellingId.value !== null && cancellingId.value === campaign.value?.id)
  const cancelError = ref<string | null>(null)

  // cancel stops a scheduled campaign. It reports whether the campaign changed
  // (cancelled, or found to be past cancelling), so the caller can move focus.
  async function cancel(): Promise<boolean> {
    const s = state.value
    if (s.phase !== 'approved' || cancelling.value) return false
    const id = s.campaign.id
    cancellingId.value = id // before the first await: a second click sends nothing
    cancelError.value = null
    const my = epoch
    try {
      let c: Campaign
      try {
        c = await api().cancel(id)
      } catch (e) {
        if (!(e instanceof ApiError) || e.code !== 'cancel_too_late') throw e
        cancelError.value = e.code
        c = await api().getCampaign(id) // sending started: show what it is now
      }
      if (my !== epoch) return false
      dispatch({ type: 'refreshed', campaign: c })
      return true
    } catch (e) {
      if (my === epoch) cancelError.value = codeOf(e)
      return false
    } finally {
      if (cancellingId.value === id) cancellingId.value = null
    }
  }

  function reset(): void {
    epoch++
    abortGenerate()
    dispatch({ type: 'reset' })
  }

  return { state, campaign, freshId, create, cancelCreate, restore, reload, generate, abortGenerate, save, approve, resending, resendError, resendFailed, cancel, cancelling, cancelError, reset }
})

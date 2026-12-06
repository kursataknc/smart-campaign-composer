import { vi } from 'vitest'
import type { Client } from '../api/client'
import type { Campaign, CampaignListItem, Content, StreamEvent } from '../api/types'

export function makeContent(over: Partial<Content> = {}): Content {
  return { revision: 1, source: 'llm', sms_body: 'Hi {{first_name}}', email_subject: 'Subject', email_body: 'Body', max_first_name_runes: 0, ...over }
}

export function makeCampaign(over: Partial<Campaign> = {}): Campaign {
  return {
    id: '11111111-1111-4111-8111-111111111111',
    brief: 'Remind cart abandoners',
    status: 'draft',
    model: 'demo',
    created_at: '2026-12-02T10:00:00Z',
    segment: {
      rule: { and: [{ field: 'city', op: 'eq', value: 'Istanbul' }] },
      audience: { sms: 40, email: 60, total: 100 },
      warnings: [],
    },
    content: null,
    approval: null,
    ...over,
  }
}

export function makeListItem(over: Partial<CampaignListItem> = {}): CampaignListItem {
  return {
    id: '11111111-1111-4111-8111-111111111111',
    brief: 'Remind cart abandoners',
    status: 'completed',
    model: 'demo',
    created_at: '2026-12-02T10:00:00Z',
    approved_at: null,
    messages: { total: 0, sent: 0, failed: 0, skipped: 0 },
    ...over,
  }
}

export const emptyAudience = (): Campaign['segment'] => ({ rule: { and: [] }, audience: { sms: 0, email: 0, total: 0 }, warnings: ['empty_audience'] })

// A scripted stream: yields the events in order, optionally waiting on gates.
export async function* scripted(events: StreamEvent[]): AsyncGenerator<StreamEvent> {
  for (const e of events) yield e
}

export type FakeClient = { [K in keyof Client]: ReturnType<typeof vi.fn> } & Client

export function fakeClient(over: Partial<Client> = {}): FakeClient {
  const base = {
    createCampaign: vi.fn(async () => makeCampaign()),
    getCampaign: vi.fn(async () => makeCampaign()),
    editContent: vi.fn(async () => makeContent({ revision: 2, source: 'human_edit' })),
    approve: vi.fn(async () => makeCampaign({ status: 'approved' })),
    cancel: vi.fn(async () => makeCampaign({ status: 'cancelled' })),
    streamContent: vi.fn(() => scripted([])),
    listCampaigns: vi.fn(async () => ({ campaigns: [], next_before: null })),
    repeats: vi.fn(async () => ({ revision: 1, sms: 0, email: 0, total: 0, contacted_sms: 0, contacted_email: 0, contacted_total: 0 })),
    failedMessages: vi.fn(async () => ({ total: 0, ambiguous: 0, retry_round: 0, max_retry_rounds: 3, messages: [], next_after: null })),
    retryFailed: vi.fn(async () => ({ requeued: 0, campaign: makeCampaign({ status: 'completed' }) })),
  }
  return { ...base, ...over } as unknown as FakeClient
}

// A stream the test drives by hand: push events, then end (or fail) it.
export function channel() {
  const queue: (StreamEvent | { end: true } | { fail: unknown })[] = []
  let wake: (() => void) | null = null
  const nudge = () => {
    wake?.()
    wake = null
  }
  async function* iter(): AsyncGenerator<StreamEvent> {
    for (;;) {
      while (queue.length === 0) await new Promise<void>((r) => (wake = r))
      const x = queue.shift()!
      if ('end' in x) return
      if ('fail' in x) throw x.fail
      yield x
    }
  }
  return {
    iter: iter(),
    push(e: StreamEvent) {
      queue.push(e)
      nudge()
    },
    end() {
      queue.push({ end: true })
      nudge()
    },
    fail(e: unknown) {
      queue.push({ fail: e })
      nudge()
    },
  }
}

// A hand-driven EventSource. `emit` delivers a named event, `fail(state)` is an
// error with the given readyState (0 = the browser will retry, 2 = it gave up).
export class FakeEventSource {
  static instances: FakeEventSource[] = []
  static reset() {
    FakeEventSource.instances = []
  }
  readyState = 0
  closed = false
  private listeners = new Map<string, ((e: Event) => void)[]>()
  constructor(public url: string) {
    FakeEventSource.instances.push(this)
  }
  addEventListener(name: string, fn: (e: Event) => void) {
    this.listeners.set(name, [...(this.listeners.get(name) ?? []), fn])
  }
  close() {
    this.closed = true
    this.readyState = 2
  }
  open() {
    this.readyState = 1
    this.fire('open', new Event('open'))
  }
  emit(name: string, data: unknown) {
    this.readyState = 1
    this.fire(name, new MessageEvent(name, { data: typeof data === 'string' ? data : JSON.stringify(data) }))
  }
  fail(readyState: 0 | 2) {
    this.readyState = readyState
    this.fire('error', new Event('error'))
  }
  private fire(name: string, e: Event) {
    if (this.closed && name !== 'error') return
    for (const fn of this.listeners.get(name) ?? []) fn(e)
  }
  get last() {
    return FakeEventSource.instances[FakeEventSource.instances.length - 1]
  }
}

export function snapshot(over: Partial<import('../api/types').Progress> = {}): import('../api/types').Progress {
  const z = { queued: 0, sending: 0, sent: 0, failed: 0, skipped: 0 }
  return { status: 'sending', total: 100, sms: { ...z, queued: 30, sent: 10 }, email: { ...z, queued: 40, sent: 20 }, warnings: [], ...over }
}

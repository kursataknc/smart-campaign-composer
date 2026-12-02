import { vi } from 'vitest'
import type { Client } from '../api/client'
import type { Campaign, Content, StreamEvent } from '../api/types'

export function makeContent(over: Partial<Content> = {}): Content {
  return { revision: 1, source: 'llm', sms_body: 'Hi {{first_name}}', email_subject: 'Subject', email_body: 'Body', ...over }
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
    streamContent: vi.fn(() => scripted([])),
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

import { expect, type APIRequestContext } from '@playwright/test'

// The example brief of the UI; a test adds its own marker so its campaign can be
// told apart in the list.
export const EXAMPLE_BRIEF =
  "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

export const briefWith = (marker: string): string => `${EXAMPLE_BRIEF} [e2e ${marker}]`

export interface Created {
  id: string
  audience: { sms: number; email: number; total: number }
}

export async function createCampaign(request: APIRequestContext, brief: string): Promise<Created> {
  const res = await request.post('/api/campaigns', { data: { brief } })
  expect(res.status(), await res.text()).toBe(201)
  const body = await res.json()
  return { id: body.id, audience: body.segment.audience }
}

export interface Streamed {
  revision: number
  maxFirstNameRunes: number
}

/** Generates content over the SSE endpoint and returns what the final event stored. */
export async function streamContent(request: APIRequestContext, id: string): Promise<Streamed> {
  const res = await request.post(`/api/campaigns/${id}/content/stream`)
  expect(res.status()).toBe(200)
  const text = await res.text()
  const lines = text.split('\n')
  const at = lines.findIndex((l) => l === 'event: final')
  expect(at, `no final event in: ${text.slice(0, 200)}`).toBeGreaterThanOrEqual(0)
  const data = JSON.parse((lines[at + 1] ?? '').replace(/^data: ?/, ''))
  return { revision: data.content.revision, maxFirstNameRunes: data.content.max_first_name_runes }
}

export async function approve(request: APIRequestContext, id: string, revision: number, sendAt?: string): Promise<void> {
  const res = await request.post(`/api/campaigns/${id}/approve`, { data: sendAt ? { revision, send_at: sendAt } : { revision } })
  expect(res.status(), await res.text()).toBe(200)
}

export async function status(request: APIRequestContext, id: string): Promise<string> {
  const res = await request.get(`/api/campaigns/${id}`)
  expect(res.status()).toBe(200)
  return (await res.json()).status
}

export async function waitCompleted(request: APIRequestContext, id: string): Promise<void> {
  await expect.poll(() => status(request, id), { timeout: 60_000, message: 'the campaign should complete' }).toBe('completed')
}

/** A campaign that went through the real flow (create, content, approve, dispatcher) to completed. */
export async function completedCampaign(request: APIRequestContext, marker: string): Promise<Created> {
  const c = await createCampaign(request, briefWith(marker))
  const s = await streamContent(request, c.id)
  await approve(request, c.id, s.revision)
  await waitCompleted(request, c.id)
  return c
}

/** A draft with generated content, ready to be opened in the browser. */
export async function draftWithContent(request: APIRequestContext, marker: string): Promise<Created & Streamed> {
  const c = await createCampaign(request, briefWith(marker))
  return { ...c, ...(await streamContent(request, c.id)) }
}

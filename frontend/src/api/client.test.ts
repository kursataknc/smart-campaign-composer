import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { ApiError, messageFor, errorFromResponse } from './errors'
import { createClient, parseStreamEvent } from './client'
import type { StreamEvent } from './types'

type Call = { url: string; init?: RequestInit }

function fakeFetch(res: () => Response | Promise<Response>, calls: Call[] = []): typeof fetch {
  return (async (url: string, init?: RequestInit) => {
    calls.push({ url, init })
    return res()
  }) as typeof fetch
}

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

describe('messageFor', () => {
  it('has a non-empty message for every error code of the backend', () => {
    const src = readFileSync(resolve(import.meta.dirname, '../../../backend/internal/api/errors.go'), 'utf8')
    const block = src.slice(src.indexOf('var messages = map[string]string{'))
    const codes = [...block.slice(0, block.indexOf('\n}\n')).matchAll(/^\s*"([a-z_]+)":/gm)].map((m) => m[1]!)
    expect(codes.length).toBeGreaterThan(15)
    for (const c of codes) expect(messageFor(c), c).not.toBe(messageFor('definitely_not_a_code'))
  })

  it('covers the client-side codes', () => {
    for (const c of ['network', 'bad_gateway', 'gateway_timeout', 'stream_ended', 'bad_event']) {
      expect(messageFor(c), c).not.toBe(messageFor('definitely_not_a_code'))
    }
  })

  it('uses one generic message for an unknown code', () => {
    expect(messageFor('definitely_not_a_code')).toBe('Something went wrong. Try again.')
  })

  it('distinguishes the model failures', () => {
    const m = new Set(['llm_refused', 'llm_invalid_output', 'llm_truncated', 'llm_unavailable', 'llm_misconfigured'].map(messageFor))
    expect(m.size).toBe(5)
  })
})

describe('client requests', () => {
  it('approve sends exactly {"revision":3} as JSON', async () => {
    const calls: Call[] = []
    const c = createClient({ fetchImpl: fakeFetch(() => json({ id: 'x' }), calls) })
    await c.approve('abc', 3)
    expect(calls[0]!.url).toBe('/api/campaigns/abc/approve')
    expect(calls[0]!.init?.method).toBe('POST')
    expect(new Headers(calls[0]!.init?.headers).get('Content-Type')).toBe('application/json')
    expect(calls[0]!.init?.body).toBe('{"revision":3}')
  })

  it('approve with a send time sends it as RFC 3339 UTC', async () => {
    const calls: Call[] = []
    const c = createClient({ fetchImpl: fakeFetch(() => json({ id: 'x' }), calls) })
    await c.approve('abc', 3, '2026-12-14T11:30:00.000Z')
    expect(JSON.parse(calls[0]!.init!.body as string)).toEqual({ revision: 3, send_at: '2026-12-14T11:30:00.000Z' })
  })

  it('cancel posts an empty JSON object (the server requires a JSON body)', async () => {
    const calls: Call[] = []
    const c = createClient({ fetchImpl: fakeFetch(() => json({ id: 'x' }), calls) })
    await c.cancel('abc')
    expect(calls[0]!.url).toBe('/api/campaigns/abc/cancel')
    expect(calls[0]!.init?.method).toBe('POST')
    expect(new Headers(calls[0]!.init?.headers).get('Content-Type')).toBe('application/json')
    expect(calls[0]!.init?.body).toBe('{}')
  })

  it('the scheduling error codes each have their own sentence', () => {
    const m = new Set(['send_at_invalid', 'send_at_in_past', 'send_at_too_far', 'cancel_too_late'].map(messageFor))
    expect(m.size).toBe(4)
    expect(messageFor('cancel_too_late')).toMatch(/sending has already started/i)
  })

  it('create sends {"brief":...}', async () => {
    const calls: Call[] = []
    const c = createClient({ fetchImpl: fakeFetch(() => json({ id: 'x' }, 201), calls) })
    await c.createCampaign('Merhaba "dünya"')
    expect(JSON.parse(calls[0]!.init!.body as string)).toEqual({ brief: 'Merhaba "dünya"' })
  })

  it('editContent PUTs the three fields', async () => {
    const calls: Call[] = []
    const c = createClient({ fetchImpl: fakeFetch(() => json({ revision: 2 }), calls) })
    await c.editContent('abc', { sms_body: 'a', email_subject: 'b', email_body: 'c' })
    expect(calls[0]!.init?.method).toBe('PUT')
    expect(JSON.parse(calls[0]!.init!.body as string)).toEqual({ sms_body: 'a', email_subject: 'b', email_body: 'c' })
  })

  it('keeps the backend code and campaign id of a JSON error', async () => {
    const c = createClient({ fetchImpl: fakeFetch(() => json({ error: { code: 'llm_refused', message: 'x', campaign_id: 'c9' } }, 422)) })
    const err = await c.createCampaign('b').catch((e) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect(err).toMatchObject({ status: 422, code: 'llm_refused', campaignId: 'c9' })
  })

  it.each([413, 502, 504])('does not crash on an HTML %i body from the proxy', async (status) => {
    const html = '<html><head><title>nginx</title></head><body><h1>error</h1></body></html>'
    const c = createClient({ fetchImpl: fakeFetch(() => new Response(html, { status, headers: { 'Content-Type': 'text/html' } })) })
    const err = await c.getCampaign('abc').catch((e) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect(err.status).toBe(status)
    expect(messageFor(err.code)).not.toContain('<')
    expect(messageFor(err.code)).not.toBe('')
  })

  it('maps an empty or non-JSON body to bad_response', async () => {
    const c = createClient({ fetchImpl: fakeFetch(() => new Response('', { status: 500 })) })
    expect(await c.getCampaign('a').catch((e) => e)).toMatchObject({ code: 'bad_response', status: 500 })
    const c2 = createClient({ fetchImpl: fakeFetch(() => new Response('not json', { status: 200, headers: { 'Content-Type': 'application/json' } })) })
    expect(await c2.getCampaign('a').catch((e) => e)).toMatchObject({ code: 'bad_response' })
  })

  it('reports a network failure', async () => {
    const c = createClient({ fetchImpl: fakeFetch(() => Promise.reject(new TypeError('Failed to fetch'))) })
    expect(await c.getCampaign('a').catch((e) => e)).toMatchObject({ code: 'network', status: 0 })
  })

  it('lets an abort through as AbortError, not ApiError', async () => {
    const ac = new AbortController()
    const f = ((_u: string, init?: RequestInit) =>
      new Promise((_r, rej) => init?.signal?.addEventListener('abort', () => rej(new DOMException('x', 'AbortError'))))) as typeof fetch
    const c = createClient({ fetchImpl: f })
    const p = c.createCampaign('b', ac.signal).catch((e) => e)
    ac.abort()
    const err = await p
    expect(err).not.toBeInstanceOf(ApiError)
    expect(err.name).toBe('AbortError')
  })
})

describe('streamContent typing', () => {
  const sseRes = (text: string) => new Response(text, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
  async function run(text: string): Promise<StreamEvent[]> {
    const c = createClient({ fetchImpl: fakeFetch(() => sseRes(text)) })
    const out: StreamEvent[] = []
    for await (const e of c.streamContent('abc', new AbortController().signal)) out.push(e)
    return out
  }
  const content = { revision: 4, source: 'llm', sms_body: 's', email_subject: 'e', email_body: 'b', max_first_name_runes: 25 }

  it('types preview, retry, final and error events', async () => {
    const got = await run(
      'event: preview\ndata: {"sms_body":"a","email_subject":"","email_body":""}\n\n' +
        'event: retry\ndata: {}\n\n' +
        `event: final\ndata: ${JSON.stringify({ content, repaired: true })}\n\n`,
    )
    expect(got).toEqual([
      { kind: 'preview', draft: { sms_body: 'a', email_subject: '', email_body: '' } },
      { kind: 'retry' },
      { kind: 'final', content, repaired: true },
    ])
  })

  it('carries the error code only, never a message from the stream', async () => {
    const got = await run('event: error\ndata: {"code":"llm_truncated","message":"model text <b>"}\n\n')
    expect(got).toEqual([{ kind: 'error', code: 'llm_truncated' }])
  })

  it('turns malformed data into a bad_event error and stops', async () => {
    const got = await run('event: preview\ndata: {not json\n\nevent: final\ndata: {}\n\n')
    expect(got).toEqual([{ kind: 'error', code: 'bad_event' }])
  })

  it('cancels the response when it stops at a malformed event, so the server stops too', async () => {
    let cancelled = false
    const body = new ReadableStream<Uint8Array>({
      start(c) {
        c.enqueue(new TextEncoder().encode('event: preview\ndata: {not json\n\n'))
      },
      cancel() {
        cancelled = true
      },
    })
    const c = createClient({ fetchImpl: fakeFetch(() => new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })) })
    const out: StreamEvent[] = []
    for await (const e of c.streamContent('abc', new AbortController().signal)) out.push(e)
    await Promise.resolve()
    expect(out).toEqual([{ kind: 'error', code: 'bad_event' }])
    expect(cancelled).toBe(true)
  })

  it('ignores unknown event names', async () => {
    expect(await run('event: whatever\ndata: 1\n\n')).toEqual([])
  })

  it('rejects a final without a numeric revision as bad_event', async () => {
    expect(await run('event: final\ndata: {"content":{"sms_body":"x"},"repaired":false}\n\n')).toEqual([{ kind: 'error', code: 'bad_event' }])
  })
})

describe('the name budget of a content revision', () => {
  const content = { revision: 1, source: 'llm', sms_body: 's', email_subject: 'j', email_body: 'b' }
  const final = (extra: object) => parseStreamEvent('final', JSON.stringify({ content: { ...content, ...extra }, repaired: false }))

  it('is kept from the final event', () => {
    expect(final({ max_first_name_runes: 25 })).toMatchObject({ content: { max_first_name_runes: 25 } })
  })

  it.each([{}, { max_first_name_runes: '25' }, { max_first_name_runes: -1 }, { max_first_name_runes: 2.5 }])('is 0, and the event still accepted, for %j', (extra) => {
    expect(final(extra)).toMatchObject({ kind: 'final', content: { max_first_name_runes: 0 } })
  })

  it('is kept from a campaign read', async () => {
    const c = createClient({ fetchImpl: fakeFetch(() => json({ content: { ...content, max_first_name_runes: 25 } })) })
    expect((await c.getCampaign('a')).content?.max_first_name_runes).toBe(25)
  })
})

describe('the reason of brief_unsupported', () => {
  const answer = (code: string, reason: unknown) =>
    new Response(JSON.stringify({ error: { code, message: 'm', reason } }), { status: 422, headers: { 'Content-Type': 'application/json' } })

  it('is read for that code only, and only as a string', async () => {
    expect((await errorFromResponse(answer('brief_unsupported', 'no age'))).reason).toBe('no age')
    expect((await errorFromResponse(answer('brief_unsupported', { a: 1 }))).reason).toBeUndefined()
    expect((await errorFromResponse(answer('llm_refused', 'no age'))).reason).toBeUndefined()
  })
})

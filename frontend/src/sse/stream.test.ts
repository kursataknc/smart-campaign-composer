import { describe, expect, it } from 'vitest'
import { ApiError } from '../api/errors'
import { postEventStream } from './stream'

const enc = new TextEncoder()

function sse(chunks: Uint8Array[], headers: Record<string, string> = { 'Content-Type': 'text/event-stream' }, status = 200): typeof fetch {
  return (async () => {
    const body = new ReadableStream<Uint8Array>({
      start(c) {
        chunks.forEach((x) => c.enqueue(x))
        c.close()
      },
    })
    return new Response(body, { status, headers })
  }) as typeof fetch
}

async function collect(f: typeof fetch) {
  const out = []
  for await (const e of postEventStream('/api/x', { signal: new AbortController().signal, fetchImpl: f })) out.push(e)
  return out
}

describe('postEventStream', () => {
  it('decodes a multi-byte character split across two chunks', async () => {
    const bytes = enc.encode('data: {"t":"ş😀"}\n\n')
    for (let i = 1; i < bytes.length; i++) {
      const got = await collect(sse([bytes.slice(0, i), bytes.slice(i)]))
      expect(got).toEqual([{ event: 'message', data: '{"t":"ş😀"}' }])
    }
  })

  it('throws the backend error for a JSON failure before the first byte', async () => {
    const f = sse([enc.encode('{"error":{"code":"invalid_state","message":"nope","campaign_id":"c1"}}')], { 'Content-Type': 'application/json' }, 409)
    const err = await collect(f).catch((e) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect(err).toMatchObject({ status: 409, code: 'invalid_state' })
  })

  it.each([
    [502, 'bad_gateway'],
    [504, 'gateway_timeout'],
    [413, 'body_too_large'],
    [500, 'bad_response'],
  ])('maps an HTML %i from the proxy to code %s without exposing the HTML', async (status, code) => {
    const f = sse([enc.encode('<html><body><script>alert(1)</script>nginx</body></html>')], { 'Content-Type': 'text/html' }, status)
    const err = await collect(f).catch((e) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect(err.status).toBe(status)
    expect(err.code).toBe(code)
    expect(err.message).not.toContain('script')
  })

  it('treats a 200 that is not an event stream as an error', async () => {
    const err = await collect(sse([enc.encode('hello')], { 'Content-Type': 'text/html' })).catch((e) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect(err.code).toBe('bad_response')
  })

  it('ends quietly when the caller aborts while reading', async () => {
    const ac = new AbortController()
    const f = (async (_u: unknown, init?: RequestInit) => {
      const body = new ReadableStream<Uint8Array>({
        start(c) {
          c.enqueue(enc.encode('data: 1\n\n'))
          init?.signal?.addEventListener('abort', () => c.error(new DOMException('aborted', 'AbortError')))
        },
      })
      return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
    }) as typeof fetch
    const seen: string[] = []
    for await (const e of postEventStream('/api/x', { signal: ac.signal, fetchImpl: f })) {
      seen.push(e.data)
      ac.abort()
    }
    expect(seen).toEqual(['1'])
  })

  it('reports a network failure as ApiError network', async () => {
    const f = (async () => {
      throw new TypeError('Failed to fetch')
    }) as typeof fetch
    const err = await collect(f).catch((e) => e)
    expect(err).toMatchObject({ code: 'network', status: 0 })
  })

  it('an empty stream yields nothing', async () => {
    expect(await collect(sse([]))).toEqual([])
  })
})

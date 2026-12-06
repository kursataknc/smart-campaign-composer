import { ApiError, errorFromResponse, networkError } from './errors'
import { postEventStream } from '../sse/stream'
import type { Campaign, CampaignPage, Content, ContentFields, FailedPage, RepeatNotice, ResendRequest, ResendResult, StreamEvent } from './types'

export interface ClientConfig {
  base?: string
  fetchImpl?: typeof fetch
}

function isAbort(e: unknown): boolean {
  return e instanceof DOMException && e.name === 'AbortError'
}

function obj(v: unknown): Record<string, unknown> | null {
  return typeof v === 'object' && v !== null && !Array.isArray(v) ? (v as Record<string, unknown>) : null
}

function str(v: unknown): string | null {
  return typeof v === 'string' ? v : null
}

// An unusable name budget is 0, which the counter raises to the fallback length.
function count(v: unknown): number {
  return typeof v === 'number' && Number.isInteger(v) && v >= 0 ? v : 0
}

function asContent(v: unknown): Content | null {
  const o = obj(v)
  if (!o || typeof o.revision !== 'number') return null
  const [source, sms, subject, body] = [str(o.source), str(o.sms_body), str(o.email_subject), str(o.email_body)]
  if (source === null || sms === null || subject === null || body === null) return null
  return { revision: o.revision, source, sms_body: sms, email_subject: subject, email_body: body, max_first_name_runes: count(o.max_first_name_runes) }
}

export function parseStreamEvent(name: string, data: string): StreamEvent | null | 'bad' {
  if (name !== 'preview' && name !== 'retry' && name !== 'final' && name !== 'error') return null // unknown names are ignored
  let v: unknown
  try {
    v = JSON.parse(data)
  } catch {
    return 'bad'
  }
  const o = obj(v)
  if (!o) return 'bad'
  switch (name) {
    case 'preview': {
      const [s, e, b] = [str(o.sms_body), str(o.email_subject), str(o.email_body)]
      return s === null || e === null || b === null ? 'bad' : { kind: 'preview', draft: { sms_body: s, email_subject: e, email_body: b } }
    }
    case 'retry':
      return { kind: 'retry' }
    case 'final': {
      const c = asContent(o.content)
      return c ? { kind: 'final', content: c, repaired: o.repaired === true } : 'bad'
    }
    case 'error': {
      const code = str(o.code)
      return code === null ? 'bad' : { kind: 'error', code }
    }
    default:
      return null
  }
}

export function createClient(cfg: ClientConfig = {}) {
  const base = cfg.base ?? '/api'
  const doFetch = (...a: Parameters<typeof fetch>) => (cfg.fetchImpl ?? fetch)(...a)

  async function call<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
    let res: Response
    try {
      res = await doFetch(base + path, {
        method,
        signal,
        headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
        body: body === undefined ? undefined : JSON.stringify(body),
      })
    } catch (e) {
      if (isAbort(e)) throw e
      throw networkError()
    }
    if (!res.ok) throw await errorFromResponse(res)
    try {
      return (await res.json()) as T
    } catch {
      throw new ApiError(res.status, 'bad_response')
    }
  }

  return {
    createCampaign: (brief: string, signal?: AbortSignal) => call<Campaign>('POST', '/campaigns', { brief }, signal),
    getCampaign: (id: string, signal?: AbortSignal) => call<Campaign>('GET', `/campaigns/${encodeURIComponent(id)}`, undefined, signal),
    editContent: (id: string, c: ContentFields) => call<Content>('PUT', `/campaigns/${encodeURIComponent(id)}/content`, c),
    // sendAt is an RFC 3339 UTC instant; without it the body is exactly {"revision":n}.
    approve: (id: string, revision: number, sendAt?: string) => call<Campaign>('POST', `/campaigns/${encodeURIComponent(id)}/approve`, sendAt ? { revision, send_at: sendAt } : { revision }),
    // The empty object is deliberate: the server requires a JSON body.
    cancel: (id: string) => call<Campaign>('POST', `/campaigns/${encodeURIComponent(id)}/cancel`, {}),
    listCampaigns: (before?: string) => call<CampaignPage>('GET', before ? `/campaigns?before=${encodeURIComponent(before)}` : '/campaigns'),
    repeats: (id: string, revision: number) => call<RepeatNotice>('GET', `/campaigns/${encodeURIComponent(id)}/repeats?revision=${revision}`),
    failedMessages: (id: string, after?: number) => call<FailedPage>('GET', `/campaigns/${encodeURIComponent(id)}/messages/failed${after ? `?after=${after}` : ''}`),
    // The empty object is deliberate: the server requires a JSON body.
    retryFailed: (id: string, r: ResendRequest) => call<ResendResult>('POST', `/campaigns/${encodeURIComponent(id)}/retry-failed`, { round: r.round, confirm_ambiguous: r.confirm_ambiguous }),

    // streamContent yields typed events. A malformed event ends the stream with
    // a single client-side `error` so a half-understood stream is never trusted.
    async *streamContent(id: string, signal: AbortSignal): AsyncGenerator<StreamEvent> {
      const url = `${base}/campaigns/${encodeURIComponent(id)}/content/stream`
      for await (const ev of postEventStream(url, { signal, fetchImpl: cfg.fetchImpl })) {
        const t = parseStreamEvent(ev.event, ev.data)
        if (t === 'bad') {
          yield { kind: 'error', code: 'bad_event' }
          return
        }
        if (t) yield t
      }
    },
  }
}

export type Client = ReturnType<typeof createClient>

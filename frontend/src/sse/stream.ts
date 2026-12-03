import { ApiError, errorFromResponse, networkError } from '../api/errors'
import { SseParser, type SseEvent } from './parser'

export interface StreamOptions {
  signal: AbortSignal
  fetchImpl?: typeof fetch
}

function isAbort(e: unknown): boolean {
  return e instanceof DOMException && e.name === 'AbortError'
}

// postEventStream POSTs to url and yields the Server-Sent Events of the answer.
// Failures before the first byte arrive as a JSON error body (or a proxy's
// HTML) and throw an ApiError. When the caller aborts, the generator just ends.
export async function* postEventStream(url: string, opts: StreamOptions): AsyncGenerator<SseEvent> {
  const doFetch = opts.fetchImpl ?? fetch
  let res: Response
  try {
    res = await doFetch(url, { method: 'POST', signal: opts.signal, headers: { Accept: 'text/event-stream' } })
  } catch (e) {
    if (isAbort(e) || opts.signal.aborted) return
    throw networkError()
  }
  const type = res.headers.get('Content-Type') ?? ''
  if (!res.ok || !type.includes('text/event-stream')) {
    const err = await errorFromResponse(res)
    throw err
  }
  if (!res.body) throw new ApiError(res.status, 'bad_response')
  const reader = res.body.getReader()
  const decoder = new TextDecoder('utf-8', { fatal: false })
  const parser = new SseParser()
  try {
    for (;;) {
      let r: ReadableStreamReadResult<Uint8Array>
      try {
        r = await reader.read()
      } catch (e) {
        if (isAbort(e) || opts.signal.aborted) return
        throw networkError()
      }
      if (r.done) break
      for (const ev of parser.push(decoder.decode(r.value, { stream: true }))) yield ev
    }
    for (const ev of parser.push(decoder.decode())) yield ev
    parser.end()
  } finally {
    reader.cancel().catch(() => undefined)
  }
}

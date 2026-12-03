// A push-based Server-Sent Events parser (WHATWG "Interpreting an event
// stream"). It takes already-decoded text in arbitrary pieces, so chunk
// boundaries never matter. EventSource cannot be used for the content stream
// because that endpoint is a POST.
export interface SseEvent {
  event: string
  data: string
  id?: string
}

export class SseParser {
  private buf = ''
  private first = true
  private event = ''
  private data: string[] = []
  private hasData = false
  private id: string | undefined

  push(chunk: string): SseEvent[] {
    if (this.first && chunk !== '') {
      this.first = false
      if (chunk.charCodeAt(0) === 0xfeff) chunk = chunk.slice(1)
    }
    this.buf += chunk
    const out: SseEvent[] = []
    let i = 0
    for (;;) {
      // find the end of the next line
      let j = i
      while (j < this.buf.length && this.buf[j] !== '\n' && this.buf[j] !== '\r') j++
      if (j >= this.buf.length) break // unterminated tail: wait for more
      if (this.buf[j] === '\r' && j + 1 >= this.buf.length) break // a CR may be the first half of CRLF
      const line = this.buf.slice(i, j)
      i = j + (this.buf[j] === '\r' && this.buf[j + 1] === '\n' ? 2 : 1)
      const ev = this.line(line)
      if (ev) out.push(ev)
    }
    this.buf = this.buf.slice(i)
    return out
  }

  // end signals the end of the stream. An event whose closing blank line never
  // arrived is incomplete and is discarded, never delivered.
  end(): SseEvent[] {
    this.buf = ''
    this.reset()
    return []
  }

  private reset() {
    this.event = ''
    this.data = []
    this.hasData = false
    this.id = undefined
  }

  private line(line: string): SseEvent | undefined {
    if (line === '') {
      if (!this.hasData) {
        this.reset()
        return undefined
      }
      const ev: SseEvent = { event: this.event || 'message', data: this.data.join('\n') }
      if (this.id !== undefined) ev.id = this.id
      this.reset()
      return ev
    }
    if (line.startsWith(':')) return undefined
    const k = line.indexOf(':')
    if (k < 0) return undefined // field without a colon: this server never sends one
    const field = line.slice(0, k)
    let value = line.slice(k + 1)
    if (value.startsWith(' ')) value = value.slice(1)
    switch (field) {
      case 'event':
        this.event = value
        break
      case 'data':
        this.data.push(value)
        this.hasData = true
        break
      case 'id':
        this.id = value
        break
    }
    return undefined
  }
}

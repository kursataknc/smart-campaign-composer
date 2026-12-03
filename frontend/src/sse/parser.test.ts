import { describe, expect, it } from 'vitest'
import { SseParser, type SseEvent } from './parser'

const frame = 'event: preview\ndata: {"sms_body":"Merhaba ş"}\n\n'

function feed(chunks: string[]): SseEvent[] {
  const p = new SseParser()
  return chunks.flatMap((c) => p.push(c))
}

describe('SseParser', () => {
  it('parses two events delivered in one chunk', () => {
    const got = feed(['event: a\ndata: 1\n\nevent: b\ndata: 2\n\n'])
    expect(got).toEqual([
      { event: 'a', data: '1' },
      { event: 'b', data: '2' },
    ])
  })

  it('gives the same result when a frame is split at every possible point', () => {
    const want = feed([frame])
    expect(want).toHaveLength(1)
    for (let i = 1; i < frame.length; i++) {
      expect(feed([frame.slice(0, i), frame.slice(i)])).toEqual(want)
    }
  })

  it('gives the same result when fed one character at a time', () => {
    expect(feed(Array.from(frame + frame))).toEqual(feed([frame + frame]))
  })

  it.each([
    ['LF', 'event: a\ndata: x\n\n'],
    ['CRLF', 'event: a\r\ndata: x\r\n\r\n'],
    ['CR', 'event: a\rdata: x\r\r'],
  ])('accepts %s line endings', (_n, raw) => {
    // A trailing lone CR may be the first half of a CRLF, so it is only final
    // once the next byte arrives; a following comment line supplies it.
    expect(feed([raw, ': next\n'])).toEqual([{ event: 'a', data: 'x' }])
  })

  it('handles CRLF split between the CR and the LF', () => {
    expect(feed(['event: a\r', '\ndata: x\r', '\n\r', '\n'])).toEqual([{ event: 'a', data: 'x' }])
  })

  it('accepts data with and without the space after the colon', () => {
    expect(feed(['data:x\n\ndata: y\n\ndata:  z\n\n']).map((e) => e.data)).toEqual(['x', 'y', ' z'])
  })

  it('joins multi-line data with newlines', () => {
    expect(feed(['data: one\ndata: two\ndata:\ndata: four\n\n'])).toEqual([{ event: 'message', data: 'one\ntwo\n\nfour' }])
  })

  it('ignores comment and keep-alive lines without losing a partial event', () => {
    expect(feed([': keepalive\n\n'])).toEqual([])
    expect(feed(['event: a\n: keepalive\ndata: x\n\n'])).toEqual([{ event: 'a', data: 'x' }])
  })

  it('ignores unknown fields and keeps id', () => {
    expect(feed(['foo: bar\nid: 7\ndata: x\n\n'])).toEqual([{ event: 'message', data: 'x', id: '7' }])
  })

  it('strips a byte-order mark at the start', () => {
    expect(feed(['﻿data: x\n\n'])).toEqual([{ event: 'message', data: 'x' }])
  })

  it('does not dispatch an event that has no data', () => {
    expect(feed(['event: retry\n\n'])).toEqual([])
    // and the event name does not leak into the next event
    expect(feed(['event: retry\n\ndata: x\n\n'])).toEqual([{ event: 'message', data: 'x' }])
  })

  it('discards an event that never got its closing blank line', () => {
    const p = new SseParser()
    expect(p.push('event: final\ndata: {"a":1}\n')).toEqual([])
    expect(p.end()).toEqual([])
  })

  it('does not treat a line without a colon as data', () => {
    expect(feed(['data\n\n'])).toEqual([])
  })
})

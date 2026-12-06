import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { GSM7_BASIC, GSM7_EXTENSION, smsEstimate, smsSize, type SmsEncoding } from './sms'

// The expected numbers were worked out from the character tables, not produced
// by the code under test.
const fixture: { name: string; text: string; encoding: SmsEncoding; units: number; segments: number }[] = JSON.parse(readFileSync(resolve(import.meta.dirname, 'sms.fixture.json'), 'utf8'))

describe('smsSize', () => {
  it.each(fixture.map((c) => [c.name, c] as const))('%s', (_n, c) => {
    expect(smsSize(c.text)).toEqual({ encoding: c.encoding, units: c.units, segments: c.segments })
  })
})

describe('GSM 03.38 tables', () => {
  it('has the whole alphabet: 126 basic characters (without ESC and 0x09) and 10 extension ones, no overlap', () => {
    expect(new Set(GSM7_BASIC).size).toBe(126)
    expect([...GSM7_BASIC]).toHaveLength(126)
    expect(new Set(GSM7_EXTENSION).size).toBe(10)
    expect([...GSM7_EXTENSION].filter((c) => GSM7_BASIC.includes(c))).toEqual([])
  })

  // https://unicode.org/Public/MAPPINGS/ETSI/GSM0338.TXT, table 2.0, in GSM
  // code order, without 0x09 (ADR-0010 D4) and 0x1B (the escape).
  it('matches the published mapping code point by code point', () => {
    const cp = (s: string) => [...s].map((c) => c.codePointAt(0)!)
    const range = (a: number, b: number) => Array.from({ length: b - a + 1 }, (_, i) => a + i)
    expect(cp(GSM7_BASIC)).toEqual([
      0x40, 0xa3, 0x24, 0xa5, 0xe8, 0xe9, 0xf9, 0xec, 0xf2, 0x0a, 0xd8, 0xf8, 0x0d, 0xc5, 0xe5,
      0x394, 0x5f, 0x3a6, 0x393, 0x39b, 0x3a9, 0x3a0, 0x3a8, 0x3a3, 0x398, 0x39e,
      0xc6, 0xe6, 0xdf, 0xc9, 0x20, 0x21, 0x22, 0x23, 0xa4, ...range(0x25, 0x3f),
      0xa1, ...range(0x41, 0x5a), 0xc4, 0xd6, 0xd1, 0xdc, 0xa7,
      0xbf, ...range(0x61, 0x7a), 0xe4, 0xf6, 0xf1, 0xfc, 0xe0,
    ])
    expect(cp(GSM7_EXTENSION)).toEqual([0x0c, 0x5e, 0x7b, 0x7d, 0x5c, 0x5b, 0x7e, 0x5d, 0x7c, 0x20ac])
  })
})

describe('smsEstimate', () => {
  it('gives both results when the name decides the encoding', () => {
    expect(smsEstimate('Hi {{first_name}}!' + 'a'.repeat(60), 10)).toEqual({
      plain: { encoding: 'GSM-7', units: 74, segments: 1 },
      wide: { encoding: 'UCS-2', units: 74, segments: 2 },
    })
  })

  it('still gives both when only the encoding differs, not the segment count', () => {
    expect(smsEstimate('Hi {{first_name}}', 10).wide).toEqual({ encoding: 'UCS-2', units: 13, segments: 1 })
  })

  it('gives one result when the copy is already UCS-2, or has no variable', () => {
    expect(smsEstimate('ş {{first_name}}', 10).wide).toBeNull()
    expect(smsEstimate('hello', 10).wide).toBeNull()
  })

  it('counts the name at the given length, spaced form too', () => {
    expect(smsEstimate('{{ first_name }}', 25).plain.units).toBe(25)
  })

  it('counts an unknown or unclosed variable as typed, braces costing 2', () => {
    expect(smsEstimate('{{city}}', 10).plain).toEqual({ encoding: 'GSM-7', units: 12, segments: 1 })
    expect(smsEstimate('{{first_name', 10).plain.units).toBe(14)
  })
})

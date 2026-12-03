import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { checkLimit, LIMITS, runeCount } from './runes'

// The same fixture backend/internal/content/runes_fixture_test.go checks with
// utf8.RuneCountInString: that is how "same result as the backend" is shown.
const fixture: { name: string; text: string; runes: number }[] = JSON.parse(readFileSync(resolve(import.meta.dirname, '../../../backend/testdata/runes.json'), 'utf8'))

describe('runeCount', () => {
  it.each(fixture.map((c) => [c.name, c] as const))('matches the backend count: %s', (_n, c) => {
    expect(runeCount(c.text)).toBe(c.runes)
  })

  it('counts code points, not UTF-16 units', () => {
    expect('😀'.length).toBe(2)
    expect(runeCount('😀')).toBe(1)
  })

  it('counts a composed and a decomposed letter differently, as the backend does', () => {
    expect(runeCount('ş')).toBe(1)
    expect(runeCount('ş')).toBe(2)
    expect(runeCount('İ')).toBe(1)
    expect(runeCount('İ')).toBe(2)
    expect(runeCount('İ'.normalize('NFD'))).toBe(2)
  })

  it('does not count graphemes: a flag is two code points, a family seven', () => {
    expect(runeCount('🇹🇷')).toBe(2)
    expect(runeCount('👨‍👩‍👧‍👦')).toBe(7)
  })
})

describe('checkLimit', () => {
  it('accepts exactly the limit and rejects one over, never cutting', () => {
    expect(checkLimit('a'.repeat(160), LIMITS.sms)).toEqual({ count: 160, over: 0, ok: true })
    expect(checkLimit('a'.repeat(161), LIMITS.sms)).toEqual({ count: 161, over: 1, ok: false })
  })

  it('counts 160 emoji as within the SMS limit (320 UTF-16 units)', () => {
    const r = checkLimit('😀'.repeat(160), LIMITS.sms)
    expect(r.ok).toBe(true)
    expect(r.count).toBe(160)
  })

  it('has the case limits', () => {
    expect(LIMITS).toMatchObject({ sms: 160, subject: 80, emailBody: 5000, brief: 2000 })
  })
})

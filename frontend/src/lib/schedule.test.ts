import { afterEach, describe, expect, it } from 'vitest'
import { describeLocal, inputBounds, localInputToDate, scheduleProblem, wallTimeNote } from './schedule'

// Node re-reads TZ when it is assigned, so each case can pick a browser zone.
const originalTZ = process.env.TZ
function inZone(tz: string): void {
  process.env.TZ = tz
}
afterEach(() => {
  if (originalTZ === undefined) delete process.env.TZ
  else process.env.TZ = originalTZ
})

describe('localInputToDate', () => {
  it('reads a datetime-local value in the browser zone (Istanbul, UTC+3, no DST)', () => {
    inZone('Europe/Istanbul')
    expect(localInputToDate('2026-12-14T14:30')?.toISOString()).toBe('2026-12-14T11:30:00.000Z')
  })

  it('handles a half-hour offset (Kolkata, UTC+5:30)', () => {
    inZone('Asia/Kolkata')
    expect(localInputToDate('2026-12-14T14:30')?.toISOString()).toBe('2026-12-14T09:00:00.000Z')
  })

  it('handles a zone behind UTC with DST in force (New York in July, UTC-4)', () => {
    inZone('America/New_York')
    expect(localInputToDate('2026-07-14T09:00')?.toISOString()).toBe('2026-07-14T13:00:00.000Z')
  })

  it.each(['', '2026-12-14', '2026-12-14T25:00', 'tomorrow', '2026-13-01T10:00', '2026-12-14T14:30:00Z', '2026-02-30T10:00'])('refuses %j', (v) => {
    inZone('Europe/Istanbul')
    expect(localInputToDate(v)).toBeNull()
  })
})

describe('wallTimeNote (daylight saving)', () => {
  it('says so when the chosen local time does not exist (spring forward, New York)', () => {
    inZone('America/New_York')
    const d = localInputToDate('2026-03-08T02:30')!
    expect(d.toISOString()).toBe('2026-03-08T07:30:00.000Z') // the browser moves it to 03:30 EDT
    expect(wallTimeNote('2026-03-08T02:30', d)).toMatch(/does not exist/i)
    expect(wallTimeNote('2026-03-08T02:30', d)).toMatch(/03:30/)
  })

  it('says so when the chosen local time happens twice (fall back, New York)', () => {
    inZone('America/New_York')
    const d = localInputToDate('2026-11-01T01:30')!
    expect(d.toISOString()).toBe('2026-11-01T05:30:00.000Z') // the first 01:30, still EDT
    expect(wallTimeNote('2026-11-01T01:30', d)).toMatch(/twice/i)
  })

  it('has nothing to say about an ordinary time', () => {
    inZone('America/New_York')
    expect(wallTimeNote('2026-07-14T09:00', localInputToDate('2026-07-14T09:00')!)).toBeNull()
    inZone('Europe/Istanbul')
    expect(wallTimeNote('2026-12-14T14:30', localInputToDate('2026-12-14T14:30')!)).toBeNull()
  })
})

describe('describeLocal', () => {
  it('names the local time, the zone, the offset and the UTC time', () => {
    inZone('Europe/Istanbul')
    const d = new Date('2026-12-14T11:30:00.000Z')
    expect(describeLocal(d, 'en-GB')).toEqual({ local: '14 Dec 2026, 14:30', zone: 'Europe/Istanbul', offset: 'UTC+03:00', utc: '2026-12-14 11:30 UTC' })
  })

  it('shows the half-hour offset and a negative one', () => {
    inZone('Asia/Kolkata')
    expect(describeLocal(new Date('2026-12-14T09:00:00Z'), 'en-GB').offset).toBe('UTC+05:30')
    inZone('America/New_York')
    expect(describeLocal(new Date('2026-07-14T13:00:00Z'), 'en-GB').offset).toBe('UTC-04:00')
    expect(describeLocal(new Date('2026-12-14T13:00:00Z'), 'en-GB').offset).toBe('UTC-05:00')
  })
})

describe('scheduleProblem (the server stays the authority)', () => {
  const now = new Date('2026-12-14T09:00:00Z')
  it('accepts the boundaries the server accepts', () => {
    expect(scheduleProblem(new Date(now.getTime() - 60_000), now)).toBeNull()
    expect(scheduleProblem(now, now)).toBeNull()
    expect(scheduleProblem(new Date(now.getTime() + 30 * 86_400_000), now)).toBeNull()
  })
  it('refuses a minute and a millisecond ago, and a millisecond beyond 30 days', () => {
    expect(scheduleProblem(new Date(now.getTime() - 60_001), now)).toMatch(/past/i)
    expect(scheduleProblem(new Date(now.getTime() + 30 * 86_400_000 + 1), now)).toMatch(/30 days/)
  })
  it('asks for a time when none was picked', () => {
    expect(scheduleProblem(null, now)).toMatch(/pick/i)
  })
})

describe('inputBounds', () => {
  it('gives datetime-local min and max in the browser zone', () => {
    inZone('Europe/Istanbul')
    const b = inputBounds(new Date('2026-12-14T09:00:00Z'))
    expect(b).toEqual({ min: '2026-12-14T12:00', max: '2027-01-13T12:00' })
  })
})

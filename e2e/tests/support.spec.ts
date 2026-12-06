import { expect, test } from '@playwright/test'
import { EXEMPTIONS, expectAccessible } from '../support/a11y'
import { completedCampaign } from '../support/api'
import { forgeFailures } from '../support/failures'
import { checkEnv, sql, uuidOrThrow } from '../support/stack'
import { localDate, offsetLabel, utcInstant } from '../support/time'

// The helpers carry the suite's safety and its one shortcut, so they are tested.

test.describe('the database helper refuses anything but the e2e stack', () => {
  const good = { E2E_PROJECT: 'composer-e2e', E2E_DB: 'composer_e2e' }
  test('the e2e environment passes', () => expect(() => checkEnv(good)).not.toThrow())
  test('another compose project is refused', () => expect(() => checkEnv({ ...good, E2E_PROJECT: 'insiderone' })).toThrow(/E2E_PROJECT/))
  test('no project is refused', () => expect(() => checkEnv({ E2E_DB: 'composer_e2e' })).toThrow(/E2E_PROJECT/))
  test('the dev database name is refused', () => expect(() => checkEnv({ ...good, E2E_DB: 'composer' })).toThrow(/E2E_DB/))
  test('only a UUID is interpolated into SQL', () => {
    expect(() => uuidOrThrow("x'; drop table campaigns; --")).toThrow(/not a campaign id/)
    expect(uuidOrThrow('0b3f2a1c-1d2e-4f50-8a9b-0c1d2e3f4a5b')).toBeTruthy()
  })
})

test('the stack really is the e2e database', async () => {
  expect(await sql('select current_database()')).toBe('composer_e2e')
})

test('forged failures show up in the real failed view, ambiguous ones flagged', async ({ request }) => {
  const c = await completedCampaign(request, 'support-forge')
  await forgeFailures(c.id, { transient: 2, ambiguous: 1 })
  const res = await request.get(`/api/campaigns/${c.id}/messages/failed`)
  expect(res.status()).toBe(200)
  const page = await res.json()
  expect(page.total).toBe(3)
  expect(page.ambiguous).toBe(1)
  expect(page.retry_round).toBe(0)
  expect(page.messages.map((m: { outcome: string }) => m.outcome).sort()).toEqual(['timeout_ambiguous', 'transient', 'transient'])
  await expect(forgeFailures(c.id, { transient: 10_000, ambiguous: 0 })).rejects.toThrow(/too few sent/)
})

test('the accessibility check fails on a violation and honours only a scoped exemption', async ({ page }) => {
  await page.setContent('<!doctype html><html lang="en"><head><title>t</title></head><body><main><img src="data:image/gif;base64,R0lGODlhAQABAAAAACw="></main></body></html>')
  await expect(expectAccessible(page, 'a page with an image without alt text')).rejects.toThrow(/image-alt/)
  EXEMPTIONS.push({ rule: 'image-alt', selector: 'img', reason: 'test only' })
  try {
    await expectAccessible(page, 'the same page, exempted')
  } finally {
    EXEMPTIONS.pop()
  }
  EXEMPTIONS.push({ rule: 'image-alt', selector: 'a', reason: 'wrong scope' })
  try {
    await expect(expectAccessible(page, 'the same page, another scope')).rejects.toThrow(/image-alt/)
  } finally {
    EXEMPTIONS.pop()
  }
})

test.describe('the time helper agrees with known zone rules', () => {
  test('Istanbul has no daylight saving: UTC+3 all year', () => {
    expect(utcInstant('2026-12-07T09:00', 'Europe/Istanbul')).toBe('2026-12-07T06:00:00.000Z')
    expect(utcInstant('2027-07-01T09:00', 'Europe/Istanbul')).toBe('2027-07-01T06:00:00.000Z')
    expect(offsetLabel('2026-12-07T09:00', 'Europe/Istanbul')).toBe('UTC+03:00')
  })
  test('New York is UTC-5 in winter and UTC-4 in summer', () => {
    expect(utcInstant('2026-12-07T09:00', 'America/New_York')).toBe('2026-12-07T14:00:00.000Z')
    expect(utcInstant('2027-07-01T09:00', 'America/New_York')).toBe('2027-07-01T13:00:00.000Z')
    expect(offsetLabel('2027-07-01T09:00', 'America/New_York')).toBe('UTC-04:00')
  })
  test('the date part is the date in that zone, not in UTC', () => {
    // 23:30 UTC on the 6th is already the 7th in Istanbul and still the 6th in New York.
    const at = new Date('2026-12-06T23:30:00Z')
    expect(localDate(at, 'Europe/Istanbul')).toBe('2026-12-07')
    expect(localDate(at, 'America/New_York')).toBe('2026-12-06')
  })
})

import { expect, test } from '@playwright/test'
import { completedCampaign } from '../support/api'
import { forgeFailures } from '../support/failures'
import { checkEnv, sql, uuidOrThrow } from '../support/stack'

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

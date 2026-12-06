import { expect, test } from '@playwright/test'
import { completedCampaign, waitCompleted } from '../support/api'
import { forgeFailures } from '../support/failures'
import { expectAccessibleBothSchemes } from '../support/ui'

// The failures are marked in the e2e database after a real run (support/failures.ts,
// ADR-0008 update): the mock provider replays idempotency keys, so no fault rate
// makes a message end possibly-delivered on demand. The failed view, the
// confirmation gate, the server's round checks, the resend and the dispatcher
// below are the real code.

test('failed messages are readable without contact data, and resend only after confirming', async ({ page, request }) => {
  const c = await completedCampaign(request, 'failed-resend')
  const { sms, email } = c.audience
  await forgeFailures(c.id, { transient: 2, ambiguous: 1 })

  // The list says what happened to the campaign.
  await page.goto('/campaigns')
  const row = page.getByTestId('campaign-row').filter({ hasText: '[e2e failed-resend]' })
  await expect(row).toContainText(`${sms + email - 3} sent, 3 failed, 0 skipped of ${sms + email}`)
  await row.getByRole('link').click()

  // The panel and the failed view: reasons as words, never contact data or provider text.
  await expect(page.getByTestId('status')).toHaveText('Completed')
  await expect(page.getByTestId('sms-failed')).toHaveText('3')
  await expect(page.getByTestId('failed-note')).toContainText('3 messages could not be sent after all retries.')
  await expect(page.getByTestId('failed-row')).toHaveCount(3)
  const rows = page.getByTestId('failed-row')
  await expect(rows.filter({ hasText: 'Provider error' })).toHaveCount(2)
  await expect(rows.filter({ hasText: 'No clear answer from the provider; it may have been delivered' })).toHaveCount(1)
  await expect(rows.filter({ hasText: '503' })).toHaveCount(2)
  const text = await page.locator('main').innerText()
  expect(text).not.toMatch(/@/)
  expect(text).not.toMatch(/\+?\d[\d ()-]{8,}\d/) // no phone number
  expect(text).not.toMatch(/transient|http 503|timeout/i) // no stored provider text
  await expect(page.getByTestId('ambiguous')).toContainText('1 of them may already have been delivered')
  await expect(page.getByTestId('rounds')).toHaveText('Resend round 1 of 3.')
  await expectAccessibleBothSchemes(page, 'the failed messages view')

  // The gate: with a possibly-delivered message the button stays closed until the box is ticked.
  await expect(page.getByTestId('resend')).toBeDisabled()
  await page.getByTestId('confirm-ambiguous').check()
  await expect(page.getByTestId('resend')).toBeEnabled()
  await page.getByTestId('confirm-ambiguous').uncheck()
  await expect(page.getByTestId('resend')).toBeDisabled()
  await page.getByTestId('confirm-ambiguous').check()
  await page.getByTestId('resend').click()

  // The dispatcher sends them again (the mock accepts) and the failures are gone.
  await expect(page.getByTestId('sms-failed')).toHaveText('0')
  await expect(page.getByTestId('sms-sent')).toHaveText(String(sms))
  await expect(page.getByTestId('status')).toHaveText('Completed')
  await expect(page.getByTestId('failed-note')).toHaveCount(0)
  await expect(page.getByTestId('failed-row')).toHaveCount(0)
  const failed = await (await request.get(`/api/campaigns/${c.id}/messages/failed`)).json()
  expect(failed).toMatchObject({ total: 0, retry_round: 1, max_retry_rounds: 3 })
})

test('a stale tab is refused, re-reads the list and sends nothing', async ({ browser, request }) => {
  const c = await completedCampaign(request, 'stale-tab')
  await forgeFailures(c.id, { transient: 2, ambiguous: 0 })
  const context = await browser.newContext()
  const a = await context.newPage()
  const b = await context.newPage()
  try {
    await a.goto(`/c/${c.id}`)
    await b.goto(`/c/${c.id}`)
    await expect(a.getByTestId('failed-row')).toHaveCount(2)
    await expect(b.getByTestId('failed-row')).toHaveCount(2)
    await expect(b.getByTestId('rounds')).toHaveText('Resend round 1 of 3.')

    // Tab A resends: round 0 becomes round 1.
    await a.getByTestId('resend').click()
    await expect(a.getByTestId('failed-row')).toHaveCount(0)
    await expect(a.getByTestId('sms-failed')).toHaveText('0')
    // The resend is over when every SMS is sent again and the campaign is completed
    // again (a requeued message is not failed any more but is not delivered yet).
    await expect(a.getByTestId('sms-sent')).toHaveText(String(c.audience.sms))
    await waitCompleted(request, c.id)

    // The same two messages fail again in the new round; tab B still shows round 1 of 3.
    await forgeFailures(c.id, { transient: 2, ambiguous: 0 })
    await b.getByTestId('resend').click()
    await expect(b.getByTestId('resend-error')).toContainText('This campaign was resent from another page, or this page is out of date.')
    await expect(b.getByTestId('rounds')).toHaveText('Resend round 2 of 3.')
    await expect(b.getByTestId('failed-row')).toHaveCount(2)
    await expectAccessibleBothSchemes(b, 'the stale resend error')

    // Nothing was sent by the refused request: the two failures are still failures.
    const failed = await (await request.get(`/api/campaigns/${c.id}/messages/failed`)).json()
    expect(failed).toMatchObject({ total: 2, retry_round: 1 })
  } finally {
    await context.close()
  }
})

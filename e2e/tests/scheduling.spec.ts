import { expect, test, type APIRequestContext, type Page } from '@playwright/test'
import { draftWithContent, status } from '../support/api'
import { localPick, offsetLabel, utcInstant } from '../support/time'
import { expectAccessibleBothSchemes } from '../support/ui'

// Nothing here waits for a send time: every pick is a day ahead (far from the
// 60 s and 30 day edges of the server's window) and the campaign is cancelled
// before it could start. That a campaign really goes out at its time is proven
// with the real clock by `make e2e` and with a fake clock by TestScheduled_*.

async function openDraft(page: Page, request: APIRequestContext, marker: string): Promise<string> {
  const d = await draftWithContent(request, marker)
  await page.goto(`/c/${d.id}`)
  await expect(page.getByTestId('revision')).toBeVisible()
  return d.id
}

async function schedule(page: Page, local: string): Promise<void> {
  await page.getByTestId('mode-later').check()
  await page.getByTestId('send-at').fill(local)
}

test.describe('the same wall-clock time in two zones is two different instants', () => {
  for (const timeZone of ['Europe/Istanbul', 'America/New_York']) {
    test.describe(timeZone, () => {
      test.use({ timezoneId: timeZone })

      test('is sent as the right UTC instant, and the page says which zone, offset and UTC it used', async ({ page, request }) => {
        const id = await openDraft(page, request, `schedule-${timeZone}`)
        const local = localPick(timeZone, 1)
        await schedule(page, local)
        const utc = utcInstant(local, timeZone)
        const utcText = `${utc.slice(0, 10)} ${utc.slice(11, 16)} UTC`
        await expect(page.getByTestId('zone-note')).toContainText(`${timeZone} (${offsetLabel(local, timeZone)}), which is ${utcText}`)
        await expect(page.getByTestId('approve')).toHaveText('Approve and schedule')
        await expect(page.getByTestId('approve')).toBeEnabled()
        await expectAccessibleBothSchemes(page, `the schedule picker in ${timeZone}`)

        const sent = page.waitForRequest((r) => r.url().endsWith(`/api/campaigns/${id}/approve`))
        await page.getByTestId('approve').click()
        expect((await sent).postDataJSON().send_at).toBe(utc)

        // Scheduled, not sent: the panel names the time in both zones and no message went out.
        await expect(page.getByTestId('scheduled')).toContainText(`${timeZone} (${offsetLabel(local, timeZone)}), which is ${utcText}`)
        await expect(page.getByTestId('status')).toHaveText('Approved, waiting to start')
        await expect(page.getByTestId('sms-sent')).toHaveText('0')
        await expect(page.getByTestId('email-sent')).toHaveText('0')
        await expectAccessibleBothSchemes(page, `a scheduled campaign in ${timeZone}`)

        // Leave nothing that would send tomorrow in a stack that is kept.
        expect((await request.post(`/api/campaigns/${id}/cancel`, { data: {} })).status()).toBe(200)
      })
    })
  }
})

test.describe('in Istanbul', () => {
  const zone = 'Europe/Istanbul'
  test.use({ timezoneId: zone })

  test('a time the server would refuse keeps Approve closed and says why', async ({ page, request }) => {
    await openDraft(page, request, 'schedule-refused')
    await page.getByTestId('mode-later').check()
    await expect(page.getByTestId('approve')).toBeDisabled()
    await expect(page.getByTestId('approve-reason')).toHaveText('Pick a date and a time to schedule the send.')

    await page.getByTestId('send-at').fill(localPick(zone, -1))
    await expect(page.getByTestId('approve')).toBeDisabled()
    await expect(page.getByTestId('approve-reason')).toHaveText('The send time is in the past. Pick a time from now on.')

    await page.getByTestId('send-at').fill(localPick(zone, 40))
    await expect(page.getByTestId('approve')).toBeDisabled()
    await expect(page.getByTestId('approve-reason')).toHaveText('The send time is more than 30 days away. Pick an earlier time.')

    // Back to sending now: Approve opens again.
    await page.getByTestId('mode-now').check()
    await expect(page.getByTestId('approve')).toBeEnabled()
    await expect(page.getByTestId('approve')).toHaveText('Approve and send')
  })

  test('a scheduled campaign can be kept, then cancelled, and stays cancelled', async ({ page, request }) => {
    const id = await openDraft(page, request, 'schedule-cancel')
    await schedule(page, localPick(zone, 1))
    await page.getByTestId('approve').click()
    await expect(page.getByTestId('scheduled')).toBeVisible()
    expect(await status(request, id)).toBe('approved')
    const total = Number((await page.getByTestId('progress-text').innerText()).match(/of (\d+) messages/)![1])
    expect(total).toBeGreaterThan(0)

    // Two steps, and the safe answer is under the keyboard.
    await page.getByTestId('cancel').click()
    await expect(page.getByTestId('cancel-confirm')).toContainText(`Cancel this campaign? ${total} messages will not be sent.`)
    await expect(page.getByTestId('cancel-keep')).toBeFocused()
    await expectAccessibleBothSchemes(page, 'the cancel confirmation')
    await page.getByTestId('cancel-keep').click()
    await expect(page.getByTestId('cancel-confirm')).toHaveCount(0)
    await expect(page.getByTestId('cancel')).toBeFocused()
    await expect(page.getByTestId('scheduled')).toBeVisible()
    expect(await status(request, id)).toBe('approved')

    await page.getByTestId('cancel').click()
    await page.getByTestId('cancel-yes').click()
    await expect(page.getByTestId('cancelled-note')).toContainText('Nothing was sent: the queued messages were skipped.')
    await expect(page.getByTestId('status')).toHaveText('Cancelled')
    await expect(page.getByTestId('cancel')).toHaveCount(0)
    await expect(page.getByTestId('scheduled')).toHaveCount(0)
    await expect(page.getByTestId('progress-text')).toHaveText(`${total} of ${total} messages done (100%)`)
    await expect(page.getByTestId('sms-sent')).toHaveText('0')
    await expect(page.getByTestId('email-sent')).toHaveText('0')
    expect(await status(request, id)).toBe('cancelled')

    // A reload and the list agree.
    await page.reload()
    await expect(page.getByTestId('cancelled-note')).toBeVisible()
    await expect(page.getByTestId('cancel')).toHaveCount(0)
    await page.goto('/campaigns')
    const row = page.getByTestId('campaign-row').filter({ hasText: '[e2e schedule-cancel]' })
    await expect(row).toContainText('Cancelled')
    await expect(row).toContainText(`0 sent, 0 failed, ${total} skipped of ${total}`)
  })
})

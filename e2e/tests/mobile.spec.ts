import { expect, test, type Page } from '@playwright/test'
import { completedCampaign, draftWithContent } from '../support/api'
import { forgeFailures } from '../support/failures'
import { localPick } from '../support/time'
import { expectAccessibleBothSchemes } from '../support/ui'

// A phone-sized screen must not need sideways scrolling. The check is the page's
// own width: the document is wider than the window exactly when it scrolls.
test.use({ viewport: { width: 360, height: 740 }, timezoneId: 'Europe/Istanbul' })

async function fits(page: Page, label: string): Promise<void> {
  const { scroll, inner } = await page.evaluate(() => ({ scroll: document.documentElement.scrollWidth, inner: window.innerWidth }))
  expect(scroll, `${label}: the page is ${scroll}px wide in a ${inner}px window`).toBeLessThanOrEqual(inner)
}

test('the review step and the send-time picker fit a 360 px screen', async ({ page, request }) => {
  const d = await draftWithContent(request, 'mobile-review')
  await page.goto(`/c/${d.id}`)
  await expect(page.getByTestId('revision')).toBeVisible()
  await fits(page, 'review')
  await page.getByTestId('mode-later').check()
  await page.getByTestId('send-at').fill(localPick('Europe/Istanbul', 1))
  await expect(page.getByTestId('zone-note')).toContainText('Europe/Istanbul')
  await fits(page, 'send-time picker')
  await expectAccessibleBothSchemes(page, 'the picker on a phone')
})

test('the delivery counts, the failed messages and the list fit a 360 px screen', async ({ page, request }) => {
  const c = await completedCampaign(request, 'mobile-delivery')
  await forgeFailures(c.id, { transient: 2, ambiguous: 1 })
  await page.goto(`/c/${c.id}`)
  await expect(page.getByTestId('failed-row')).toHaveCount(3)
  await fits(page, 'delivery counts and failed messages')
  // The reason is text: it reads from the left like the other columns.
  const align = await page.getByTestId('failed-row').first().locator('td').nth(1).evaluate((el) => getComputedStyle(el).textAlign)
  expect(['left', 'start']).toContain(align)
  await expectAccessibleBothSchemes(page, 'delivery on a phone')
  await page.goto('/campaigns')
  await expect(page.getByTestId('campaign-row').first()).toBeVisible()
  await fits(page, 'campaign list')
})

test('a scheduled campaign fits a 360 px screen', async ({ page, request }) => {
  const d = await draftWithContent(request, 'mobile-scheduled')
  await page.goto(`/c/${d.id}`)
  await page.getByTestId('mode-later').check()
  await page.getByTestId('send-at').fill(localPick('Europe/Istanbul', 1))
  await page.getByTestId('approve').click()
  await expect(page.getByTestId('scheduled')).toBeVisible()
  await fits(page, 'scheduled panel')
  // Leave nothing that would send tomorrow in a stack that is kept.
  expect((await request.post(`/api/campaigns/${d.id}/cancel`, { data: {} })).status()).toBe(200)
})

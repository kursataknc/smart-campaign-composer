import { expect, test, type Locator, type Page } from '@playwright/test'
import { createFromBrief, expectAccessibleBothSchemes } from '../support/ui'

// data-test="sms" is both the audience figure (dd) and the SMS field (textarea).
const figure = (page: Page, key: 'total' | 'sms' | 'email'): Locator => page.locator(`dd[data-test="${key}"]`)
const number = async (loc: Locator): Promise<number> => Number((await loc.innerText()).trim())

test('brief to a completed delivery', async ({ page }) => {
  const id = await createFromBrief(page, 'happy-path')

  // Audience: numbers from the real database and the compiled rule in words.
  const total = await number(figure(page, 'total'))
  const sms = await number(figure(page, 'sms'))
  const email = await number(figure(page, 'email'))
  expect(total).toBeGreaterThan(0)
  expect(sms).toBeGreaterThan(0)
  expect(email).toBeGreaterThan(0)
  await expect(page.getByTestId('summary')).toContainText('Istanbul')
  await expectAccessibleBothSchemes(page, 'audience step')

  // Content streams in and only the final version can be approved.
  await page.getByTestId('generate').click()
  await expect(page.getByTestId('revision')).toHaveText('Revision 1 (written by the AI)')
  await expect(page.getByLabel('SMS', { exact: true })).toHaveValue(/%30 indirim/)
  await expect(page.getByTestId('approve')).toBeEnabled()
  await expectAccessibleBothSchemes(page, 'review step')

  // Approve and wait for the dispatcher: a condition, not a sleep.
  await page.getByTestId('approve').click()
  await expect(page.getByTestId('approved')).toBeVisible()
  await expect(page.getByTestId('status')).toHaveText('Completed')
  const messages = sms + email
  await expect(page.getByTestId('progress-text')).toHaveText(`${messages} of ${messages} messages done (100%)`)
  await expect(page.getByTestId('sms-sent')).toHaveText(String(sms))
  await expect(page.getByTestId('email-sent')).toHaveText(String(email))
  await expect(page.getByTestId('sms-failed')).toHaveText('0')
  await expect(page.getByTestId('email-failed')).toHaveText('0')
  await expect(page.getByTestId('failed-note')).toHaveCount(0)
  await expectAccessibleBothSchemes(page, 'delivery panel')

  // The campaign is listed with its numbers.
  await page.goto('/campaigns')
  const row = page.getByTestId('campaign-row').filter({ hasText: '[e2e happy-path]' })
  await expect(row).toContainText(`Completed`)
  await expect(row).toContainText(`${messages} sent, 0 failed, 0 skipped of ${messages}`)
  await row.getByRole('link').click()
  await expect(page).toHaveURL(new RegExp(`/c/${id}$`))
})

test('a double click on Approve queues once, and a reload keeps the result', async ({ page }) => {
  await createFromBrief(page, 'double-click')
  const total = await number(figure(page, 'total'))
  const sms = await number(figure(page, 'sms'))
  const email = await number(figure(page, 'email'))
  await page.getByTestId('generate').click()
  await expect(page.getByTestId('approve')).toBeEnabled()

  // The browser must send one approval, not two: the server would answer both with 200
  // (approval is idempotent), so only counting the requests can tell.
  let approvals = 0
  page.on('request', (r) => {
    if (r.method() === 'POST' && r.url().endsWith('/approve')) approvals++
  })
  // Two clicks in the same task, before the page can re-render: the store's guard is
  // the only thing between them (a real dblclick is slower than a render, which then
  // removes the button, so it would pass even without that guard).
  await page.getByTestId('approve').evaluate((button: HTMLElement) => {
    button.click()
    button.click()
  })
  await expect(page.getByTestId('status')).toHaveText('Completed')
  const messages = sms + email
  await expect(page.getByTestId('progress-text')).toHaveText(`${messages} of ${messages} messages done (100%)`)
  expect(approvals, 'POST /approve requests sent by a double click').toBe(1)
  // One set of messages: the people queued and the per-channel split are the audience's.
  await expect(page.getByTestId('queued')).toHaveText(String(total))
  await expect(page.getByTestId('queued-channels')).toContainText(`${sms} by SMS, ${email} by email`)

  // Restoring from /c/:id reads the campaign again and shows the same end state.
  await page.reload()
  await expect(page.getByTestId('status')).toHaveText('Completed')
  await expect(page.getByTestId('progress-text')).toHaveText(`${messages} of ${messages} messages done (100%)`)
  await expect(page.getByTestId('sms-sent')).toHaveText(String(sms))
})

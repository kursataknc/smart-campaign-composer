import { expect, test } from '@playwright/test'
import { draftWithContent } from '../support/api'
import { expectAccessibleBothSchemes } from '../support/ui'

const LIMIT = 160
const TAG = '{{first_name}}'

test('the SMS estimate and the name budget warn before the server does', async ({ page, request }) => {
  const d = await draftWithContent(request, 'sms-field')
  // The warning below only exists when the longest first name is longer than the
  // fallback (10). The number comes from the stored revision, not from an assumption:
  // if the seed ever changes this says so instead of passing without checking.
  const longest = d.maxFirstNameRunes
  expect(longest, 'the seeded audience needs a first name longer than 10 characters for this test').toBeGreaterThan(10)

  await page.goto(`/c/${d.id}`)
  const sms = page.getByLabel('SMS', { exact: true })
  const count = page.getByTestId('sms-count')
  const segments = page.getByTestId('sms-segments')
  const save = page.getByTestId('save')

  // The demo copy uses letters outside GSM-7 (ğ, ü, ı), so the estimate says UCS-2 and two parts.
  await expect(sms).toHaveValue(/%30 indirim/)
  await expect(segments).toHaveText('Estimate: UCS-2, 2 segments.')
  await expect(count).toHaveText(/^\d+ \/ 160$/)
  await expectAccessibleBothSchemes(page, 'the SMS field with an estimate')

  // Plain ASCII: one GSM-7 message, and the page says a name with ş or ğ could change that.
  await sms.fill(`Merhaba ${TAG}, sepetin seni bekliyor`)
  await expect(segments).toContainText('Estimate: GSM-7, 1 segment.')
  await expect(segments).toContainText('UCS-2, 1 segment if the name has a letter outside GSM-7')

  // Fits at 10 characters for the name but not at the longest one: a warning, and Save stays open
  // (the server has the last word).
  const fitsAtTen = `${TAG} ${'a'.repeat(LIMIT - longest)}`
  await sms.fill(fitsAtTen)
  await expect(count).toHaveText(`${longest + 1 + LIMIT - longest} / ${LIMIT} — may not fit the longest name`)
  await expect(sms).toHaveAttribute('aria-invalid', 'false')
  await expect(save).toBeEnabled()
  await expectAccessibleBothSchemes(page, 'the name budget warning')

  // Save sends it anyway: the server measures with today's audience and answers inline, nothing is cut.
  await save.click()
  await expect(page.getByTestId('edit-error')).toContainText('The content is over a length limit')
  await expect(sms).toHaveValue(fitsAtTen)
  await expect(page.getByTestId('revision')).toHaveText('Revision 1 (written by the AI)')

  // Over the limit even with a 10 character name: marked invalid, Save closed.
  const overAtTen = `${TAG} ${'a'.repeat(LIMIT - 10)}`
  await sms.fill(overAtTen)
  await expect(count).toHaveText(`${longest + 1 + LIMIT - 10} / ${LIMIT} — ${longest + 1 + LIMIT - 10 - LIMIT} over the limit`)
  await expect(sms).toHaveAttribute('aria-invalid', 'true')
  await expect(save).toBeDisabled()
  await expectAccessibleBothSchemes(page, 'the over-limit SMS')

  // An unknown variable is named.
  await sms.fill('Merhaba {{city}}')
  await expect(page.getByTestId('sms-vars')).toHaveText('Unknown variable {{city}}: only {{first_name}} is supported.')
})

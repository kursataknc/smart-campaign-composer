import { expect, test } from '@playwright/test'
import { completedCampaign, draftWithContent } from '../support/api'
import { expectAccessibleBothSchemes } from '../support/ui'

// The demo model writes the same copy for every brief, so once any campaign was
// approved, the next draft repeats it to the people both audiences share. The
// counts depend on what earlier tests left in the shared database, so only the
// presence of the notice and its promise are asserted here, never a number.

test('a draft whose text another campaign already sent shows a notice that blocks nothing', async ({ page, request }) => {
  await completedCampaign(request, 'repeat-first')
  const d = await draftWithContent(request, 'repeat-second')
  await page.goto(`/c/${d.id}`)
  const notice = page.getByTestId('repeat-notice')
  await expect(notice).toBeVisible()
  await expect(notice).toContainText('already got or will get this exact text')
  await expect(notice).toContainText('Nothing is blocked')
  await expect(page.getByTestId('approve')).toBeEnabled()
  await expectAccessibleBothSchemes(page, 'the repeat notice')

  // Changing the text is a new revision: the notice is not shown for text that is gone.
  await page.getByLabel('SMS', { exact: true }).fill('Tamamen başka bir metin, hiçbir kampanyada yok: {{first_name}} [repeat-second]')
  await page.getByLabel('Email subject').fill('Başka bir konu [repeat-second]')
  await page.getByLabel('Email body').fill('Başka bir gövde [repeat-second]')
  await page.getByTestId('save').click()
  await expect(page.getByTestId('revision')).toContainText('Revision 2')
  await expect(page.getByTestId('repeat-notice')).toHaveCount(0)
  await expect(page.getByTestId('approve')).toBeEnabled()
})

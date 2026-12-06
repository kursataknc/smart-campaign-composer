import { expect, test } from '@playwright/test'
import { EXAMPLE_BRIEF } from '../support/api'
import { expectAccessibleBothSchemes } from '../support/ui'

// The demo model declines a brief about viewed products (README, ADR-0009), so
// anyone can reach this screen without an API key.
const unsupportedBrief = 'Geçen hafta bir ürünü görüntüleyen ama sepete eklemeyen kullanıcılara indirim gönder. [e2e unsupported]'

test('a brief the rule language cannot express shows the model\'s reason and does not reach approval', async ({ page }) => {
  await page.goto('/')
  await page.getByLabel('Campaign brief').fill(unsupportedBrief)
  await page.getByRole('button', { name: 'Create campaign' }).click()

  const alert = page.getByRole('alert')
  await expect(alert).toContainText('This audience cannot be expressed with the available data.')
  await expect(page.getByTestId('reason')).toContainText("The model's explanation: Product views are not stored")
  await expect(page).toHaveURL(/\/$/)
  await expect(page.getByTestId('approve')).toHaveCount(0)
  await expectAccessibleBothSchemes(page, 'unsupported brief')

  // The text stays, so the marketer can edit it; a supported brief then goes on.
  await expect(page.getByLabel('Campaign brief')).toHaveValue(unsupportedBrief)
  await page.getByLabel('Campaign brief').fill(`${EXAMPLE_BRIEF} [e2e unsupported-then-ok]`)
  await page.getByRole('button', { name: 'Create campaign' }).click()
  await expect(page).toHaveURL(/\/c\/[0-9a-f-]{36}$/)
  await expect(page.getByTestId('total')).toBeVisible()
})

test('an unknown campaign id ends on a not-found card, not a blank page', async ({ page }) => {
  await page.goto('/c/00000000-0000-4000-8000-000000000000')
  await expect(page.getByTestId('notfound')).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Campaign not found' })).toBeVisible()
  await expectAccessibleBothSchemes(page, 'campaign not found')
  await page.goto('/c/not-a-uuid')
  await expect(page.getByTestId('notfound')).toBeVisible()
})

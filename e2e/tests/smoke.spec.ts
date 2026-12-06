import { expect, test } from '@playwright/test'

test('the brief step is the home page', async ({ page }) => {
  await page.goto('/')
  await expect(page.getByRole('heading', { name: 'Describe the campaign' })).toBeVisible()
  await expect(page.getByTestId('example')).toBeVisible()
})

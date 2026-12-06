import { expect, type Page } from '@playwright/test'
import { expectAccessible } from './a11y'
import { briefWith } from './api'

/** Axe on the current screen in the light and in the dark colour scheme. */
export async function expectAccessibleBothSchemes(page: Page, label: string): Promise<void> {
  for (const scheme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: scheme })
    await expectAccessible(page, `${label} (${scheme})`)
  }
  await page.emulateMedia({ colorScheme: null })
}

/** Types a brief with a marker and creates the campaign; leaves the page on the audience step. */
export async function createFromBrief(page: Page, marker: string): Promise<string> {
  await page.goto('/')
  await page.getByLabel('Campaign brief').fill(briefWith(marker))
  await page.getByRole('button', { name: 'Create campaign' }).click()
  await expect(page).toHaveURL(/\/c\/[0-9a-f-]{36}$/)
  return new URL(page.url()).pathname.split('/').pop()!
}

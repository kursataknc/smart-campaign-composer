import AxeBuilder from '@axe-core/playwright'
import { expect, type Page } from '@playwright/test'

// Rules the suite knowingly does not fail on. Each entry needs a reason and a
// scope; the list is meant to stay short and is documented in ADR-0008.
export interface Exemption {
  rule: string
  /** CSS selector the rule may fire on; the exemption covers nothing else. */
  selector: string
  reason: string
}
export const EXEMPTIONS: Exemption[] = []

/** Fails on any axe violation (WCAG 2.x A/AA) that no exemption covers. */
export async function expectAccessible(page: Page, label: string): Promise<void> {
  const result = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze()
  const found = result.violations.flatMap((v) =>
    v.nodes
      .filter((n) => !EXEMPTIONS.some((e) => e.rule === v.id && n.target.join(' ') === e.selector))
      .map((n) => `${v.id} (${v.impact}) ${n.target.join(' ')}: ${v.help}`),
  )
  expect(found, `accessibility violations on ${label}`).toEqual([])
}

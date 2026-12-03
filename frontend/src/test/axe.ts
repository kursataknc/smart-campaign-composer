import axe from 'axe-core'
import { expect } from 'vitest'

// jsdom has no layout, so colour contrast and landmark rules cannot run here:
// contrast is covered by styles/tokens.test.ts, landmarks by the App shell test.
export async function expectNoA11yViolations(el: Element): Promise<void> {
  if (!el.isConnected) document.body.appendChild(el) // axe needs an attached tree
  const res = await axe.run(el, { rules: { 'color-contrast': { enabled: false }, region: { enabled: false } } })
  const summary = res.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.html).join(' | ')}`)
  expect(summary).toEqual([])
}

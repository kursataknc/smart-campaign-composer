import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { FlowState } from '../flow/machine'
import { expectNoA11yViolations } from '../test/axe'
import { makeCampaign, makeContent } from '../test/fakes'
import ApproveBar from './ApproveBar.vue'

const review: FlowState = { phase: 'review', campaign: makeCampaign(), content: makeContent() }
const originalTZ = process.env.TZ

function setup(state: FlowState = review) {
  return mount(ApproveBar, { props: { state, dirty: false }, attachTo: document.body })
}

beforeEach(() => {
  document.body.innerHTML = ''
  process.env.TZ = 'Europe/Istanbul'
  vi.useFakeTimers({ toFake: ['Date'] }) // only Date: the DOM and promises keep running
  vi.setSystemTime(new Date('2026-12-14T09:00:00Z')) // 12:00 in Istanbul
})
afterEach(() => {
  vi.useRealTimers()
  if (originalTZ === undefined) delete process.env.TZ
  else process.env.TZ = originalTZ
})

describe('ApproveBar: choosing when to send', () => {
  it('defaults to sending now: no time picker, and approve carries no send time', async () => {
    const w = setup()
    expect((w.get('[data-test=mode-now]').element as HTMLInputElement).checked).toBe(true)
    expect(w.find('[data-test=send-at]').exists()).toBe(false)
    expect(w.get('[data-test=approve]').text()).toBe('Approve and send')
    await w.get('[data-test=approve]').trigger('click')
    expect(w.emitted('approve')).toEqual([[{ sendAt: null }]])
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('Schedule shows a labelled picker limited to now..30 days, and closes Approve until a time is picked', async () => {
    const w = setup()
    await w.get('[data-test=mode-later]').setValue(true)
    const input = w.get('[data-test=send-at]')
    expect(input.attributes('type')).toBe('datetime-local')
    expect(input.attributes('min')).toBe('2026-12-14T12:00')
    expect(input.attributes('max')).toBe('2027-01-13T12:00')
    expect(w.get(`label[for="${input.attributes('id')}"]`).text()).toMatch(/send at/i)
    expect(w.get('[data-test=approve]').attributes('disabled')).toBeDefined()
    expect(w.get('[data-test=approve-reason]').text()).toMatch(/pick a date and a time/i)
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('shows the picked time with its zone, offset and UTC, and sends UTC', async () => {
    const w = setup()
    await w.get('[data-test=mode-later]').setValue(true)
    await w.get('[data-test=send-at]').setValue('2026-12-14T14:30')
    const note = w.get('[data-test=zone-note]').text()
    expect(note).toContain('Europe/Istanbul')
    expect(note).toContain('UTC+03:00')
    expect(note).toContain('2026-12-14 11:30 UTC')
    expect(w.get('[data-test=send-at]').attributes('aria-describedby')).toContain(w.get('[data-test=zone-note]').attributes('id'))
    expect(w.get('[data-test=approve]').text()).toBe('Approve and schedule')
    expect(w.get('[data-test=approve]').attributes('disabled')).toBeUndefined()
    await w.get('[data-test=approve]').trigger('click')
    expect(w.emitted('approve')).toEqual([[{ sendAt: '2026-12-14T11:30:00.000Z' }]])
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('switching back to Send now drops the picked time', async () => {
    const w = setup()
    await w.get('[data-test=mode-later]').setValue(true)
    await w.get('[data-test=send-at]').setValue('2026-12-14T14:30')
    await w.get('[data-test=mode-now]').setValue(true)
    await w.get('[data-test=approve]').trigger('click')
    expect(w.emitted('approve')).toEqual([[{ sendAt: null }]])
    w.unmount()
  })

  it('refuses a time in the past or beyond 30 days, with the reason, at the boundaries', async () => {
    const w = setup()
    await w.get('[data-test=mode-later]').setValue(true)
    for (const [value, reason] of [
      ['2026-12-14T11:58', /in the past/i], // 61 s before now (12:00 local)... minute resolution: 11:58 is 2 min back
      ['2027-01-13T12:01', /30 days/],
    ] as const) {
      await w.get('[data-test=send-at]').setValue(value)
      expect(w.get('[data-test=approve]').attributes('disabled'), value).toBeDefined()
      expect(w.get('[data-test=approve-reason]').text(), value).toMatch(reason)
    }
    for (const value of ['2026-12-14T11:59', '2026-12-14T12:00', '2027-01-13T12:00']) {
      await w.get('[data-test=send-at]').setValue(value)
      expect(w.get('[data-test=approve]').attributes('disabled'), value).toBeUndefined()
    }
    w.unmount()
  })

  it('says so when the clock change makes the picked local time not exist (New York, spring forward)', async () => {
    process.env.TZ = 'America/New_York'
    vi.setSystemTime(new Date('2026-03-01T12:00:00Z'))
    const w = setup()
    await w.get('[data-test=mode-later]').setValue(true)
    await w.get('[data-test=send-at]').setValue('2026-03-08T02:30')
    expect(w.get('[data-test=wall-note]').text()).toMatch(/does not exist/i)
    expect(w.get('[data-test=zone-note]').text()).toContain('2026-03-08 07:30 UTC')
    await w.get('[data-test=approve]').trigger('click')
    expect(w.emitted('approve')).toEqual([[{ sendAt: '2026-03-08T07:30:00.000Z' }]])
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('is closed with the reason while approving, whatever was picked', () => {
    const w = setup({ phase: 'approving', campaign: makeCampaign(), content: makeContent() })
    expect(w.get('[data-test=approve]').attributes('disabled')).toBeDefined()
    expect(w.get('[data-test=approve]').text()).toBe('Approving…')
    w.unmount()
  })
})

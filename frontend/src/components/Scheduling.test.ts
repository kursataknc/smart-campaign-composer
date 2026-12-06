import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/errors'
import { setClient, useCampaignStore } from '../stores/campaign'
import { setEventSourceFactory } from '../stores/live'
import { expectNoA11yViolations } from '../test/axe'
import { FakeEventSource, fakeClient, makeCampaign, makeContent, snapshot } from '../test/fakes'
import LivePanel from './LivePanel.vue'

const originalTZ = process.env.TZ
const SEND_AT = '2026-12-14T11:30:00Z' // 14:30 in Istanbul

const scheduled = (over = {}) =>
  makeCampaign({
    status: 'approved',
    content: makeContent(),
    approval: { approved_at: '2026-12-14T08:00:00Z', send_at: SEND_AT, audience: { sms: 40, email: 60, total: 100 }, queued: { sms: 40, email: 60, total: 100 }, skipped_over_limit: 0, warnings: [], ...over },
  })

async function setup(campaign = scheduled(), over = {}) {
  FakeEventSource.reset()
  setActivePinia(createPinia())
  const client = fakeClient({ getCampaign: vi.fn(async () => campaign) as never, ...over })
  setClient(client)
  setEventSourceFactory((u) => new FakeEventSource(u) as never)
  await useCampaignStore().restore(campaign.id)
  const w = mount(LivePanel, { attachTo: document.body })
  const src = FakeEventSource.instances[0]!
  src.emit('status', snapshot({ status: 'approved', total: 100, sms: { queued: 40, sending: 0, sent: 0, failed: 0, skipped: 0 }, email: { queued: 60, sending: 0, sent: 0, failed: 0, skipped: 0 } }))
  await flushPromises()
  return { w, src, client }
}

beforeEach(() => {
  localStorage.clear()
  document.body.innerHTML = ''
  process.env.TZ = 'Europe/Istanbul'
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date('2026-12-14T09:00:00Z'))
})
afterEach(() => {
  vi.useRealTimers()
  if (originalTZ === undefined) delete process.env.TZ
  else process.env.TZ = originalTZ
})

describe('a scheduled campaign', () => {
  it('says when it will be sent, in local time with the zone, and that nothing goes before then', async () => {
    const { w } = await setup()
    const box = w.get('[data-test=scheduled]').text()
    expect(box).toMatch(/Nothing is sent before then/)
    expect(box).toContain('14:30')
    expect(box).toContain('Europe/Istanbul')
    expect(box).toContain('UTC+03:00')
    expect(box).toContain('2026-12-14 11:30 UTC')
    expect(box).toMatch(/nothing is sent before then/i)
    expect(w.get('[data-test=sms-queued]').text()).toBe('40')
    expect(w.find('[data-test=cancel]').exists()).toBe(true)
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('after the send time has passed but before the first message, it is waiting, not scheduled', async () => {
    vi.setSystemTime(new Date('2026-12-14T11:31:00Z'))
    const { w } = await setup()
    expect(w.find('[data-test=scheduled]').exists()).toBe(false)
    expect(w.get('[data-test=waiting]').text()).toMatch(/waiting to start/i)
    expect(w.find('[data-test=cancel]').exists()).toBe(true)
    w.unmount()
  })

  it('an approval without a send time shows no schedule and no Cancel button', async () => {
    const { w } = await setup(scheduled({ send_at: null }))
    expect(w.find('[data-test=scheduled]').exists()).toBe(false)
    expect(w.find('[data-test=cancel]').exists()).toBe(false)
    w.unmount()
  })

  it('Cancel asks first, and Keep it goes back without a request', async () => {
    const { w, client } = await setup()
    await w.get('[data-test=cancel]').trigger('click')
    const confirm = w.get('[data-test=cancel-confirm]')
    expect(confirm.text()).toMatch(/100 messages will not be sent/i)
    expect(document.activeElement).toBe(w.get('[data-test=cancel-keep]').element)
    await expectNoA11yViolations(w.element)
    await w.get('[data-test=cancel-keep]').trigger('click')
    expect(w.find('[data-test=cancel-confirm]').exists()).toBe(false)
    expect(document.activeElement).toBe(w.get('[data-test=cancel]').element)
    expect(client.cancel).not.toHaveBeenCalled()
    w.unmount()
  })

  it('confirming cancels once (a double click sends one request) and shows the cancelled state', async () => {
    const cancelled = makeCampaign({ ...scheduled(), status: 'cancelled', cancelled_at: '2026-12-14T09:00:00Z' })
    let release: (c: typeof cancelled) => void = () => {}
    const cancel = vi.fn(() => new Promise<typeof cancelled>((r) => (release = r)))
    const { w, src } = await setup(scheduled(), { cancel })
    await w.get('[data-test=cancel]').trigger('click')
    const yes = w.get('[data-test=cancel-yes]')
    await yes.trigger('click')
    await yes.trigger('click')
    expect(cancel).toHaveBeenCalledTimes(1)
    expect(cancel).toHaveBeenCalledWith(cancelled.id)
    expect(w.get('[data-test=cancel-yes]').attributes('disabled')).toBeDefined()
    release(cancelled)
    await flushPromises()
    expect(w.get('[data-test=status]').text()).toMatch(/cancelled/i)
    expect(w.get('[data-test=cancelled-note]').text()).toMatch(/nothing was sent/i)
    expect(w.find('[data-test=cancel]').exists()).toBe(false)
    expect(w.find('[data-test=scheduled]').exists()).toBe(false)
    src.emit('status', snapshot({ status: 'cancelled', total: 100, sms: { queued: 0, sending: 0, sent: 0, failed: 0, skipped: 40 }, email: { queued: 0, sending: 0, sent: 0, failed: 0, skipped: 60 } }))
    await flushPromises()
    expect(src.closed).toBe(true) // a cancelled campaign is terminal: no reconnect loop
    expect(w.get('[data-test=sms-skipped]').text()).toBe('40')
    expect(document.activeElement).toBe(w.get('[data-test=status-line]').element)
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('the store itself ignores a second cancel while one is in flight (not only the disabled button)', async () => {
    const cancelled = makeCampaign({ ...scheduled(), status: 'cancelled' })
    let release: (c: typeof cancelled) => void = () => {}
    const cancel = vi.fn(() => new Promise<typeof cancelled>((r) => (release = r)))
    const { w } = await setup(scheduled(), { cancel })
    const store = useCampaignStore()
    const first = store.cancel()
    const second = await store.cancel()
    expect(second).toBe(false)
    expect(cancel).toHaveBeenCalledTimes(1)
    release(cancelled)
    expect(await first).toBe(true)
    w.unmount()
  })

  it('409 cancel_too_late says so, re-reads the campaign and removes the button', async () => {
    const sending = makeCampaign({ ...scheduled(), status: 'sending' })
    const getCampaign = vi.fn().mockResolvedValueOnce(scheduled()).mockResolvedValue(sending)
    const cancel = vi.fn().mockRejectedValue(new ApiError(409, 'cancel_too_late'))
    const { w } = await setup(scheduled(), { getCampaign, cancel })
    await w.get('[data-test=cancel]').trigger('click')
    await w.get('[data-test=cancel-yes]').trigger('click')
    await flushPromises()
    expect(w.get('[data-test=cancel-error]').text()).toMatch(/sending has already started/i)
    expect(w.get('[data-test=cancel-error]').attributes('role')).toBe('alert')
    expect(w.find('[data-test=cancel]').exists()).toBe(false)
    expect(getCampaign).toHaveBeenCalledTimes(2)
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('a network failure keeps the campaign scheduled and lets the user try again', async () => {
    const cancel = vi.fn().mockRejectedValueOnce(new ApiError(0, 'network'))
    const { w } = await setup(scheduled(), { cancel })
    await w.get('[data-test=cancel]').trigger('click')
    await w.get('[data-test=cancel-yes]').trigger('click')
    await flushPromises()
    expect(w.get('[data-test=cancel-error]').text()).toMatch(/could not reach the server/i)
    expect(w.find('[data-test=scheduled]').exists()).toBe(true)
    expect(w.find('[data-test=cancel]').exists()).toBe(true)
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('a campaign cancelled from another tab shows as cancelled without any click', async () => {
    const { w, src } = await setup()
    src.emit('status', snapshot({ status: 'cancelled', total: 100, sms: { queued: 0, sending: 0, sent: 0, failed: 0, skipped: 40 }, email: { queued: 0, sending: 0, sent: 0, failed: 0, skipped: 60 } }))
    await flushPromises()
    expect(w.get('[data-test=status]').text()).toMatch(/cancelled/i)
    expect(w.find('[data-test=cancel]').exists()).toBe(false)
    expect(w.find('[data-test=cancelled-note]').exists()).toBe(true)
    expect(w.find('[data-test=notices]').exists()).toBe(false) // a cancel is not "every recipient was skipped"
    w.unmount()
  })
})

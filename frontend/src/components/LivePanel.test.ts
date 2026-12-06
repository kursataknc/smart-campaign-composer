import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/errors'
import { setClient, useCampaignStore } from '../stores/campaign'
import { useAnnounceStore } from '../stores/announce'
import { setEventSourceFactory } from '../stores/live'
import { expectNoA11yViolations } from '../test/axe'
import { FakeEventSource, fakeClient, makeCampaign, makeContent, snapshot } from '../test/fakes'
import LivePanel from './LivePanel.vue'

const approved = (over = {}) =>
  makeCampaign({
    status: 'approved',
    content: makeContent(),
    approval: { approved_at: '2026-12-02T10:00:00Z', audience: { sms: 40, email: 60, total: 100 }, queued: { sms: 40, email: 60, total: 100 }, skipped_over_limit: 0, warnings: [], ...over },
  })

async function setup(campaign = approved()) {
  FakeEventSource.reset()
  setActivePinia(createPinia())
  const client = fakeClient({ getCampaign: vi.fn(async () => campaign) as never })
  setClient(client)
  setEventSourceFactory((u) => new FakeEventSource(u) as never)
  await useCampaignStore().restore(campaign.id)
  const w = mount(LivePanel, { attachTo: document.body })
  const src = FakeEventSource.instances[0]!
  return { w, src, client }
}

beforeEach(() => {
  localStorage.clear()
  document.body.innerHTML = ''
})

describe('LivePanel', () => {
  it('shows a connecting state before the first snapshot', async () => {
    const { w } = await setup()
    expect(w.get('[data-test=connection]').text()).toMatch(/connecting/i)
    expect(w.get('[role=progressbar]').attributes('aria-valuenow')).toBe('0')
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('before the first snapshot the total counts messages (sms + email), not people (review M5)', async () => {
    const { w } = await setup(approved({ audience: { sms: 60, email: 70, total: 100 }, queued: { sms: 60, email: 70, total: 100 } }))
    expect(w.get('[data-test=progress-text]').text()).toMatch(/0 of 130 messages/)
    expect(w.get('[role=progressbar]').attributes('aria-valuemax')).toBe('130')
    w.unmount()
  })

  it('updates the per-channel counts and the progress bar from snapshots', async () => {
    const { w, src } = await setup()
    src.emit('status', snapshot())
    await flushPromises()
    expect(w.get('[data-test=sms-queued]').text()).toBe('30')
    expect(w.get('[data-test=sms-sent]').text()).toBe('10')
    expect(w.get('[data-test=email-sent]').text()).toBe('20')
    expect(w.get('[data-test=status]').text()).toMatch(/sending/i)
    const bar = w.get('[role=progressbar]')
    expect(bar.attributes('aria-valuemax')).toBe('100')
    expect(bar.attributes('aria-valuenow')).toBe('30') // sent + failed + skipped
    src.emit('status', snapshot({ sms: { queued: 0, sending: 0, sent: 38, failed: 2, skipped: 0 }, email: { queued: 0, sending: 0, sent: 55, failed: 0, skipped: 5 } }))
    await flushPromises()
    expect(bar.attributes('aria-valuenow')).toBe('100')
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('says "failed" in words, not only in colour', async () => {
    const { w, src } = await setup()
    src.emit('status', snapshot({ sms: { queued: 0, sending: 0, sent: 8, failed: 2, skipped: 0 } }))
    await flushPromises()
    expect(w.get('[data-test=failed-note]').text()).toMatch(/2 messages could not be sent/i)
    w.unmount()
  })

  it('handles a first event that is already completed and closes the source', async () => {
    const { w, src } = await setup()
    src.emit('status', snapshot({ status: 'completed', sms: { queued: 0, sending: 0, sent: 40, failed: 0, skipped: 0 }, email: { queued: 0, sending: 0, sent: 60, failed: 0, skipped: 0 } }))
    await flushPromises()
    expect(w.get('[data-test=status]').text()).toMatch(/completed/i)
    expect(w.get('[data-test=sms-sent]').text()).toBe('40')
    expect(w.get('[role=progressbar]').attributes('aria-valuenow')).toBe('100')
    expect(w.find('[data-test=connection]').exists()).toBe(false)
    expect(src.closed).toBe(true)
    expect(FakeEventSource.instances).toHaveLength(1)
    w.unmount()
  })

  it('shows reconnecting, then recovers', async () => {
    const { w, src } = await setup()
    src.emit('status', snapshot())
    src.fail(0)
    await flushPromises()
    expect(w.get('[data-test=connection]').text()).toMatch(/reconnecting/i)
    expect(w.get('[data-test=sms-sent]').text()).toBe('10') // last counts stay
    src.emit('status', snapshot())
    await flushPromises()
    expect(w.find('[data-test=connection]').exists()).toBe(false)
    w.unmount()
  })

  it('shows connection lost with a Retry that opens a new stream', async () => {
    const { w, src } = await setup()
    src.fail(2)
    await vi.waitFor(() => expect(w.find('[data-test=lost]').exists()).toBe(true))
    expect(w.get('[data-test=lost]').text()).toMatch(/connection lost/i)
    await w.get('[data-test=live-retry]').trigger('click')
    expect(FakeEventSource.instances).toHaveLength(2)
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('shows campaign not found when the server says so', async () => {
    const { w, src, client } = await setup()
    client.getCampaign.mockRejectedValueOnce(new ApiError(404, 'not_found'))
    src.fail(2)
    await vi.waitFor(() => expect(w.find('[data-test=live-notfound]').exists()).toBe(true))
    w.unmount()
  })

  it('explains all_recipients_skipped and shows the approval notices', async () => {
    const { w, src } = await setup(approved({ skipped_over_limit: 3, warnings: ['audience_changed'] }))
    src.emit('status', snapshot({ status: 'completed', total: 5, sms: { queued: 0, sending: 0, sent: 0, failed: 0, skipped: 2 }, email: { queued: 0, sending: 0, sent: 0, failed: 0, skipped: 3 }, warnings: ['all_recipients_skipped'] }))
    await flushPromises()
    const notices = w.get('[data-test=notices]').text()
    expect(notices).toMatch(/every recipient was skipped/i)
    expect(notices).toMatch(/3 recipients/)
    expect(notices).toMatch(/audience changed/i)
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('closes the source when unmounted', async () => {
    const { w, src } = await setup()
    w.unmount()
    expect(src.closed).toBe(true)
  })

  it('announces a status change once, not every counter tick', async () => {
    const { w, src } = await setup()
    const announce = useAnnounceStore()
    src.emit('status', snapshot())
    await flushPromises()
    const first = announce.message
    expect(first).toMatch(/sending/i)
    src.emit('status', snapshot({ sms: { queued: 29, sending: 0, sent: 11, failed: 0, skipped: 0 } }))
    await flushPromises()
    expect(announce.message).toBe(first)
    src.emit('status', snapshot({ status: 'completed', sms: { queued: 0, sending: 0, sent: 40, failed: 0, skipped: 0 }, email: { queued: 0, sending: 0, sent: 60, failed: 0, skipped: 0 } }))
    await flushPromises()
    expect(announce.message).toMatch(/completed.*100 of 100/i)
    w.unmount()
  })

  it('disables the bar animation for reduced motion', () => {
    const css = readFileSync(resolve(import.meta.dirname, '../styles/base.css'), 'utf8')
    expect(css).toMatch(/prefers-reduced-motion: no-preference[^}]*\.bar/s)
  })
})

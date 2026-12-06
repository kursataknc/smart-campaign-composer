import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/errors'
import type { FailedMessage } from '../api/types'
import { setClient, useCampaignStore } from '../stores/campaign'
import { setEventSourceFactory, useLiveStore } from '../stores/live'
import { expectNoA11yViolations } from '../test/axe'
import { FakeEventSource, fakeClient, makeCampaign, makeContent, snapshot } from '../test/fakes'
import LivePanel from './LivePanel.vue'

const z = { queued: 0, sending: 0, sent: 0, failed: 0, skipped: 0 }
const done = snapshot({ status: 'completed', total: 3, sms: { ...z, sent: 1, failed: 2 }, email: z })
const campaign = (status: 'completed' | 'sending' = 'completed', id?: string) =>
  makeCampaign({
    ...(id ? { id } : {}),
    status,
    content: makeContent(),
    approval: { approved_at: '2026-12-02T10:00:00Z', audience: { sms: 3, email: 0, total: 3 }, queued: { sms: 3, email: 0, total: 3 }, skipped_over_limit: 0, warnings: [] },
  })
const row = (over: Partial<FailedMessage> = {}): FailedMessage => ({ id: 1, user_id: 42, channel: 'sms', tries: 5, outcome: 'permanent', http_status: 422, ambiguous: false, ...over })
const page = (messages: FailedMessage[], over = {}) => ({ total: messages.length, ambiguous: messages.filter((m) => m.ambiguous).length, messages, next_after: null, ...over })

async function setup(over: Parameters<typeof fakeClient>[0] = {}) {
  FakeEventSource.reset()
  setActivePinia(createPinia())
  const client = fakeClient({
    getCampaign: vi.fn(async () => campaign()) as never,
    failedMessages: vi.fn(async () => page([row()])) as never,
    retryFailed: vi.fn(async () => ({ requeued: 2, campaign: campaign('sending') })) as never,
    ...over,
  })
  setClient(client)
  setEventSourceFactory((u) => new FakeEventSource(u) as never)
  await useCampaignStore().restore(campaign().id)
  const w = mount(LivePanel, { attachTo: document.body })
  const src = FakeEventSource.instances[0]!
  src.emit('status', done)
  await flushPromises()
  return { w, client, src }
}

beforeEach(() => {
  localStorage.clear()
  document.body.innerHTML = ''
})

describe('failed messages', () => {
  it('lists each failed message with a plain sentence, and no ambiguity warning without cause', async () => {
    const { w, client } = await setup({ failedMessages: vi.fn(async () => page([row(), row({ id: 2, user_id: 43, outcome: 'invalid_message', http_status: null }), row({ id: 3, outcome: 'brand_new_code' })])) as never })
    expect(client.failedMessages).toHaveBeenCalledWith(campaign().id, undefined)
    const rows = w.findAll('[data-test=failed-row]').map((r) => r.text())
    expect(rows[0]).toMatch(/SMS.*42.*Rejected by the provider.*422.*5/)
    expect(rows[1]).toMatch(/recipient or the message is not valid/)
    expect(rows[2]).toMatch(/The send failed/)
    expect(rows[2]).not.toContain('brand_new_code')
    expect(w.find('[data-test=ambiguous]').exists()).toBe(false)
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('warns when some may already have been delivered', async () => {
    const { w } = await setup({ failedMessages: vi.fn(async () => page([row({ ambiguous: true, outcome: 'timeout_ambiguous' })])) as never })
    expect(w.get('[data-test=ambiguous]').text()).toMatch(/1 .*may already have been delivered/)
    w.unmount()
  })

  it('loads further pages', async () => {
    const failedMessages = vi.fn(async (_id: string, after?: number) => (after ? page([row({ id: 9, user_id: 99 })], { total: 2 }) : page([row()], { total: 2, next_after: 1 })))
    const { w } = await setup({ failedMessages: failedMessages as never })
    await w.get('[data-test=failed-more]').trigger('click')
    await flushPromises()
    expect(failedMessages).toHaveBeenLastCalledWith(campaign().id, 1)
    expect(w.findAll('[data-test=failed-row]')).toHaveLength(2)
    expect(w.find('[data-test=failed-more]').exists()).toBe(false)
    w.unmount()
  })

  it('keeps the resend button when the list cannot be read', async () => {
    const { w } = await setup({ failedMessages: vi.fn(async () => Promise.reject(new ApiError(500, 'internal'))) as never })
    expect(w.find('[data-test=failed-error]').exists()).toBe(true)
    expect(w.find('[data-test=resend]').exists()).toBe(true)
    w.unmount()
  })
})

describe('resend', () => {
  it('is offered only for a completed campaign with failures', async () => {
    const { w } = await setup()
    expect(w.find('[data-test=resend]').exists()).toBe(true)
    useLiveStore().retry() // the first source is closed after "completed"
    FakeEventSource.instances.at(-1)!.emit('status', snapshot({ status: 'sending', sms: { ...z, failed: 2 } }))
    await flushPromises()
    expect(w.find('[data-test=resend]').exists()).toBe(false)
    w.unmount()
  })

  it('is not offered when nothing failed', async () => {
    FakeEventSource.reset()
    const { w } = await setup()
    w.unmount()
    const w2 = mount(LivePanel, { attachTo: document.body })
    FakeEventSource.instances.at(-1)!.emit('status', snapshot({ status: 'completed', sms: { ...z, sent: 3 }, email: z }))
    await flushPromises()
    expect(w2.find('[data-test=resend]').exists()).toBe(false)
    w2.unmount()
  })

  it('reconnects after a resend and follows the campaign back to completed', async () => {
    const { w, client, src } = await setup()
    expect(src.closed).toBe(true)
    await w.get('[data-test=resend]').trigger('click')
    await flushPromises()
    expect(client.retryFailed).toHaveBeenCalledWith(campaign().id)
    expect(FakeEventSource.instances).toHaveLength(2)
    const next = FakeEventSource.instances[1]!
    expect(next.url).toBe(src.url)
    // before the first new snapshot the old "completed" is gone
    expect(w.get('[data-test=status]').text()).toBe('Sending')
    expect(w.find('[data-test=resend]').exists()).toBe(false)
    expect(document.activeElement).toBe(w.get('[data-test=status-line]').element)

    next.emit('status', snapshot({ status: 'sending', total: 3, sms: { ...z, sent: 1, queued: 2 }, email: z }))
    await flushPromises()
    expect(w.get('[data-test=sms-queued]').text()).toBe('2')
    next.emit('status', snapshot({ status: 'completed', total: 3, sms: { ...z, sent: 3 }, email: z }))
    await flushPromises()
    expect(w.get('[data-test=status]').text()).toBe('Completed')
    expect(w.get('[data-test=sms-sent]').text()).toBe('3')
    expect(next.closed).toBe(true)
    w.unmount()
  })

  it('sends one request for a double click', async () => {
    const { w, client } = await setup()
    const b = w.get('[data-test=resend]')
    void b.trigger('click')
    void b.trigger('click')
    await flushPromises()
    expect(client.retryFailed).toHaveBeenCalledTimes(1)
    w.unmount()
  })

  it('guards a second call in the store itself', async () => {
    const { w, client } = await setup()
    const store = useCampaignStore()
    await Promise.all([store.resendFailed(), store.resendFailed()])
    expect(client.retryFailed).toHaveBeenCalledTimes(1)
    w.unmount()
  })

  it('shows why a resend failed and stays', async () => {
    const { w } = await setup({ retryFailed: vi.fn(async () => Promise.reject(new ApiError(500, 'internal'))) as never })
    await w.get('[data-test=resend]').trigger('click')
    await flushPromises()
    expect(w.get('[data-test=resend-error]').text()).toMatch(/server/i)
    expect(w.get('[data-test=resend]').attributes('disabled')).toBeUndefined()
    expect(FakeEventSource.instances).toHaveLength(1)
    w.unmount()
  })

  it('re-reads the campaign and reconnects when it was already resent elsewhere', async () => {
    const getCampaign = vi.fn(async () => campaign()).mockResolvedValueOnce(campaign()).mockResolvedValueOnce(campaign('sending'))
    const { w } = await setup({ getCampaign: getCampaign as never, retryFailed: vi.fn(async () => Promise.reject(new ApiError(409, 'invalid_state'))) as never })
    await w.get('[data-test=resend]').trigger('click')
    await flushPromises()
    expect(getCampaign).toHaveBeenCalledTimes(2)
    expect(FakeEventSource.instances).toHaveLength(2)
    expect(w.get('[data-test=status]').text()).toBe('Sending')
    w.unmount()
  })

  it('drops the answer for a campaign the user left', async () => {
    let release!: (v: unknown) => void
    const retryFailed = vi.fn(() => new Promise((r) => (release = r)))
    const other = '22222222-2222-4222-8222-222222222222'
    const getCampaign = vi.fn(async (id: string) => campaign('completed', id))
    const { w } = await setup({ retryFailed: retryFailed as never, getCampaign: getCampaign as never })
    const store = useCampaignStore()
    const answer = store.resendFailed()
    await store.restore(other)
    release({ requeued: 2, campaign: campaign('sending') })
    expect(await answer).toBe(false)
    expect(store.campaign?.id).toBe(other)
    expect(store.resending).toBe(false)
    w.unmount()
  })
})

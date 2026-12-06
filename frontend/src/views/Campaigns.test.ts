import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import { ApiError } from '../api/errors'
import App from '../App.vue'
import { routes } from '../router'
import { setClient } from '../stores/campaign'
import { expectNoA11yViolations } from '../test/axe'
import { fakeClient, makeListItem } from '../test/fakes'

async function boot(path = '/campaigns') {
  const pinia = createPinia()
  setActivePinia(pinia)
  const router = createRouter({ history: createMemoryHistory(), routes })
  router.push(path)
  await router.isReady()
  const w = mount(App, { global: { plugins: [pinia, router] }, attachTo: document.body })
  await flushPromises()
  return { w, router }
}

beforeEach(() => {
  localStorage.clear()
  document.body.innerHTML = ''
})

describe('campaign list: scheduled sending', () => {
  it('shows when a scheduled campaign will start, in local time with the offset', async () => {
    const original = process.env.TZ
    process.env.TZ = 'Europe/Istanbul'
    try {
      setClient(fakeClient({ listCampaigns: vi.fn(async () => ({ campaigns: [makeListItem({ id: 's1', status: 'approved', send_at: '2026-12-14T11:30:00Z' }), makeListItem({ id: 's2', status: 'cancelled' })], next_before: null })) as never }))
      const { w } = await boot()
      const [first, second] = w.findAll('[data-test=campaign-row]')
      expect(first!.text()).toMatch(/Scheduled for .*14:30.*UTC\+03:00/)
      expect(second!.text()).toMatch(/Cancelled/)
      expect(second!.text()).not.toMatch(/Scheduled for/)
      await expectNoA11yViolations(w.element)
      w.unmount()
    } finally {
      if (original === undefined) delete process.env.TZ
      else process.env.TZ = original
    }
  })
})

describe('campaign list', () => {
  it('is linked from the header and lists campaigns with links and counts', async () => {
    setClient(fakeClient({ listCampaigns: vi.fn(async () => ({ campaigns: [makeListItem({ id: 'a1', brief: 'First', messages: { total: 5, sent: 3, failed: 2, skipped: 0 } })], next_before: null })) as never }))
    const { w } = await boot()
    expect(w.get('header [data-test=nav-campaigns]').attributes('href')).toBe('/campaigns')
    const row = w.get('[data-test=campaign-row]')
    expect(row.get('a').attributes('href')).toBe('/c/a1')
    expect(row.text()).toMatch(/First/)
    expect(row.text()).toMatch(/Completed/)
    expect(row.text()).toMatch(/3 sent, 2 failed, 0 skipped of 5/)
    expect(w.find('[data-test=more]').exists()).toBe(false)
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('shows a hostile brief as text', async () => {
    const brief = '<img src=x onerror=alert(1)>'
    setClient(fakeClient({ listCampaigns: vi.fn(async () => ({ campaigns: [makeListItem({ brief })], next_before: null })) as never }))
    const { w } = await boot()
    expect(w.find('main img').exists()).toBe(false)
    expect(w.get('[data-test=campaign-row]').text()).toContain(brief)
    w.unmount()
  })

  it('appends the next page, once per click burst', async () => {
    const listCampaigns = vi.fn(async (before?: string) => (before ? { campaigns: [makeListItem({ id: 'b2', brief: 'Older' })], next_before: null } : { campaigns: [makeListItem({ id: 'a1', brief: 'Newer' })], next_before: 'a1' }))
    setClient(fakeClient({ listCampaigns: listCampaigns as never }))
    const { w } = await boot()
    const more = w.get('[data-test=more]')
    void more.trigger('click')
    void more.trigger('click')
    await flushPromises()
    expect(listCampaigns).toHaveBeenCalledTimes(2)
    expect(listCampaigns).toHaveBeenLastCalledWith('a1')
    expect(w.findAll('[data-test=campaign-row]').map((r) => r.get('a').attributes('href'))).toEqual(['/c/a1', '/c/b2'])
    expect(w.find('[data-test=more]').exists()).toBe(false)
    w.unmount()
  })

  it('says when there is nothing yet', async () => {
    setClient(fakeClient())
    const { w } = await boot()
    expect(w.get('[data-test=empty]').text()).toMatch(/no campaigns/i)
    w.unmount()
  })

  it('shows an error with a Retry that works', async () => {
    const listCampaigns = vi.fn(async () => ({ campaigns: [makeListItem()], next_before: null })).mockRejectedValueOnce(new ApiError(500, 'internal'))
    setClient(fakeClient({ listCampaigns: listCampaigns as never }))
    const { w } = await boot()
    expect(w.get('[role=alert]').text()).toMatch(/server/i)
    await w.get('[data-test=list-retry]').trigger('click')
    await flushPromises()
    expect(w.findAll('[data-test=campaign-row]')).toHaveLength(1)
    expect(w.find('[role=alert]').exists()).toBe(false)
    w.unmount()
  })
})

import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import { ApiError } from '../api/errors'
import App from '../App.vue'
import { routes } from '../router'
import { useAnnounceStore } from '../stores/announce'
import { setClient } from '../stores/campaign'
import { expectNoA11yViolations } from '../test/axe'
import { setEventSourceFactory } from '../stores/live'
import { FakeEventSource, channel, fakeClient, makeCampaign, makeContent, snapshot } from '../test/fakes'

async function boot(path: string) {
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

describe('app shell', () => {
  it('has a banner, a main landmark, a skip link and one polite live region', async () => {
    setClient(fakeClient())
    const { w } = await boot('/')
    expect(w.find('header').exists()).toBe(true)
    expect(w.find('main#main').exists()).toBe(true)
    expect(w.get('a.skip-link').attributes('href')).toBe('#main')
    const live = w.findAll('[role=status][aria-live=polite]')
    expect(live).toHaveLength(1)
    expect(w.get('h1').text()).toMatch(/Smart Campaign Composer/)
    await expectNoA11yViolations(w.element)
    w.unmount()
  })
})

describe('home', () => {
  it('shows the brief form, and no mode badge before a campaign exists', async () => {
    setClient(fakeClient())
    const { w } = await boot('/')
    expect(w.find('textarea').exists()).toBe(true)
    expect(w.find('[data-test=mode]').exists()).toBe(false)
    expect(w.find('[data-test=continue]').exists()).toBe(false)
    w.unmount()
  })

  it('offers the last campaign when one is remembered', async () => {
    localStorage.setItem('composer.lastCampaignId', 'abc-123')
    setClient(fakeClient())
    const { w } = await boot('/')
    const link = w.get('[data-test=continue]')
    expect(link.attributes('href')).toBe('/c/abc-123')
    w.unmount()
  })

  it('creating a campaign navigates to its URL and remembers it', async () => {
    setClient(fakeClient())
    const { w, router } = await boot('/')
    await w.get('textarea').setValue('hello')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe(`/c/${makeCampaign().id}`)
    expect(localStorage.getItem('composer.lastCampaignId')).toBe(makeCampaign().id)
    // the campaign created a moment ago is not fetched a second time
    expect(document.activeElement?.tagName).toBe('H2')
    expect(document.activeElement?.textContent).toMatch(/Audience/)
    expect(useAnnounceStore().message).toMatch(/audience ready: 100 recipients/i)
    expect(w.find('[data-test=total]').exists()).toBe(true)
    w.unmount()
  })
})

describe('campaign view', () => {
  it('shows the brief as step 1 and renders markup in it as inert text', async () => {
    const evil = '<img src=x onerror=alert(1)><script>alert(2)</script>'
    setClient(fakeClient({ getCampaign: vi.fn(async () => makeCampaign({ brief: evil })) as never }))
    const { w } = await boot('/c/xyz')
    const card = w.get('[data-test=brief-card]')
    expect(card.get('h2').text()).toContain('Brief')
    expect(card.get('[data-test=brief]').text()).toBe(evil)
    expect(w.find('img').exists()).toBe(false)
    expect(w.find('script').exists()).toBe(false)
    w.unmount()
  })

  it('shows a loading state, then the audience, and the mode badge in the header', async () => {
    let release: (c: ReturnType<typeof makeCampaign>) => void = () => undefined
    setClient(fakeClient({ getCampaign: vi.fn(() => new Promise((r) => (release = r as never))) as never }))
    const { w } = await boot('/c/xyz')
    expect(w.get('[data-test=loading]').text()).toMatch(/loading/i)
    expect(w.get('main').attributes('aria-busy')).toBe('true')
    release(makeCampaign({ model: 'demo' }))
    await flushPromises()
    expect(w.find('[data-test=loading]').exists()).toBe(false)
    expect(w.get('[data-test=total]').text()).toBe('100')
    expect(w.get('header [data-test=mode]').text()).toContain('Demo mode')
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('shows not found, clears the remembered id and links to a new campaign', async () => {
    localStorage.setItem('composer.lastCampaignId', 'nope')
    setClient(fakeClient({ getCampaign: vi.fn(async () => Promise.reject(new ApiError(404, 'not_found'))) as never }))
    const { w } = await boot('/c/nope')
    expect(w.get('[data-test=notfound]').text()).toMatch(/not found/i)
    expect(w.get('[data-test=notfound] a').attributes('href')).toBe('/')
    expect(localStorage.getItem('composer.lastCampaignId')).toBeNull()
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('shows a failure with a Retry that loads the campaign', async () => {
    const client = fakeClient({ getCampaign: vi.fn(async () => Promise.reject(new ApiError(0, 'network'))) as never })
    setClient(client)
    const { w } = await boot('/c/xyz')
    const alert = w.get('[role=alert]')
    expect(alert.text()).toMatch(/could not reach the server/i)
    client.getCampaign.mockResolvedValueOnce(makeCampaign())
    await w.get('[data-test=retry]').trigger('click')
    await flushPromises()
    expect(w.find('[role=alert]').exists()).toBe(false)
    expect(w.find('[data-test=total]').exists()).toBe(true)
    w.unmount()
  })

  it('loads another campaign when the id in the URL changes', async () => {
    const client = fakeClient({ getCampaign: vi.fn(async (id: string) => makeCampaign({ id, brief: `brief of ${id}` })) as never })
    setClient(client)
    const { w, router } = await boot('/c/one')
    expect(w.text()).toContain('brief of one')
    await router.push('/c/two')
    await flushPromises()
    expect(w.text()).toContain('brief of two')
    w.unmount()
  })
})

const approvedCampaign = (status: 'approved' | 'completed' = 'approved') =>
  makeCampaign({
    status,
    content: makeContent(),
    approval: { approved_at: '2026-12-02T10:00:00Z', audience: { sms: 40, email: 60, total: 100 }, queued: { sms: 40, email: 60, total: 100 }, skipped_over_limit: 0, warnings: [] },
  })

describe('page refresh on an approved campaign', () => {
  beforeEach(() => {
    FakeEventSource.reset()
    setEventSourceFactory((u) => new FakeEventSource(u) as never)
  })

  it('shows the delivery panel and opens exactly one stream', async () => {
    setClient(fakeClient({ getCampaign: vi.fn(async () => approvedCampaign()) as never }))
    const { w } = await boot('/c/xyz')
    expect(w.find('[data-test=status]').exists()).toBe(true)
    expect(FakeEventSource.instances).toHaveLength(1)
    expect(FakeEventSource.instances[0]!.url).toBe(`/api/campaigns/${makeCampaign().id}/events`)
    w.unmount()
  })

  it('a first event that is already completed renders the final counts and closes the stream', async () => {
    // A small campaign finishes in seconds: after a refresh the very first
    // snapshot can be `completed`, and the server hangs up right after it.
    setClient(fakeClient({ getCampaign: vi.fn(async () => approvedCampaign('completed')) as never }))
    const { w } = await boot('/c/xyz')
    const src = FakeEventSource.instances[0]!
    src.emit('status', snapshot({ status: 'completed', sms: { queued: 0, sending: 0, sent: 38, failed: 2, skipped: 0 }, email: { queued: 0, sending: 0, sent: 60, failed: 0, skipped: 0 } }))
    await flushPromises()
    expect(w.get('[data-test=status]').text()).toBe('Completed')
    expect(w.get('[data-test=sms-sent]').text()).toBe('38')
    expect(w.get('[data-test=sms-failed]').text()).toBe('2')
    expect(w.get('[role=progressbar]').attributes('aria-valuenow')).toBe('100')
    expect(w.find('[data-test=connection]').exists()).toBe(false)
    expect(w.find('[data-test=lost]').exists()).toBe(false)
    expect(src.closed).toBe(true)
    // the server's hang-up must not make the page reconnect
    src.fail(2)
    await flushPromises()
    expect(FakeEventSource.instances).toHaveLength(1)
    expect(w.get('[data-test=status]').text()).toBe('Completed')
    w.unmount()
  })
})

describe('whole flow in one page', () => {
  it('create, generate, approve and reach the live panel', async () => {
    FakeEventSource.reset()
    setEventSourceFactory((u) => new FakeEventSource(u) as never)
    const gate = channel()
    const client = fakeClient({
      streamContent: vi.fn(() => gate.iter) as never,
      approve: vi.fn(async () => approvedCampaign()) as never,
    })
    setClient(client)
    const { w } = await boot('/')
    await w.get('textarea').setValue('hello')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(w.find('[data-test=status]').exists()).toBe(false)
    await w.get('[data-test=generate]').trigger('click')
    gate.push({ kind: 'final', content: makeContent({ revision: 4 }), repaired: false })
    await flushPromises()
    await w.get('[data-test=approve]').trigger('click')
    await flushPromises()
    expect(client.approve).toHaveBeenCalledWith(makeCampaign().id, 4)
    expect(w.get('[data-test=status]').text()).toMatch(/approved/i)
    expect(FakeEventSource.instances).toHaveLength(1)
    expect(document.activeElement?.tagName).toBe('H2') // focus moved to the new step
    expect(document.activeElement?.textContent).toMatch(/Delivery/)
    w.unmount()
  })
})

import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/errors'
import { setClient } from '../stores/campaign'
import { expectNoA11yViolations } from '../test/axe'
import { fakeClient } from '../test/fakes'
import RepeatNotice from './RepeatNotice.vue'

const id = '11111111-1111-4111-8111-111111111111'
// The contacted tier defaults to the exact counts: a notice with no different text.
const notice = (over: Record<string, number> = {}) => {
  const n = { revision: 1, sms: 3, email: 2, total: 4, ...over }
  return { contacted_sms: n.sms, contacted_email: n.email, contacted_total: n.total, ...n }
}

beforeEach(() => {
  setActivePinia(createPinia())
  document.body.innerHTML = ''
})

describe('repeat notice', () => {
  it('says how many people already have this exact text, and that nothing is blocked', async () => {
    const client = fakeClient({ repeats: vi.fn(async () => notice()) as never })
    setClient(client)
    const w = mount(RepeatNotice, { props: { id, revision: 1 }, attachTo: document.body })
    await flushPromises()
    expect(client.repeats).toHaveBeenCalledWith(id, 1)
    const t = w.get('[data-test=repeat-notice]').text()
    expect(t).toMatch(/4 people/)
    expect(t).toMatch(/SMS: 3/)
    expect(t).toMatch(/email: 2/)
    expect(t).toMatch(/24 hours/)
    expect(t).toMatch(/Nothing is blocked/)
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('uses the singular for one person', async () => {
    setClient(fakeClient({ repeats: vi.fn(async () => notice({ sms: 1, email: 0, total: 1 })) as never }))
    const w = mount(RepeatNotice, { props: { id, revision: 1 } })
    await flushPromises()
    expect(w.get('[data-test=repeat-notice]').text()).toMatch(/1 person\b/)
  })

  it('shows nothing when nobody repeats', async () => {
    setClient(fakeClient({ repeats: vi.fn(async () => notice({ sms: 0, email: 0, total: 0 })) as never }))
    const w = mount(RepeatNotice, { props: { id, revision: 1 } })
    await flushPromises()
    expect(w.find('[data-test=repeat-notice]').exists()).toBe(false)
  })

  it('shows nothing, and breaks nothing, when the read fails', async () => {
    setClient(fakeClient({ repeats: vi.fn(async () => { throw new ApiError(500, 'internal', 'x') }) as never }))
    const w = mount(RepeatNotice, { props: { id, revision: 1 } })
    await flushPromises()
    expect(w.find('[data-test=repeat-notice]').exists()).toBe(false)
  })

  it('reads again for a new revision and drops the old notice before the new answer arrives', async () => {
    let release!: (n: ReturnType<typeof notice>) => void
    const pending = new Promise<ReturnType<typeof notice>>((r) => (release = r))
    const repeats = vi.fn((_id: string, rev: number) => (rev === 1 ? Promise.resolve(notice()) : pending))
    setClient(fakeClient({ repeats: repeats as never }))
    const w = mount(RepeatNotice, { props: { id, revision: 1 } })
    await flushPromises()
    expect(w.find('[data-test=repeat-notice]').exists()).toBe(true)
    await w.setProps({ revision: 2 })
    await flushPromises()
    expect(repeats).toHaveBeenCalledWith(id, 2)
    expect(w.find('[data-test=repeat-notice]').exists()).toBe(false) // the answer for revision 2 is still on its way
    release(notice({ revision: 2, sms: 1, email: 0, total: 1 }))
    await flushPromises()
    expect(w.get('[data-test=repeat-notice]').text()).toMatch(/1 person\b/)
  })

  it('ignores a slow answer for a revision that is no longer on screen', async () => {
    let release!: (n: ReturnType<typeof notice>) => void
    const slow = new Promise<ReturnType<typeof notice>>((r) => (release = r))
    const repeats = vi.fn((_id: string, rev: number) => (rev === 1 ? slow : Promise.resolve(notice({ revision: 2, sms: 0, email: 0, total: 0 }))))
    setClient(fakeClient({ repeats: repeats as never }))
    const w = mount(RepeatNotice, { props: { id, revision: 1 } })
    await w.setProps({ revision: 2 })
    await flushPromises()
    release(notice())
    await flushPromises()
    expect(w.find('[data-test=repeat-notice]').exists()).toBe(false)
  })

  it('has a live region from the start, so a screen reader hears the notice when it arrives', async () => {
    let release!: (n: ReturnType<typeof notice>) => void
    setClient(fakeClient({ repeats: vi.fn(() => new Promise<ReturnType<typeof notice>>((r) => (release = r))) as never }))
    const w = mount(RepeatNotice, { props: { id, revision: 1 } })
    expect(w.get('[data-test=repeat-region]').attributes('role')).toBe('status')
    release(notice())
    await flushPromises()
    expect(w.get('[data-test=repeat-region]').find('[data-test=repeat-notice]').exists()).toBe(true)
  })

  it('keeps the live region when the read fails or nobody repeats', async () => {
    setClient(fakeClient({ repeats: vi.fn(async () => { throw new ApiError(500, 'internal', 'x') }) as never }))
    const w = mount(RepeatNotice, { props: { id, revision: 1 } })
    await flushPromises()
    expect(w.get('[data-test=repeat-region]').attributes('role')).toBe('status')
  })

  it('says a failed attempt may have delivered it', async () => {
    setClient(fakeClient({ repeats: vi.fn(async () => notice()) as never }))
    const w = mount(RepeatNotice, { props: { id, revision: 1 } })
    await flushPromises()
    expect(w.get('[data-test=repeat-notice]').text()).toMatch(/may have delivered/)
  })

  it('adds a muted line for people who have a different message, without calling it exact', async () => {
    setClient(fakeClient({ repeats: vi.fn(async () => notice({ sms: 1, email: 0, total: 1, contacted_sms: 3, contacted_email: 2, contacted_total: 4 })) as never }))
    const w = mount(RepeatNotice, { props: { id, revision: 1 }, attachTo: document.body })
    await flushPromises()
    expect(w.get('[data-test=repeat-notice]').text()).toMatch(/1 person already got or will get this exact text/)
    const line = w.get('[data-test=repeat-contacted]').text()
    expect(line).toMatch(/4 people/)
    expect(line).toMatch(/SMS: 3/)
    expect(line).toMatch(/email: 2/)
    expect(line).toMatch(/different text/)
    expect(line).not.toMatch(/exact/)
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('shows only the muted line when nobody has this exact text', async () => {
    setClient(fakeClient({ repeats: vi.fn(async () => notice({ sms: 0, email: 0, total: 0, contacted_sms: 2, contacted_email: 0, contacted_total: 2 })) as never }))
    const w = mount(RepeatNotice, { props: { id, revision: 1 } })
    await flushPromises()
    expect(w.find('[data-test=repeat-notice]').exists()).toBe(false)
    expect(w.get('[data-test=repeat-contacted]').text()).toMatch(/2 people/)
  })

  it('does not repeat itself when the contacted people are the same as the exact ones', async () => {
    setClient(fakeClient({ repeats: vi.fn(async () => notice()) as never }))
    const w = mount(RepeatNotice, { props: { id, revision: 1 } })
    await flushPromises()
    expect(w.find('[data-test=repeat-contacted]').exists()).toBe(false)
  })
})

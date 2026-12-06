import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/errors'
import { setClient } from '../stores/campaign'
import { expectNoA11yViolations } from '../test/axe'
import { fakeClient } from '../test/fakes'
import RepeatNotice from './RepeatNotice.vue'

const id = '11111111-1111-4111-8111-111111111111'
const notice = (over = {}) => ({ revision: 1, sms: 3, email: 2, total: 4, ...over })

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
})

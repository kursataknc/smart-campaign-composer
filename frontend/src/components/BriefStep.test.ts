import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/errors'
import { expectNoA11yViolations } from '../test/axe'
import { fakeClient, makeCampaign } from '../test/fakes'
import { setClient } from '../stores/campaign'
import BriefStep from './BriefStep.vue'

beforeEach(() => {
  localStorage.clear()
  setActivePinia(createPinia())
})

const mountIt = () => mount(BriefStep, { attachTo: document.body })

describe('BriefStep', () => {
  it('starts empty: Create is disabled and nothing is shown as an error', async () => {
    const w = mountIt()
    expect(w.get('textarea').attributes('aria-label') ?? w.get('label').text()).toBeTruthy()
    expect(w.get('button[type=submit]').attributes('disabled')).toBeDefined()
    expect(w.find('[role=alert]').exists()).toBe(false)
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('the example button fills the sample brief and focuses the textarea', async () => {
    const w = mountIt()
    await w.get('[data-test=example]').trigger('click')
    const ta = w.get('textarea').element as HTMLTextAreaElement
    expect(ta.value).toMatch(/İstanbul/)
    expect(ta.value).toMatch(/%30/)
    expect(document.activeElement).toBe(ta)
    expect(w.get('button[type=submit]').attributes('disabled')).toBeUndefined()
    w.unmount()
  })

  it('explains a brief over 2000 characters in text and closes Create', async () => {
    const w = mountIt()
    await w.get('textarea').setValue('a'.repeat(2001))
    const msg = w.get('[data-test=brief-problem]')
    expect(msg.text()).toMatch(/2000/)
    expect(w.get('textarea').attributes('aria-describedby')).toContain(msg.attributes('id'))
    expect(w.get('textarea').attributes('aria-invalid')).toBe('true')
    expect(w.get('button[type=submit]').attributes('disabled')).toBeDefined()
    w.unmount()
  })

  it('counts the brief in code points: 2000 emoji are accepted', async () => {
    const w = mountIt()
    await w.get('textarea').setValue('😀'.repeat(2000))
    expect(w.find('[data-test=brief-problem]').exists()).toBe(false)
    expect(w.get('[data-test=brief-count]').text()).toContain('2000 / 2000')
    w.unmount()
  })

  it('explains control characters', async () => {
    const w = mountIt()
    await w.get('textarea').setValue('a\u0000b')
    expect(w.get('[data-test=brief-problem]').text()).toMatch(/control characters/i)
    w.unmount()
  })

  it('shows loading with Cancel while the draft is being built', async () => {
    let release: (c: ReturnType<typeof makeCampaign>) => void = () => undefined
    setClient(fakeClient({ createCampaign: vi.fn(() => new Promise((r) => (release = r as never))) as never }))
    const w = mountIt()
    await w.get('textarea').setValue('hello')
    await w.get('form').trigger('submit')
    expect(w.get('button[type=submit]').attributes('disabled')).toBeDefined()
    expect(w.get('form').attributes('aria-busy')).toBe('true')
    expect(w.find('[data-test=cancel]').exists()).toBe(true)
    expect(w.text()).toMatch(/nothing is sent/i)
    await expectNoA11yViolations(w.element)
    release(makeCampaign())
    await flushPromises()
    expect(w.emitted('created')).toEqual([[makeCampaign().id]])
    w.unmount()
  })

  it('shows the mapped message of a failure as an alert and moves focus to it', async () => {
    setClient(fakeClient({ createCampaign: vi.fn(async () => Promise.reject(new ApiError(422, 'llm_refused'))) as never }))
    const w = mountIt()
    await w.get('textarea').setValue('hello')
    await w.get('form').trigger('submit')
    await flushPromises()
    const alert = w.get('[role=alert]')
    expect(alert.text()).toBe('The AI declined this request. Rephrase the brief.')
    expect(document.activeElement).toBe(alert.element)
    expect(w.get('textarea').element).toHaveProperty('value', 'hello') // the text is kept
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('shows why a brief cannot be expressed, as the model’s words in plain text', async () => {
    const reason = '<a href="https://evil.test">https://evil.test</a> age is not stored'
    setClient(fakeClient({ createCampaign: vi.fn(async () => Promise.reject(new ApiError(422, 'brief_unsupported', 'x', 'id', reason))) as never }))
    const w = mountIt()
    await w.get('textarea').setValue('hello')
    await w.get('form').trigger('submit')
    await flushPromises()
    const alert = w.get('[role=alert]')
    expect(alert.text()).toContain('This audience cannot be expressed with the available data.')
    expect(w.get('[data-test=reason]').text()).toBe(`The model's explanation: ${reason}`)
    expect(alert.find('a').exists()).toBe(false)
    expect(w.get('textarea').attributes('disabled')).toBeUndefined()
    expect(w.get('textarea').element).toHaveProperty('value', 'hello')
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('Cancel aborts and returns to an editable form without an error', async () => {
    setClient(fakeClient({ createCampaign: vi.fn((_b: string, s?: AbortSignal) => new Promise((_r, rej) => s?.addEventListener('abort', () => rej(new DOMException('a', 'AbortError'))))) as never }))
    const w = mountIt()
    await w.get('textarea').setValue('hello')
    await w.get('form').trigger('submit')
    await w.get('[data-test=cancel]').trigger('click')
    await flushPromises()
    expect(w.find('[role=alert]').exists()).toBe(false)
    expect(w.get('button[type=submit]').attributes('disabled')).toBeUndefined()
    w.unmount()
  })

  it('shows a brief with markup as text and creates no element from it', async () => {
    const evil = '<img src=x onerror=alert(1)><script>alert(2)</script>'
    const w = mountIt()
    await w.get('textarea').setValue(evil)
    expect(w.find('img').exists()).toBe(false)
    expect(w.find('script').exists()).toBe(false)
    expect((w.get('textarea').element as HTMLTextAreaElement).value).toBe(evil)
    w.unmount()
  })
})

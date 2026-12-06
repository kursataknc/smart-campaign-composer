import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/errors'
import type { StreamEvent } from '../api/types'
import { setClient, useCampaignStore } from '../stores/campaign'
import { expectNoA11yViolations } from '../test/axe'
import { channel, fakeClient, makeCampaign, makeContent } from '../test/fakes'
import ContentStep from './ContentStep.vue'

const preview = (sms: string, subject = '', body = ''): StreamEvent => ({ kind: 'preview', draft: { sms_body: sms, email_subject: subject, email_body: body } })
const final = (over = {}, repaired = false): StreamEvent => ({ kind: 'final', content: makeContent(over), repaired })

async function setup(campaign = makeCampaign()) {
  setActivePinia(createPinia())
  const gate = channel()
  const client = fakeClient({ createCampaign: vi.fn(async () => campaign) as never, streamContent: vi.fn((_id: string, sig: AbortSignal) => {
      sig.addEventListener('abort', () => gate.end()) // a real stream ends when its request is aborted
      return gate.iter
    }) as never,
  })
  setClient(client)
  const store = useCampaignStore()
  await store.create('brief')
  const w = mount(ContentStep, { attachTo: document.body })
  return { w, store, gate, client }
}

async function reviewing(over = {}) {
  const s = await setup()
  await s.w.get('[data-test=generate]').trigger('click')
  s.gate.push(final(over))
  await flushPromises()
  return s
}

beforeEach(() => {
  localStorage.clear()
  document.body.innerHTML = ''
})

describe('before generating', () => {
  it('shows an empty state with the Generate button and nothing else', async () => {
    const { w } = await setup()
    expect(w.get('[data-test=generate]').text()).toMatch(/generate/i)
    expect(w.find('textarea').exists()).toBe(false)
    expect(w.find('[data-test=approve]').exists()).toBe(false)
    await expectNoA11yViolations(w.element)
    w.unmount()
  })
})

describe('streaming', () => {
  it('shows previews, no edit form and a disabled Approve', async () => {
    const { w, gate } = await setup()
    await w.get('[data-test=generate]').trigger('click')
    gate.push(preview('Hello wor'))
    await flushPromises()
    expect(w.get('[data-test=draft-sms]').text()).toContain('Hello wor')
    expect(w.find('textarea').exists()).toBe(false)
    expect(w.get('[data-test=approve]').attributes('disabled')).toBeDefined()
    expect(w.get('[data-test=approve-reason]').text()).toMatch(/finished generating/i)
    expect(w.get('[data-test=draft]').attributes('aria-busy')).toBe('true')
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('a preview alone never enables Approve or editing, even a complete-looking one', async () => {
    const { w, gate } = await setup()
    await w.get('[data-test=generate]').trigger('click')
    gate.push(preview('full sms', 'full subject', 'full body'))
    gate.end() // the stream ends without a final
    await flushPromises()
    expect(w.find('textarea').exists()).toBe(false)
    expect(w.find('[data-test=approve]').exists()).toBe(false)
    expect(w.get('[role=alert]').text()).toMatch(/ended before the result/i)
    w.unmount()
  })

  it('a retry clears the draft and says the AI is correcting its answer', async () => {
    const { w, gate } = await setup()
    await w.get('[data-test=generate]').trigger('click')
    gate.push(preview('bad copy'))
    await flushPromises()
    gate.push({ kind: 'retry' })
    await flushPromises()
    expect(w.get('[data-test=draft-sms]').text()).not.toContain('bad copy')
    expect(w.get('[data-test=retrying]').text()).toMatch(/correcting its answer/i)
    gate.push(preview('good copy'))
    await flushPromises()
    expect(w.find('[data-test=retrying]').exists()).toBe(false)
    w.unmount()
  })

  it('only the final opens the editor and Approve', async () => {
    const { w, gate } = await setup()
    await w.get('[data-test=generate]').trigger('click')
    gate.push(preview('a'))
    await flushPromises()
    expect(w.find('textarea').exists()).toBe(false)
    gate.push(final({ revision: 3, sms_body: 'Final sms' }))
    await flushPromises()
    expect((w.get('[data-test=sms]').element as HTMLTextAreaElement).value).toBe('Final sms')
    expect(w.get('[data-test=approve]').attributes('disabled')).toBeUndefined()
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('Cancel stops the stream and returns to the Generate button', async () => {
    const { w, client } = await setup()
    await w.get('[data-test=generate]').trigger('click')
    const signal = client.streamContent.mock.calls[0]![1] as AbortSignal
    await w.get('[data-test=cancel-generate]').trigger('click')
    await flushPromises()
    expect(signal.aborted).toBe(true)
    expect(w.find('[data-test=generate]').exists()).toBe(true)
    expect(w.find('[role=alert]').exists()).toBe(false)
    w.unmount()
  })

  it('unmounting during streaming aborts the request', async () => {
    const { w, client } = await setup()
    await w.get('[data-test=generate]').trigger('click')
    const signal = client.streamContent.mock.calls[0]![1] as AbortSignal
    w.unmount()
    expect(signal.aborted).toBe(true)
  })
})

describe('stream errors', () => {
  it.each([
    ['llm_invalid_output', /invalid format/i],
    ['llm_truncated', /cut off/i],
    ['llm_refused', /declined/i],
  ])('shows %s with its own message, clears the draft and offers Try again', async (code, re) => {
    const { w, gate } = await setup()
    await w.get('[data-test=generate]').trigger('click')
    gate.push(preview('<b>raw model text</b>'))
    gate.push({ kind: 'error', code })
    await flushPromises()
    const alert = w.get('[role=alert]')
    expect(alert.text()).toMatch(re)
    expect(w.text()).not.toContain('raw model text')
    expect(w.get('[data-test=generate]').text()).toMatch(/try again/i)
    expect(document.activeElement).toBe(alert.element)
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('shows the message of a JSON failure before the first byte', async () => {
    const { w, gate } = await setup()
    await w.get('[data-test=generate]').trigger('click')
    gate.fail(new ApiError(409, 'invalid_state'))
    await flushPromises()
    expect(w.get('[role=alert]').text()).toMatch(/not in a state/i)
    w.unmount()
  })

  it('after an error, Try again starts a new stream', async () => {
    const { w, gate, client } = await setup()
    await w.get('[data-test=generate]').trigger('click')
    gate.push({ kind: 'error', code: 'llm_truncated' })
    await flushPromises()
    const g2 = channel()
    client.streamContent.mockReturnValueOnce(g2.iter)
    await w.get('[data-test=generate]').trigger('click')
    g2.push(final({ revision: 2 }))
    await flushPromises()
    expect(w.find('textarea').exists()).toBe(true)
    w.unmount()
  })
})

describe('counter and the server agree on variables (review I1)', () => {
  it('a stored text that is valid on the server is not shown as over the limit and can be approved', async () => {
    // {{first_name}} is 14 characters as typed, but 10 once filled in: this is exactly 160 for the server.
    const sms = '{{first_name}}' + 'a'.repeat(150)
    const { w } = await reviewing({ sms_body: sms })
    expect(w.get('[data-test=sms-count]').text()).toBe('160 / 160')
    expect(w.get('[data-test=sms-count]').attributes('data-state')).toBe('ok')
    expect(w.get('[data-test=sms]').attributes('aria-invalid')).toBe('false')
    expect(w.get('[data-test=approve]').attributes('disabled')).toBeUndefined()
    w.unmount()
  })

  it('an edit that is valid after rendering can be saved; one more character is over', async () => {
    const { w } = await reviewing()
    await w.get('[data-test=sms]').setValue('{{first_name}}' + 'b'.repeat(150))
    expect(w.get('[data-test=save]').attributes('disabled')).toBeUndefined()
    await w.get('[data-test=sms]').setValue('{{first_name}}' + 'b'.repeat(151))
    expect(w.get('[data-test=sms-count]').text()).toMatch(/161 \/ 160 — 1 over the limit/)
    expect(w.get('[data-test=save]').attributes('disabled')).toBeDefined()
    w.unmount()
  })

  it('the footnote gives the fallback length when no name is stored', async () => {
    const { w } = await reviewing()
    expect(w.text()).toMatch(/counted as 10 characters/i)
    w.unmount()
  })
})

describe('focus follows the flow (review I2)', () => {
  it('moves focus to the preview when streaming starts, to the SMS field when the final arrives', async () => {
    const { w, gate } = await setup()
    await w.get('[data-test=generate]').trigger('click')
    await flushPromises()
    expect(document.activeElement).toBe(w.get('[data-test=draft]').element)
    gate.push(final())
    await flushPromises()
    expect(document.activeElement).toBe(w.get('[data-test=sms]').element)
    w.unmount()
  })

  it('returns focus to the Generate button when the stream is cancelled', async () => {
    const { w } = await setup()
    await w.get('[data-test=generate]').trigger('click')
    await w.get('[data-test=cancel-generate]').trigger('click')
    await flushPromises()
    expect(document.activeElement).toBe(w.get('[data-test=generate]').element)
    w.unmount()
  })

  it('moves focus to the SMS field after Reload brings the fresh content', async () => {
    const { w, client } = await reviewing({ revision: 3 })
    client.approve.mockRejectedValueOnce(new ApiError(409, 'content_changed'))
    await w.get('[data-test=approve]').trigger('click')
    await flushPromises()
    client.getCampaign.mockResolvedValueOnce(makeCampaign({ content: makeContent({ revision: 7 }) }))
    await w.get('[data-test=reload]').trigger('click')
    await flushPromises()
    expect(document.activeElement).toBe(w.get('[data-test=sms]').element)
    w.unmount()
  })
})

describe('editing', () => {
  it('counts the SMS in code points and closes Save and Approve at 161', async () => {
    const { w } = await reviewing()
    const sms = w.get('[data-test=sms]')
    await sms.setValue('😀'.repeat(160))
    expect(w.get('[data-test=sms-count]').text()).toContain('160 / 160')
    expect(w.get('[data-test=save]').attributes('disabled')).toBeUndefined()
    await sms.setValue('😀'.repeat(161))
    const count = w.get('[data-test=sms-count]')
    expect(count.text()).toMatch(/161 \/ 160/)
    expect(count.text()).toMatch(/1 over the limit/)
    expect(count.attributes('data-state')).toBe('over')
    expect(w.get('[data-test=save]').attributes('disabled')).toBeDefined()
    expect(w.get('[data-test=approve]').attributes('disabled')).toBeDefined()
    expect(sms.attributes('aria-describedby')).toContain(count.attributes('id'))
    expect((sms.element as HTMLTextAreaElement).value).toHaveLength(322) // the text is never cut
    w.unmount()
  })

  it('limits the email subject to 80', async () => {
    const { w } = await reviewing()
    await w.get('[data-test=subject]').setValue('s'.repeat(81))
    expect(w.get('[data-test=subject-count]').text()).toMatch(/81 \/ 80/)
    expect(w.get('[data-test=save]').attributes('disabled')).toBeDefined()
    w.unmount()
  })

  it('warns about a variable other than first_name but still lets the backend decide', async () => {
    const { w } = await reviewing()
    await w.get('[data-test=sms]').setValue('Hi {{first_name}} from {{city}}')
    const warn = w.get('[data-test=sms-vars]')
    expect(warn.text()).toContain('{{city}}')
    expect(warn.text()).toMatch(/only \{\{first_name\}\}/)
    expect(w.get('[data-test=save]').attributes('disabled')).toBeUndefined()
    w.unmount()
  })

  it('Save sends the three fields, applies the new revision and reopens Approve', async () => {
    const { w, client } = await reviewing({ revision: 3 })
    await w.get('[data-test=sms]').setValue('New sms')
    await w.get('[data-test=subject]').setValue('New subject')
    await w.get('[data-test=body]').setValue('New body')
    expect(w.get('[data-test=approve]').attributes('disabled')).toBeDefined()
    expect(w.get('[data-test=approve-reason]').text()).toMatch(/save your changes/i)
    await w.get('[data-test=save]').trigger('click')
    expect(client.editContent).toHaveBeenCalledWith(makeCampaign().id, { sms_body: 'New sms', email_subject: 'New subject', email_body: 'New body' })
    await flushPromises()
    expect(w.get('[data-test=revision]').text()).toContain('2')
    expect(w.get('[data-test=approve]').attributes('disabled')).toBeUndefined()
    w.unmount()
  })

  it("shows the backend's verdict inline when Save is refused, keeping the text", async () => {
    const { w, client } = await reviewing()
    client.editContent.mockRejectedValueOnce(new ApiError(422, 'content_over_limit'))
    await w.get('[data-test=sms]').setValue('x'.repeat(150))
    await w.get('[data-test=save]').trigger('click')
    await flushPromises()
    expect(w.get('[data-test=edit-error]').text()).toMatch(/longest first name/i)
    expect((w.get('[data-test=sms]').element as HTMLTextAreaElement).value).toBe('x'.repeat(150))
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('shows markup in model copy as inert text', async () => {
    const evil = '<img src=x onerror=alert(1)><script>alert(2)</script>'
    const { w, gate } = await setup()
    await w.get('[data-test=generate]').trigger('click')
    gate.push(preview(evil, evil, evil))
    await flushPromises()
    expect(w.find('img').exists()).toBe(false)
    expect(w.find('script').exists()).toBe(false)
    expect(w.get('[data-test=draft-sms]').text()).toContain(evil)
    gate.push(final({ sms_body: evil, email_subject: evil, email_body: evil }))
    await flushPromises()
    expect(w.find('img').exists()).toBe(false)
    expect(w.find('script').exists()).toBe(false)
    expect((w.get('[data-test=sms]').element as HTMLTextAreaElement).value).toBe(evil)
    w.unmount()
  })
})

describe('approving', () => {
  it('sends the revision that is shown', async () => {
    const { w, client } = await reviewing({ revision: 3 })
    await w.get('[data-test=approve]').trigger('click')
    await flushPromises()
    expect(client.approve).toHaveBeenCalledWith(makeCampaign().id, 3)
    w.unmount()
  })

  it('a double click sends one request', async () => {
    const { w, client } = await reviewing()
    const btn = w.get('[data-test=approve]')
    await btn.trigger('click')
    await btn.trigger('click')
    await flushPromises()
    expect(client.approve).toHaveBeenCalledTimes(1)
    w.unmount()
  })

  it('approving with a scheduled time sends that UTC time with the revision, and keeps the pick on a refusal', async () => {
    const original = process.env.TZ
    process.env.TZ = 'Europe/Istanbul'
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-12-14T09:00:00Z'))
    try {
      const { w, client } = await reviewing({ revision: 3 })
      client.approve.mockRejectedValueOnce(new ApiError(422, 'send_at_in_past'))
      await w.get('[data-test=mode-later]').setValue(true)
      await w.get('[data-test=send-at]').setValue('2026-12-14T14:30')
      await w.get('[data-test=approve]').trigger('click')
      await flushPromises()
      expect(client.approve).toHaveBeenCalledWith(makeCampaign().id, 3, '2026-12-14T11:30:00.000Z')
      expect(w.get('[data-test=edit-error]').text()).toMatch(/send time is in the past/i)
      expect((w.get('[data-test=send-at]').element as HTMLInputElement).value).toBe('2026-12-14T14:30')
      expect(w.get('[data-test=approve]').attributes('disabled')).toBeUndefined()
      await expectNoA11yViolations(w.element)
      w.unmount()
    } finally {
      vi.useRealTimers()
      if (original === undefined) delete process.env.TZ
      else process.env.TZ = original
    }
  })

  it('shows the approved state with what was queued (notices live in the live panel)', async () => {
    const { w, client } = await reviewing()
    client.approve.mockResolvedValueOnce(
      makeCampaign({
        status: 'approved',
        content: makeContent(),
        approval: { approved_at: '2026-12-02T10:00:00Z', audience: { sms: 40, email: 60, total: 100 }, queued: { sms: 38, email: 59, total: 97 }, skipped_over_limit: 3, warnings: ['audience_changed'] },
      }),
    )
    await w.get('[data-test=approve]').trigger('click')
    await flushPromises()
    expect(w.get('[data-test=approved]').text()).toMatch(/approved/i)
    expect(w.get('[data-test=queued]').text()).toContain('97')
    expect(w.get('[data-test=queued-label]').text()).toBe('Recipients queued')
    expect(w.get('[data-test=queued-channels]').text()).toMatch(/38 by SMS.*59 by email/)
    expect(w.find('[data-test=approve]').exists()).toBe(false)
    expect(w.find('textarea').exists()).toBe(false)
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('409 content_changed shows a focusable stale notice, closes Approve and Reload brings the new revision', async () => {
    const { w, client } = await reviewing({ revision: 3 })
    client.approve.mockRejectedValueOnce(new ApiError(409, 'content_changed'))
    await w.get('[data-test=approve]').trigger('click')
    await flushPromises()
    const stale = w.get('[data-test=stale]')
    expect(stale.text()).toMatch(/changed elsewhere/i)
    expect(document.activeElement).toBe(stale.element)
    expect(w.get('[data-test=approve]').attributes('disabled')).toBeDefined()
    client.getCampaign.mockResolvedValueOnce(makeCampaign({ content: makeContent({ revision: 7, sms_body: 'Fresh' }) }))
    await w.get('[data-test=reload]').trigger('click')
    await flushPromises()
    expect(w.find('[data-test=stale]').exists()).toBe(false)
    expect((w.get('[data-test=sms]').element as HTMLTextAreaElement).value).toBe('Fresh')
    await w.get('[data-test=approve]').trigger('click')
    await flushPromises()
    expect(client.approve).toHaveBeenLastCalledWith(makeCampaign().id, 7)
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('shows another approval failure inline and keeps the editor', async () => {
    const { w, client } = await reviewing()
    client.approve.mockRejectedValueOnce(new ApiError(500, 'internal'))
    await w.get('[data-test=approve]').trigger('click')
    await flushPromises()
    expect(w.get('[data-test=edit-error]').text()).toMatch(/went wrong/i)
    expect(w.find('textarea').exists()).toBe(true)
    w.unmount()
  })

  it('an empty audience closes Approve and says why in visible text', async () => {
    setActivePinia(createPinia())
    const gate = channel()
    setClient(fakeClient({ createCampaign: vi.fn(async () => makeCampaign({ segment: { rule: {}, audience: { sms: 0, email: 0, total: 0 }, warnings: ['empty_audience'] } })) as never, streamContent: vi.fn(() => gate.iter) as never }))
    const store = useCampaignStore()
    await store.create('b')
    const w = mount(ContentStep, { attachTo: document.body })
    await w.get('[data-test=generate]').trigger('click')
    gate.push(final())
    await flushPromises()
    expect(w.get('[data-test=approve]').attributes('disabled')).toBeDefined()
    expect(w.get('[data-test=approve-reason]').text()).toMatch(/nobody can receive/i)
    w.unmount()
  })
})

describe('the name budget: Save is never stricter than the server', () => {
  type W = Awaited<ReturnType<typeof reviewing>>['w']
  const filled = (literal: number) => 'x'.repeat(literal) + '{{first_name}}'
  const state = (w: W, field: string) => ({
    count: w.get(`[data-test=${field}-count]`).text(),
    state: w.get(`[data-test=${field}-count]`).attributes('data-state'),
    invalid: w.get(`[data-test=${field}]`).attributes('aria-invalid'),
    save: w.get('[data-test=save]').attributes('disabled') === undefined,
  })

  it.each([
    ['sms', 160],
    ['subject', 80],
    ['body', 5000],
  ])('%s: fits at 10 but not with the stored name: warns and leaves Save open', async (field, limit) => {
    const { w } = await reviewing({ max_first_name_runes: 20 })
    await w.get(`[data-test=${field}]`).setValue(filled(limit - 15))
    expect(state(w, field)).toEqual({ count: `${limit + 5} / ${limit} — may not fit the longest name`, state: 'warn', invalid: 'false', save: true })
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it.each([
    ['sms', 160],
    ['subject', 80],
    ['body', 5000],
  ])('%s: over even at 10: invalid and Save closed', async (field, limit) => {
    const { w } = await reviewing({ max_first_name_runes: 20 })
    await w.get(`[data-test=${field}]`).setValue(filled(limit - 9))
    expect(state(w, field)).toEqual({ count: `${limit + 11} / ${limit} — 11 over the limit`, state: 'over', invalid: 'true', save: false })
    w.unmount()
  })

  it('the longest name left the audience: the server accepts, and the new revision updates the counter', async () => {
    const { w, client } = await reviewing({ max_first_name_runes: 20 })
    const sms = filled(145)
    client.editContent.mockResolvedValueOnce(makeContent({ revision: 2, source: 'human_edit', sms_body: sms, max_first_name_runes: 6 }))
    await w.get('[data-test=sms]').setValue(sms)
    expect(state(w, 'sms')).toMatchObject({ state: 'warn', save: true })
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(client.editContent).toHaveBeenCalled()
    expect(state(w, 'sms')).toMatchObject({ count: '155 / 160', state: 'ok' })
    w.unmount()
  })

  it('a longer name joined: the counter cannot know, the server refuses inline and the text stays', async () => {
    const { w, client } = await reviewing({ max_first_name_runes: 6 })
    client.editContent.mockRejectedValueOnce(new ApiError(422, 'content_over_limit'))
    const sms = filled(145)
    await w.get('[data-test=sms]').setValue(sms)
    expect(state(w, 'sms')).toEqual({ count: '155 / 160', state: 'ok', invalid: 'false', save: true })
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(w.get('[data-test=edit-error]').text()).toMatch(/over a length limit/i)
    expect((w.get('[data-test=sms]').element as HTMLTextAreaElement).value).toBe(sms)
    w.unmount()
  })

  it('a missing field counts as 10', async () => {
    const { w } = await reviewing({ max_first_name_runes: undefined })
    await w.get('[data-test=sms]').setValue(filled(150))
    expect(state(w, 'sms')).toEqual({ count: '160 / 160', state: 'ok', invalid: 'false', save: true })
    w.unmount()
  })

  it('a warned stored revision can still be approved, and the hint names the number', async () => {
    const { w } = await reviewing({ sms_body: filled(145), max_first_name_runes: 20 })
    expect(w.get('[data-test=sms-count]').attributes('data-state')).toBe('warn')
    expect(w.get('[data-test=approve]').attributes('disabled')).toBeUndefined()
    expect(w.text()).toMatch(/counted as 20 characters/i)
    w.unmount()
  })
})

describe('SMS segment estimate', () => {
  type W = Awaited<ReturnType<typeof reviewing>>['w']
  const line = (w: W) => w.get('[data-test=sms-segments]')
  const describedBy = (w: W) => w.get('[data-test=sms]').attributes('aria-describedby')!.split(' ')

  it('shows one estimate for GSM-7 copy and ties it to the SMS field', async () => {
    const { w } = await reviewing({ sms_body: 'Hello' })
    expect(line(w).text()).toBe('Estimate: GSM-7, 1 segment.')
    expect(describedBy(w)).toContain(line(w).attributes('id'))
    await expectNoA11yViolations(w.element)
    w.unmount()
  })

  it('shows both results when the name decides the encoding', async () => {
    const { w } = await reviewing({ sms_body: 'Hi {{first_name}}!' + 'a'.repeat(60) })
    expect(line(w).text()).toBe('Estimate: GSM-7, 1 segment. UCS-2, 2 segments if the name has a letter outside GSM-7 (such as ş or ğ).')
    w.unmount()
  })

  it('follows typing: one Turkish letter changes the encoding', async () => {
    const { w } = await reviewing({ sms_body: 'Hello' })
    await w.get('[data-test=sms]').setValue('Hello ş')
    expect(line(w).text()).toBe('Estimate: UCS-2, 1 segment.')
    w.unmount()
  })

  it('counts the name at the length stored with the revision', async () => {
    // 'ş' + 55 letters + name: 66 units at 10 (1 part), 81 at 25 (2 parts).
    const { w } = await reviewing({ sms_body: 'ş' + 'a'.repeat(55) + '{{first_name}}', max_first_name_runes: 25 })
    expect(line(w).text()).toBe('Estimate: UCS-2, 2 segments.')
    w.unmount()
  })

  it('is information only: three segments neither mark the field nor close Approve or Save', async () => {
    const { w } = await reviewing({ sms_body: 'ş'.repeat(160) })
    expect(line(w).text()).toBe('Estimate: UCS-2, 3 segments.')
    expect(w.get('[data-test=sms]').attributes('aria-invalid')).toBe('false')
    expect(w.get('[data-test=sms-count]').text()).toBe('160 / 160')
    expect(w.get('[data-test=approve]').attributes('disabled')).toBeUndefined()
    await w.get('[data-test=sms]').setValue('ğ'.repeat(160))
    expect(w.get('[data-test=save]').attributes('disabled')).toBeUndefined()
    w.unmount()
  })

  it('shows nothing for an empty field and leaves no dangling description', async () => {
    const { w } = await reviewing({ sms_body: 'Hello' })
    await w.get('[data-test=sms]').setValue('')
    expect(w.find('[data-test=sms-segments]').exists()).toBe(false)
    for (const id of describedBy(w)) expect(w.find(`[id="${id}"]`).exists()).toBe(true)
    w.unmount()
  })

  it('says in the footnote that it is an estimate', async () => {
    const { w } = await reviewing()
    expect(w.text()).toMatch(/segment figure is an estimate .*operators can count differently, and national language tables are not counted/i)
    w.unmount()
  })
})

describe('repeat notice in review', () => {
  it('shows beside the approval, follows the revision, and never disables Approve', async () => {
    const repeats = vi.fn(async (_id: string, rev: number) => ({ revision: rev, sms: rev === 1 ? 2 : 0, email: 0, total: rev === 1 ? 2 : 0, contacted_sms: rev === 1 ? 2 : 0, contacted_email: 0, contacted_total: rev === 1 ? 2 : 0 }))
    const s = await setup()
    ;(s.client as unknown as { repeats: unknown }).repeats = repeats
    await s.w.get('[data-test=generate]').trigger('click')
    s.gate.push(final({ revision: 1 }))
    await flushPromises()
    expect(repeats).toHaveBeenCalledWith(makeCampaign().id, 1)
    expect(s.w.get('[data-test=repeat-notice]').text()).toMatch(/2 people/)
    expect(s.w.get('[data-test=approve]').attributes('disabled')).toBeUndefined()
    await expectNoA11yViolations(s.w.element)
    s.w.unmount()
  })

  it('is not asked for while the content is still streaming', async () => {
    const s = await setup()
    const repeats = vi.fn(async () => ({ revision: 1, sms: 1, email: 0, total: 1, contacted_sms: 1, contacted_email: 0, contacted_total: 1 }))
    ;(s.client as unknown as { repeats: unknown }).repeats = repeats
    await s.w.get('[data-test=generate]').trigger('click')
    s.gate.push(preview('Hi'))
    await flushPromises()
    expect(repeats).not.toHaveBeenCalled()
    expect(s.w.find('[data-test=repeat-notice]').exists()).toBe(false)
    s.w.unmount()
  })

  it('is hidden while the editor holds unsaved text, which it no longer describes', async () => {
    const repeats = vi.fn(async (_id: string, rev: number) => ({ revision: rev, sms: 2, email: 0, total: 2, contacted_sms: 2, contacted_email: 0, contacted_total: 2 }))
    const s = await setup()
    ;(s.client as unknown as { repeats: unknown }).repeats = repeats
    await s.w.get('[data-test=generate]').trigger('click')
    s.gate.push(final({ revision: 1 }))
    await flushPromises()
    expect(s.w.find('[data-test=repeat-notice]').exists()).toBe(true)
    await s.w.get('[data-test=sms]').setValue('Something else entirely')
    expect(s.w.find('[data-test=repeat-notice]').exists()).toBe(false)
    s.w.unmount()
  })
})

import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/errors'
import type { StreamEvent } from '../api/types'
import { getLastCampaignId } from '../lib/storage'
import { emptyAudience, fakeClient, makeCampaign, makeContent, scripted } from '../test/fakes'
import { setClient, useCampaignStore } from './campaign'

const final = (rev = 1, repaired = false): StreamEvent => ({ kind: 'final', content: makeContent({ revision: rev }), repaired })
const preview = (t: string): StreamEvent => ({ kind: 'preview', draft: { sms_body: t, email_subject: '', email_body: '' } })

beforeEach(() => {
  localStorage.clear()
  setActivePinia(createPinia())
})

async function reviewed(client = fakeClient({ streamContent: vi.fn(() => scripted([preview('a'), final(3)])) as never })) {
  setClient(client)
  const s = useCampaignStore()
  await s.create('brief')
  await s.generate()
  return { s, client }
}

describe('create', () => {
  it('moves to audience and remembers the id', async () => {
    const client = fakeClient()
    setClient(client)
    const s = useCampaignStore()
    const id = await s.create('hello')
    expect(client.createCampaign).toHaveBeenCalledWith('hello', expect.anything())
    expect(s.state.phase).toBe('audience')
    expect(id).toBe(makeCampaign().id)
    expect(getLastCampaignId()).toBe(makeCampaign().id)
  })

  it('shows the code of a failure and stays on the brief', async () => {
    setClient(fakeClient({ createCampaign: vi.fn(async () => Promise.reject(new ApiError(422, 'llm_refused', 'x', 'd1'))) as never }))
    const s = useCampaignStore()
    expect(await s.create('x')).toBeNull()
    expect(s.state).toEqual({ phase: 'empty', error: 'llm_refused' })
    expect(getLastCampaignId()).toBeNull()
  })

  it('ignores a second create while one is running', async () => {
    const client = fakeClient()
    setClient(client)
    const s = useCampaignStore()
    await Promise.all([s.create('a'), s.create('a')])
    expect(client.createCampaign).toHaveBeenCalledTimes(1)
  })

  it('cancel aborts the request and returns to an empty brief without an error', async () => {
    setClient(fakeClient({ createCampaign: vi.fn((_b: string, sig?: AbortSignal) => new Promise((_r, rej) => sig?.addEventListener('abort', () => rej(new DOMException('a', 'AbortError'))))) as never }))
    const s = useCampaignStore()
    const p = s.create('x')
    s.cancelCreate()
    expect(await p).toBeNull()
    expect(s.state).toEqual({ phase: 'empty' })
  })
})

describe('generate', () => {
  it('consumes previews and ends in review with the final revision', async () => {
    const { s } = await reviewed()
    expect(s.state).toMatchObject({ phase: 'review', content: { revision: 3 } })
  })

  it('a retry then a final still ends in review', async () => {
    const { s } = await reviewed(fakeClient({ streamContent: vi.fn(() => scripted([preview('a'), { kind: 'retry' }, preview('b'), final(1, true)])) as never }))
    expect(s.state).toMatchObject({ phase: 'review', repaired: true })
  })

  it('an error event returns to audience with its code', async () => {
    const { s } = await reviewed(fakeClient({ streamContent: vi.fn(() => scripted([preview('a'), { kind: 'error', code: 'llm_truncated' }])) as never }))
    expect(s.state).toMatchObject({ phase: 'audience', error: 'llm_truncated' })
  })

  it('a stream that ends silently is an error', async () => {
    const { s } = await reviewed(fakeClient({ streamContent: vi.fn(() => scripted([preview('a')])) as never }))
    expect(s.state).toMatchObject({ phase: 'audience', error: 'stream_ended' })
  })

  it('a failure before the first byte shows its code', async () => {
    const client = fakeClient({
      // eslint-disable-next-line require-yield
      streamContent: vi.fn(async function* () {
        throw new ApiError(409, 'invalid_state')
      }) as never,
    })
    const { s } = await reviewed(client)
    expect(s.state).toMatchObject({ phase: 'audience', error: 'invalid_state' })
  })

  it('a second generate while streaming starts no second stream', async () => {
    const client = fakeClient({ streamContent: vi.fn(() => scripted([preview('a'), final()])) as never })
    setClient(client)
    const s = useCampaignStore()
    await s.create('b')
    await Promise.all([s.generate(), s.generate()])
    expect(client.streamContent).toHaveBeenCalledTimes(1)
  })

  it('abortGenerate aborts the request signal', async () => {
    let signal: AbortSignal | undefined
    const client = fakeClient({
      streamContent: vi.fn((_id: string, sig: AbortSignal) => {
        signal = sig
        return (async function* () {
          yield preview('a')
          await new Promise((r) => sig.addEventListener('abort', r))
        })()
      }) as never,
    })
    setClient(client)
    const s = useCampaignStore()
    await s.create('b')
    const p = s.generate()
    await vi.waitFor(() => expect(s.state).toMatchObject({ phase: 'streaming', draft: { sms_body: 'a' } }))
    s.abortGenerate()
    await p
    expect(signal?.aborted).toBe(true)
    expect(s.state).toEqual({ phase: 'audience', campaign: expect.anything() })
  })
})

describe('save and approve', () => {
  it('approve sends the revision of the last save', async () => {
    const { s, client } = await reviewed()
    await s.save({ sms_body: 'a', email_subject: 'b', email_body: 'c' })
    expect(s.state).toMatchObject({ phase: 'review', content: { revision: 2 } })
    await s.approve()
    expect(client.approve).toHaveBeenCalledWith(makeCampaign().id, 2)
    expect(s.state.phase).toBe('approved')
  })

  it('approve carries the revision of the final when nothing was edited', async () => {
    const { s, client } = await reviewed()
    await s.approve()
    expect(client.approve).toHaveBeenCalledWith(makeCampaign().id, 3)
  })

  it('a double approve sends one request', async () => {
    const { s, client } = await reviewed()
    await Promise.all([s.approve(), s.approve(), s.approve()])
    expect(client.approve).toHaveBeenCalledTimes(1)
    expect(s.state.phase).toBe('approved')
  })

  it('approving again after success sends nothing and stays approved', async () => {
    const { s, client } = await reviewed()
    await s.approve()
    await s.approve()
    expect(client.approve).toHaveBeenCalledTimes(1)
    expect(s.state.phase).toBe('approved')
  })

  it('content_changed makes the state stale and reload brings the new revision', async () => {
    const { s, client } = await reviewed()
    client.approve.mockRejectedValueOnce(new ApiError(409, 'content_changed'))
    client.getCampaign.mockResolvedValueOnce(makeCampaign({ content: makeContent({ revision: 7 }) }))
    await s.approve()
    expect(s.state.phase).toBe('stale')
    await s.approve()
    expect(client.approve).toHaveBeenCalledTimes(1)
    await s.reload()
    expect(s.state).toMatchObject({ phase: 'review', content: { revision: 7 } })
  })

  it('an empty audience closes approval without a request', async () => {
    setClient(fakeClient({ createCampaign: vi.fn(async () => makeCampaign({ segment: emptyAudience() })) as never, streamContent: vi.fn(() => scripted([final()])) as never }))
    const s = useCampaignStore()
    await s.create('b')
    await s.generate()
    const client = fakeClient()
    setClient(client)
    await s.approve()
    expect(client.approve).not.toHaveBeenCalled()
  })

  it('a server-side empty_audience answer returns to review with the error', async () => {
    const { s, client } = await reviewed()
    client.approve.mockRejectedValueOnce(new ApiError(409, 'empty_audience'))
    await s.approve()
    expect(s.state).toMatchObject({ phase: 'review', error: 'empty_audience' })
  })

  it('a failed save keeps the stored content', async () => {
    const { s, client } = await reviewed()
    client.editContent.mockRejectedValueOnce(new ApiError(422, 'content_over_limit'))
    await s.save({ sms_body: 'x', email_subject: 'y', email_body: 'z' })
    expect(s.state).toMatchObject({ phase: 'review', content: { revision: 3 }, error: 'content_over_limit' })
  })
})

describe('restore', () => {
  it.each([
    ['a draft', makeCampaign(), 'audience'],
    ['a draft with content', makeCampaign({ content: makeContent() }), 'review'],
    ['an approved campaign', makeCampaign({ status: 'approved', content: makeContent() }), 'approved'],
    ['a completed campaign', makeCampaign({ status: 'completed', content: makeContent() }), 'approved'],
  ])('restores %s', async (_n, c, phase) => {
    setClient(fakeClient({ getCampaign: vi.fn(async () => c) as never }))
    const s = useCampaignStore()
    await s.restore(c.id)
    expect(s.state.phase).toBe(phase)
  })

  it('an unknown id is notfound and clears the remembered id', async () => {
    localStorage.setItem('composer.lastCampaignId', 'gone')
    setClient(fakeClient({ getCampaign: vi.fn(async () => Promise.reject(new ApiError(404, 'not_found'))) as never }))
    const s = useCampaignStore()
    await s.restore('gone')
    expect(s.state.phase).toBe('notfound')
    expect(getLastCampaignId()).toBeNull()
  })

  it('a network failure is a failure, not notfound, and keeps the id', async () => {
    localStorage.setItem('composer.lastCampaignId', 'keep')
    setClient(fakeClient({ getCampaign: vi.fn(async () => Promise.reject(new ApiError(0, 'network'))) as never }))
    const s = useCampaignStore()
    await s.restore('keep')
    expect(s.state).toMatchObject({ phase: 'failed', code: 'network' })
    expect(getLastCampaignId()).toBe('keep')
  })
})

describe('storage failures', () => {
  it('a throwing localStorage does not break create', async () => {
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError')
    })
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError')
    })
    setClient(fakeClient())
    const s = useCampaignStore()
    await s.create('x')
    expect(s.state.phase).toBe('audience')
    expect(getLastCampaignId()).toBeNull()
  })
})

describe('requests of another campaign never land (review M1)', () => {
  it('a slow restore of campaign one cannot replace campaign two', async () => {
    let releaseOne: (c: ReturnType<typeof makeCampaign>) => void = () => undefined
    setClient(
      fakeClient({
        getCampaign: vi.fn((id: string) => (id === 'one' ? new Promise((r) => (releaseOne = r as never)) : Promise.resolve(makeCampaign({ id: 'two' })))) as never,
      }),
    )
    const s = useCampaignStore()
    const p1 = s.restore('one')
    await s.restore('two')
    releaseOne(makeCampaign({ id: 'one' }))
    await p1
    expect(s.campaign?.id).toBe('two')
  })

  it('a not-found answer for campaign one does not show not-found for campaign two or clear its id', async () => {
    localStorage.setItem('composer.lastCampaignId', 'two')
    let failOne: (e: unknown) => void = () => undefined
    setClient(
      fakeClient({
        getCampaign: vi.fn((id: string) => (id === 'one' ? new Promise((_r, rej) => (failOne = rej)) : Promise.resolve(makeCampaign({ id: 'two' })))) as never,
      }),
    )
    const s = useCampaignStore()
    const p1 = s.restore('one')
    await s.restore('two')
    failOne(new ApiError(404, 'not_found'))
    await p1
    expect(s.state.phase).toBe('audience')
    expect(getLastCampaignId()).toBe('two')
  })

  it('the answer to an approve of campaign A cannot finish the approval of campaign B', async () => {
    const pending: ((c: ReturnType<typeof makeCampaign>) => void)[] = []
    const client = fakeClient({
      createCampaign: vi.fn(async () => makeCampaign({ id: 'A' })) as never,
      streamContent: vi.fn(() => scripted([final(3)])) as never,
      approve: vi.fn(() => new Promise((r) => pending.push(r as never))) as never,
      getCampaign: vi.fn(async (id: string) => makeCampaign({ id, content: makeContent({ revision: 9 }) })) as never,
    })
    setClient(client)
    const s = useCampaignStore()
    await s.create('b')
    await s.generate()
    const pa = s.approve() // A is being approved
    await s.restore('B') // the user moved to B
    const pb = s.approve() // and approves B
    expect(s.state.phase).toBe('approving')
    pending[0]!(makeCampaign({ id: 'A', status: 'approved' })) // A's answer arrives first
    await pa
    expect(s.state.phase).toBe('approving')
    expect(s.campaign?.id).toBe('B')
    pending[1]!(makeCampaign({ id: 'B', status: 'approved' }))
    await pb
    expect(s.state).toMatchObject({ phase: 'approved', campaign: { id: 'B' } })
  })
})

describe('approve failing with invalid_state (review M7)', () => {
  it('re-reads the campaign instead of leaving a dead Approve (approved in another tab)', async () => {
    const { s, client } = await reviewed()
    client.approve.mockRejectedValueOnce(new ApiError(409, 'invalid_state'))
    client.getCampaign.mockResolvedValueOnce(makeCampaign({ status: 'approved', content: makeContent() }))
    await s.approve()
    expect(s.state.phase).toBe('approved')
  })
})

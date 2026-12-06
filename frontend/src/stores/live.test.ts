import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/errors'
import { FakeEventSource, fakeClient, makeCampaign, snapshot } from '../test/fakes'
import { setClient } from './campaign'
import { setEventSourceFactory, useLiveStore } from './live'

beforeEach(() => {
  FakeEventSource.reset()
  setActivePinia(createPinia())
  setClient(fakeClient())
  setEventSourceFactory((url) => new FakeEventSource(url) as never)
})

const src = () => FakeEventSource.instances[FakeEventSource.instances.length - 1]!

describe('live store', () => {
  it('opens the events URL through the proxy prefix', () => {
    const live = useLiveStore()
    live.connect('abc')
    expect(src().url).toBe('/api/campaigns/abc/events')
    expect(live.phase).toBe('connecting')
  })

  it('a status snapshot makes the phase live and replaces the counts', () => {
    const live = useLiveStore()
    live.connect('abc')
    src().emit('status', snapshot())
    expect(live.phase).toBe('live')
    expect(live.snapshot?.sms.sent).toBe(10)
    src().emit('status', snapshot({ sms: { queued: 0, sending: 0, sent: 40, failed: 0, skipped: 0 } }))
    expect(live.snapshot?.sms.sent).toBe(40)
  })

  it('a completed first event ends the stream and closes the source', () => {
    const live = useLiveStore()
    live.connect('abc')
    src().emit('status', snapshot({ status: 'completed' }))
    expect(live.phase).toBe('completed')
    expect(src().closed).toBe(true)
  })

  it('a cancelled event is terminal too: the source is closed and does not reconnect', () => {
    const live = useLiveStore()
    live.connect('abc')
    const z = { queued: 0, sending: 0, sent: 0, failed: 0, skipped: 5 }
    src().emit('status', snapshot({ status: 'cancelled', sms: z, email: z }))
    expect(live.phase).toBe('completed')
    expect(src().closed).toBe(true)
    expect(live.snapshot?.status).toBe('cancelled')
  })

  it('a cancelled frame that still counts queued messages is not final: the next frame arrives', () => {
    const live = useLiveStore()
    live.connect('abc')
    src().emit('status', snapshot({ status: 'cancelled' })) // snapshot() has queued rows
    expect(src().closed).toBe(false)
    expect(live.phase).toBe('live')
    const z = { queued: 0, sending: 0, sent: 0, failed: 0, skipped: 0 }
    src().emit('status', snapshot({ status: 'cancelled', sms: { ...z, skipped: 40 }, email: { ...z, skipped: 60 } }))
    expect(live.phase).toBe('completed')
    expect(src().closed).toBe(true)
  })

  it('a completed event after several updates closes the source', () => {
    const live = useLiveStore()
    live.connect('abc')
    src().emit('status', snapshot())
    src().emit('status', snapshot({ status: 'sending' }))
    expect(src().closed).toBe(false)
    src().emit('status', snapshot({ status: 'completed' }))
    expect(src().closed).toBe(true)
    // the browser would reconnect after the server hangs up; a closed source cannot
    src().fail(2)
    expect(live.phase).toBe('completed')
  })

  it('an error while the browser retries is "reconnecting" and the next event recovers', () => {
    const live = useLiveStore()
    live.connect('abc')
    src().emit('status', snapshot())
    src().fail(0)
    expect(live.phase).toBe('reconnecting')
    expect(live.snapshot).not.toBeNull() // the last counts stay visible
    src().emit('status', snapshot({ status: 'sending' }))
    expect(live.phase).toBe('live')
  })

  it('an error after the browser gave up reconciles: a 404 is notfound', async () => {
    setClient(fakeClient({ getCampaign: vi.fn(async () => Promise.reject(new ApiError(404, 'not_found'))) as never }))
    const live = useLiveStore()
    live.connect('abc')
    src().fail(2)
    await vi.waitFor(() => expect(live.phase).toBe('notfound'))
  })

  it('an error after the browser gave up on an existing campaign is "lost" and retry opens a new source', async () => {
    setClient(fakeClient({ getCampaign: vi.fn(async () => makeCampaign({ status: 'sending' })) as never }))
    const live = useLiveStore()
    live.connect('abc')
    src().fail(2)
    await vi.waitFor(() => expect(live.phase).toBe('lost'))
    const before = FakeEventSource.instances.length
    live.retry()
    expect(FakeEventSource.instances.length).toBe(before + 1)
    expect(live.phase).toBe('connecting')
  })

  it('ignores malformed and mis-shaped data and keeps the last good snapshot', () => {
    const live = useLiveStore()
    live.connect('abc')
    src().emit('status', snapshot())
    src().emit('status', '{not json')
    src().emit('status', { status: 'sending' })
    src().emit('status', { status: 'weird', total: 1, sms: {}, email: {}, warnings: [] })
    expect(live.snapshot?.sms.sent).toBe(10)
  })

  it('close() closes the source; connecting to another id closes the old one', () => {
    const live = useLiveStore()
    live.connect('one')
    const first = src()
    live.connect('two')
    expect(first.closed).toBe(true)
    const second = src()
    live.close()
    expect(second.closed).toBe(true)
  })

  it('events of a replaced source are ignored even if the old source still delivers them', () => {
    const live = useLiveStore()
    live.connect('one')
    const old = src()
    live.connect('two')
    old.closed = false // a source that misbehaves and keeps delivering after close()
    old.emit('status', snapshot())
    expect(live.snapshot).toBeNull()
  })

  it('a reconcile answer for a replaced source does not change the phase of the new one', async () => {
    let answer: (c: ReturnType<typeof makeCampaign>) => void = () => undefined
    setClient(fakeClient({ getCampaign: vi.fn(() => new Promise((r) => (answer = r as never))) as never }))
    const live = useLiveStore()
    live.connect('a')
    src().fail(2) // the reconcile GET for A is now pending
    live.connect('b')
    expect(live.phase).toBe('connecting')
    answer(makeCampaign({ status: 'sending' }))
    await Promise.resolve()
    await Promise.resolve()
    expect(live.phase).toBe('connecting')
  })

  it('Retry keeps the last numbers instead of zeroing them (review M4)', async () => {
    setClient(fakeClient({ getCampaign: vi.fn(async () => makeCampaign({ status: 'sending' })) as never }))
    const live = useLiveStore()
    live.connect('abc')
    src().emit('status', snapshot())
    src().fail(2)
    await vi.waitFor(() => expect(live.phase).toBe('lost'))
    live.retry()
    expect(live.snapshot?.sms.sent).toBe(10)
    live.connect('other')
    expect(live.snapshot).toBeNull() // another campaign never shows the old numbers
  })
})

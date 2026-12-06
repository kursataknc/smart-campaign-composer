// Picking a send time in the browser (ADR-0012). The user types a local time
// (a datetime-local value, which has no zone); the browser's own zone turns it
// into one instant, sent as UTC. The server checks the same window and stays
// the authority: these limits only close the button early with a reason.

// Mirror backend/internal/campaign/schedule.go (PastTolerance, MaxScheduleHorizon).
export const PAST_TOLERANCE_MS = 60_000
export const MAX_HORIZON_MS = 30 * 24 * 60 * 60 * 1000

const inputShape = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})$/

const pad = (n: number): string => String(n).padStart(2, '0')

// wall is the local wall-clock time of d as a datetime-local value.
function wall(d: Date): string {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

// localInputToDate reads a datetime-local value in the browser's zone. It is
// null for anything that is not a real calendar date and time (the browser
// would otherwise roll 30 February into March).
export function localInputToDate(value: string): Date | null {
  const m = inputShape.exec(value)
  if (!m) return null
  const [y, mo, d, h, mi] = m.slice(1).map(Number) as [number, number, number, number, number]
  if (mo < 1 || mo > 12 || d < 1 || d > 31 || h > 23 || mi > 59) return null
  const date = new Date(y, mo - 1, d, h, mi)
  if (Number.isNaN(date.getTime())) return null
  // A calendar date that does not exist rolls over (30 Feb); a daylight-saving gap
  // moves the time but keeps the date: tell the two apart by the date part.
  if (date.getFullYear() !== y || date.getMonth() !== mo - 1 || date.getDate() !== d) return null
  return date
}

// wallTimeNote explains a local time that the clock change makes unusual: one
// that does not exist (the browser moves it forward) or happens twice (the
// browser takes the first). It is shown next to the resolved time, so the person
// sees the instant that will really be used.
export function wallTimeNote(value: string, d: Date): string | null {
  const resolved = wall(d)
  if (resolved !== value) {
    return `${value.slice(11)} does not exist on ${value.slice(0, 10)} in your time zone (the clocks change). It was moved to ${resolved.slice(11)}.`
  }
  for (const delta of [-3_600_000, 3_600_000]) {
    if (wall(new Date(d.getTime() + delta)) === value) return `${value.slice(11)} happens twice on ${value.slice(0, 10)} in your time zone (the clocks change). The first one is used.`
  }
  return null
}

export interface LocalDescription {
  local: string
  zone: string
  offset: string
  utc: string
}

// describeLocal says when d is, in the person's own words (local time, zone,
// offset) and in UTC, so no one has to guess which zone a time was meant in.
export function describeLocal(d: Date, locale?: string): LocalDescription {
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone
  const minutes = -d.getTimezoneOffset()
  const abs = Math.abs(minutes)
  const offset = `UTC${minutes < 0 ? '-' : '+'}${pad(Math.floor(abs / 60))}:${pad(abs % 60)}`
  const local = new Intl.DateTimeFormat(locale, { day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).format(d)
  const iso = d.toISOString()
  return { local, zone, offset, utc: `${iso.slice(0, 10)} ${iso.slice(11, 16)} UTC` }
}

// scheduleProblem is the reason a picked time cannot be used, or null.
export function scheduleProblem(d: Date | null, now: Date): string | null {
  if (!d) return 'Pick a date and a time to schedule the send.'
  const delta = d.getTime() - now.getTime()
  if (delta < -PAST_TOLERANCE_MS) return 'The send time is in the past. Pick a time from now on.'
  if (delta > MAX_HORIZON_MS) return 'The send time is more than 30 days away. Pick an earlier time.'
  return null
}

// inputBounds are the min and max of the datetime-local input, in local time.
export function inputBounds(now: Date): { min: string; max: string } {
  return { min: wall(now), max: wall(new Date(now.getTime() + MAX_HORIZON_MS)) }
}

// Zone arithmetic for the scheduling tests, computed with Intl and never with
// the code under test, so the expected instants are independent of the app.

const part = (parts: Intl.DateTimeFormatPart[], type: string): string => parts.find((p) => p.type === type)!.value

/** The offset of a zone at an instant, in minutes east of UTC. */
function offsetMinutes(at: Date, timeZone: string): number {
  const f = new Intl.DateTimeFormat('en-US', { timeZone, hourCycle: 'h23', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit' })
  const p = f.formatToParts(at)
  const asUtc = Date.UTC(+part(p, 'year'), +part(p, 'month') - 1, +part(p, 'day'), +part(p, 'hour'), +part(p, 'minute'), +part(p, 'second'))
  return Math.round((asUtc - Math.floor(at.getTime() / 1000) * 1000) / 60_000)
}

/** The instant (ISO, UTC) of a wall-clock time `YYYY-MM-DDTHH:mm` in a zone. Not for times inside a clock change. */
export function utcInstant(local: string, timeZone: string): string {
  const asIfUtc = new Date(`${local}:00Z`)
  let at = new Date(asIfUtc.getTime() - offsetMinutes(asIfUtc, timeZone) * 60_000)
  at = new Date(asIfUtc.getTime() - offsetMinutes(at, timeZone) * 60_000) // the offset at the real instant
  return at.toISOString()
}

/** `UTC+03:00` for the zone at that wall-clock time, the way the page writes it. */
export function offsetLabel(local: string, timeZone: string): string {
  const m = offsetMinutes(new Date(utcInstant(local, timeZone)), timeZone)
  const abs = Math.abs(m)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `UTC${m < 0 ? '-' : '+'}${pad(Math.floor(abs / 60))}:${pad(abs % 60)}`
}

/** `YYYY-MM-DD` of an instant in a zone. */
export function localDate(at: Date, timeZone: string): string {
  const p = new Intl.DateTimeFormat('en-US', { timeZone, year: 'numeric', month: '2-digit', day: '2-digit' }).formatToParts(at)
  return `${part(p, 'year')}-${part(p, 'month')}-${part(p, 'day')}`
}

/** A wall-clock time `daysAhead` days from now in a zone (09:00 unless said), for a datetime-local input. */
export function localPick(timeZone: string, daysAhead: number, time = '09:00'): string {
  return `${localDate(new Date(Date.now() + daysAhead * 86_400_000), timeZone)}T${time}`
}

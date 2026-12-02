// Limits are counted in Unicode code points, which is what the backend counts
// (Go runes, backend/internal/content/limits.go). Array.from iterates code
// points. String.length counts UTF-16 units (an emoji would count 2) and
// Intl.Segmenter counts graphemes (a flag would count 1 where the backend
// counts 2), so both would disagree with the server.
export function runeCount(s: string): number {
  let n = 0
  for (const _ of s) n++ // string iteration is by code point, like Array.from
  return n
}

export const LIMITS = { sms: 160, subject: 80, emailBody: 5000, brief: 2000 } as const

export interface LimitCheck {
  count: number
  over: number
  ok: boolean
}

// checkLimit reports how far text is over a limit. It never cuts the text.
export function checkLimit(text: string, limit: number): LimitCheck {
  const count = runeCount(text)
  const over = Math.max(0, count - limit)
  return { count, over, ok: over === 0 }
}

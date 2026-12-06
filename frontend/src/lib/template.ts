import { LIMITS, runeCount, type LimitCheck } from './runes'

// Mirrors backend/internal/content/vars.go: {{ name }} with surrounding spaces
// trimmed, one known variable, and errors for an unknown name, an unclosed
// "{{", an empty "{{}}" and a stray "}}".
export const KNOWN_VARS = ['first_name'] as const

export interface TemplateReport {
  names: string[]
  unknown: string[]
  malformed: ('unclosed' | 'empty' | 'stray')[]
}

export function analyzeTemplate(tmpl: string): TemplateReport {
  const r: TemplateReport = { names: [], unknown: [], malformed: [] }
  let i = 0
  while (i < tmpl.length) {
    const rest = tmpl.slice(i)
    const open = rest.indexOf('{{')
    const close = rest.indexOf('}}')
    if (close >= 0 && (open < 0 || close < open)) {
      r.malformed.push('stray')
      i += close + 2
      continue
    }
    if (open < 0) break
    const after = rest.slice(open + 2)
    const end = after.indexOf('}}')
    if (end < 0) {
      r.malformed.push('unclosed')
      break
    }
    const name = after.slice(0, end).trim()
    if (name === '') r.malformed.push('empty')
    else if ((KNOWN_VARS as readonly string[]).includes(name)) {
      if (!r.names.includes(name)) r.names.push(name)
    } else if (!r.unknown.includes(name)) r.unknown.push(name)
    i += open + 2 + end + 2
  }
  return r
}

export type BriefProblem = 'empty' | 'too_long' | 'control'

// briefProblem applies the backend's brief rules (llm.ValidateBrief and
// campaign.checkBriefChars) so the form can explain instead of waiting for a 400.
export function briefProblem(s: string): BriefProblem | null {
  if (s.trim() === '') return 'empty'
  if (runeCount(s) > LIMITS.brief) return 'too_long'
  for (const ch of s) {
    const c = ch.codePointAt(0)!
    if (ch === '\n' || ch === '\r' || ch === '\t') continue
    if (c < 0x20 || (c >= 0x7f && c < 0xa0) || c === 0x2028 || c === 0x2029) return 'control'
  }
  return null
}

// The backend fills {{first_name}} with the recipient's name, or with this
// fallback when it is blank (content/vars.go: "Müşterimiz"), and measures the
// result against the longest name in the audience. Text over a limit even with
// the fallback length is certainly refused.
export const FIRST_NAME_FALLBACK_RUNES = 10

// nameRunes is the length the server counts {{first_name}} as, from a stored
// revision's max_first_name_runes (content/limits.go: worstValue). Anything
// unusable counts as the fallback.
export function nameRunes(stored: number | undefined): number {
  return typeof stored === 'number' && Number.isInteger(stored) && stored > FIRST_NAME_FALLBACK_RUNES ? stored : FIRST_NAME_FALLBACK_RUNES
}

// fillFirstName puts filler where the backend would put the recipient's name.
export function fillFirstName(s: string, filler: string): string {
  return s.replace(/\{\{\s*first_name\s*\}\}/g, () => filler)
}

export function estimateRunes(s: string, names: number): number {
  return runeCount(fillFirstName(s, 'x'.repeat(names)))
}

export function checkEstimate(text: string, limit: number, names: number): LimitCheck {
  const count = estimateRunes(text, names)
  const over = Math.max(0, count - limit)
  return { count, over, ok: over === 0 }
}

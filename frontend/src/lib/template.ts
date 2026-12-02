import { LIMITS, runeCount } from './runes'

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

import { describe, expect, it } from 'vitest'
import { runeCount } from './runes'
import { analyzeTemplate, briefProblem, estimateRunes, FIRST_NAME_FALLBACK_RUNES } from './template'

describe('analyzeTemplate', () => {
  it('finds distinct known variables in order, trimming spaces like the backend', () => {
    expect(analyzeTemplate('{{first_name}} x {{ first_name }}')).toEqual({ names: ['first_name'], unknown: [], malformed: [] })
  })

  it('reports unknown variables', () => {
    expect(analyzeTemplate('{{first_name}} {{city}} {{ city }} {{age}}').unknown).toEqual(['city', 'age'])
  })

  it('reports an unclosed, an empty and a stray marker', () => {
    expect(analyzeTemplate('hi {{first_name').malformed).toEqual(['unclosed'])
    expect(analyzeTemplate('hi {{ }}').malformed).toEqual(['empty'])
    expect(analyzeTemplate('hi }} there').malformed).toEqual(['stray'])
  })

  it('does not rescan text and finds nothing in plain text', () => {
    expect(analyzeTemplate('no variables, 100% {single} braces')).toEqual({ names: [], unknown: [], malformed: [] })
  })
})

describe('briefProblem', () => {
  const rune2000 = 'a'.repeat(2000)
  it('mirrors the backend rules', () => {
    expect(briefProblem('')).toBe('empty')
    expect(briefProblem('  \n\t ')).toBe('empty')
    expect(briefProblem('x')).toBeNull()
    expect(briefProblem(rune2000)).toBeNull()
    expect(briefProblem(rune2000 + 'a')).toBe('too_long')
    expect(briefProblem('😀'.repeat(2000))).toBeNull()
    expect(briefProblem('😀'.repeat(2001))).toBe('too_long')
  })

  it('allows newline, CR and tab but not other control characters', () => {
    expect(briefProblem('a\nb\r\nc\td')).toBeNull()
    expect(briefProblem('a\u0000b')).toBe('control')
    expect(briefProblem('a\u0007b')).toBe('control')
    expect(briefProblem('a\u007fb')).toBe('control')
    expect(briefProblem('a\u0085b')).toBe('control')
    expect(briefProblem('a b')).toBe('control')
    expect(briefProblem('a b')).toBe('control')
    expect(briefProblem('Samimi ama kısa olsun. İstanbul’daki')).toBeNull()
  })
})

describe('estimateRunes', () => {
  it('counts a known variable at its fallback length (10), not as typed (14)', () => {
    expect(estimateRunes('{{first_name}}')).toBe(10)
    expect(estimateRunes('{{ first_name }}')).toBe(10)
    expect(estimateRunes('{{first_name}}' + 'a'.repeat(150))).toBe(160)
    expect(estimateRunes('Hi {{first_name}}, {{first_name}}')).toBe(3 + 10 + 2 + 10)
  })

  it('counts unknown or malformed markers as typed and plain text in code points', () => {
    expect(estimateRunes('{{city}}')).toBe(8)
    expect(estimateRunes('{{first_name')).toBe(12)
    expect(estimateRunes('😀😀')).toBe(2)
  })

  it('the fallback length equals the backend fallback word', () => {
    expect(runeCount('Müşterimiz')).toBe(FIRST_NAME_FALLBACK_RUNES)
  })
})

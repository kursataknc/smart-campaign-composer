import { describe, expect, it } from 'vitest'
import { contrastRatio } from './contrast'

describe('contrastRatio', () => {
  it('matches known values', () => {
    expect(contrastRatio('#000000', '#ffffff')).toBeCloseTo(21, 1)
    expect(contrastRatio('#ffffff', '#ffffff')).toBeCloseTo(1, 5)
    expect(contrastRatio('#777777', '#ffffff')).toBeCloseTo(4.48, 1)
    expect(contrastRatio('#fff', '#000')).toBeCloseTo(21, 1)
  })
  it('is symmetric', () => {
    expect(contrastRatio('#1a56db', '#f4f6fb')).toBeCloseTo(contrastRatio('#f4f6fb', '#1a56db'), 6)
  })
})

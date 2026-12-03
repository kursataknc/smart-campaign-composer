import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { contrastRatio } from '../lib/contrast'
import { dark, light, textPairs, type Palette } from './tokens'

const css = readFileSync(resolve(import.meta.dirname, 'tokens.css'), 'utf8')
const kebab = (k: string) => k.replace(/[A-Z]/g, (c) => '-' + c.toLowerCase())

describe.each([
  ['light', light],
  ['dark', dark],
] as [string, Palette][])('%s palette', (name, p) => {
  it.each(textPairs)('%s on %s has contrast >= %f', (fg, bg, min) => {
    expect(contrastRatio(p[fg], p[bg]), `${name}: ${fg} on ${bg}`).toBeGreaterThanOrEqual(min)
  })

  it('is mirrored in tokens.css', () => {
    for (const [k, v] of Object.entries(p)) expect(css, `${name} --${kebab(k)}`).toContain(`--${kebab(k)}: ${v};`)
  })
})

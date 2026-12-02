import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

function files(dir: string): string[] {
  return readdirSync(dir).flatMap((f) => {
    const p = join(dir, f)
    return statSync(p).isDirectory() ? files(p) : [p]
  })
}

// Model text, the brief and error text must only ever be interpolated as text.
describe('source scan', () => {
  const src = resolve(import.meta.dirname, '..')
  const prod = files(src).filter((f) => /\.(vue|ts)$/.test(f) && !/\.test\.ts$/.test(f) && !f.includes('/test/'))

  it('finds the production sources', () => {
    expect(prod.length).toBeGreaterThan(10)
  })

  it.each([['v-html'], ['innerHTML'], ['outerHTML'], ['insertAdjacentHTML'], ['document.write'], ['eval('], ['new Function']])('has no %s', (needle) => {
    const hits = prod.filter((f) => readFileSync(f, 'utf8').includes(needle))
    expect(hits).toEqual([])
  })
})

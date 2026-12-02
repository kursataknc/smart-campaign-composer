import { describe, expect, it } from 'vitest'

describe('toolchain', () => {
  it('runs in jsdom with Vite env available', () => {
    expect(document.body).toBeTruthy()
    expect(import.meta.env).toBeDefined()
  })
})

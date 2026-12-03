import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import ModeBadge from './ModeBadge.vue'

describe('ModeBadge', () => {
  it('says demo mode for the demo model', () => {
    expect(mount(ModeBadge, { props: { model: 'demo' } }).text()).toBe('Demo mode (mock LLM, no API key)')
  })

  it('names a real model', () => {
    expect(mount(ModeBadge, { props: { model: 'claude-sonnet-5-5' } }).text()).toBe('Claude: claude-sonnet-5-5')
  })

  it('renders the model name as text only', () => {
    const w = mount(ModeBadge, { props: { model: '<img src=x onerror=alert(1)>' } })
    expect(w.find('img').exists()).toBe(false)
    expect(w.text()).toContain('<img src=x onerror=alert(1)>')
  })
})

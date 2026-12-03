import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { nextTick } from 'vue'
import StepCard from './StepCard.vue'

describe('StepCard', () => {
  it('is a labelled region with a numbered heading', () => {
    const w = mount(StepCard, { props: { n: 2, title: 'Audience', state: 'active' }, slots: { default: '<p>body</p>' } })
    const h = w.find('h2')
    expect(h.text()).toContain('Audience')
    expect(w.find('section').attributes('aria-labelledby')).toBe(h.attributes('id'))
    expect(w.attributes('data-state')).toBe('active')
  })

  it('moves focus to its heading when it becomes active', async () => {
    const w = mount(StepCard, { props: { n: 3, title: 'Content', state: 'todo' }, attachTo: document.body })
    await w.setProps({ state: 'active' })
    await nextTick()
    expect(document.activeElement).toBe(w.find('h2').element)
    w.unmount()
  })

  it('does not steal focus when it is active on first render', async () => {
    const input = document.createElement('input')
    document.body.appendChild(input)
    input.focus()
    const w = mount(StepCard, { props: { n: 1, title: 'Brief', state: 'active' }, attachTo: document.body })
    await nextTick()
    expect(document.activeElement).toBe(input)
    w.unmount()
    input.remove()
  })
})

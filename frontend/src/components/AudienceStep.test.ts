import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { expectNoA11yViolations } from '../test/axe'
import { emptyAudience, makeCampaign } from '../test/fakes'
import AudienceStep from './AudienceStep.vue'

const demoRule = {
  and: [
    { field: 'city', op: 'eq', value: 'Istanbul' },
    { exists: { relation: 'cart_events', within_days: 30, where: [{ field: 'event_type', op: 'eq', value: 'added' }] } },
    { not_exists: { relation: 'orders', within_days: 30 } },
  ],
}

describe('AudienceStep', () => {
  it('shows the sizes, the readable summary and the raw rule', async () => {
    const c = makeCampaign({ segment: { rule: demoRule, audience: { sms: 40, email: 60, total: 100 }, warnings: [] } })
    const w = mount(AudienceStep, { props: { campaign: c } })
    expect(w.get('[data-test=total]').text()).toContain('100')
    expect(w.get('[data-test=sms]').text()).toContain('40')
    expect(w.get('[data-test=email]').text()).toContain('60')
    expect(w.findAll('[data-test=summary] li').map((l) => l.text())).toEqual(['lives in Istanbul', 'added a product to the cart in the last 30 days', 'placed no order in the last 30 days'])
    const details = w.get('details')
    expect(details.get('summary').text()).toMatch(/raw rule/i)
    expect(JSON.parse(details.get('pre').text())).toEqual(demoRule)
    expect(w.find('[role=alert]').exists()).toBe(false)
    await expectNoA11yViolations(w.element)
  })

  it('shows the brief and the empty_audience warning visibly, and says approval is closed', async () => {
    const c = makeCampaign({ segment: emptyAudience() })
    const w = mount(AudienceStep, { props: { campaign: c } })
    const alert = w.get('[role=alert]')
    expect(alert.text()).toMatch(/nobody can receive/i)
    expect(alert.text()).toMatch(/cannot be approved/i)
    await expectNoA11yViolations(w.element)
  })

  it('renders a brief and a rule value with markup as inert text', () => {
    const evil = '<img src=x onerror=alert(1)><script>alert(2)</script>'
    const c = makeCampaign({ brief: evil, segment: { rule: { field: 'city', op: 'eq', value: evil }, audience: { sms: 1, email: 1, total: 1 }, warnings: [] } })
    const w = mount(AudienceStep, { props: { campaign: c } })
    expect(w.find('img').exists()).toBe(false)
    expect(w.find('script').exists()).toBe(false)
    expect(w.text()).toContain(evil)
  })

  it('shows an empty state when the campaign has no audience yet', () => {
    const w = mount(AudienceStep, { props: { campaign: makeCampaign({ segment: null }) } })
    expect(w.text()).toMatch(/no audience/i)
  })
})

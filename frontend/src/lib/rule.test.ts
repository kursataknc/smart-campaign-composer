import { describe, expect, it } from 'vitest'
import { describeRule } from './rule'

const demo = {
  and: [
    { field: 'city', op: 'eq', value: 'Istanbul' },
    { exists: { relation: 'cart_events', within_days: 30, where: [{ field: 'event_type', op: 'eq', value: 'added' }] } },
    { not_exists: { relation: 'orders', within_days: 30 } },
  ],
}

describe('describeRule', () => {
  it('describes the demo rule as one line per top-level condition', () => {
    expect(describeRule(demo)).toEqual(['lives in Istanbul', 'added a product to the cart in the last 30 days', 'placed no order in the last 30 days'])
  })

  it('describes field conditions', () => {
    expect(describeRule({ field: 'city', op: 'neq', value: 'Ankara' })).toEqual(['does not live in Ankara'])
    expect(describeRule({ field: 'city', op: 'in', value: ['Izmir', 'Bursa', 'Adana'] })).toEqual(['lives in Izmir, Bursa or Adana'])
    expect(describeRule({ field: 'language', op: 'eq', value: 'tr' })).toEqual(['speaks tr'])
  })

  it('describes relations with filters', () => {
    expect(describeRule({ exists: { relation: 'orders', within_days: 7, where: [{ field: 'total', op: 'gte', value: 100 }] } })).toEqual([
      'placed an order with a total of at least 100 in the last 7 days',
    ])
    expect(describeRule({ exists: { relation: 'cart_events', within_days: 1, where: [{ field: 'category', op: 'eq', value: 'shoes' }] } })).toEqual([
      'had a cart event in category shoes in the last day',
    ])
  })

  it('describes or and not inline', () => {
    expect(describeRule({ or: [{ field: 'city', op: 'eq', value: 'A' }, { field: 'city', op: 'eq', value: 'B' }] })).toEqual(['either lives in A or lives in B'])
    expect(describeRule({ not: { field: 'language', op: 'eq', value: 'en' } })).toEqual(['not: speaks en'])
  })

  it('never throws on an unknown shape', () => {
    expect(describeRule({ weird: true })).toEqual(['Unrecognised condition'])
    expect(describeRule(null)).toEqual(['Unrecognised condition'])
    expect(describeRule({ and: [{ field: 'city', op: 'zzz', value: 1 }] })).toEqual(['Unrecognised condition'])
    expect(describeRule('text')).toEqual(['Unrecognised condition'])
  })

  it('stays text: markup in a value is returned as plain characters', () => {
    expect(describeRule({ field: 'city', op: 'eq', value: '<script>x</script>' })).toEqual(['lives in <script>x</script>'])
  })
})

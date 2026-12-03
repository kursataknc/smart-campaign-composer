// describeRule turns the validated segment rule (backend/internal/segment/dsl.go)
// into plain English for the marketer. It only ever returns text, and an
// unknown shape becomes "Unrecognised condition" instead of an exception, so a
// future DSL addition degrades safely.
const UNKNOWN = 'Unrecognised condition'

type Obj = Record<string, unknown>
const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v)
const scalar = (v: unknown): string | null => (typeof v === 'string' || typeof v === 'number' ? String(v) : null)

function list(values: string[]): string {
  return values.length <= 1 ? (values[0] ?? '') : `${values.slice(0, -1).join(', ')} or ${values[values.length - 1]}`
}

function window(n: unknown): string | null {
  if (typeof n !== 'number' || !Number.isInteger(n) || n < 1) return null
  return n === 1 ? 'in the last day' : `in the last ${n} days`
}

function userField(n: Obj): string | null {
  const field = n.field
  const op = n.op
  if ((field !== 'city' && field !== 'language') || typeof op !== 'string') return null
  const [yes, no] = field === 'city' ? ['lives in', 'does not live in'] : ['speaks', 'does not speak']
  if (op === 'in') {
    if (!Array.isArray(n.value)) return null
    const vals = n.value.map(scalar)
    return vals.length > 0 && vals.every((v) => v !== null) ? `${yes} ${list(vals as string[])}` : null
  }
  const v = scalar(n.value)
  if (v === null) return null
  if (op === 'eq') return `${yes} ${v}`
  if (op === 'neq') return `${no} ${v}`
  return null
}

const totalOps: Record<string, string> = { gt: 'above', gte: 'of at least', lt: 'below', lte: 'of at most' }

function relation(r: unknown, negate: boolean): string | null {
  if (!isObj(r)) return null
  const win = window(r.within_days)
  if (win === null) return null
  const where = Array.isArray(r.where) ? r.where : []
  let eventType = ''
  let category = ''
  let total = ''
  for (const c of where) {
    if (!isObj(c)) return null
    const v = scalar(c.value)
    if (v === null || typeof c.op !== 'string') return null
    if (c.field === 'event_type' && c.op === 'eq') eventType = v
    else if (c.field === 'category' && c.op === 'eq') category = v
    else if (c.field === 'total' && c.op in totalOps) total = `with a total ${totalOps[c.op]} ${v}`
    else return null
  }
  let head: string
  if (r.relation === 'orders') {
    if (category || eventType) return null
    head = (negate ? 'placed no order' : 'placed an order') + (total ? ` ${total}` : '')
  } else if (r.relation === 'cart_events') {
    if (total) return null
    if (eventType === 'added') head = negate ? 'added nothing to the cart' : 'added a product to the cart'
    else if (eventType === 'removed') head = negate ? 'removed nothing from the cart' : 'removed a product from the cart'
    else if (eventType === '') head = negate ? 'had no cart event' : 'had a cart event'
    else return null
    if (category) head += ` in category ${category}`
  } else return null
  return `${head} ${win}`
}

function node(n: unknown): string {
  if (!isObj(n)) return UNKNOWN
  if (Array.isArray(n.and)) return n.and.map(node).join(' and ')
  if (Array.isArray(n.or)) return 'either ' + n.or.map(node).join(' or ')
  if (n.not !== undefined) return 'not: ' + node(n.not)
  if (n.exists !== undefined) return relation(n.exists, false) ?? UNKNOWN
  if (n.not_exists !== undefined) return relation(n.not_exists, true) ?? UNKNOWN
  return userField(n) ?? UNKNOWN
}

export function describeRule(rule: unknown): string[] {
  if (isObj(rule) && Array.isArray(rule.and) && rule.and.length > 0) return rule.and.map(node)
  return [node(rule)]
}

export const stripeMethods = ['alipay', 'wechat_pay', 'card', 'link', 'amazon_pay', 'cashapp', 'klarna', 'paypal'] as const

export function normalizeStripeMethods(values: string[]) {
  return [...new Set(values.flatMap(value => value.toLowerCase().split(/[,，\s]+/)).filter(Boolean))]
}

export function readStripeMethods(raw: unknown) {
  const methods = normalizeStripeMethods(Array.isArray(raw) ? raw.filter(v => typeof v === 'string') : [])
  const known = new Set<string>(stripeMethods)
  return {
    selected: methods.filter(method => known.has(method)),
    extra: methods.filter(method => !known.has(method)).join(', '),
  }
}

export const stripeEvents = [
  'checkout.session.completed',
  'checkout.session.async_payment_succeeded',
  'checkout.session.async_payment_failed',
  'checkout.session.expired',
]

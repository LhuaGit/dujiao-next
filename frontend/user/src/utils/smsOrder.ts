const SMS_PANEL_ELIGIBLE_STATUSES = new Set([
  'paid',
  'fulfilling',
  'partially_delivered',
  'delivered',
  'completed',
])

export function orderHasSmsItems(order: any): boolean {
  if (!order) return false
  const items = Array.isArray(order.items) ? order.items : []
  if (items.some((item: any) => String(item?.fulfillment_type || '').trim() === 'sms')) {
    return true
  }
  const children = Array.isArray(order.children) ? order.children : []
  return children.some(
    (child: any) =>
      Array.isArray(child?.items) &&
      child.items.some((item: any) => String(item?.fulfillment_type || '').trim() === 'sms'),
  )
}

export function isSmsPanelEligible(order: any): boolean {
  if (!order?.order_no) return false
  if (!orderHasSmsItems(order)) return false
  return SMS_PANEL_ELIGIBLE_STATUSES.has(String(order.status || '').trim())
}

export function scrollToSmsPanel(): void {
  if (typeof document === 'undefined') return
  const el = document.getElementById('sms-receive-panel')
  if (!el) return
  el.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

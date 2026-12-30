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

const SMS_INACTIVE_SESSION_STATUSES = new Set(['expired', 'canceled', 'failed'])

const SMS_SESSION_ERROR_KEY_MAP: Record<string, string> = {
  upstream_temporarily_unavailable: 'smsReceive.sessionErrors.upstream_temporarily_unavailable',
  no_numbers_available: 'smsReceive.sessionErrors.no_numbers_available',
  early_cancel_denied: 'smsReceive.sessionErrors.early_cancel_denied',
  cancel_refused: 'smsReceive.sessionErrors.cancel_refused',
}

export function isSmsSessionInactive(status?: string | null): boolean {
  return SMS_INACTIVE_SESSION_STATUSES.has(String(status || '').trim().toLowerCase())
}

export function resolveSmsSessionErrorKey(rawError?: string | null): string | null {
  const normalized = String(rawError || '').trim().toLowerCase()
  if (!normalized) return null
  return SMS_SESSION_ERROR_KEY_MAP[normalized] || 'smsReceive.sessionErrors.unknown'
}

export function scrollToSmsPanel(): void {
  if (typeof document === 'undefined') return
  const el = document.getElementById('sms-receive-panel')
  if (!el) return
  el.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

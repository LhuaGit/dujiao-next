import type { TranslateFn } from './status'

export type FulfillmentLabelScope = 'orderDetail' | 'admin.orders'

export const isSemiAutoManualFulfillmentType = (type?: string): boolean => {
  return String(type || '').trim() === 'xxchun-manual'
}

export const isManualLikeFulfillmentType = (type?: string): boolean => {
  const normalized = String(type || '').trim()
  return normalized === 'manual' || isSemiAutoManualFulfillmentType(normalized)
}

export const usesManualStockFulfillmentType = (type?: string): boolean => {
  const normalized = String(type || '').trim()
  return isManualLikeFulfillmentType(normalized) || normalized === 'sms'
}

export const fulfillmentTypeLabel = (t: TranslateFn, type?: string, scope: FulfillmentLabelScope = 'orderDetail') => {
  if (!type) return '-'
  const baseKey = `${scope}.fulfillmentTypes`
  const map: Record<string, string> = {
    manual: t(`${baseKey}.manual`),
    auto: t(`${baseKey}.auto`),
    sms: t(`${baseKey}.sms`),
    'xxchun-manual': t(`${baseKey}.xxchunManual`),
  }
  return map[type] || type
}

export const fulfillmentStatusLabel = (
  t: TranslateFn,
  status?: string,
  scope: FulfillmentLabelScope = 'orderDetail'
) => {
  if (!status) return '-'
  const baseKey = `${scope}.fulfillmentStatuses`
  const map: Record<string, string> = {
    pending: t(`${baseKey}.pending`),
    delivered: t(`${baseKey}.delivered`),
  }
  return map[status] || status
}

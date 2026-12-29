export function parseAffiliateRate(raw: unknown): number | null {
  if (raw === null || raw === undefined || raw === '') return null
  const parsed = Number(raw)
  if (!Number.isFinite(parsed)) return null
  return Math.round(parsed * 100) / 100
}

export function formatAffiliateRateValue(raw: unknown): string {
  const rate = parseAffiliateRate(raw)
  if (rate === null) return ''
  return String(Number(rate.toFixed(2)))
}

export function validateAffiliateRateInput(raw: unknown): { valid: boolean; value: number | null } {
  if (raw === null || raw === undefined || String(raw).trim() === '') {
    return { valid: false, value: null }
  }
  const parsed = Number(raw)
  if (!Number.isFinite(parsed) || parsed < 0 || parsed > 100) {
    return { valid: false, value: null }
  }
  return { valid: true, value: Math.round(parsed * 100) / 100 }
}

import { describe, expect, it } from 'vitest'
import { formatAffiliateRateValue, parseAffiliateRate, validateAffiliateRateInput } from './affiliateRate'

describe('affiliateRate utils', () => {
  it('parses nullable and numeric commission rate values', () => {
    expect(parseAffiliateRate(null)).toBeNull()
    expect(parseAffiliateRate(undefined)).toBeNull()
    expect(parseAffiliateRate('')).toBeNull()
    expect(parseAffiliateRate('0.00')).toBe(0)
    expect(parseAffiliateRate('25.50')).toBe(25.5)
    expect(parseAffiliateRate(12.345)).toBe(12.35)
    expect(parseAffiliateRate('abc')).toBeNull()
  })

  it('formats commission rate values without trailing zeroes', () => {
    expect(formatAffiliateRateValue(null)).toBe('')
    expect(formatAffiliateRateValue('0.00')).toBe('0')
    expect(formatAffiliateRateValue('25.00')).toBe('25')
    expect(formatAffiliateRateValue('12.50')).toBe('12.5')
    expect(formatAffiliateRateValue('12.35')).toBe('12.35')
  })

  it('validates commission rate bounds 0-100', () => {
    expect(validateAffiliateRateInput('')).toEqual({ valid: false, value: null })
    expect(validateAffiliateRateInput(-0.01)).toEqual({ valid: false, value: null })
    expect(validateAffiliateRateInput(100.01)).toEqual({ valid: false, value: null })
    expect(validateAffiliateRateInput('not-a-number')).toEqual({ valid: false, value: null })
    expect(validateAffiliateRateInput(0)).toEqual({ valid: true, value: 0 })
    expect(validateAffiliateRateInput('25.5')).toEqual({ valid: true, value: 25.5 })
    expect(validateAffiliateRateInput(100)).toEqual({ valid: true, value: 100 })
  })
})

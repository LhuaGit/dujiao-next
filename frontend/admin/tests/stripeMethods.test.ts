import { describe, expect, it } from 'vitest'
import { normalizeStripeMethods, readStripeMethods } from '../src/utils/stripeMethods'

describe('Stripe channel settings', () => {
  it('defaults to dynamic methods and can clear an old filter', () => {
    expect(readStripeMethods(undefined)).toEqual({ selected: [], extra: '' })
    expect(normalizeStripeMethods(['', ' , '])).toEqual([])
  })

  it('round-trips existing and custom codes without duplicates', () => {
    const { selected, extra } = readStripeMethods(['WECHAT_PAY', 'card', 'pix', 'card', ' ideal '])
    expect(selected).toEqual(['wechat_pay', 'card'])
    expect(extra).toBe('pix, ideal')
    expect(normalizeStripeMethods([...selected, extra, 'alipay，PIX'])).toEqual(['wechat_pay', 'card', 'pix', 'ideal', 'alipay'])
  })
})

import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import {
  isSmsSessionInactive,
  resolveSmsSessionErrorKey,
} from '../src/utils/smsOrder.ts'

test('resolveSmsSessionErrorKey maps sanitized backend error codes to i18n keys', () => {
  assert.equal(
    resolveSmsSessionErrorKey('upstream_temporarily_unavailable'),
    'smsReceive.sessionErrors.upstream_temporarily_unavailable',
  )
  assert.equal(
    resolveSmsSessionErrorKey('  NO_NUMBERS_AVAILABLE  '),
    'smsReceive.sessionErrors.no_numbers_available',
  )
  assert.equal(
    resolveSmsSessionErrorKey('early_cancel_denied'),
    'smsReceive.sessionErrors.early_cancel_denied',
  )
  assert.equal(
    resolveSmsSessionErrorKey('cancel_refused'),
    'smsReceive.sessionErrors.cancel_refused',
  )
  assert.equal(
    resolveSmsSessionErrorKey('some_unexpected_code'),
    'smsReceive.sessionErrors.unknown',
  )
  assert.equal(resolveSmsSessionErrorKey(''), null)
  assert.equal(resolveSmsSessionErrorKey('   '), null)
  assert.equal(resolveSmsSessionErrorKey(undefined), null)
})

test('isSmsSessionInactive identifies expired, canceled, and failed sessions', () => {
  assert.equal(isSmsSessionInactive('expired'), true)
  assert.equal(isSmsSessionInactive('canceled'), true)
  assert.equal(isSmsSessionInactive('failed'), true)
  assert.equal(isSmsSessionInactive('FAILED'), true)
  assert.equal(isSmsSessionInactive('pending'), false)
  assert.equal(isSmsSessionInactive('waiting_code'), false)
  assert.equal(isSmsSessionInactive('switching'), false)
  assert.equal(isSmsSessionInactive('completed'), false)
  assert.equal(isSmsSessionInactive(''), false)
})

test('all three user locale files define friendly SMS session error translations', () => {
  const locales = ['zh-CN', 'zh-TW', 'en-US']
  const requiredErrorKeys = [
    'upstream_temporarily_unavailable',
    'no_numbers_available',
    'early_cancel_denied',
    'cancel_refused',
    'unknown',
  ]

  for (const locale of locales) {
    const filePath = resolve(process.cwd(), 'src/i18n/locales', `${locale}.json`)
    const data = JSON.parse(readFileSync(filePath, 'utf8'))
    assert.ok(
      typeof data.smsReceive?.phoneNotAssigned === 'string' && data.smsReceive.phoneNotAssigned.trim().length > 0,
      `${locale}: missing smsReceive.phoneNotAssigned`,
    )
    for (const key of requiredErrorKeys) {
      const value = data.smsReceive?.sessionErrors?.[key]
      assert.ok(
        typeof value === 'string' && value.trim().length > 0,
        `${locale}: missing smsReceive.sessionErrors.${key}`,
      )
    }
  }
})

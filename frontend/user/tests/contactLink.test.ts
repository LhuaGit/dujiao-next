import assert from 'node:assert/strict'
import test from 'node:test'
import { getQQLabel, getQQLink } from '../src/utils/contactLink.ts'

test('getQQLink formats plain QQ numbers and preserves allowed QQ links', () => {
  assert.equal(
    getQQLink('123456789'),
    'https://wpa.qq.com/msgrd?v=3&uin=123456789&site=qq&menu=yes',
  )
  assert.equal(getQQLink('https://qm.qq.com/q/abcDEF123'), 'https://qm.qq.com/q/abcDEF123')
  assert.equal(getQQLink('tencent://message/?uin=123456789'), 'tencent://message/?uin=123456789')
})

test('getQQLink rejects unsafe or invalid QQ values', () => {
  assert.equal(getQQLink(''), '')
  assert.equal(getQQLink('01234'), '')
  assert.equal(getQQLink('1234'), '')
  assert.equal(getQQLink('javascript:alert(1)'), '')
  assert.equal(getQQLink('http://wpa.qq.com/msgrd?v=3&uin=123456'), '')
})

test('getQQLabel shows number for plain QQ and generic label for links', () => {
  assert.equal(getQQLabel('123456789'), 'QQ 123456789')
  assert.equal(getQQLabel('https://qm.qq.com/q/abcDEF123'), 'QQ')
})

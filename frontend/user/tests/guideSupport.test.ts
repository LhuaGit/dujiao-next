import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import {
  CHATGPT_LOGIN_URL,
  CHATGPT_SESSION_URL,
  resolveSupportChannels,
} from '../src/utils/guideSupport.ts'

test('resolveSupportChannels filters unsafe URLs and orders support channels predictably', () => {
  const channels = resolveSupportChannels(
    {
      support_url: 'https://help.example.com/chat',
      telegram: 'https://t.me/cloudbox_support',
      whatsapp: 'javascript:alert(1)',
      qq: '1219550675',
      email: 'support@example.com',
    },
    { supportUrl: '在线客服', email: '联系邮箱' },
  )

  assert.deepEqual(
    channels.map((item) => item.key),
    ['support_url', 'telegram', 'qq', 'email'],
  )
  assert.equal(channels[0].label, '在线客服')
  assert.equal(channels[2].href, 'https://wpa.qq.com/msgrd?v=3&uin=1219550675&site=qq&menu=yes')
  assert.equal(channels[2].copyValue, '1219550675')
  assert.equal(channels[3].href, 'mailto:support@example.com')
  assert.equal(CHATGPT_LOGIN_URL, 'https://chatgpt.com')
  assert.equal(CHATGPT_SESSION_URL, 'https://chatgpt.com/api/auth/session')
})

test('resolveSupportChannels returns empty list when contact config is missing or empty', () => {
  assert.deepEqual(resolveSupportChannels(undefined), [])
  assert.deepEqual(resolveSupportChannels({}), [])
})

test('all three user locale files define complete nav.guide and guide translations with identical key sets', () => {
  const flattenKeys = (obj: Record<string, unknown>, prefix = ''): string[] => {
    const out: string[] = []
    for (const [k, v] of Object.entries(obj)) {
      const next = prefix ? `${prefix}.${k}` : k
      if (v && typeof v === 'object' && !Array.isArray(v)) {
        out.push(...flattenKeys(v as Record<string, unknown>, next))
      } else {
        out.push(next)
      }
    }
    return out.sort()
  }

  const locales = ['zh-CN', 'zh-TW', 'en-US']
  const parsed = locales.map((locale) => {
    const filePath = resolve(process.cwd(), 'src/i18n/locales', `${locale}.json`)
    return { locale, data: JSON.parse(readFileSync(filePath, 'utf8')) }
  })

  for (const { locale, data } of parsed) {
    assert.ok(typeof data.nav?.guide === 'string' && data.nav.guide.trim().length > 0, `${locale}: missing nav.guide`)
    assert.ok(data.guide && typeof data.guide === 'object', `${locale}: missing guide namespace`)
    assert.ok(
      typeof data.guide.trustBanner?.headline === 'string' && data.guide.trustBanner.headline.trim().length > 0,
      `${locale}: missing guide.trustBanner.headline`,
    )
    assert.ok(
      typeof data.guide.session?.step1Heading === 'string' && data.guide.session.step1Heading.trim().length > 0,
      `${locale}: missing guide.session.step1Heading`,
    )
  }

  const baseKeys = flattenKeys(parsed[0].data)
  for (let i = 1; i < parsed.length; i++) {
    assert.deepEqual(
      flattenKeys(parsed[i].data),
      baseKeys,
      `${parsed[i].locale} locale keys diverge from zh-CN`,
    )
  }
})

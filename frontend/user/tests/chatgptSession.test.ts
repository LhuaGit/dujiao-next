import test from 'node:test'
import assert from 'node:assert/strict'
import {
  collectChatGPTSessionItems,
  isChatGPTSeriesProduct,
  isPaidChatGPTPlan,
  orderHasChatGPTSessionPanel,
  parseChatGPTSession,
} from '../src/utils/chatgptSession.ts'

function makeJwt(claims: Record<string, unknown>): string {
  const encode = (obj: unknown) =>
    Buffer.from(JSON.stringify(obj))
      .toString('base64')
      .replace(/\+/g, '-')
      .replace(/\//g, '_')
      .replace(/=+$/g, '')
  return `${encode({ alg: 'RS256', typ: 'JWT' })}.${encode(claims)}.sig`
}

test('parseChatGPTSession detects free and paid plans from session JSON and JWT claims', () => {
  const nowMs = Date.parse('2026-12-30T04:00:00Z')
  const freeJwt = makeJwt({
    'https://api.openai.com/auth': {
      chatgpt_plan_type: 'free',
      chatgpt_account_id: 'acct-free-1',
    },
    'https://api.openai.com/profile': {
      email: 'free@example.com',
    },
    exp: Math.floor(nowMs / 1000) + 3600,
  })
  const freeRes = parseChatGPTSession(
    JSON.stringify({
      user: { id: 'user-1', email: 'free@example.com' },
      expires: '2027-01-15T00:00:00.000Z',
      accessToken: freeJwt,
    }),
    { nowMs },
  )
  assert.equal(freeRes.ok, true)
  assert.equal(freeRes.data?.email, 'free@example.com')
  assert.equal(freeRes.data?.planType, 'free')
  assert.equal(isPaidChatGPTPlan(freeRes.data?.planType), false)

  const proJwt = makeJwt({
    'https://api.openai.com/auth': {
      chatgpt_plan_type: 'pro',
      chatgpt_subscription_active_until: '2027-01-30T00:00:00Z',
    },
    exp: Math.floor(nowMs / 1000) + 7200,
  })
  const proRes = parseChatGPTSession(
    JSON.stringify({
      user: { email: 'pro@example.com' },
      account: { id: 'acct-pro-1', planType: 'pro' },
      accessToken: proJwt,
    }),
    { nowMs },
  )
  assert.equal(proRes.ok, true)
  assert.equal(proRes.data?.planType, 'pro')
  assert.equal(proRes.data?.subscriptionUntil, '2027-01-30T00:00:00Z')
  assert.equal(isPaidChatGPTPlan(proRes.data?.planType), true)
})

test('parseChatGPTSession rejects empty, invalid, and expired sessions', () => {
  const nowMs = Date.parse('2026-12-30T04:00:00Z')
  assert.equal(parseChatGPTSession('', { nowMs }).errorCode, 'empty')
  assert.equal(parseChatGPTSession('{}', { nowMs }).errorCode, 'missing_token')
  assert.equal(parseChatGPTSession('not-json', { nowMs }).errorCode, 'invalid_json')

  const expiredJwt = makeJwt({
    'https://api.openai.com/auth': { chatgpt_plan_type: 'plus' },
    exp: Math.floor(nowMs / 1000) - 60,
  })
  const expiredRes = parseChatGPTSession(
    JSON.stringify({
      user: { email: 'expired@example.com' },
      accessToken: expiredJwt,
    }),
    { nowMs },
  )
  assert.equal(expiredRes.ok, false)
  assert.equal(expiredRes.errorCode, 'expired')
  assert.equal(expiredRes.data?.email, 'expired@example.com')
  assert.equal(expiredRes.data?.planType, 'plus')
})

test('collectChatGPTSessionItems extracts eligible manual ChatGPT items across child orders', () => {
  const unpaid = {
    status: 'pending_payment',
    items: [{ chatgpt_session_eligible: true, chatgpt_session_status: 'pending_submission' }],
  }
  assert.equal(orderHasChatGPTSessionPanel(unpaid), false)

  const fulfilling = {
    status: 'fulfilling',
    children: [
      {
        order_no: 'DJ-CHILD-1',
        items: [
          {
            title: { 'zh-CN': 'ChatGPT Plus 月付直充' },
            chatgpt_session_eligible: true,
            chatgpt_session_status: 'queued',
            chatgpt_session_summary: { email: 'buyer@example.com', plan_type: 'free' },
          },
        ],
      },
    ],
  }
  assert.equal(orderHasChatGPTSessionPanel(fulfilling), true)
  const items = collectChatGPTSessionItems(fulfilling)
  assert.equal(items.length, 1)
  assert.equal(items[0].childOrderNo, 'DJ-CHILD-1')
  assert.equal(items[0].status, 'queued')
  assert.equal(items[0].summary?.email, 'buyer@example.com')
})

test('isChatGPTSeriesProduct matches ChatGPT category or product slugs and rejects unrelated products', () => {
  assert.equal(isChatGPTSeriesProduct({ category: { slug: 'chatgpt-series' } }), true)
  assert.equal(
    isChatGPTSeriesProduct({ category: { slug: 'ai-plans', name: { 'zh-CN': 'ChatGPT 系列' } } }),
    true,
  )
  assert.equal(isChatGPTSeriesProduct({ slug: 'chatgpt-plus', category: { slug: 'misc' } }), true)
  assert.equal(
    isChatGPTSeriesProduct({ slug: 'spotify-vip', category: { slug: 'music', name: { 'zh-CN': '音乐会员' } } }),
    false,
  )
  assert.equal(isChatGPTSeriesProduct(null), false)
})

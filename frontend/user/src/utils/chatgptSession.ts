export interface ParsedChatGPTSession {
  email: string
  planType: string
  accountId: string
  userId: string
  subscriptionUntil: string
  expiresAt: string
  isExpired: boolean
  isFullSessionJson: boolean
}

export type ChatGPTSessionParseError =
  | 'empty'
  | 'too_large'
  | 'invalid_json'
  | 'missing_token'
  | 'missing_identity'
  | 'expired'

export interface ChatGPTSessionParseResult {
  ok: boolean
  errorCode?: ChatGPTSessionParseError
  data?: ParsedChatGPTSession
}

export interface ChatGPTSessionOrderItemTarget {
  key: string
  childOrderNo: string
  itemIndex: number
  title: any
  skuSnapshot: any
  status: 'pending_submission' | 'queued' | 'completed' | ''
  summary: {
    email?: string
    plan_type?: string
    account_id?: string
    subscription_until?: string
    expires_at?: string
    submitted_at?: string
  } | null
}

const MAX_SESSION_BYTES = 65536

const ELIGIBLE_ORDER_STATUSES = new Set([
  'paid',
  'fulfilling',
  'partially_delivered',
  'delivered',
  'completed',
])

function decodeBase64UrlToUtf8(segment: string): string | null {
  try {
    const normalized = segment.replace(/-/g, '+').replace(/_/g, '/')
    const padLen = (4 - (normalized.length % 4)) % 4
    const padded = normalized + '='.repeat(padLen)
    const binary = atob(padded)
    const bytes = new Uint8Array(binary.length)
    for (let i = 0; i < binary.length; i++) {
      bytes[i] = binary.charCodeAt(i)
    }
    return new TextDecoder().decode(bytes)
  } catch {
    return null
  }
}

function decodeJwtPayload(token: string): Record<string, any> | null {
  const trimmed = String(token || '').trim()
  const parts = trimmed.split('.')
  if (parts.length !== 3 || !parts[0] || !parts[1] || !parts[2]) {
    return null
  }
  const decoded = decodeBase64UrlToUtf8(parts[1])
  if (!decoded) return null
  try {
    const parsed = JSON.parse(decoded)
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed : null
  } catch {
    return null
  }
}

function pickString(...values: unknown[]): string {
  for (const val of values) {
    if (typeof val === 'string' && val.trim()) {
      return val.trim()
    }
  }
  return ''
}

export function normalizeChatGPTPlanType(raw?: string | null): string {
  const val = String(raw || '').trim().toLowerCase()
  if (!val) return ''
  if (['free', 'go', 'plus', 'pro', 'team', 'enterprise', 'edu'].includes(val)) {
    return val
  }
  if (val.startsWith('chatgpt')) {
    const trimmed = val.slice('chatgpt'.length).replace(/^[\s_-]+/, '')
    if (trimmed) return trimmed
  }
  return val
}

export function isPaidChatGPTPlan(planType?: string | null): boolean {
  const normalized = normalizeChatGPTPlanType(planType)
  return Boolean(normalized && normalized !== 'free' && normalized !== 'unknown')
}

export function parseChatGPTSession(
  raw: string,
  options: { nowMs?: number; allowBareJwt?: boolean } = {},
): ChatGPTSessionParseResult {
  const cleaned = String(raw || '').replace(/^\uFEFF/, '').trim()
  if (!cleaned) {
    return { ok: false, errorCode: 'empty' }
  }
  if (cleaned.length > MAX_SESSION_BYTES) {
    return { ok: false, errorCode: 'too_large' }
  }

  let doc: Record<string, any> | null = null
  let jwtClaims: Record<string, any> | null = null
  let isFullSessionJson = false

  if (cleaned.startsWith('{')) {
    try {
      const parsed = JSON.parse(cleaned)
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        return { ok: false, errorCode: 'invalid_json' }
      }
      doc = parsed
      isFullSessionJson = true
    } catch {
      return { ok: false, errorCode: 'invalid_json' }
    }
    const accessToken = pickString(doc?.accessToken, doc?.access_token)
    jwtClaims = decodeJwtPayload(accessToken)
    if (!jwtClaims) {
      return { ok: false, errorCode: 'missing_token' }
    }
  } else if (options.allowBareJwt) {
    jwtClaims = decodeJwtPayload(cleaned)
    if (!jwtClaims) {
      return { ok: false, errorCode: 'invalid_json' }
    }
  } else {
    return { ok: false, errorCode: 'invalid_json' }
  }

  const userObj = doc?.user && typeof doc.user === 'object' ? doc.user : null
  const accountObj = doc?.account && typeof doc.account === 'object' ? doc.account : null
  const authClaim =
    jwtClaims['https://api.openai.com/auth'] && typeof jwtClaims['https://api.openai.com/auth'] === 'object'
      ? jwtClaims['https://api.openai.com/auth']
      : null
  const profileClaim =
    jwtClaims['https://api.openai.com/profile'] && typeof jwtClaims['https://api.openai.com/profile'] === 'object'
      ? jwtClaims['https://api.openai.com/profile']
      : null

  const email = pickString(userObj?.email, profileClaim?.email, jwtClaims.email)
  const userId = pickString(userObj?.id, authClaim?.chatgpt_user_id, authClaim?.user_id, jwtClaims.sub)
  const accountId = pickString(accountObj?.id, authClaim?.chatgpt_account_id, doc?.accountId, doc?.account_id)

  if (!email && !userId && !accountId) {
    return { ok: false, errorCode: 'missing_identity' }
  }

  let planType = normalizeChatGPTPlanType(
    pickString(
      accountObj?.planType,
      accountObj?.plan_type,
      authClaim?.chatgpt_plan_type,
      doc?.planType,
      doc?.plan_type,
      jwtClaims.chatgpt_plan_type,
    ),
  )
  if (!planType) {
    planType = authClaim ? 'free' : 'unknown'
  }

  const subscriptionUntil = pickString(
    authClaim?.chatgpt_subscription_active_until,
    accountObj?.subscriptionActiveUntil,
  )

  const nowMs = options.nowMs ?? Date.now()
  let expiresAt = ''
  let earliestExpMs: number | null = null

  const rawExpires = pickString(doc?.expires, doc?.expired)
  if (rawExpires) {
    const parsedMs = Date.parse(rawExpires)
    if (!Number.isNaN(parsedMs)) {
      expiresAt = new Date(parsedMs).toISOString()
      earliestExpMs = parsedMs
    }
  }
  const rawJwtExp = Number(jwtClaims.exp)
  if (Number.isFinite(rawJwtExp) && rawJwtExp > 0) {
    const jwtExpMs = rawJwtExp * 1000
    if (!expiresAt) {
      expiresAt = new Date(jwtExpMs).toISOString()
    }
    if (earliestExpMs === null || jwtExpMs < earliestExpMs) {
      earliestExpMs = jwtExpMs
    }
  }

  const isExpired = earliestExpMs !== null && earliestExpMs < nowMs
  const data: ParsedChatGPTSession = {
    email,
    planType,
    accountId,
    userId,
    subscriptionUntil,
    expiresAt,
    isExpired,
    isFullSessionJson,
  }

  if (isExpired) {
    return { ok: false, errorCode: 'expired', data }
  }
  return { ok: true, data }
}

export function collectChatGPTSessionItems(order: any): ChatGPTSessionOrderItemTarget[] {
  if (!order) return []
  const orderStatus = String(order.status || '').trim()
  if (!ELIGIBLE_ORDER_STATUSES.has(orderStatus)) {
    return []
  }

  const targets: ChatGPTSessionOrderItemTarget[] = []
  const children = Array.isArray(order.children) ? order.children : []

  if (children.length > 0) {
    for (const child of children) {
      const childOrderNo = String(child?.order_no || '').trim()
      const items = Array.isArray(child?.items) ? child.items : []
      items.forEach((item: any, idx: number) => {
        if (!item?.chatgpt_session_eligible) return
        targets.push({
          key: `${childOrderNo || 'child'}-${idx}`,
          childOrderNo,
          itemIndex: idx,
          title: item.title,
          skuSnapshot: item.sku_snapshot,
          status: item.chatgpt_session_status || '',
          summary: item.chatgpt_session_summary || null,
        })
      })
    }
  } else {
    const items = Array.isArray(order.items) ? order.items : []
    items.forEach((item: any, idx: number) => {
      if (!item?.chatgpt_session_eligible) return
      targets.push({
        key: `root-${idx}`,
        childOrderNo: '',
        itemIndex: idx,
        title: item.title,
        skuSnapshot: item.sku_snapshot,
        status: item.chatgpt_session_status || '',
        summary: item.chatgpt_session_summary || null,
      })
    })
  }

  return targets
}

export function orderHasChatGPTSessionPanel(order: any): boolean {
  return collectChatGPTSessionItems(order).length > 0
}

export function isChatGPTSeriesProduct(product: any): boolean {
  if (!product || typeof product !== 'object') return false
  const categorySlug = String(product.category?.slug || '').trim().toLowerCase()
  if (categorySlug.includes('chatgpt')) return true
  const categoryName = product.category?.name
  if (typeof categoryName === 'string' && categoryName.toLowerCase().includes('chatgpt')) {
    return true
  }
  if (categoryName && typeof categoryName === 'object') {
    for (const value of Object.values(categoryName)) {
      if (typeof value === 'string' && value.toLowerCase().includes('chatgpt')) {
        return true
      }
    }
  }
  const productSlug = String(product.slug || '').trim().toLowerCase()
  if (productSlug.includes('chatgpt')) return true
  return false
}


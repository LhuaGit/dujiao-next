import { getQQLabel, getQQLink } from './contactLink.ts'

export const CHATGPT_LOGIN_URL = 'https://chatgpt.com'
export const CHATGPT_SESSION_URL = 'https://chatgpt.com/api/auth/session'
export const CHATGPT_SESSION_PREVIEW_URL = 'chatgpt.com/api/auth/session'
export const CHATGPT_SESSION_SAMPLE_JSON =
  '{"user":{"id":"user-8fK2...","email":"you@example.com","name":"..."},"expires":"2027-01-01T00:00:00.000Z","accessToken":"eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCIsImtpZCI6Ik1UaEVOVUpHTkVNMVFURTRNMEZCTWp'

export interface StoreContactConfig {
  support_url?: string
  telegram?: string
  whatsapp?: string
  qq?: string
  email?: string
}

export interface SupportChannelItem {
  key: 'support_url' | 'telegram' | 'whatsapp' | 'qq' | 'email'
  label: string
  href: string
  external: boolean
  copyValue?: string
}

function isSafeHttpUrl(raw?: string | null): boolean {
  const trimmed = String(raw || '').trim()
  return /^https?:\/\//i.test(trimmed)
}

/**
 * 将后台 contact 配置整理为安全可点击的客服渠道列表（按在线客服 > Telegram > WhatsApp > QQ > 邮箱排序）。
 */
export function resolveSupportChannels(
  contact?: StoreContactConfig | null,
  labels?: { supportUrl?: string; email?: string },
): SupportChannelItem[] {
  if (!contact) return []
  const items: SupportChannelItem[] = []

  const supportUrl = String(contact.support_url || '').trim()
  if (isSafeHttpUrl(supportUrl)) {
    items.push({
      key: 'support_url',
      label: labels?.supportUrl || '在线客服',
      href: supportUrl,
      external: supportUrl.startsWith('https://'),
    })
  }

  const telegram = String(contact.telegram || '').trim()
  if (isSafeHttpUrl(telegram)) {
    items.push({
      key: 'telegram',
      label: 'Telegram',
      href: telegram,
      external: true,
    })
  }

  const whatsapp = String(contact.whatsapp || '').trim()
  if (isSafeHttpUrl(whatsapp)) {
    items.push({
      key: 'whatsapp',
      label: 'WhatsApp',
      href: whatsapp,
      external: true,
    })
  }

  const qqRaw = String(contact.qq || '').trim()
  const qqHref = getQQLink(qqRaw)
  if (qqHref) {
    items.push({
      key: 'qq',
      label: getQQLabel(qqRaw),
      href: qqHref,
      external: true,
      copyValue: /^[1-9][0-9]{4,11}$/.test(qqRaw) ? qqRaw : undefined,
    })
  }

  const email = String(contact.email || '').trim()
  if (email && !/\s/.test(email) && email.includes('@')) {
    items.push({
      key: 'email',
      label: labels?.email ? `${labels.email} (${email})` : email,
      href: `mailto:${email}`,
      external: false,
      copyValue: email,
    })
  }

  return items
}

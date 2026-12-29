const QQ_NUMBER_RE = /^[1-9][0-9]{4,11}$/
const QQ_LINK_PREFIXES = ['https://wpa.qq.com/', 'https://qm.qq.com/', 'https://jq.qq.com/', 'tencent://']

/**
 * 将后台配置的 QQ 号或 QQ 链接转换为安全可点击的跳转地址。
 * 不合法的值返回空串，避免渲染不安全协议。
 */
export function getQQLink(raw?: string | null): string {
  const value = String(raw || '').trim()
  if (!value || /\s/.test(value)) return ''
  if (QQ_NUMBER_RE.test(value)) {
    return `https://wpa.qq.com/msgrd?v=3&uin=${value}&site=qq&menu=yes`
  }
  if (QQ_LINK_PREFIXES.some((prefix) => value.startsWith(prefix))) {
    return value
  }
  return ''
}

/**
 * 生成 QQ 联系方式展示文案：纯 QQ 号直接展示号码，链接仅展示 "QQ"。
 */
export function getQQLabel(raw?: string | null): string {
  const value = String(raw || '').trim()
  if (QQ_NUMBER_RE.test(value)) {
    return `QQ ${value}`
  }
  return 'QQ'
}

// The caller supplies the same filtered channels and amount check as the checkout UI.
export function resolveCheckoutChannel<T extends { id: number }>(options: {
  channels: readonly T[]
  current: number | null
  manual: boolean
  defaultId?: number
  online: boolean
  disabled: (channel: T) => boolean
}): number | null {
  const { channels, current, manual, defaultId, online, disabled } = options
  if (!online) return null

  const findEnabledId = (candidateId?: number | null): number | null => {
    if (!candidateId) return null
    const channel = channels.find(item => Number(item.id) === Number(candidateId))
    return channel && !disabled(channel) ? Number(channel.id) : null
  }

  const firstEnabled = channels.find(item => !disabled(item))
  const fallbackId = firstEnabled ? Number(firstEnabled.id) : null

  if (manual) {
    return findEnabledId(current) ?? fallbackId
  }

  return findEnabledId(defaultId) ?? fallbackId
}

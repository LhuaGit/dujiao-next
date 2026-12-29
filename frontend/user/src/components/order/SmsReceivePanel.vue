<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check, Copy, RefreshCw, RotateCcw, Smartphone, XCircle } from 'lucide-vue-next'
import { guestOrderAPI, userOrderAPI } from '../../api'
import type { SMSSessionView } from '../../api/types'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { copyText } from '../../utils/clipboard'
import { useConfirmDialog } from '../../composables/useConfirmDialog'
import { toast } from '../../composables/useToast'

interface GuestAuth {
  email: string
  order_password: string
}

const props = defineProps<{
  order: any
  mode: 'user' | 'guest'
  guestAuth?: GuestAuth
}>()

const emit = defineEmits<{
  (e: 'updated'): void
}>()

const { t, locale } = useI18n()
const { confirm: showConfirm } = useConfirmDialog()

const loading = ref(false)
const sessions = ref<SMSSessionView[]>([])
const loadError = ref('')
const pollingId = ref<number | null>(null)
const switchingId = ref<number | null>(null)
const cancelingId = ref<number | null>(null)
const copiedKey = ref('')
const nowMs = ref(Date.now())
const fetchedAtMs = ref(Date.now())

let tickTimer: ReturnType<typeof setInterval> | null = null
let pollTimer: ReturnType<typeof setInterval> | null = null
let backgroundPolling = false

const ELIGIBLE_ORDER_STATUSES = new Set([
  'paid',
  'fulfilling',
  'partially_delivered',
  'delivered',
  'completed',
])

const hasSmsItems = computed(() => {
  const order = props.order
  if (!order) return false
  const items = Array.isArray(order.items) ? order.items : []
  if (items.some((item: any) => String(item?.fulfillment_type || '').trim() === 'sms')) {
    return true
  }
  const children = Array.isArray(order.children) ? order.children : []
  return children.some((child: any) =>
    Array.isArray(child?.items) &&
    child.items.some((item: any) => String(item?.fulfillment_type || '').trim() === 'sms'),
  )
})

const shouldShowPanel = computed(() => {
  if (!props.order?.order_no) return false
  if (!hasSmsItems.value) return false
  return ELIGIBLE_ORDER_STATUSES.has(String(props.order.status || '').trim())
})

const hasActivePollingSessions = computed(() =>
  sessions.value.some((s) => s.status === 'waiting_code' || s.status === 'pending' || s.status === 'switching'),
)

const extractErrorMessage = (err: any, fallback: string) => {
  const msg = err?.response?.data?.message || err?.message
  return typeof msg === 'string' && msg.trim() ? msg.trim() : fallback
}

const getGuestCredentials = (): GuestAuth => ({
  email: String(props.guestAuth?.email || '').trim(),
  order_password: String(props.guestAuth?.order_password || '').trim(),
})

const replaceSession = (updated: SMSSessionView) => {
  fetchedAtMs.value = Date.now()
  const idx = sessions.value.findIndex((item) => item.id === updated.id)
  if (idx >= 0) {
    const prevStatus = sessions.value[idx]?.status
    sessions.value[idx] = updated
    if (prevStatus !== updated.status && ['completed', 'expired', 'canceled', 'failed'].includes(updated.status)) {
      emit('updated')
    }
  } else {
    sessions.value = [...sessions.value, updated]
  }
}

const loadSessions = async (silent = false) => {
  if (!shouldShowPanel.value) {
    sessions.value = []
    return
  }
  if (props.mode === 'guest') {
    const auth = getGuestCredentials()
    if (!auth.email || !auth.order_password) return
  }
  if (!silent) loading.value = true
  loadError.value = ''
  try {
    const res = props.mode === 'guest'
      ? await guestOrderAPI.smsSessions(props.order.order_no, getGuestCredentials())
      : await userOrderAPI.smsSessions(props.order.order_no)
    sessions.value = (res.data?.data as SMSSessionView[]) || []
    fetchedAtMs.value = Date.now()
  } catch (err: any) {
    if (!silent) {
      loadError.value = extractErrorMessage(err, t('smsReceive.errors.loadFailed'))
    }
  } finally {
    if (!silent) loading.value = false
  }
}

const pollSession = async (session: SMSSessionView, manual = false) => {
  if (!props.order?.order_no) return
  if (switchingId.value === session.id || cancelingId.value === session.id) return
  if (manual) pollingId.value = session.id
  try {
    const opts = manual ? undefined : { silentBusinessError: true }
    const res = props.mode === 'guest'
      ? await guestOrderAPI.pollSMSSession(props.order.order_no, session.id, getGuestCredentials(), opts)
      : await userOrderAPI.pollSMSSession(props.order.order_no, session.id, opts)
    const updated = res.data?.data as SMSSessionView | null
    if (updated) {
      const wasWaiting = session.status !== 'completed'
      replaceSession(updated)
      if (updated.status === 'completed' && updated.code && wasWaiting) {
        toast.success(t('smsReceive.messages.codeReceived', { code: updated.code }))
      } else if (manual) {
        toast.info(t('smsReceive.messages.stillWaiting'))
      }
    }
  } catch (err: any) {
    if (manual) {
      toast.error(extractErrorMessage(err, t('smsReceive.errors.pollFailed')))
    }
  } finally {
    if (manual) pollingId.value = null
  }
}

const handleSwitch = async (session: SMSSessionView) => {
  if (!props.order?.order_no) return
  const confirmed = await showConfirm({
    title: t('smsReceive.actions.switchTitle'),
    message: t('smsReceive.actions.switchConfirm', { remaining: session.remaining_switches }),
    confirmText: t('common.confirm'),
    cancelText: t('common.cancel'),
  })
  if (!confirmed) return

  switchingId.value = session.id
  try {
    const res = props.mode === 'guest'
      ? await guestOrderAPI.switchSMSSession(props.order.order_no, session.id, getGuestCredentials())
      : await userOrderAPI.switchSMSSession(props.order.order_no, session.id)
    const updated = res.data?.data as SMSSessionView | null
    if (updated) {
      replaceSession(updated)
      toast.success(t('smsReceive.messages.switchSuccess', { phone: updated.phone_number }))
    }
  } catch (err: any) {
    toast.error(extractErrorMessage(err, t('smsReceive.errors.switchFailed')))
    // 换号失败时同步刷新一次会话（例如验证码在换号前已到达）
    await loadSessions(true)
  } finally {
    switchingId.value = null
  }
}

const handleCancel = async (session: SMSSessionView) => {
  if (!props.order?.order_no) return
  const confirmed = await showConfirm({
    title: t('smsReceive.actions.cancelTitle'),
    message: t('smsReceive.actions.cancelConfirm'),
    confirmText: t('common.confirm'),
    cancelText: t('common.cancel'),
    variant: 'danger',
  })
  if (!confirmed) return

  cancelingId.value = session.id
  try {
    const res = props.mode === 'guest'
      ? await guestOrderAPI.cancelSMSSession(props.order.order_no, session.id, getGuestCredentials())
      : await userOrderAPI.cancelSMSSession(props.order.order_no, session.id)
    const updated = res.data?.data as SMSSessionView | null
    if (updated) {
      replaceSession(updated)
      toast.info(t('smsReceive.messages.cancelSuccess'))
    }
  } catch (err: any) {
    toast.error(extractErrorMessage(err, t('smsReceive.errors.cancelFailed')))
    await loadSessions(true)
  } finally {
    cancelingId.value = null
  }
}

const handleCopy = async (key: string, value: string) => {
  if (!value) return
  try {
    await copyText(value)
    copiedKey.value = key
    toast.success(t('smsReceive.messages.copied'))
    setTimeout(() => {
      if (copiedKey.value === key) copiedKey.value = ''
    }, 1800)
  } catch {
    toast.error(t('smsReceive.errors.copyFailed'))
  }
}

const remainingCooldownSec = (session: SMSSessionView): number => {
  if (session.status !== 'waiting_code') return 0
  if (session.switch_available_at) {
    const diff = Math.ceil((new Date(session.switch_available_at).getTime() - nowMs.value) / 1000)
    return Math.max(0, diff)
  }
  const elapsed = Math.floor((nowMs.value - fetchedAtMs.value) / 1000)
  return Math.max(0, (session.cooldown_remaining_seconds || 0) - elapsed)
}

const remainingExpireSec = (session: SMSSessionView): number => {
  if (session.status !== 'waiting_code') return 0
  if (session.expires_at) {
    const diff = Math.ceil((new Date(session.expires_at).getTime() - nowMs.value) / 1000)
    return Math.max(0, diff)
  }
  const elapsed = Math.floor((nowMs.value - fetchedAtMs.value) / 1000)
  return Math.max(0, (session.remaining_expire_seconds || 0) - elapsed)
}

const canSwitchNow = (session: SMSSessionView): boolean => {
  return (
    session.status === 'waiting_code' &&
    session.remaining_switches > 0 &&
    remainingCooldownSec(session) <= 0 &&
    switchingId.value !== session.id &&
    cancelingId.value !== session.id
  )
}

const canCancelNow = (session: SMSSessionView): boolean => {
  return (
    session.status === 'waiting_code' &&
    remainingCooldownSec(session) <= 0 &&
    switchingId.value !== session.id &&
    cancelingId.value !== session.id
  )
}

const formatDuration = (totalSeconds: number): string => {
  const s = Math.max(0, Math.floor(totalSeconds))
  const mins = Math.floor(s / 60)
  const secs = s % 60
  return `${String(mins).padStart(2, '0')}:${String(secs).padStart(2, '0')}`
}

const countryDisplay = (session: SMSSessionView): string => {
  const isEn = String(locale.value || '').toLowerCase().startsWith('en')
  return isEn
    ? (session.country_name || session.country_name_zh || session.country_code)
    : (session.country_name_zh || session.country_name || session.country_code)
}

const statusLabel = (status: string): string => {
  const key = `smsReceive.status.${status}`
  const translated = t(key)
  return translated === key ? status : translated
}

const statusVariant = (status: string): 'success' | 'info' | 'warning' | 'destructive' | 'neutral' => {
  switch (status) {
    case 'completed':
      return 'success'
    case 'waiting_code':
      return 'info'
    case 'pending':
    case 'switching':
      return 'warning'
    case 'failed':
      return 'destructive'
    default:
      return 'neutral'
  }
}

const startTimers = () => {
  if (!tickTimer) {
    tickTimer = setInterval(() => {
      nowMs.value = Date.now()
    }, 1000)
  }
  if (!pollTimer) {
    pollTimer = setInterval(async () => {
      if (backgroundPolling || !shouldShowPanel.value || !hasActivePollingSessions.value) return
      if (typeof document !== 'undefined' && document.hidden) return
      backgroundPolling = true
      try {
        const active = sessions.value.filter((s) => s.status === 'waiting_code')
        if (active.length > 0) {
          for (const sess of active) {
            await pollSession(sess, false)
          }
        } else {
          await loadSessions(true)
        }
      } finally {
        backgroundPolling = false
      }
    }, 4000)
  }
}

const stopTimers = () => {
  if (tickTimer) {
    clearInterval(tickTimer)
    tickTimer = null
  }
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

watch(
  () => [props.order?.order_no, props.order?.status, shouldShowPanel.value],
  ([, , eligible]) => {
    if (eligible) {
      loadSessions(false)
      startTimers()
    } else {
      sessions.value = []
    }
  },
  { immediate: true },
)

onMounted(() => {
  if (shouldShowPanel.value) {
    startTimers()
  }
})

onUnmounted(() => {
  stopTimers()
})
</script>

<template>
  <section
    v-if="shouldShowPanel"
    class="rounded-2xl border border-border bg-card p-5 shadow-sm md:p-6"
  >
    <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
      <div class="flex items-center gap-2.5">
        <div class="flex h-9 w-9 items-center justify-center rounded-xl bg-primary/10 text-primary">
          <Smartphone class="h-4.5 w-4.5" />
        </div>
        <div>
          <h2 class="text-base font-bold text-foreground">{{ t('smsReceive.title') }}</h2>
          <p class="text-xs text-muted-foreground">{{ t('smsReceive.subtitle') }}</p>
        </div>
      </div>
      <Button
        size="sm"
        variant="outline"
        :disabled="loading"
        @click="loadSessions(false)"
      >
        <RefreshCw class="mr-1.5 h-3.5 w-3.5" :class="loading ? 'animate-spin' : ''" />
        {{ t('smsReceive.actions.refresh') }}
      </Button>
    </div>

    <div v-if="loading && sessions.length === 0" class="rounded-xl bg-secondary/50 p-5 text-center text-sm text-muted-foreground">
      {{ t('smsReceive.loading') }}
    </div>

    <div v-else-if="loadError && sessions.length === 0" class="rounded-xl border border-destructive/30 bg-destructive/5 p-4 text-sm text-destructive">
      {{ loadError }}
    </div>

    <div v-else-if="sessions.length === 0" class="rounded-xl bg-secondary/50 p-5 text-center text-sm text-muted-foreground">
      {{ t('smsReceive.preparing') }}
    </div>

    <div v-else class="space-y-4">
      <div
        v-for="session in sessions"
        :key="session.id"
        class="rounded-xl border border-border bg-secondary/35 p-4 space-y-4"
      >
        <!-- Header: Country + Status + Expire Countdown -->
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-2">
            <span class="text-sm font-semibold text-foreground">{{ countryDisplay(session) }}</span>
            <Badge :variant="statusVariant(session.status)" size="sm">
              {{ statusLabel(session.status) }}
            </Badge>
          </div>
          <div v-if="session.status === 'waiting_code'" class="flex items-center gap-2 text-xs text-muted-foreground">
            <span>{{ t('smsReceive.expiresIn') }}</span>
            <span class="rounded-md bg-background px-2 py-0.5 font-mono font-semibold text-foreground">
              {{ formatDuration(remainingExpireSec(session)) }}
            </span>
          </div>
        </div>

        <!-- Assigned Phone Number -->
        <div class="flex flex-col gap-2 rounded-xl border border-border bg-background p-3.5 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <div class="text-xs text-muted-foreground">{{ t('smsReceive.phoneLabel') }}</div>
            <div class="mt-1 font-mono text-lg font-bold tracking-wide text-foreground">
              {{ session.phone_number || t('smsReceive.acquiringPhone') }}
            </div>
          </div>
          <Button
            v-if="session.phone_number"
            size="sm"
            variant="outline"
            @click="handleCopy(`phone-${session.id}`, session.phone_number)"
          >
            <Check v-if="copiedKey === `phone-${session.id}`" class="mr-1.5 h-3.5 w-3.5 text-emerald-600" />
            <Copy v-else class="mr-1.5 h-3.5 w-3.5" />
            {{ copiedKey === `phone-${session.id}` ? t('smsReceive.actions.copied') : t('smsReceive.actions.copyPhone') }}
          </Button>
        </div>

        <!-- Received Verification Code -->
        <div
          v-if="session.status === 'completed' && session.code"
          class="rounded-xl border border-emerald-200 bg-emerald-50/80 p-4 dark:border-emerald-800 dark:bg-emerald-950/30 space-y-2"
        >
          <div class="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
            <div>
              <div class="text-xs font-medium text-emerald-700 dark:text-emerald-300">
                {{ t('smsReceive.codeLabel') }}
              </div>
              <div class="mt-1 font-mono text-2xl font-extrabold tracking-widest text-emerald-700 dark:text-emerald-200">
                {{ session.code }}
              </div>
            </div>
            <Button
              size="sm"
              @click="handleCopy(`code-${session.id}`, session.code)"
            >
              <Check v-if="copiedKey === `code-${session.id}`" class="mr-1.5 h-3.5 w-3.5" />
              <Copy v-else class="mr-1.5 h-3.5 w-3.5" />
              {{ copiedKey === `code-${session.id}` ? t('smsReceive.actions.copied') : t('smsReceive.actions.copyCode') }}
            </Button>
          </div>
          <div v-if="session.raw_text" class="rounded-lg bg-background/80 p-2.5 font-mono text-xs text-muted-foreground break-all">
            {{ session.raw_text }}
          </div>
        </div>

        <!-- Waiting for SMS Controls -->
        <div v-if="session.status === 'waiting_code'" class="space-y-3">
          <div class="flex items-center gap-2 text-xs text-muted-foreground">
            <span class="inline-block h-2 w-2 animate-pulse rounded-full bg-primary"></span>
            <span>{{ t('smsReceive.autoPollingHint') }}</span>
          </div>

          <div class="flex flex-wrap items-center gap-2.5">
            <Button
              size="sm"
              variant="outline"
              :disabled="pollingId === session.id"
              @click="pollSession(session, true)"
            >
              <RefreshCw class="mr-1.5 h-3.5 w-3.5" :class="pollingId === session.id ? 'animate-spin' : ''" />
              {{ pollingId === session.id ? t('smsReceive.actions.polling') : t('smsReceive.actions.pollNow') }}
            </Button>

            <Button
              size="sm"
              variant="outline"
              :disabled="!canSwitchNow(session)"
              @click="handleSwitch(session)"
            >
              <RotateCcw class="mr-1.5 h-3.5 w-3.5" :class="switchingId === session.id ? 'animate-spin' : ''" />
              <template v-if="switchingId === session.id">
                {{ t('smsReceive.actions.switching') }}
              </template>
              <template v-else-if="session.remaining_switches <= 0">
                {{ t('smsReceive.actions.noSwitchesLeft') }}
              </template>
              <template v-else-if="remainingCooldownSec(session) > 0">
                {{ t('smsReceive.actions.switchCooldown', { seconds: remainingCooldownSec(session) }) }}
              </template>
              <template v-else>
                {{ t('smsReceive.actions.switchNumber', { remaining: session.remaining_switches }) }}
              </template>
            </Button>

            <Button
              size="sm"
              variant="ghost"
              class="text-destructive hover:bg-destructive/10 hover:text-destructive"
              :disabled="!canCancelNow(session)"
              @click="handleCancel(session)"
            >
              <XCircle class="mr-1.5 h-3.5 w-3.5" />
              <template v-if="cancelingId === session.id">
                {{ t('smsReceive.actions.canceling') }}
              </template>
              <template v-else-if="remainingCooldownSec(session) > 0">
                {{ t('smsReceive.actions.cancelCooldown', { seconds: remainingCooldownSec(session) }) }}
              </template>
              <template v-else>
                {{ t('smsReceive.actions.cancelSession') }}
              </template>
            </Button>
          </div>

          <p class="text-[11px] text-muted-foreground">
            {{ t('smsReceive.conservativePolicyHint', { cooldown: session.cooldown_seconds, max: session.max_switches }) }}
          </p>
        </div>

        <!-- Inactive / Expired / Canceled / Failed Notice -->
        <div
          v-if="['expired', 'canceled', 'failed'].includes(session.status)"
          class="rounded-xl border border-amber-200 bg-amber-50/70 p-3.5 text-xs text-amber-800 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-300 space-y-1"
        >
          <div class="font-medium">{{ t('smsReceive.manualRefundNotice') }}</div>
          <div v-if="session.last_error" class="opacity-80 break-all">{{ session.last_error }}</div>
        </div>
      </div>
    </div>
  </section>
</template>

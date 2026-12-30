<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { CheckCircle2, ExternalLink, RefreshCw, Zap, AlertTriangle } from 'lucide-vue-next'
import { adminAPI } from '@/api/admin'
import type { AdminOrderItem, AdminSemiAutoTask } from '@/api/types'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { adminUrl } from '@/utils/adminBase'
import { formatDate } from '@/utils/format'
import { fulfillmentTypeLabel } from '@/utils/fulfillment'
import { confirmAction } from '@/utils/confirm'
import { notifyError, notifySuccess } from '@/utils/notify'

const props = defineProps<{
  orderId: number
  orderStatus: string
  item: AdminOrderItem
  task?: AdminSemiAutoTask | null
  hasBuyerSession: boolean
}>()

const emit = defineEmits<{
  (e: 'taskUpdated', task: AdminSemiAutoTask): void
  (e: 'orderDelivered'): void
}>()

const { t } = useI18n()

const externalRef = ref(props.task?.external_order_id || '')
const binding = ref(false)
const syncing = ref(false)
const confirming = ref(false)

watch(
  () => props.task?.external_order_id,
  (nextId) => {
    if (nextId) {
      externalRef.value = nextId
    }
  },
  { immediate: true },
)

const semiAutoChannelsHref = computed(() => adminUrl('/semiauto-channels'))

const canBind = computed(() => {
  return props.orderStatus !== 'pending_payment' && props.orderStatus !== 'canceled' && props.orderStatus !== 'refunded'
})

const showConfirmUpstreamBtn = computed(() => {
  if (!props.task) return false
  if (props.task.upstream_confirmed) return false
  return Boolean(props.task.can_confirm_upstream || props.task.upstream_state === 'verification_required')
})

const taskStatusBadgeClass = (status?: string) => {
  switch (status) {
    case 'completed':
      return 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-800 dark:bg-emerald-950/40 dark:text-emerald-300'
    case 'processing':
      return 'border-sky-200 bg-sky-50 text-sky-700 dark:border-sky-800 dark:bg-sky-950/40 dark:text-sky-300'
    case 'waiting_credential':
    case 'awaiting_upstream_payment':
      return 'border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-300'
    case 'paused_auth':
    case 'failed':
      return 'border-rose-200 bg-rose-50 text-rose-700 dark:border-rose-800 dark:bg-rose-950/40 dark:text-rose-300'
    default:
      return 'border-border bg-muted/40 text-muted-foreground'
  }
}

const taskStatusText = (status?: string) => {
  if (!status) return '-'
  const key = `admin.orders.semiAuto.statuses.${status}`
  const translated = t(key)
  return translated === key ? status : translated
}

const handleBind = async () => {
  const trimmed = externalRef.value.trim()
  if (!trimmed) {
    notifyError(t('admin.orders.semiAuto.refRequired'))
    return
  }
  binding.value = true
  try {
    const res = await adminAPI.bindOrderSemiAutoTask(props.orderId, {
      order_item_id: props.item.id,
      external_order_ref: trimmed,
    })
    const updated = res.data?.data as AdminSemiAutoTask | undefined
    if (updated) {
      emit('taskUpdated', updated)
      if (updated.status === 'completed') {
        notifySuccess(t('admin.orders.semiAuto.deliveredSuccess'))
        emit('orderDelivered')
        return
      }
    }
    notifySuccess(t('admin.orders.semiAuto.bindSuccess'))
  } catch (err: any) {
    notifyError(err?.response?.data?.msg || err?.response?.data?.message || err?.message || t('admin.orders.semiAuto.bindFailed'))
  } finally {
    binding.value = false
  }
}

const handleSync = async () => {
  if (!props.task) return
  syncing.value = true
  try {
    const res = await adminAPI.syncSemiAutoTask(props.task.id)
    const updated = res.data?.data as AdminSemiAutoTask | undefined
    if (updated) {
      emit('taskUpdated', updated)
      if (updated.status === 'completed' && props.orderStatus !== 'delivered' && props.orderStatus !== 'completed') {
        notifySuccess(t('admin.orders.semiAuto.deliveredSuccess'))
        emit('orderDelivered')
        return
      }
    }
    notifySuccess(t('admin.orders.semiAuto.syncSuccess'))
  } catch (err: any) {
    notifyError(err?.response?.data?.msg || err?.response?.data?.message || err?.message || t('admin.orders.semiAuto.syncFailed'))
  } finally {
    syncing.value = false
  }
}

const handleConfirmUpstream = async () => {
  if (!props.task) return
  const confirmed = await confirmAction({
    title: t('admin.orders.semiAuto.confirmUpstreamTitle'),
    description: t('admin.orders.semiAuto.confirmUpstreamPrompt'),
  })
  if (!confirmed) return

  confirming.value = true
  try {
    const res = await adminAPI.confirmSemiAutoUpstream(props.task.id)
    const updated = res.data?.data as AdminSemiAutoTask | undefined
    if (updated) {
      emit('taskUpdated', updated)
      if (updated.status === 'completed' && props.orderStatus !== 'delivered' && props.orderStatus !== 'completed') {
        emit('orderDelivered')
      }
    }
    notifySuccess(t('admin.orders.semiAuto.confirmUpstreamSuccess'))
  } catch (err: any) {
    notifyError(err?.response?.data?.msg || err?.response?.data?.message || err?.message || t('admin.orders.semiAuto.confirmUpstreamFailed'))
  } finally {
    confirming.value = false
  }
}
</script>

<template>
  <div class="mt-3 rounded-lg border border-teal-300/70 bg-teal-50/40 p-3 space-y-2.5 dark:border-teal-800/60 dark:bg-teal-950/20">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="inline-flex flex-wrap items-center gap-1.5 text-xs font-semibold text-teal-900 dark:text-teal-200">
        <Zap class="h-3.5 w-3.5 shrink-0" />
        <span>{{ t('admin.orders.semiAuto.cardTitle') }}</span>
        <span class="rounded-full border border-teal-300/80 bg-background px-2 py-0.5 text-[11px] font-medium text-teal-700 dark:border-teal-700 dark:text-teal-300">
          {{ fulfillmentTypeLabel(t, item.fulfillment_type, 'admin.orders') }}
        </span>
      </div>
      <a
        :href="semiAutoChannelsHref"
        target="_blank"
        rel="noopener"
        class="inline-flex items-center gap-1 text-[11px] font-medium text-teal-700 hover:underline dark:text-teal-300"
      >
        <span>{{ t('admin.orders.semiAuto.channelConfigLink') }}</span>
        <ExternalLink class="h-3 w-3" />
      </a>
    </div>

    <div v-if="!canBind" class="text-xs text-muted-foreground">
      {{ t('admin.orders.semiAuto.unpaidOrderHint') }}
    </div>

    <template v-else>
      <div
        v-if="!task?.session_submitted"
        class="text-xs"
        :class="hasBuyerSession ? 'text-emerald-700 dark:text-emerald-400' : 'text-amber-700 dark:text-amber-400'"
      >
        {{ hasBuyerSession ? t('admin.orders.semiAuto.buyerSessionReady') : t('admin.orders.semiAuto.buyerSessionWaiting') }}
      </div>

      <form class="flex flex-col gap-2 sm:flex-row" @submit.prevent="handleBind">
        <Input
          v-model="externalRef"
          class="h-8 flex-1 bg-background font-mono text-xs"
          :placeholder="t('admin.orders.semiAuto.refPlaceholder')"
          :disabled="binding || syncing || confirming"
        />
        <Button
          type="submit"
          size="sm"
          class="h-8 shrink-0 text-xs"
          :disabled="binding || syncing || confirming"
        >
          {{
            binding
              ? t('admin.orders.semiAuto.binding')
              : task
                ? t('admin.orders.semiAuto.rebindBtn')
                : t('admin.orders.semiAuto.bindBtn')
          }}
        </Button>
      </form>
    </template>

    <div v-if="task" class="rounded-md border border-border/80 bg-background/95 p-2.5 space-y-2 text-xs">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-2">
          <span class="rounded-full border px-2 py-0.5 text-[11px] font-medium" :class="taskStatusBadgeClass(task.status)">
            {{ taskStatusText(task.status) }}
          </span>
          <a
            v-if="task.external_order_url"
            :href="task.external_order_url"
            target="_blank"
            rel="noopener noreferrer"
            class="inline-flex items-center gap-1 font-mono text-xs font-medium text-primary hover:underline break-all"
          >
            <span>{{ task.external_order_id }}</span>
            <ExternalLink class="h-3 w-3 shrink-0" />
          </a>
          <span v-else class="font-mono text-foreground break-all">{{ task.external_order_id }}</span>
        </div>

        <div class="flex flex-wrap items-center gap-1.5">
          <Button
            type="button"
            size="sm"
            variant="outline"
            class="h-7 px-2.5 text-[11px]"
            :disabled="syncing || binding || confirming"
            @click="handleSync"
          >
            <RefreshCw class="mr-1 h-3 w-3" :class="syncing ? 'animate-spin' : ''" />
            {{ syncing ? t('admin.orders.semiAuto.syncing') : t('admin.orders.semiAuto.syncBtn') }}
          </Button>
          <Button
            v-if="showConfirmUpstreamBtn"
            type="button"
            size="sm"
            variant="secondary"
            class="h-7 px-2.5 text-[11px]"
            :disabled="confirming || syncing || binding"
            @click="handleConfirmUpstream"
          >
            <CheckCircle2 class="mr-1 h-3 w-3" />
            {{ confirming ? t('admin.orders.semiAuto.confirmingUpstream') : t('admin.orders.semiAuto.confirmUpstreamBtn') }}
          </Button>
        </div>
      </div>

      <div class="grid grid-cols-1 gap-x-4 gap-y-1 text-[11px] text-muted-foreground sm:grid-cols-2">
        <div>
          <span>{{ t('admin.orders.semiAuto.upstreamState') }}：</span>
          <span class="font-mono text-foreground">
            {{ task.upstream_state || '-' }}{{ task.upstream_step ? ` / ${task.upstream_step}` : '' }}
          </span>
        </div>
        <div>
          <span>{{ t('admin.orders.semiAuto.sessionSubmittedLabel') }}：</span>
          <span :class="task.session_submitted ? 'font-medium text-emerald-700 dark:text-emerald-400' : 'text-muted-foreground'">
            {{ task.session_submitted ? t('admin.orders.semiAuto.sessionSubmittedYes') : t('admin.orders.semiAuto.sessionSubmittedNo') }}
          </span>
        </div>
        <div>
          <span>{{ t('admin.orders.semiAuto.upstreamConfirmedLabel') }}：</span>
          <span :class="task.upstream_confirmed ? 'font-medium text-emerald-700 dark:text-emerald-400' : 'text-muted-foreground'">
            {{
              task.upstream_confirmed
                ? t('admin.orders.semiAuto.upstreamConfirmedYes')
                : task.can_confirm_upstream
                  ? t('admin.orders.semiAuto.upstreamConfirmedPending')
                  : '-'
            }}
          </span>
        </div>
        <div v-if="task.last_polled_at">
          <span>{{ t('admin.orders.semiAuto.lastPolledAt') }}：</span>
          <span>{{ formatDate(task.last_polled_at) }} (#{{ task.poll_count }})</span>
        </div>
      </div>

      <div
        v-if="task.last_notice"
        class="rounded border border-emerald-200/80 bg-emerald-50/70 px-2.5 py-1.5 text-[11px] text-emerald-800 dark:border-emerald-800/60 dark:bg-emerald-950/30 dark:text-emerald-300"
      >
        {{ task.last_notice }}
      </div>

      <div
        v-if="task.last_error"
        class="flex items-start gap-1.5 rounded border border-rose-200/80 bg-rose-50/70 px-2.5 py-1.5 text-[11px] text-rose-700 dark:border-rose-800/60 dark:bg-rose-950/30 dark:text-rose-300"
      >
        <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
        <span class="break-words">{{ task.last_error }}</span>
      </div>
    </div>
  </div>
</template>

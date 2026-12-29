<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useDebounceFn } from '@vueuse/core'
import { adminAPI } from '@/api/admin'
import type { AdminSMSSession } from '@/api/types'
import IdCell from '@/components/IdCell.vue'
import TableSkeleton from '@/components/TableSkeleton.vue'
import ListPagination from '@/components/ListPagination.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Dialog, DialogScrollContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { formatDate } from '@/utils/format'
import { copyText } from '@/utils/clipboard'
import { confirmAction } from '@/utils/confirm'
import { notifyError, notifySuccess } from '@/utils/notify'

const { t, locale } = useI18n()

const loading = ref(true)
const sessions = ref<AdminSMSSession[]>([])
const pagination = reactive({
  page: 1,
  page_size: 20,
  total: 0,
  total_page: 1,
})
const pageSizeOptions = [10, 20, 50, 100]

const filters = reactive({
  status: '__all__',
  needs_manual_refund: '__all__',
  order_no: '',
  phone: '',
})

const showDetail = ref(false)
const detailLoading = ref(false)
const detailSession = ref<AdminSMSSession | null>(null)
const pollingId = ref<number | null>(null)
const retryingId = ref<number | null>(null)
const cancelingId = ref<number | null>(null)

const statusOptions = [
  'pending',
  'waiting_code',
  'switching',
  'completed',
  'expired',
  'canceled',
  'failed',
]

const fetchSessions = async (page = 1) => {
  loading.value = true
  try {
    const params: Record<string, unknown> = {
      page,
      page_size: pagination.page_size,
    }
    if (filters.status !== '__all__') params.status = filters.status
    if (filters.needs_manual_refund !== '__all__') params.needs_manual_refund = filters.needs_manual_refund
    if (filters.order_no.trim()) params.order_no = filters.order_no.trim()
    if (filters.phone.trim()) params.phone = filters.phone.trim()

    const res = await adminAPI.getSMSSessions(params)
    sessions.value = (res.data.data as AdminSMSSession[]) || []
    const p = res.data.pagination
    if (p) {
      pagination.page = p.page
      pagination.page_size = p.page_size
      pagination.total = p.total
      pagination.total_page = p.total_page
    }
  } catch {
    sessions.value = []
  } finally {
    loading.value = false
  }
}

const handleSearch = () => {
  fetchSessions(1)
}
const debouncedSearch = useDebounceFn(handleSearch, 300)

const resetFilters = () => {
  filters.status = '__all__'
  filters.needs_manual_refund = '__all__'
  filters.order_no = ''
  filters.phone = ''
  fetchSessions(1)
}

const changePage = (page: number) => {
  if (page < 1 || page > pagination.total_page) return
  fetchSessions(page)
}

const changePageSize = (size: number) => {
  if (size === pagination.page_size) return
  pagination.page_size = size
  fetchSessions(1)
}

const openDetail = async (session: AdminSMSSession) => {
  showDetail.value = true
  detailSession.value = session
  detailLoading.value = true
  try {
    const res = await adminAPI.getSMSSession(session.id)
    detailSession.value = (res.data.data as AdminSMSSession) || session
  } catch {
    // keep list row snapshot
  } finally {
    detailLoading.value = false
  }
}

const closeDetail = () => {
  showDetail.value = false
  detailSession.value = null
}

const handlePoll = async (session: AdminSMSSession) => {
  pollingId.value = session.id
  try {
    const res = await adminAPI.pollSMSSession(session.id)
    const updated = res.data.data as AdminSMSSession | null
    if (updated?.code) {
      notifySuccess(t('admin.smsSessions.messages.pollCodeReceived', { code: updated.code }))
    } else {
      notifySuccess(t('admin.smsSessions.messages.pollDone'))
    }
    await fetchSessions(pagination.page)
    if (showDetail.value && detailSession.value?.id === session.id && updated) {
      detailSession.value = updated
    }
  } catch (err: any) {
    notifyError(err?.response?.data?.message || err?.message || t('admin.smsSessions.errors.pollFailed'))
  } finally {
    pollingId.value = null
  }
}

const handleRetry = async (session: AdminSMSSession) => {
  const confirmed = await confirmAction({
    description: t('admin.smsSessions.messages.retryConfirm', { orderNo: session.order_no }),
    confirmText: t('admin.smsSessions.actions.retry'),
  })
  if (!confirmed) return
  retryingId.value = session.id
  try {
    const res = await adminAPI.retrySMSSession(session.id)
    notifySuccess(t('admin.smsSessions.messages.retrySuccess'))
    await fetchSessions(pagination.page)
    if (showDetail.value && detailSession.value?.id === session.id) {
      detailSession.value = (res.data.data as AdminSMSSession) || detailSession.value
    }
  } catch (err: any) {
    notifyError(err?.response?.data?.message || err?.message || t('admin.smsSessions.errors.retryFailed'))
  } finally {
    retryingId.value = null
  }
}

const handleCancel = async (session: AdminSMSSession) => {
  const confirmed = await confirmAction({
    description: t('admin.smsSessions.messages.cancelConfirm', { orderNo: session.order_no }),
    confirmText: t('admin.smsSessions.actions.cancel'),
    variant: 'destructive',
  })
  if (!confirmed) return
  cancelingId.value = session.id
  try {
    const res = await adminAPI.cancelSMSSession(session.id)
    notifySuccess(t('admin.smsSessions.messages.cancelSuccess'))
    await fetchSessions(pagination.page)
    if (showDetail.value && detailSession.value?.id === session.id) {
      detailSession.value = (res.data.data as AdminSMSSession) || detailSession.value
    }
  } catch (err: any) {
    notifyError(err?.response?.data?.message || err?.message || t('admin.smsSessions.errors.cancelFailed'))
  } finally {
    cancelingId.value = null
  }
}

const handleCopy = async (text: string) => {
  if (!text) return
  try {
    await copyText(text)
    notifySuccess(t('admin.common.copied'))
  } catch {
    notifyError(t('admin.common.copyFailed'))
  }
}

const countryDisplay = (session: AdminSMSSession) => {
  const isEn = String(locale.value || '').toLowerCase().startsWith('en')
  const name = isEn
    ? (session.country_name || session.country_name_zh || session.country_code)
    : (session.country_name_zh || session.country_name || session.country_code)
  return `${name} (#${session.country_code})`
}

const statusBadgeClass = (status: string) => {
  switch (status) {
    case 'completed':
      return 'border-emerald-200 bg-emerald-50 text-emerald-700'
    case 'waiting_code':
      return 'border-sky-200 bg-sky-50 text-sky-700'
    case 'switching':
    case 'pending':
      return 'border-amber-200 bg-amber-50 text-amber-700'
    case 'expired':
    case 'canceled':
      return 'border-zinc-200 bg-zinc-50 text-zinc-700'
    case 'failed':
      return 'border-rose-200 bg-rose-50 text-rose-700'
    default:
      return 'border-border bg-muted/40 text-muted-foreground'
  }
}

const statusLabel = (status: string) => {
  const key = `admin.smsSessions.status.${status}`
  const translated = t(key)
  return translated === key ? status : translated
}

onMounted(() => {
  fetchSessions(1)
})
</script>

<template>
  <div class="space-y-6">
    <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
      <div>
        <h1 class="text-2xl font-semibold">{{ t('admin.smsSessions.title') }}</h1>
        <p class="mt-1 text-sm text-muted-foreground">{{ t('admin.smsSessions.subtitle') }}</p>
      </div>
      <Button variant="outline" class="w-full sm:w-auto" @click="fetchSessions(pagination.page)">
        {{ t('admin.common.refresh') }}
      </Button>
    </div>

    <div class="rounded-xl border border-border bg-card p-4 shadow-sm">
      <div class="flex flex-col gap-3 sm:flex-row sm:flex-wrap sm:items-center">
        <div class="w-full sm:w-44">
          <Select v-model="filters.status" @update:model-value="handleSearch">
            <SelectTrigger class="h-9 w-full">
              <SelectValue :placeholder="t('admin.smsSessions.filters.statusAll')" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="__all__">{{ t('admin.smsSessions.filters.statusAll') }}</SelectItem>
              <SelectItem v-for="st in statusOptions" :key="st" :value="st">
                {{ statusLabel(st) }}
              </SelectItem>
            </SelectContent>
          </Select>
        </div>

        <div class="w-full sm:w-48">
          <Select v-model="filters.needs_manual_refund" @update:model-value="handleSearch">
            <SelectTrigger class="h-9 w-full">
              <SelectValue :placeholder="t('admin.smsSessions.filters.refundAll')" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="__all__">{{ t('admin.smsSessions.filters.refundAll') }}</SelectItem>
              <SelectItem value="true">{{ t('admin.smsSessions.filters.refundNeeded') }}</SelectItem>
              <SelectItem value="false">{{ t('admin.smsSessions.filters.refundNotNeeded') }}</SelectItem>
            </SelectContent>
          </Select>
        </div>

        <div class="w-full sm:w-56">
          <Input
            v-model="filters.order_no"
            class="h-9"
            :placeholder="t('admin.smsSessions.filters.orderNoPlaceholder')"
            @update:model-value="debouncedSearch"
            @keydown.enter="handleSearch"
          />
        </div>

        <div class="w-full sm:w-48">
          <Input
            v-model="filters.phone"
            class="h-9"
            :placeholder="t('admin.smsSessions.filters.phonePlaceholder')"
            @update:model-value="debouncedSearch"
            @keydown.enter="handleSearch"
          />
        </div>

        <Button variant="outline" size="sm" class="h-9 w-full sm:w-auto" @click="resetFilters">
          {{ t('admin.common.reset') }}
        </Button>
      </div>
    </div>

    <div class="rounded-xl border border-border bg-card overflow-x-auto">
      <Table class="min-w-[1080px]">
        <TableHeader class="border-b border-border bg-muted/40 text-xs uppercase text-muted-foreground">
          <TableRow>
            <TableHead class="px-4 py-3">{{ t('admin.smsSessions.table.id') }}</TableHead>
            <TableHead class="px-4 py-3">{{ t('admin.smsSessions.table.order') }}</TableHead>
            <TableHead class="px-4 py-3">{{ t('admin.smsSessions.table.country') }}</TableHead>
            <TableHead class="px-4 py-3">{{ t('admin.smsSessions.table.phone') }}</TableHead>
            <TableHead class="px-4 py-3">{{ t('admin.smsSessions.table.code') }}</TableHead>
            <TableHead class="px-4 py-3">{{ t('admin.smsSessions.table.switchesCost') }}</TableHead>
            <TableHead class="px-4 py-3">{{ t('admin.smsSessions.table.status') }}</TableHead>
            <TableHead class="px-4 py-3">{{ t('admin.smsSessions.table.createdAt') }}</TableHead>
            <TableHead class="px-4 py-3 text-right">{{ t('admin.smsSessions.table.action') }}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody class="divide-y divide-border">
          <TableRow v-if="loading">
            <TableCell :colspan="9" class="p-0">
              <TableSkeleton :columns="9" :rows="5" />
            </TableCell>
          </TableRow>
          <TableRow v-else-if="sessions.length === 0">
            <TableCell :colspan="9" class="px-6 py-8 text-center text-muted-foreground">
              {{ t('admin.smsSessions.empty') }}
            </TableCell>
          </TableRow>
          <TableRow v-for="session in sessions" :key="session.id" class="hover:bg-muted/30">
            <TableCell class="px-4 py-4">
              <IdCell :value="session.id" />
            </TableCell>
            <TableCell class="px-4 py-4">
              <div class="font-mono text-xs font-medium text-foreground">{{ session.order_no }}</div>
              <div class="mt-0.5 text-xs text-muted-foreground">
                {{ session.provider?.name || `#${session.provider_id}` }} · {{ session.service_code }}
              </div>
            </TableCell>
            <TableCell class="px-4 py-4 text-xs text-foreground">
              {{ countryDisplay(session) }}
            </TableCell>
            <TableCell class="px-4 py-4">
              <button
                v-if="session.current_phone"
                type="button"
                class="font-mono text-xs text-foreground hover:text-primary underline-offset-2 hover:underline"
                @click="handleCopy(session.current_phone)"
              >
                {{ session.current_phone }}
              </button>
              <span v-else class="text-xs text-muted-foreground">-</span>
            </TableCell>
            <TableCell class="px-4 py-4">
              <button
                v-if="session.code"
                type="button"
                class="inline-flex rounded-md border border-emerald-200 bg-emerald-50 px-2 py-0.5 font-mono text-xs font-semibold text-emerald-700 hover:bg-emerald-100"
                @click="handleCopy(session.code)"
              >
                {{ session.code }}
              </button>
              <span v-else class="text-xs text-muted-foreground">-</span>
            </TableCell>
            <TableCell class="px-4 py-4 text-xs text-muted-foreground">
              <div>{{ session.switch_count }} / {{ session.max_switches }}</div>
              <div class="font-mono text-[11px]">{{ t('admin.smsSessions.table.costLabel', { cost: session.upstream_cost || '0' }) }}</div>
            </TableCell>
            <TableCell class="px-4 py-4">
              <div class="flex flex-col items-start gap-1">
                <span class="inline-flex rounded-full border px-2 py-0.5 text-[11px]" :class="statusBadgeClass(session.status)">
                  {{ statusLabel(session.status) }}
                </span>
                <span
                  v-if="session.needs_manual_refund"
                  class="inline-flex rounded-full border border-rose-300 bg-rose-50 px-2 py-0.5 text-[11px] font-medium text-rose-700"
                >
                  {{ t('admin.smsSessions.manualRefundBadge') }}
                </span>
              </div>
            </TableCell>
            <TableCell class="px-4 py-4 text-xs text-muted-foreground">
              <div>{{ formatDate(session.created_at) }}</div>
              <div v-if="session.last_error" class="mt-0.5 max-w-[180px] truncate text-[11px] text-rose-600" :title="session.last_error">
                {{ session.last_error }}
              </div>
            </TableCell>
            <TableCell class="px-4 py-4 text-right">
              <div class="flex flex-wrap items-center justify-end gap-1.5">
                <Button size="sm" variant="outline" @click="openDetail(session)">
                  {{ t('admin.smsSessions.actions.detail') }}
                </Button>
                <Button
                  v-if="session.status === 'waiting_code'"
                  size="sm"
                  variant="outline"
                  :disabled="pollingId === session.id"
                  @click="handlePoll(session)"
                >
                  {{ pollingId === session.id ? t('admin.smsSessions.actions.polling') : t('admin.smsSessions.actions.poll') }}
                </Button>
                <Button
                  v-if="session.status === 'failed' || session.status === 'pending'"
                  size="sm"
                  variant="outline"
                  :disabled="retryingId === session.id"
                  @click="handleRetry(session)"
                >
                  {{ retryingId === session.id ? t('admin.smsSessions.actions.retrying') : t('admin.smsSessions.actions.retry') }}
                </Button>
                <Button
                  v-if="session.status === 'waiting_code'"
                  size="sm"
                  variant="destructive"
                  :disabled="cancelingId === session.id"
                  @click="handleCancel(session)"
                >
                  {{ cancelingId === session.id ? t('admin.smsSessions.actions.canceling') : t('admin.smsSessions.actions.cancel') }}
                </Button>
              </div>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>

      <ListPagination
        :page="pagination.page"
        :total-page="pagination.total_page"
        :total="pagination.total"
        :page-size="pagination.page_size"
        :page-size-options="pageSizeOptions"
        @change-page="changePage"
        @change-page-size="changePageSize"
      />
    </div>

    <Dialog :open="showDetail" @update:open="(val) => { if (!val) closeDetail() }">
      <DialogScrollContent class="max-w-3xl">
        <DialogHeader>
          <DialogTitle>
            {{ t('admin.smsSessions.detail.title', { id: detailSession?.id || '' }) }}
          </DialogTitle>
        </DialogHeader>

        <div v-if="detailSession" class="space-y-4 text-sm">
          <div
            v-if="detailSession.needs_manual_refund"
            class="rounded-lg border border-rose-200 bg-rose-50 px-4 py-3 text-xs text-rose-800"
          >
            {{ t('admin.smsSessions.detail.manualRefundNotice') }}
          </div>

          <div class="grid grid-cols-1 gap-3 rounded-lg border border-border bg-muted/20 p-4 sm:grid-cols-2">
            <div>
              <div class="text-xs text-muted-foreground">{{ t('admin.smsSessions.table.order') }}</div>
              <div class="mt-0.5 font-mono font-medium">{{ detailSession.order_no }}</div>
            </div>
            <div>
              <div class="text-xs text-muted-foreground">{{ t('admin.smsSessions.table.status') }}</div>
              <div class="mt-0.5">
                <span class="inline-flex rounded-full border px-2 py-0.5 text-xs" :class="statusBadgeClass(detailSession.status)">
                  {{ statusLabel(detailSession.status) }}
                </span>
              </div>
            </div>
            <div>
              <div class="text-xs text-muted-foreground">{{ t('admin.smsSessions.table.country') }}</div>
              <div class="mt-0.5">{{ countryDisplay(detailSession) }} · {{ detailSession.service_code }}</div>
            </div>
            <div>
              <div class="text-xs text-muted-foreground">{{ t('admin.smsSessions.table.phone') }}</div>
              <div class="mt-0.5 font-mono">{{ detailSession.current_phone || '-' }}</div>
            </div>
            <div>
              <div class="text-xs text-muted-foreground">{{ t('admin.smsSessions.table.code') }}</div>
              <div class="mt-0.5 font-mono font-semibold text-emerald-700">{{ detailSession.code || '-' }}</div>
            </div>
            <div>
              <div class="text-xs text-muted-foreground">{{ t('admin.smsSessions.table.switchesCost') }}</div>
              <div class="mt-0.5">
                {{ detailSession.switch_count }} / {{ detailSession.max_switches }} ·
                {{ t('admin.smsSessions.table.costLabel', { cost: detailSession.upstream_cost || '0' }) }}
              </div>
            </div>
            <div v-if="detailSession.raw_text" class="sm:col-span-2">
              <div class="text-xs text-muted-foreground">{{ t('admin.smsSessions.detail.rawText') }}</div>
              <div class="mt-1 rounded border border-border bg-background p-2 font-mono text-xs break-all">
                {{ detailSession.raw_text }}
              </div>
            </div>
            <div v-if="detailSession.last_error" class="sm:col-span-2">
              <div class="text-xs text-muted-foreground">{{ t('admin.smsSessions.detail.lastError') }}</div>
              <div class="mt-1 rounded border border-rose-200 bg-rose-50/70 p-2 text-xs text-rose-700 break-all">
                {{ detailSession.last_error }}
              </div>
            </div>
          </div>

          <div>
            <h3 class="mb-2 text-sm font-semibold">{{ t('admin.smsSessions.detail.attemptsTitle') }}</h3>
            <div v-if="detailLoading" class="py-4 text-center text-xs text-muted-foreground">
              {{ t('admin.common.loading') }}
            </div>
            <div v-else-if="!detailSession.attempts || detailSession.attempts.length === 0" class="rounded-lg border border-dashed border-border p-4 text-center text-xs text-muted-foreground">
              {{ t('admin.smsSessions.detail.attemptsEmpty') }}
            </div>
            <div v-else class="overflow-x-auto rounded-lg border border-border">
              <Table>
                <TableHeader class="bg-muted/40 text-xs text-muted-foreground">
                  <TableRow>
                    <TableHead class="px-3 py-2">#</TableHead>
                    <TableHead class="px-3 py-2">{{ t('admin.smsSessions.table.phone') }}</TableHead>
                    <TableHead class="px-3 py-2">{{ t('admin.smsSessions.detail.handle') }}</TableHead>
                    <TableHead class="px-3 py-2">{{ t('admin.smsSessions.detail.price') }}</TableHead>
                    <TableHead class="px-3 py-2">{{ t('admin.smsSessions.table.status') }}</TableHead>
                    <TableHead class="px-3 py-2">{{ t('admin.smsSessions.table.code') }}</TableHead>
                    <TableHead class="px-3 py-2">{{ t('admin.smsSessions.detail.acquiredAt') }}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody class="divide-y divide-border text-xs">
                  <TableRow v-for="att in detailSession.attempts" :key="att.id">
                    <TableCell class="px-3 py-2 font-mono">{{ att.sequence }}</TableCell>
                    <TableCell class="px-3 py-2 font-mono">{{ att.phone_number || '-' }}</TableCell>
                    <TableCell class="px-3 py-2 font-mono text-muted-foreground">{{ att.remote_handle || '-' }}</TableCell>
                    <TableCell class="px-3 py-2 font-mono">{{ att.upstream_price || '0' }}</TableCell>
                    <TableCell class="px-3 py-2">{{ att.status }}</TableCell>
                    <TableCell class="px-3 py-2 font-mono text-emerald-700">{{ att.code || '-' }}</TableCell>
                    <TableCell class="px-3 py-2 text-muted-foreground">{{ formatDate(att.acquired_at) }}</TableCell>
                  </TableRow>
                </TableBody>
              </Table>
            </div>
          </div>
        </div>
      </DialogScrollContent>
    </Dialog>
  </div>
</template>

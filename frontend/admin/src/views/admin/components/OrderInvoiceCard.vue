<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Copy, FileText } from 'lucide-vue-next'
import { adminAPI } from '@/api/admin'
import type { AdminOrder } from '@/api/types'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { copyText } from '@/utils/clipboard'
import { formatDate, formatMoney } from '@/utils/format'
import { notifyError, notifySuccess } from '@/utils/notify'

const props = defineProps<{
  order: AdminOrder
}>()

const emit = defineEmits<{
  (e: 'updated'): void
}>()

const { t } = useI18n()
const submitting = ref(false)
const form = reactive({
  status: 'pending',
  invoice_no: '',
  invoice_url: '',
  admin_note: '',
})

const syncForm = () => {
  const req = props.order.invoice_request
  if (!req) {
    form.status = 'pending'
    form.invoice_no = ''
    form.invoice_url = ''
    form.admin_note = ''
    return
  }
  form.status = req.status || 'pending'
  form.invoice_no = req.invoice_no || ''
  form.invoice_url = req.invoice_url || ''
  form.admin_note = req.admin_note || ''
}

watch(() => props.order.invoice_request, syncForm, { immediate: true, deep: true })

const statusBadgeClass = (status: string) => {
  if (status === 'issued') {
    return 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/10 dark:text-emerald-300'
  }
  if (status === 'rejected') {
    return 'border-rose-200 bg-rose-50 text-rose-700 dark:border-rose-500/30 dark:bg-rose-500/10 dark:text-rose-300'
  }
  return 'border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300'
}

const handleCopy = async (value?: string) => {
  const text = String(value || '').trim()
  if (!text) return
  try {
    await copyText(text)
    notifySuccess(t('admin.common.copied'))
  } catch {
    notifyError(t('admin.common.copyFailed'))
  }
}

const handleSave = async () => {
  if (!props.order?.invoice_request) return
  submitting.value = true
  try {
    await adminAPI.updateOrderInvoiceRequest(Number(props.order.id), {
      status: form.status,
      invoice_no: form.invoice_no.trim() || undefined,
      invoice_url: form.invoice_url.trim() || undefined,
      admin_note: form.admin_note.trim() || undefined,
    })
    notifySuccess(t('admin.orders.invoice.saveSuccess'))
    emit('updated')
  } catch (err: any) {
    notifyError(err?.response?.data?.message || err?.message || t('admin.orders.invoice.saveFailed'))
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div
    v-if="order.invoice_request || (order.invoice_eligible && order.paid_at)"
    class="rounded-xl border border-border bg-muted/20 p-4 space-y-4"
  >
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex items-center gap-2">
        <FileText class="h-4 w-4 text-sky-600 dark:text-sky-400" />
        <h3 class="text-sm font-semibold text-foreground">{{ t('admin.orders.invoice.cardTitle') }}</h3>
        <span
          v-if="order.invoice_request"
          class="inline-flex rounded-full border px-2 py-0.5 text-xs"
          :class="statusBadgeClass(order.invoice_request.status)"
        >
          {{ t(`admin.orders.invoice.status.${order.invoice_request.status}`) }}
        </span>
      </div>
      <span class="text-xs text-muted-foreground">
        {{ Number(order.invoice_request?.fee_rate ?? order.invoice_fee_rate ?? 0) > 0
          ? t('admin.orders.invoice.feeRateDisplay', { rate: Number(order.invoice_request?.fee_rate ?? order.invoice_fee_rate ?? 0) })
          : t('admin.orders.invoice.feeRateFree') }}
      </span>
    </div>

    <div v-if="!order.invoice_request" class="text-xs text-muted-foreground">
      {{ t('admin.orders.invoice.notRequestedYet') }}
    </div>

    <template v-else>
      <div class="grid grid-cols-1 gap-3 rounded-lg border border-border bg-background p-3 text-xs md:grid-cols-2">
        <div>
          <div class="text-muted-foreground">{{ t('admin.orders.invoice.invoiceType') }}</div>
          <div class="mt-1 font-medium text-foreground">
            {{ order.invoice_request.invoice_type === 'personal'
              ? t('admin.orders.invoice.typePersonal')
              : t('admin.orders.invoice.typeEnterprise') }}
          </div>
        </div>
        <div>
          <div class="text-muted-foreground">{{ t('admin.orders.invoice.amountSummary') }}</div>
          <div class="mt-1 font-mono font-medium text-foreground">
            {{ formatMoney(order.invoice_request.order_amount, order.invoice_request.currency) }}
            <span v-if="Number(order.invoice_request.fee_amount || 0) > 0" class="ml-1.5 text-amber-600 dark:text-amber-400">
              ({{ t('admin.orders.invoice.feeAmountLabel') }}: {{ formatMoney(order.invoice_request.fee_amount, order.invoice_request.currency) }})
            </span>
          </div>
        </div>
        <div>
          <div class="text-muted-foreground">{{ t('admin.orders.invoice.title') }}</div>
          <div class="mt-1 flex items-center gap-1.5 font-medium text-foreground break-all">
            <span>{{ order.invoice_request.title }}</span>
            <button
              type="button"
              class="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded border border-border/70 text-muted-foreground hover:text-foreground"
              :title="t('admin.common.copy')"
              @click="handleCopy(order.invoice_request.title)"
            >
              <Copy class="h-3 w-3" />
            </button>
          </div>
        </div>
        <div>
          <div class="text-muted-foreground">{{ t('admin.orders.invoice.taxNo') }}</div>
          <div class="mt-1 flex items-center gap-1.5 font-mono font-medium text-foreground break-all">
            <span>{{ order.invoice_request.tax_no || '-' }}</span>
            <button
              v-if="order.invoice_request.tax_no"
              type="button"
              class="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded border border-border/70 text-muted-foreground hover:text-foreground"
              :title="t('admin.common.copy')"
              @click="handleCopy(order.invoice_request.tax_no)"
            >
              <Copy class="h-3 w-3" />
            </button>
          </div>
        </div>
        <div>
          <div class="text-muted-foreground">{{ t('admin.orders.invoice.email') }}</div>
          <div class="mt-1 font-medium text-foreground break-all">{{ order.invoice_request.email || '-' }}</div>
        </div>
        <div>
          <div class="text-muted-foreground">{{ t('admin.orders.invoice.requestedAt') }}</div>
          <div class="mt-1 text-foreground">{{ formatDate(order.invoice_request.created_at) }}</div>
        </div>
        <div v-if="order.invoice_request.remark" class="md:col-span-2">
          <div class="text-muted-foreground">{{ t('admin.orders.invoice.buyerRemark') }}</div>
          <div class="mt-1 whitespace-pre-wrap text-foreground">{{ order.invoice_request.remark }}</div>
        </div>
      </div>

      <form class="grid grid-cols-1 gap-3 md:grid-cols-2" @submit.prevent="handleSave">
        <div>
          <label class="mb-1 block text-xs font-medium text-muted-foreground">{{ t('admin.orders.invoice.statusLabel') }}</label>
          <Select v-model="form.status" :disabled="submitting">
            <SelectTrigger class="h-9 w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="pending">{{ t('admin.orders.invoice.status.pending') }}</SelectItem>
              <SelectItem value="issued">{{ t('admin.orders.invoice.status.issued') }}</SelectItem>
              <SelectItem value="rejected">{{ t('admin.orders.invoice.status.rejected') }}</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div>
          <label class="mb-1 block text-xs font-medium text-muted-foreground">{{ t('admin.orders.invoice.invoiceNo') }}</label>
          <Input
            v-model="form.invoice_no"
            :placeholder="t('admin.orders.invoice.invoiceNoPlaceholder')"
            :disabled="submitting"
          />
        </div>
        <div>
          <label class="mb-1 block text-xs font-medium text-muted-foreground">{{ t('admin.orders.invoice.invoiceUrl') }}</label>
          <Input
            v-model="form.invoice_url"
            :placeholder="t('admin.orders.invoice.invoiceUrlPlaceholder')"
            :disabled="submitting"
          />
        </div>
        <div>
          <label class="mb-1 block text-xs font-medium text-muted-foreground">{{ t('admin.orders.invoice.adminNote') }}</label>
          <Input
            v-model="form.admin_note"
            :placeholder="t('admin.orders.invoice.adminNotePlaceholder')"
            :disabled="submitting"
          />
        </div>
        <div class="md:col-span-2 flex justify-end">
          <Button type="submit" size="sm" :disabled="submitting">
            {{ submitting ? t('admin.common.saving') : t('admin.orders.invoice.saveAction') }}
          </Button>
        </div>
      </form>
    </template>
  </div>
</template>

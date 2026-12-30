<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { AlertCircle, CheckCircle2, Clock, ExternalLink, FileText, Pencil, Send } from 'lucide-vue-next'
import { guestOrderAPI, userOrderAPI } from '../../api'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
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

const { t } = useI18n()

const PAID_STATUSES = new Set(['paid', 'fulfilling', 'partially_delivered', 'delivered', 'completed'])

const isPaidOrder = computed(() => {
  if (!props.order) return false
  return PAID_STATUSES.has(String(props.order.status || '').toLowerCase()) && Boolean(props.order.paid_at)
})

const invoiceRequest = computed(() => props.order?.invoice_request || null)

const shouldShow = computed(
  () => Boolean(invoiceRequest.value) || (isPaidOrder.value && Boolean(props.order?.invoice_eligible)),
)

const feeRate = computed(() => {
  const raw = Number(invoiceRequest.value?.fee_rate ?? props.order?.invoice_fee_rate ?? 0)
  if (!Number.isFinite(raw) || raw <= 0) return 0
  return Number(raw.toFixed(2))
})

const currencyCode = computed(() => String(invoiceRequest.value?.currency || props.order?.currency || 'CNY'))

const orderAmount = computed(() => {
  const raw = Number(invoiceRequest.value?.order_amount ?? props.order?.total_amount ?? 0)
  return Number.isFinite(raw) ? raw : 0
})

const feeAmount = computed(() => {
  if (invoiceRequest.value?.fee_amount !== undefined && invoiceRequest.value?.fee_amount !== null) {
    const raw = Number(invoiceRequest.value.fee_amount)
    return Number.isFinite(raw) && raw > 0 ? raw : 0
  }
  if (feeRate.value <= 0 || orderAmount.value <= 0) return 0
  return Number(((orderAmount.value * feeRate.value) / 100).toFixed(2))
})

const formatMoneyText = (val: number) => `${val.toFixed(2)} ${currencyCode.value}`

const formatTimestamp = (raw?: string | null): string => {
  if (!raw) return '-'
  const d = new Date(raw)
  if (Number.isNaN(d.getTime())) return raw
  return d.toLocaleString()
}

const safeInvoiceUrl = computed(() => {
  const raw = String(invoiceRequest.value?.invoice_url || '').trim()
  if (!raw) return ''
  try {
    const parsed = new URL(raw)
    if (parsed.protocol === 'http:' || parsed.protocol === 'https:') {
      return parsed.toString()
    }
  } catch {
    return ''
  }
  return ''
})

const editing = ref(false)
const submitting = ref(false)

const form = reactive({
  invoice_type: 'enterprise' as 'enterprise' | 'personal',
  title: '',
  tax_no: '',
  email: '',
  remark: '',
})

const syncFormFromOrder = () => {
  const req = invoiceRequest.value
  if (req) {
    form.invoice_type = req.invoice_type === 'personal' ? 'personal' : 'enterprise'
    form.title = String(req.title || '')
    form.tax_no = String(req.tax_no || '')
    form.email = String(req.email || '')
    form.remark = String(req.remark || '')
    return
  }
  form.invoice_type = 'enterprise'
  form.title = ''
  form.tax_no = ''
  form.email = String(props.order?.guest_email || props.guestAuth?.email || '')
  form.remark = ''
}

watch(
  () => [props.order?.order_no, invoiceRequest.value?.id, invoiceRequest.value?.updated_at],
  () => {
    if (!editing.value) {
      syncFormFromOrder()
    }
  },
  { immediate: true },
)

const showForm = computed(() => {
  if (!invoiceRequest.value) return true
  if (invoiceRequest.value.status === 'issued') return false
  return editing.value
})

const startEditing = () => {
  syncFormFromOrder()
  editing.value = true
}

const cancelEditing = () => {
  editing.value = false
  syncFormFromOrder()
}

const statusBadgeVariant = computed(() => {
  const status = invoiceRequest.value?.status
  if (status === 'issued') return 'success'
  if (status === 'rejected') return 'destructive'
  if (status === 'pending') return 'warning'
  return 'info'
})

const statusLabel = computed(() => {
  const status = invoiceRequest.value?.status
  if (status === 'issued') return t('orderInvoice.status.issued')
  if (status === 'rejected') return t('orderInvoice.status.rejected')
  if (status === 'pending') return t('orderInvoice.status.pending')
  return t('orderInvoice.status.notRequested')
})

const handleSubmit = async () => {
  if (!props.order?.order_no) return
  const title = form.title.trim()
  const taxNo = form.tax_no.trim()
  const email = form.email.trim()
  const remark = form.remark.trim()

  if (!title) {
    toast.error(t('orderInvoice.errors.titleRequired'))
    return
  }
  if (form.invoice_type === 'enterprise' && !taxNo) {
    toast.error(t('orderInvoice.errors.taxNoRequired'))
    return
  }

  submitting.value = true
  try {
    const payload = {
      invoice_type: form.invoice_type,
      title,
      tax_no: taxNo || undefined,
      email: email || undefined,
      remark: remark || undefined,
    }
    if (props.mode === 'guest') {
      await guestOrderAPI.submitInvoiceRequest(
        props.order.order_no,
        {
          email: String(props.guestAuth?.email || '').trim(),
          order_password: String(props.guestAuth?.order_password || '').trim(),
        },
        payload,
      )
    } else {
      await userOrderAPI.submitInvoiceRequest(props.order.order_no, payload)
    }
    editing.value = false
    toast.success(t('orderInvoice.submitSuccess'))
    emit('updated')
  } catch (err: any) {
    const msg = err?.response?.data?.message || err?.message
    toast.error(typeof msg === 'string' && msg.trim() ? msg.trim() : t('orderInvoice.submitFailed'))
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <section
    v-if="shouldShow"
    id="order-invoice-panel"
    class="scroll-mt-24 rounded-2xl border border-sky-500/25 bg-card p-5 shadow-sm md:p-6"
  >
    <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
      <div class="flex items-center gap-2.5">
        <div class="flex h-10 w-10 items-center justify-center rounded-xl bg-sky-500/10 text-sky-600 dark:text-sky-400">
          <FileText class="h-5 w-5" aria-hidden="true" />
        </div>
        <div>
          <div class="flex flex-wrap items-center gap-2">
            <h2 class="text-base font-bold text-foreground">{{ t('orderInvoice.title') }}</h2>
            <Badge :variant="statusBadgeVariant" size="sm">
              {{ statusLabel }}
            </Badge>
          </div>
          <p class="mt-0.5 text-xs text-muted-foreground">
            {{ feeRate > 0
              ? t('orderInvoice.subtitleWithRate', { rate: feeRate, fee: formatMoneyText(feeAmount) })
              : t('orderInvoice.subtitleFree') }}
          </p>
        </div>
      </div>

      <Button
        v-if="invoiceRequest && invoiceRequest.status !== 'issued' && !showForm"
        type="button"
        variant="outline"
        size="sm"
        class="gap-1.5"
        @click="startEditing"
      >
        <Pencil class="h-3.5 w-3.5" aria-hidden="true" />
        <span>
          {{ invoiceRequest.status === 'rejected' ? t('orderInvoice.resubmitAction') : t('orderInvoice.editAction') }}
        </span>
      </Button>
    </div>

    <!-- Existing invoice request summary -->
    <div v-if="invoiceRequest && !showForm" class="space-y-3">
      <div
        v-if="invoiceRequest.status === 'issued'"
        class="rounded-xl border border-emerald-500/30 bg-emerald-500/10 p-3.5 text-xs text-emerald-800 dark:text-emerald-200 space-y-1.5"
      >
        <div class="flex items-center gap-1.5 font-semibold">
          <CheckCircle2 class="h-4 w-4 shrink-0" aria-hidden="true" />
          <span>{{ t('orderInvoice.issuedBanner') }}</span>
        </div>
        <div v-if="invoiceRequest.invoice_no" class="font-mono">
          {{ t('orderInvoice.fields.invoiceNo') }}：{{ invoiceRequest.invoice_no }}
        </div>
        <div v-if="safeInvoiceUrl">
          <a
            :href="safeInvoiceUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="inline-flex items-center gap-1 font-semibold underline underline-offset-4 hover:opacity-80"
          >
            <span>{{ t('orderInvoice.downloadInvoice') }}</span>
            <ExternalLink class="h-3.5 w-3.5" aria-hidden="true" />
          </a>
        </div>
        <div v-if="invoiceRequest.admin_note" class="opacity-90">
          {{ t('orderInvoice.fields.adminNote') }}：{{ invoiceRequest.admin_note }}
        </div>
      </div>

      <div
        v-else-if="invoiceRequest.status === 'rejected'"
        class="rounded-xl border border-rose-500/30 bg-rose-500/10 p-3.5 text-xs text-rose-800 dark:text-rose-200 space-y-1"
      >
        <div class="flex items-center gap-1.5 font-semibold">
          <AlertCircle class="h-4 w-4 shrink-0" aria-hidden="true" />
          <span>{{ t('orderInvoice.rejectedBanner') }}</span>
        </div>
        <div v-if="invoiceRequest.admin_note" class="opacity-90">
          {{ t('orderInvoice.fields.rejectReason') }}：{{ invoiceRequest.admin_note }}
        </div>
      </div>

      <div
        v-else
        class="rounded-xl border border-amber-500/30 bg-amber-500/10 p-3.5 text-xs text-amber-800 dark:text-amber-200"
      >
        <div class="flex items-center gap-1.5 font-medium">
          <Clock class="h-4 w-4 shrink-0" aria-hidden="true" />
          <span>{{ t('orderInvoice.pendingBanner') }}</span>
        </div>
      </div>

      <div class="grid grid-cols-1 gap-3 rounded-xl border border-border bg-secondary/30 p-4 text-xs sm:grid-cols-2">
        <div>
          <div class="text-muted-foreground">{{ t('orderInvoice.fields.type') }}</div>
          <div class="mt-1 font-medium text-foreground">
            {{ invoiceRequest.invoice_type === 'personal' ? t('orderInvoice.typePersonal') : t('orderInvoice.typeEnterprise') }}
          </div>
        </div>
        <div>
          <div class="text-muted-foreground">{{ t('orderInvoice.fields.amount') }}</div>
          <div class="mt-1 font-mono font-medium text-foreground">
            {{ formatMoneyText(orderAmount) }}
            <span v-if="feeAmount > 0" class="ml-1 text-amber-600 dark:text-amber-400">
              ({{ t('orderInvoice.fields.feeAmount') }}: {{ formatMoneyText(feeAmount) }})
            </span>
          </div>
        </div>
        <div>
          <div class="text-muted-foreground">{{ t('orderInvoice.fields.title') }}</div>
          <div class="mt-1 font-medium text-foreground break-all">{{ invoiceRequest.title }}</div>
        </div>
        <div>
          <div class="text-muted-foreground">{{ t('orderInvoice.fields.taxNo') }}</div>
          <div class="mt-1 font-mono font-medium text-foreground break-all">{{ invoiceRequest.tax_no || '-' }}</div>
        </div>
        <div>
          <div class="text-muted-foreground">{{ t('orderInvoice.fields.email') }}</div>
          <div class="mt-1 font-medium text-foreground break-all">{{ invoiceRequest.email || '-' }}</div>
        </div>
        <div>
          <div class="text-muted-foreground">{{ t('orderInvoice.fields.requestedAt') }}</div>
          <div class="mt-1 text-foreground">{{ formatTimestamp(invoiceRequest.created_at) }}</div>
        </div>
        <div v-if="invoiceRequest.remark" class="sm:col-span-2">
          <div class="text-muted-foreground">{{ t('orderInvoice.fields.remark') }}</div>
          <div class="mt-1 whitespace-pre-wrap text-foreground">{{ invoiceRequest.remark }}</div>
        </div>
      </div>
    </div>

    <!-- Invoice request form -->
    <form v-else class="space-y-4" @submit.prevent="handleSubmit">
      <div class="space-y-1.5">
        <label class="block text-xs font-medium text-muted-foreground">{{ t('orderInvoice.fields.type') }}</label>
        <div class="inline-flex rounded-lg border border-border bg-secondary/40 p-1">
          <button
            type="button"
            class="rounded-md px-3.5 py-1.5 text-xs font-medium transition-colors"
            :class="form.invoice_type === 'enterprise'
              ? 'bg-primary text-primary-foreground shadow-2xs'
              : 'text-muted-foreground hover:text-foreground'"
            @click="form.invoice_type = 'enterprise'"
          >
            {{ t('orderInvoice.typeEnterprise') }}
          </button>
          <button
            type="button"
            class="rounded-md px-3.5 py-1.5 text-xs font-medium transition-colors"
            :class="form.invoice_type === 'personal'
              ? 'bg-primary text-primary-foreground shadow-2xs'
              : 'text-muted-foreground hover:text-foreground'"
            @click="form.invoice_type = 'personal'"
          >
            {{ t('orderInvoice.typePersonal') }}
          </button>
        </div>
      </div>

      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <div class="space-y-1.5">
          <label class="block text-xs font-medium text-muted-foreground">
            {{ t('orderInvoice.fields.title') }} <span class="text-destructive">*</span>
          </label>
          <Input
            v-model="form.title"
            maxlength="200"
            :placeholder="form.invoice_type === 'personal'
              ? t('orderInvoice.placeholders.titlePersonal')
              : t('orderInvoice.placeholders.titleEnterprise')"
            :disabled="submitting"
          />
        </div>

        <div class="space-y-1.5">
          <label class="block text-xs font-medium text-muted-foreground">
            {{ t('orderInvoice.fields.taxNo') }}
            <span v-if="form.invoice_type === 'enterprise'" class="text-destructive">*</span>
            <span v-else class="text-[11px] font-normal">({{ t('orderInvoice.optional') }})</span>
          </label>
          <Input
            v-model="form.tax_no"
            maxlength="64"
            :placeholder="t('orderInvoice.placeholders.taxNo')"
            :disabled="submitting"
          />
        </div>

        <div class="space-y-1.5">
          <label class="block text-xs font-medium text-muted-foreground">
            {{ t('orderInvoice.fields.email') }}
          </label>
          <Input
            v-model="form.email"
            type="email"
            maxlength="160"
            :placeholder="t('orderInvoice.placeholders.email')"
            :disabled="submitting"
          />
        </div>

        <div class="space-y-1.5">
          <label class="block text-xs font-medium text-muted-foreground">
            {{ t('orderInvoice.fields.remark') }}
          </label>
          <Input
            v-model="form.remark"
            maxlength="500"
            :placeholder="t('orderInvoice.placeholders.remark')"
            :disabled="submitting"
          />
        </div>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-3 pt-1">
        <p class="text-[11px] text-muted-foreground">
          {{ t('orderInvoice.formHint') }}
        </p>
        <div class="flex items-center gap-2">
          <Button
            v-if="invoiceRequest"
            type="button"
            variant="outline"
            size="sm"
            :disabled="submitting"
            @click="cancelEditing"
          >
            {{ t('orderInvoice.cancelAction') }}
          </Button>
          <Button type="submit" size="sm" class="gap-1.5" :disabled="submitting">
            <Send class="h-3.5 w-3.5" aria-hidden="true" />
            <span>{{ submitting ? t('orderInvoice.submitting') : t('orderInvoice.submitAction') }}</span>
          </Button>
        </div>
      </div>
    </form>
  </section>
</template>

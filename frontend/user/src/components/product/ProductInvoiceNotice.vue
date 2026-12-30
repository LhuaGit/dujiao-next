<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { FileText } from 'lucide-vue-next'

const props = withDefaults(
  defineProps<{
    invoiceSupported?: boolean
    invoiceFeeRate?: string | number
    variant?: 'classic' | 'vault' | 'atelier' | 'compact'
  }>(),
  {
    invoiceSupported: false,
    invoiceFeeRate: 0,
    variant: 'classic',
  },
)

const { t } = useI18n()

const normalizedFeeRate = computed(() => {
  const num = Number(props.invoiceFeeRate ?? 0)
  if (!Number.isFinite(num) || num <= 0) return 0
  return Number(num.toFixed(2))
})

const containerClass = computed(() => {
  if (props.variant === 'vault') {
    return 'mt-3 flex items-start gap-2.5 rounded-md border border-sky-200/80 bg-sky-50/70 px-[18px] py-3 text-xs text-sky-900 dark:border-sky-500/30 dark:bg-sky-500/10 dark:text-sky-200'
  }
  if (props.variant === 'atelier') {
    return 'mt-3 flex items-start gap-2.5 rounded-[10px] border border-sky-200/80 bg-sky-50/70 px-3 py-2.5 text-xs text-sky-900 dark:border-sky-500/30 dark:bg-sky-500/10 dark:text-sky-200'
  }
  if (props.variant === 'compact') {
    return 'mb-4 flex items-start gap-2 rounded-lg border border-sky-200/80 bg-sky-50/70 px-3 py-2 text-xs text-sky-900 dark:border-sky-500/30 dark:bg-sky-500/10 dark:text-sky-200'
  }
  return 'mt-4 flex items-start gap-2.5 rounded-2xl border border-sky-200/80 bg-sky-50/70 px-4 py-3 text-xs text-sky-900 dark:border-sky-500/30 dark:bg-sky-500/10 dark:text-sky-200'
})
</script>

<template>
  <div v-if="invoiceSupported" :class="containerClass">
    <FileText class="mt-0.5 h-4 w-4 shrink-0 text-sky-600 dark:text-sky-400" aria-hidden="true" />
    <div class="min-w-0 space-y-0.5 leading-relaxed">
      <div class="flex flex-wrap items-center gap-1.5 font-semibold text-sky-800 dark:text-sky-200">
        <span>{{ t('productDetail.invoice.supportedTitle') }}</span>
        <span
          class="inline-flex items-center rounded-full border border-sky-300/80 bg-background/80 px-2 py-0.5 text-[11px] font-medium text-sky-700 dark:border-sky-500/40 dark:bg-sky-950/60 dark:text-sky-300"
        >
          {{ normalizedFeeRate > 0
            ? t('productDetail.invoice.feeRateTag', { rate: normalizedFeeRate })
            : t('productDetail.invoice.freeTag') }}
        </span>
      </div>
      <p class="text-[11px] text-sky-700/90 dark:text-sky-300/90">
        {{ normalizedFeeRate > 0
          ? t('productDetail.invoice.supportedWithRateDesc', { rate: normalizedFeeRate })
          : t('productDetail.invoice.supportedFreeDesc') }}
      </p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { BookOpen, ChevronRight, ShieldCheck } from 'lucide-vue-next'

const props = withDefaults(
  defineProps<{
    fulfillmentType?: string
    variant?: 'classic' | 'vault' | 'atelier'
  }>(),
  {
    fulfillmentType: 'manual',
    variant: 'classic',
  },
)

const { t } = useI18n()

const containerClass = computed(() => {
  if (props.variant === 'vault') {
    return 'mt-3 rounded-md border border-primary/20 bg-primary/5 px-[18px] py-3.5 text-xs'
  }
  if (props.variant === 'atelier') {
    return 'mt-3 rounded-[10px] border border-primary/20 bg-primary/5 p-3 text-xs'
  }
  return 'mt-5 rounded-2xl border border-primary/20 bg-primary/5 p-4 text-xs'
})

const step3Key = computed(() =>
  props.fulfillmentType === 'manual' || props.fulfillmentType === 'xxchun-manual'
    ? 'productDetail.chatgptGuide.step3Manual'
    : 'productDetail.chatgptGuide.step3Auto',
)
</script>

<template>
  <div :class="containerClass">
    <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
      <div class="flex items-center gap-1.5 font-semibold text-foreground">
        <BookOpen class="h-4 w-4 shrink-0 text-primary" aria-hidden="true" />
        <span>{{ t('productDetail.chatgptGuide.title') }}</span>
      </div>
      <router-link
        to="/guide"
        class="inline-flex items-center gap-0.5 rounded-full bg-background/90 px-2.5 py-1 text-[11px] font-semibold text-primary shadow-2xs ring-1 ring-primary/20 transition-colors hover:bg-primary hover:text-primary-foreground"
      >
        <span>{{ t('productDetail.chatgptGuide.openGuide') }}</span>
        <ChevronRight class="h-3 w-3" aria-hidden="true" />
      </router-link>
    </div>

    <ol class="list-decimal space-y-1.5 pl-4 leading-relaxed text-muted-foreground">
      <li>{{ t('productDetail.chatgptGuide.step1') }}</li>
      <li>{{ t('productDetail.chatgptGuide.step2') }}</li>
      <li>{{ t(step3Key) }}</li>
    </ol>

    <div class="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-primary/15 pt-2.5 text-[11px]">
      <span class="inline-flex items-center gap-1 font-medium text-emerald-700 dark:text-emerald-400">
        <ShieldCheck class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
        <span>{{ t('productDetail.chatgptGuide.warrantyBrief') }}</span>
      </span>
      <router-link
        to="/guide#warranty"
        class="font-medium text-muted-foreground underline-offset-4 transition-colors hover:text-foreground hover:underline"
      >
        {{ t('productDetail.chatgptGuide.viewWarranty') }}
      </router-link>
    </div>
  </div>
</template>

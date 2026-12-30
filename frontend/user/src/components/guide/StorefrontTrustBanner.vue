<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { BookOpen, ChevronRight, ShieldCheck } from 'lucide-vue-next'
import TrustWarrantyModal from './TrustWarrantyModal.vue'

const { t } = useI18n()
const modalVisible = ref(false)
</script>

<template>
  <section class="relative z-10" :aria-label="t('guide.trustBanner.ariaLabel')">
    <div class="grid grid-cols-1 gap-3 lg:grid-cols-12">
      <!-- Primary Warranty Strip -->
      <div
        class="theme-float flex flex-col justify-between gap-3.5 rounded-[20px] border bg-card px-4 py-3.5 sm:flex-row sm:items-center sm:px-5 md:rounded-[22px] lg:col-span-8 xl:col-span-9"
      >
        <div class="flex items-start gap-3 sm:items-center">
          <span
            class="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-lime-400/25 text-emerald-700 dark:bg-lime-400/20 dark:text-lime-300"
          >
            <ShieldCheck class="h-5 w-5" aria-hidden="true" />
          </span>
          <div class="min-w-0">
            <p class="text-[14.5px] font-semibold leading-snug text-foreground sm:text-[15px]">
              {{ t('guide.trustBanner.headline') }}
            </p>
            <p class="mt-0.5 text-xs text-muted-foreground">
              {{ t('guide.trustBanner.subline') }}
            </p>
          </div>
        </div>

        <button
          type="button"
          class="inline-flex h-9 w-fit shrink-0 items-center justify-center rounded-full bg-foreground px-4 text-xs font-semibold text-background transition-all hover:opacity-90 active:scale-[0.98] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary sm:h-10 sm:px-5 sm:text-[13px]"
          @click="modalVisible = true"
        >
          {{ t('guide.trustBanner.cta') }}
        </button>
      </div>

      <!-- Quick Guide Entry Card -->
      <router-link
        to="/guide"
        class="theme-float group flex items-center justify-between gap-3 rounded-[20px] border bg-card px-4 py-3.5 transition-colors hover:border-foreground/25 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary sm:px-5 md:rounded-[22px] lg:col-span-4 xl:col-span-3"
      >
        <div class="flex min-w-0 items-center gap-3">
          <span
            class="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-secondary text-foreground transition-colors group-hover:bg-foreground group-hover:text-background"
          >
            <BookOpen class="h-4 w-4" aria-hidden="true" />
          </span>
          <div class="min-w-0">
            <div class="truncate text-[14px] font-semibold text-foreground">
              {{ t('guide.trustBanner.guideCardTitle') }}
            </div>
            <div class="mt-0.5 truncate text-xs text-muted-foreground">
              {{ t('guide.trustBanner.guideCardDesc') }}
            </div>
          </div>
        </div>
        <ChevronRight
          class="h-4 w-4 shrink-0 text-muted-foreground transition-transform group-hover:translate-x-0.5 group-hover:text-foreground"
          aria-hidden="true"
        />
      </router-link>
    </div>

    <TrustWarrantyModal :visible="modalVisible" @update:visible="modalVisible = $event" />
  </section>
</template>

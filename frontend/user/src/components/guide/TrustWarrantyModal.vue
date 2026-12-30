<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  ArrowRight,
  CheckCircle2,
  Headphones,
  ReceiptText,
  ShieldCheck,
  Smartphone,
  X,
} from 'lucide-vue-next'
import { useFooterConfig } from '../../composables/useFooterConfig'
import { resolveSupportChannels } from '../../utils/guideSupport'

const props = defineProps<{
  visible: boolean
}>()

const emit = defineEmits<{
  'update:visible': [value: boolean]
}>()

const router = useRouter()
const { t } = useI18n()
const { contact } = useFooterConfig()

const supportChannels = computed(() =>
  resolveSupportChannels(contact.value, {
    supportUrl: t('footer.supportUrl'),
    email: t('footer.email'),
  }),
)
const primarySupport = computed(() => supportChannels.value[0] || null)

const close = () => emit('update:visible', false)

const goToFullGuide = () => {
  close()
  void router.push({ path: '/guide', hash: '#warranty' })
}

const dialogRef = ref<HTMLElement | null>(null)

const onKeydown = (e: KeyboardEvent) => {
  if (e.key === 'Escape') close()
}

watch(
  () => props.visible,
  async (isVisible) => {
    if (isVisible) {
      document.addEventListener('keydown', onKeydown)
      await nextTick()
      const focusTarget = dialogRef.value?.querySelector('button') as HTMLElement | null
      focusTarget?.focus()
    } else {
      document.removeEventListener('keydown', onKeydown)
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  document.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <Teleport to="body">
    <Transition
      enter-active-class="transition-opacity duration-200 ease-out"
      enter-from-class="opacity-0"
      enter-to-class="opacity-100"
      leave-active-class="transition-opacity duration-150 ease-in"
      leave-from-class="opacity-100"
      leave-to-class="opacity-0"
    >
      <div
        v-if="visible"
        class="fixed inset-0 z-[120] flex items-center justify-center bg-black/50 p-4 backdrop-blur-xs sm:p-6"
        role="dialog"
        aria-modal="true"
        :aria-label="t('guide.trustModal.title')"
        @click.self="close"
      >
        <div
          ref="dialogRef"
          class="flex max-h-[88vh] w-full max-w-2xl flex-col overflow-hidden rounded-[24px] border bg-card text-foreground shadow-2xl"
        >
          <!-- Header -->
          <div class="flex items-start justify-between gap-4 border-b px-5 py-4 sm:px-6 sm:py-5">
            <div class="flex items-center gap-3">
              <div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-emerald-500/15 text-emerald-600 dark:bg-emerald-400/15 dark:text-emerald-400">
                <ShieldCheck class="h-5 w-5" aria-hidden="true" />
              </div>
              <div>
                <h2 class="text-lg font-bold tracking-tight text-foreground">
                  {{ t('guide.trustModal.title') }}
                </h2>
                <p class="mt-0.5 text-xs text-muted-foreground sm:text-[13px]">
                  {{ t('guide.trustModal.subtitle') }}
                </p>
              </div>
            </div>
            <button
              type="button"
              class="grid h-8 w-8 shrink-0 place-items-center rounded-full text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground"
              :aria-label="t('common.cancel')"
              @click="close"
            >
              <X class="h-4 w-4" aria-hidden="true" />
            </button>
          </div>

          <!-- Body -->
          <div class="flex-1 space-y-4 overflow-y-auto px-5 py-5 sm:px-6">
            <!-- Pillar 1: ChatGPT Warranty -->
            <section class="rounded-2xl border bg-secondary/45 p-4 sm:p-5">
              <div class="flex items-center gap-2.5">
                <span class="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-emerald-500/15 text-emerald-600 dark:text-emerald-400">
                  <ShieldCheck class="h-4 w-4" aria-hidden="true" />
                </span>
                <h3 class="text-[15px] font-bold text-foreground">
                  {{ t('guide.warranty.gpt.title') }}
                </h3>
              </div>
              <p class="mt-2 text-sm font-semibold text-emerald-700 dark:text-emerald-400">
                {{ t('guide.warranty.gpt.headline') }}
              </p>
              <ul class="mt-3 space-y-2 text-[13px] leading-relaxed text-muted-foreground">
                <li class="flex items-start gap-2">
                  <CheckCircle2 class="mt-0.5 h-4 w-4 shrink-0 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                  <span>{{ t('guide.warranty.gpt.point1') }}</span>
                </li>
                <li class="flex items-start gap-2">
                  <CheckCircle2 class="mt-0.5 h-4 w-4 shrink-0 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                  <span>{{ t('guide.warranty.gpt.point2') }}</span>
                </li>
                <li class="flex items-start gap-2">
                  <CheckCircle2 class="mt-0.5 h-4 w-4 shrink-0 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                  <span>{{ t('guide.warranty.gpt.point3') }}</span>
                </li>
              </ul>
              <p class="mt-3 border-t pt-2.5 text-xs leading-relaxed text-muted-foreground">
                {{ t('guide.warranty.gpt.verify') }}
              </p>
              <p class="mt-1.5 text-xs leading-relaxed text-muted-foreground/85">
                {{ t('guide.warranty.gpt.exception') }}
              </p>
            </section>

            <!-- Pillar 2: Auto SMS -->
            <section class="rounded-2xl border bg-secondary/45 p-4 sm:p-5">
              <div class="flex items-center gap-2.5">
                <span class="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-primary/15 text-primary">
                  <Smartphone class="h-4 w-4" aria-hidden="true" />
                </span>
                <h3 class="text-[15px] font-bold text-foreground">
                  {{ t('guide.warranty.sms.title') }}
                </h3>
              </div>
              <ul class="mt-3 space-y-2 text-[13px] leading-relaxed text-muted-foreground">
                <li class="flex items-start gap-2">
                  <CheckCircle2 class="mt-0.5 h-4 w-4 shrink-0 text-primary" aria-hidden="true" />
                  <span>{{ t('guide.warranty.sms.point1') }}</span>
                </li>
                <li class="flex items-start gap-2">
                  <CheckCircle2 class="mt-0.5 h-4 w-4 shrink-0 text-primary" aria-hidden="true" />
                  <span>{{ t('guide.warranty.sms.point2') }}</span>
                </li>
                <li class="flex items-start gap-2">
                  <CheckCircle2 class="mt-0.5 h-4 w-4 shrink-0 text-primary" aria-hidden="true" />
                  <span>{{ t('guide.warranty.sms.point3') }}</span>
                </li>
              </ul>
            </section>

            <!-- Pillar 3: Transparent Order -->
            <section class="rounded-2xl border bg-secondary/45 p-4 sm:p-5">
              <div class="flex items-center gap-2.5">
                <span class="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-foreground/10 text-foreground">
                  <ReceiptText class="h-4 w-4" aria-hidden="true" />
                </span>
                <h3 class="text-[15px] font-bold text-foreground">
                  {{ t('guide.warranty.order.title') }}
                </h3>
              </div>
              <p class="mt-2.5 text-[13px] leading-relaxed text-muted-foreground">
                {{ t('guide.warranty.order.desc') }}
              </p>
            </section>
          </div>

          <!-- Footer -->
          <div class="flex flex-wrap items-center justify-between gap-2.5 border-t bg-card px-5 py-3.5 sm:px-6">
            <div class="flex flex-wrap items-center gap-2">
              <button
                type="button"
                class="inline-flex h-9 items-center gap-1.5 rounded-full bg-secondary px-4 text-xs font-semibold text-foreground transition-colors hover:bg-secondary/80 sm:text-[13px]"
                @click="goToFullGuide"
              >
                <span>{{ t('guide.trustModal.viewGuide') }}</span>
                <ArrowRight class="h-3.5 w-3.5" aria-hidden="true" />
              </button>
              <a
                v-if="primarySupport"
                :href="primarySupport.href"
                :target="primarySupport.external ? '_blank' : undefined"
                rel="noopener noreferrer"
                class="inline-flex h-9 items-center gap-1.5 rounded-full border bg-background px-4 text-xs font-semibold text-foreground transition-colors hover:bg-secondary sm:text-[13px]"
              >
                <Headphones class="h-3.5 w-3.5" aria-hidden="true" />
                <span>{{ t('guide.supportButton') }}</span>
              </a>
            </div>
            <button
              type="button"
              class="inline-flex h-9 items-center rounded-full bg-foreground px-5 text-xs font-semibold text-background transition-opacity hover:opacity-90 sm:text-[13px]"
              @click="close"
            >
              {{ t('guide.trustModal.gotIt') }}
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

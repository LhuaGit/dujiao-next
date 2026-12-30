<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  AlertTriangle,
  ArrowLeft,
  ArrowRight,
  ArrowUpRight,
  Check,
  CheckCircle2,
  ClipboardList,
  Copy,
  Headphones,
  HelpCircle,
  Lock,
  ReceiptText,
  ShieldCheck,
  ShoppingBag,
  Smartphone,
  Sparkles,
} from 'lucide-vue-next'
import { Badge } from '@/components/ui/badge'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { useUserAuthStore } from '../stores/userAuth'
import { useFooterConfig } from '../composables/useFooterConfig'
import { usePageSeo } from '../composables/usePageSeo'
import { getActiveTemplate } from '../templates/registry'
import { copyText } from '../utils/clipboard'
import { toast } from '../composables/useToast'
import {
  CHATGPT_LOGIN_URL,
  CHATGPT_SESSION_PREVIEW_URL,
  CHATGPT_SESSION_SAMPLE_JSON,
  CHATGPT_SESSION_URL,
  resolveSupportChannels,
} from '../utils/guideSupport'
import { isPaidChatGPTPlan, parseChatGPTSession } from '../utils/chatgptSession'
import StorefrontFaqSection from '../components/guide/StorefrontFaqSection.vue'

const { t } = useI18n()
const userAuthStore = useUserAuthStore()
const { contact } = useFooterConfig()

usePageSeo({
  canonicalPath: () => '/guide',
  title: () => t('guide.seoTitle'),
  description: () => t('guide.seoDescription'),
})

const topSpacingClass = computed(() => (getActiveTemplate() === 'vault' ? 'pt-8' : 'pt-24'))

const activeStep = ref<1 | 2>(1)
const copiedLink = ref(false)
const copiedContactKey = ref('')
const safetyOpen = ref(false)
const supportPopoverOpen = ref(false)
const sessionInput = ref('')

const ordersPath = computed(() => (userAuthStore.isAuthenticated ? '/me/orders' : '/guest/orders'))

const sessionCheckResult = computed(() => {
  if (!sessionInput.value.trim()) return null
  return parseChatGPTSession(sessionInput.value, { allowBareJwt: true })
})

const planLabel = (planType?: string | null): string => {
  const normalized = String(planType || '').trim().toLowerCase()
  if (!normalized) return t('guide.checker.plans.unknown')
  const key = `guide.checker.plans.${normalized}`
  const translated = t(key)
  return translated === key ? normalized.toUpperCase() : translated
}

const checkErrorLabel = (code?: string): string => {
  if (!code) return ''
  const key = `guide.checker.errors.${code}`
  const translated = t(key)
  return translated === key ? t('guide.checker.errors.invalid_json') : translated
}

const formatCheckDate = (raw?: string | null): string => {
  if (!raw) return ''
  const d = new Date(raw)
  if (Number.isNaN(d.getTime())) return raw
  return d.toLocaleString()
}

const supportChannels = computed(() =>
  resolveSupportChannels(contact.value, {
    supportUrl: t('footer.supportUrl'),
    email: t('footer.email'),
  }),
)

const handleCopySessionUrl = async () => {
  try {
    await copyText(CHATGPT_SESSION_URL)
    copiedLink.value = true
    toast.success(t('guide.session.copiedToast'))
    window.setTimeout(() => {
      copiedLink.value = false
    }, 2000)
  } catch {
    toast.error(t('guide.session.copyFailed'))
  }
}

const handleCopyContact = async (key: string, value: string) => {
  try {
    await copyText(value)
    copiedContactKey.value = key
    toast.success(t('guide.contactCopied'))
    window.setTimeout(() => {
      if (copiedContactKey.value === key) copiedContactKey.value = ''
    }, 1800)
  } catch {
    toast.error(t('guide.session.copyFailed'))
  }
}

const scrollToSection = (id: string) => {
  if (typeof document === 'undefined') return
  document.getElementById(id)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}
</script>

<template>
  <div class="min-h-screen bg-background pb-20 text-foreground" :class="topSpacingClass">
    <div class="container mx-auto max-w-4xl px-4">
      <!-- Quick Section Jump Pills -->
      <nav
        class="mb-6 flex flex-wrap items-center gap-2"
        :aria-label="t('guide.navLabel')"
      >
        <button
          type="button"
          class="inline-flex h-8 items-center rounded-full bg-foreground px-3.5 text-xs font-semibold text-background transition-opacity hover:opacity-90"
          @click="scrollToSection('session-guide')"
        >
          {{ t('guide.sections.session') }}
        </button>
        <button
          type="button"
          class="inline-flex h-8 items-center rounded-full border bg-card px-3.5 text-xs font-medium text-muted-foreground transition-colors hover:border-foreground/30 hover:text-foreground"
          @click="scrollToSection('warranty')"
        >
          {{ t('guide.sections.warranty') }}
        </button>
        <button
          type="button"
          class="inline-flex h-8 items-center rounded-full border bg-card px-3.5 text-xs font-medium text-muted-foreground transition-colors hover:border-foreground/30 hover:text-foreground"
          @click="scrollToSection('sms-guide')"
        >
          {{ t('guide.sections.sms') }}
        </button>
        <button
          type="button"
          class="inline-flex h-8 items-center rounded-full border bg-card px-3.5 text-xs font-medium text-muted-foreground transition-colors hover:border-foreground/30 hover:text-foreground"
          @click="scrollToSection('faq')"
        >
          {{ t('guide.sections.faq') }}
        </button>
      </nav>

      <!-- ==================== Section 1: Interactive 2-Step ChatGPT Session Guide ==================== -->
      <section
        id="session-guide"
        class="theme-float scroll-mt-24 rounded-[26px] border bg-card p-6 sm:p-8 md:p-10"
      >
        <!-- Top Pill Row: Step Badge + Support Button -->
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="flex flex-wrap items-center gap-2">
            <span
              class="inline-flex h-9 items-center gap-2 rounded-full bg-foreground px-4 text-xs font-semibold text-background sm:text-[13px]"
            >
              <span class="h-2 w-2 rounded-full bg-lime-400" aria-hidden="true"></span>
              <span>{{ t('guide.session.stepBadge', { current: activeStep, total: 2 }) }}</span>
            </span>

            <!-- Step Switcher -->
            <div class="inline-flex rounded-full border bg-secondary/70 p-0.5 text-xs">
              <button
                type="button"
                class="rounded-full px-3 py-1 font-medium transition-colors"
                :class="activeStep === 1 ? 'bg-card text-foreground shadow-2xs' : 'text-muted-foreground hover:text-foreground'"
                @click="activeStep = 1"
              >
                {{ t('guide.session.tabStep1') }}
              </button>
              <button
                type="button"
                class="rounded-full px-3 py-1 font-medium transition-colors"
                :class="activeStep === 2 ? 'bg-card text-foreground shadow-2xs' : 'text-muted-foreground hover:text-foreground'"
                @click="activeStep = 2"
              >
                {{ t('guide.session.tabStep2') }}
              </button>
            </div>
          </div>

          <!-- Support Popover -->
          <Popover v-if="supportChannels.length > 0" v-model:open="supportPopoverOpen">
            <PopoverTrigger as-child>
              <button
                type="button"
                class="inline-flex h-9 items-center gap-1.5 rounded-full bg-secondary px-4 text-xs font-medium text-foreground transition-colors hover:bg-secondary/80 sm:text-[13px]"
              >
                <Headphones class="h-3.5 w-3.5" aria-hidden="true" />
                <span>{{ t('guide.supportShort') }}</span>
              </button>
            </PopoverTrigger>
            <PopoverContent align="end" class="w-64 rounded-2xl p-2">
              <div class="px-2.5 pb-2 pt-1 text-xs font-semibold text-muted-foreground">
                {{ t('guide.supportPopoverTitle') }}
              </div>
              <div class="space-y-1">
                <div
                  v-for="ch in supportChannels"
                  :key="ch.key"
                  class="flex items-center justify-between gap-2 rounded-xl px-2.5 py-2 text-xs hover:bg-secondary"
                >
                  <a
                    :href="ch.href"
                    :target="ch.external ? '_blank' : undefined"
                    rel="noopener noreferrer"
                    class="flex min-w-0 flex-1 items-center gap-2 font-medium text-foreground hover:text-primary"
                    @click="supportPopoverOpen = false"
                  >
                    <Headphones class="h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
                    <span class="truncate">{{ ch.label }}</span>
                  </a>
                  <button
                    v-if="ch.copyValue"
                    type="button"
                    class="shrink-0 rounded-md px-1.5 py-0.5 text-[11px] font-medium text-muted-foreground hover:bg-background hover:text-foreground"
                    @click="handleCopyContact(ch.key, ch.copyValue)"
                  >
                    {{ copiedContactKey === ch.key ? t('smsReceive.actions.copied') : t('guide.copyShort') }}
                  </button>
                </div>
              </div>
            </PopoverContent>
          </Popover>
        </div>

        <!-- ===== Step 1 Content ===== -->
        <div v-if="activeStep === 1" class="mt-7">
          <h1 class="text-[26px] font-extrabold tracking-tight text-foreground sm:text-[34px]">
            {{ t('guide.session.step1Heading') }}
          </h1>
          <p class="mt-2.5 max-w-2xl text-[15px] leading-relaxed text-muted-foreground">
            {{ t('guide.session.step1Subtitle') }}
          </p>

          <div class="mt-8 space-y-8">
            <!-- Sub-step 1: Open ChatGPT & Sign In -->
            <div class="flex items-start gap-3.5 sm:gap-4">
              <span
                class="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-secondary text-xs font-bold text-foreground"
              >
                1
              </span>
              <div class="min-w-0 flex-1">
                <h2 class="text-base font-bold text-foreground">
                  {{ t('guide.session.sub1Title') }}
                </h2>
                <p class="mt-1 text-sm text-muted-foreground">
                  {{ t('guide.session.sub1Desc') }}
                </p>
                <a
                  :href="CHATGPT_LOGIN_URL"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="mt-4 inline-flex items-center gap-2 rounded-2xl border bg-background px-5 py-3 text-sm font-semibold text-foreground shadow-2xs transition-colors hover:bg-secondary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary"
                >
                  <span>{{ t('guide.session.openLoginBtn') }}</span>
                  <ArrowUpRight class="h-4 w-4 text-muted-foreground" aria-hidden="true" />
                </a>
              </div>
            </div>

            <!-- Sub-step 2: Open Session Endpoint -->
            <div class="flex items-start gap-3.5 sm:gap-4">
              <span
                class="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-secondary text-xs font-bold text-foreground"
              >
                2
              </span>
              <div class="min-w-0 flex-1">
                <h2 class="text-base font-bold text-foreground">
                  {{ t('guide.session.sub2Title') }}
                </h2>
                <p class="mt-1 text-sm text-muted-foreground">
                  {{ t('guide.session.sub2Desc') }}
                </p>

                <!-- Mock Browser Preview Card -->
                <div class="mt-4 max-w-lg overflow-hidden rounded-2xl border bg-background">
                  <div class="flex items-center gap-3 border-b bg-secondary/45 px-3.5 py-2.5">
                    <div class="flex items-center gap-1.5" aria-hidden="true">
                      <span class="h-2.5 w-2.5 rounded-full bg-border"></span>
                      <span class="h-2.5 w-2.5 rounded-full bg-border"></span>
                      <span class="h-2.5 w-2.5 rounded-full bg-border"></span>
                    </div>
                    <div class="min-w-0 flex-1 truncate rounded-full bg-secondary px-3 py-1 font-mono text-xs text-muted-foreground">
                      {{ CHATGPT_SESSION_PREVIEW_URL }}
                    </div>
                  </div>
                  <div class="px-4 py-3.5 font-mono text-[12px] leading-relaxed text-muted-foreground break-all">
                    {{ CHATGPT_SESSION_SAMPLE_JSON }}
                  </div>
                </div>

                <!-- Primary Open Session CTA -->
                <div class="mt-4 max-w-lg">
                  <a
                    :href="CHATGPT_SESSION_URL"
                    target="_blank"
                    rel="noopener noreferrer"
                    class="flex w-full items-center justify-center gap-2 rounded-full bg-foreground px-6 py-3.5 text-[15px] font-semibold text-background shadow-sm transition-all hover:opacity-90 active:scale-[0.99] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary"
                  >
                    <span>{{ t('guide.session.openSessionBtn') }}</span>
                    <ArrowUpRight class="h-4 w-4" aria-hidden="true" />
                  </a>
                  <p class="mt-2.5 text-xs text-muted-foreground">
                    {{ t('guide.session.loginFirstTip') }}
                  </p>
                </div>
              </div>
            </div>
          </div>

          <!-- Bottom Utility Row -->
          <div class="mt-7 flex flex-wrap items-center justify-between gap-4 border-t pt-5">
            <div class="flex flex-wrap items-center gap-5 text-sm">
              <button
                type="button"
                class="inline-flex items-center gap-1.5 border-b border-dashed border-border pb-0.5 text-muted-foreground transition-colors hover:border-foreground hover:text-foreground"
                @click="handleCopySessionUrl"
              >
                <Check v-if="copiedLink" class="h-4 w-4 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                <Copy v-else class="h-4 w-4" aria-hidden="true" />
                <span>{{ copiedLink ? t('guide.session.linkCopied') : t('guide.session.copyLink') }}</span>
              </button>

              <button
                type="button"
                class="inline-flex items-center gap-1.5 border-b border-dashed border-border pb-0.5 text-muted-foreground transition-colors hover:border-foreground hover:text-foreground"
                :aria-expanded="safetyOpen"
                @click="safetyOpen = !safetyOpen"
              >
                <HelpCircle class="h-4 w-4" aria-hidden="true" />
                <span>{{ t('guide.session.whatIsThis') }}</span>
              </button>
            </div>

            <button
              type="button"
              class="inline-flex h-9 items-center gap-1.5 rounded-full bg-secondary px-4 text-xs font-semibold text-foreground transition-colors hover:bg-secondary/80 sm:text-[13px]"
              @click="activeStep = 2"
            >
              <span>{{ t('guide.session.goStep2') }}</span>
              <ArrowRight class="h-3.5 w-3.5" aria-hidden="true" />
            </button>
          </div>

          <!-- Expandable Security Explanation -->
          <div
            v-if="safetyOpen"
            class="mt-4 rounded-2xl border bg-secondary/50 p-4 text-[13px] leading-relaxed text-muted-foreground sm:p-5"
          >
            <div class="flex items-center gap-2 font-semibold text-foreground">
              <Lock class="h-4 w-4 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
              <span>{{ t('guide.session.safetyTitle') }}</span>
            </div>
            <ul class="mt-2.5 space-y-1.5">
              <li>• {{ t('guide.session.safetyPoint1') }}</li>
              <li>• {{ t('guide.session.safetyPoint2') }}</li>
              <li>• {{ t('guide.session.safetyPoint3') }}</li>
            </ul>
          </div>
        </div>

        <!-- ===== Step 2 Content ===== -->
        <div v-else class="mt-7">
          <h1 class="text-[26px] font-extrabold tracking-tight text-foreground sm:text-[34px]">
            {{ t('guide.session.step2Heading') }}
          </h1>
          <p class="mt-2.5 max-w-2xl text-[15px] leading-relaxed text-muted-foreground">
            {{ t('guide.session.step2Subtitle') }}
          </p>

          <!-- Interactive Local ChatGPT Plan Checker -->
          <div class="mt-6 rounded-2xl border bg-secondary/35 p-4 sm:p-5 space-y-3.5">
            <div class="flex flex-wrap items-start justify-between gap-2">
              <div class="flex items-start gap-2.5">
                <span class="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-xl bg-foreground text-background">
                  <Sparkles class="h-4 w-4" aria-hidden="true" />
                </span>
                <div>
                  <h2 class="text-sm font-bold text-foreground sm:text-[15px]">
                    {{ t('guide.checker.title') }}
                  </h2>
                  <p class="mt-0.5 text-xs text-muted-foreground">
                    {{ t('guide.checker.subtitle') }}
                  </p>
                </div>
              </div>
              <button
                v-if="sessionInput.trim()"
                type="button"
                class="inline-flex h-7 items-center rounded-full border bg-background px-3 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground"
                @click="sessionInput = ''"
              >
                {{ t('guide.checker.clearBtn') }}
              </button>
            </div>

            <textarea
              v-model="sessionInput"
              rows="4"
              class="w-full rounded-2xl border bg-background p-3.5 font-mono text-xs leading-relaxed text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-primary/30"
              :placeholder="t('guide.checker.textareaPlaceholder')"
            ></textarea>

            <!-- Parsed Result -->
            <div v-if="sessionCheckResult" class="text-xs">
              <div
                v-if="sessionCheckResult.ok && sessionCheckResult.data"
                class="rounded-2xl border border-emerald-200 bg-emerald-50/75 p-4 dark:border-emerald-800/70 dark:bg-emerald-950/30 space-y-3"
              >
                <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                  <div class="min-w-0">
                    <div class="text-[11px] text-muted-foreground">{{ t('guide.checker.emailLabel') }}</div>
                    <div class="mt-1 truncate font-semibold text-foreground">
                      {{ sessionCheckResult.data.email || sessionCheckResult.data.accountId || '-' }}
                    </div>
                  </div>
                  <div>
                    <div class="text-[11px] text-muted-foreground">{{ t('guide.checker.planLabel') }}</div>
                    <div class="mt-1">
                      <Badge
                        :variant="
                          sessionCheckResult.data.planType === 'free'
                            ? 'success'
                            : isPaidChatGPTPlan(sessionCheckResult.data.planType)
                              ? 'warning'
                              : 'secondary'
                        "
                        size="sm"
                      >
                        {{ planLabel(sessionCheckResult.data.planType) }}
                      </Badge>
                    </div>
                  </div>
                  <div v-if="sessionCheckResult.data.subscriptionUntil">
                    <div class="text-[11px] text-muted-foreground">{{ t('guide.checker.subUntilLabel') }}</div>
                    <div class="mt-1 font-medium text-foreground">
                      {{ formatCheckDate(sessionCheckResult.data.subscriptionUntil) }}
                    </div>
                  </div>
                  <div v-if="sessionCheckResult.data.expiresAt">
                    <div class="text-[11px] text-muted-foreground">{{ t('guide.checker.expiresLabel') }}</div>
                    <div class="mt-1 font-medium text-foreground">
                      {{ formatCheckDate(sessionCheckResult.data.expiresAt) }}
                    </div>
                  </div>
                </div>

                <div class="flex items-start gap-2 border-t border-emerald-200/70 pt-2.5 text-xs leading-relaxed text-emerald-900 dark:border-emerald-800/60 dark:text-emerald-200">
                  <CheckCircle2 class="mt-0.5 h-4 w-4 shrink-0 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                  <span>
                    {{
                      sessionCheckResult.data.planType === 'free'
                        ? t('guide.checker.freePlanHint')
                        : isPaidChatGPTPlan(sessionCheckResult.data.planType)
                          ? t('guide.checker.paidPlanHint', { plan: planLabel(sessionCheckResult.data.planType) })
                          : t('guide.checker.unknownPlanHint')
                    }}
                  </span>
                </div>
              </div>

              <div
                v-else
                class="rounded-2xl border border-destructive/30 bg-destructive/5 p-3.5 text-destructive space-y-2"
              >
                <div class="flex items-start gap-2">
                  <AlertTriangle class="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
                  <span>{{ checkErrorLabel(sessionCheckResult.errorCode) }}</span>
                </div>
                <div
                  v-if="sessionCheckResult.data && (sessionCheckResult.data.email || sessionCheckResult.data.planType)"
                  class="flex flex-wrap items-center gap-2 pl-6 text-[11px] text-muted-foreground"
                >
                  <span v-if="sessionCheckResult.data.email" class="font-medium text-foreground">
                    {{ sessionCheckResult.data.email }}
                  </span>
                  <Badge v-if="sessionCheckResult.data.planType" variant="secondary" size="sm">
                    {{ planLabel(sessionCheckResult.data.planType) }}
                  </Badge>
                </div>
              </div>
            </div>

            <div class="flex items-center gap-1.5 text-[11px] text-muted-foreground">
              <Lock class="h-3.5 w-3.5 shrink-0 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
              <span>{{ t('guide.checker.localOnlyNote') }}</span>
            </div>
          </div>

          <div class="mt-7 space-y-5">
            <div class="flex items-start gap-3.5 sm:gap-4">
              <span class="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-secondary text-xs font-bold text-foreground">
                1
              </span>
              <div class="min-w-0 flex-1">
                <h2 class="text-base font-bold text-foreground">{{ t('guide.session.step2Item1Title') }}</h2>
                <p class="mt-1 text-sm text-muted-foreground">{{ t('guide.session.step2Item1Desc') }}</p>
              </div>
            </div>

            <div class="flex items-start gap-3.5 sm:gap-4">
              <span class="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-secondary text-xs font-bold text-foreground">
                2
              </span>
              <div class="min-w-0 flex-1">
                <h2 class="text-base font-bold text-foreground">{{ t('guide.session.step2Item2Title') }}</h2>
                <p class="mt-1 text-sm text-muted-foreground">{{ t('guide.session.step2Item2Desc') }}</p>
              </div>
            </div>

            <div class="flex items-start gap-3.5 sm:gap-4">
              <span class="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-secondary text-xs font-bold text-foreground">
                3
              </span>
              <div class="min-w-0 flex-1">
                <h2 class="text-base font-bold text-foreground">{{ t('guide.session.step2Item3Title') }}</h2>
                <p class="mt-1 text-sm text-muted-foreground">{{ t('guide.session.step2Item3Desc') }}</p>
              </div>
            </div>
          </div>

          <!-- Step 2 Actions -->
          <div class="mt-8 flex flex-wrap items-center justify-between gap-3 border-t pt-5">
            <button
              type="button"
              class="inline-flex h-10 items-center gap-1.5 rounded-full bg-secondary px-4 text-sm font-medium text-foreground transition-colors hover:bg-secondary/80"
              @click="activeStep = 1"
            >
              <ArrowLeft class="h-4 w-4" aria-hidden="true" />
              <span>{{ t('guide.session.backStep1') }}</span>
            </button>

            <div class="flex flex-wrap items-center gap-2.5">
              <router-link
                :to="ordersPath"
                class="inline-flex h-10 items-center gap-1.5 rounded-full border bg-background px-5 text-sm font-semibold text-foreground transition-colors hover:bg-secondary"
              >
                <ClipboardList class="h-4 w-4" aria-hidden="true" />
                <span>{{ t('guide.session.openOrdersBtn') }}</span>
              </router-link>
              <router-link
                to="/products"
                class="inline-flex h-10 items-center gap-1.5 rounded-full bg-foreground px-5 text-sm font-semibold text-background transition-opacity hover:opacity-90"
              >
                <ShoppingBag class="h-4 w-4" aria-hidden="true" />
                <span>{{ t('guide.session.browseProductsBtn') }}</span>
              </router-link>
            </div>
          </div>
        </div>
      </section>

      <!-- ==================== Section 2: Warranty & Trust Guarantees ==================== -->
      <section id="warranty" class="mt-12 scroll-mt-24">
        <div class="mb-5">
          <h2 class="theme-section-heading text-[22px] sm:text-[26px]">
            {{ t('guide.warranty.sectionTitle') }}
          </h2>
          <p class="mt-1 text-sm text-muted-foreground">
            {{ t('guide.warranty.sectionSubtitle') }}
          </p>
        </div>

        <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
          <!-- ChatGPT Warranty Card -->
          <article class="theme-float rounded-[22px] border bg-card p-6 md:col-span-2">
            <div class="flex flex-wrap items-center gap-3">
              <span class="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-lime-400/25 text-emerald-700 dark:bg-lime-400/20 dark:text-lime-300">
                <ShieldCheck class="h-5 w-5" aria-hidden="true" />
              </span>
              <div>
                <h3 class="text-base font-bold text-foreground">{{ t('guide.warranty.gpt.title') }}</h3>
                <p class="text-sm font-semibold text-emerald-700 dark:text-emerald-400">
                  {{ t('guide.warranty.gpt.headline') }}
                </p>
              </div>
            </div>

            <div class="mt-4 grid grid-cols-1 gap-3 sm:grid-cols-3">
              <div class="rounded-2xl bg-secondary/55 p-4 text-[13px] leading-relaxed text-muted-foreground">
                <div class="mb-1.5 flex items-center gap-1.5 font-semibold text-foreground">
                  <CheckCircle2 class="h-4 w-4 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                  <span>{{ t('guide.warranty.gpt.card1Title') }}</span>
                </div>
                {{ t('guide.warranty.gpt.point1') }}
              </div>
              <div class="rounded-2xl bg-secondary/55 p-4 text-[13px] leading-relaxed text-muted-foreground">
                <div class="mb-1.5 flex items-center gap-1.5 font-semibold text-foreground">
                  <CheckCircle2 class="h-4 w-4 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                  <span>{{ t('guide.warranty.gpt.card2Title') }}</span>
                </div>
                {{ t('guide.warranty.gpt.point2') }}
              </div>
              <div class="rounded-2xl bg-secondary/55 p-4 text-[13px] leading-relaxed text-muted-foreground">
                <div class="mb-1.5 flex items-center gap-1.5 font-semibold text-foreground">
                  <CheckCircle2 class="h-4 w-4 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                  <span>{{ t('guide.warranty.gpt.card3Title') }}</span>
                </div>
                {{ t('guide.warranty.gpt.point3') }}
              </div>
            </div>

            <div class="mt-4 space-y-1 border-t pt-3.5 text-xs leading-relaxed text-muted-foreground">
              <p>{{ t('guide.warranty.gpt.verify') }}</p>
              <p class="opacity-85">{{ t('guide.warranty.gpt.exception') }}</p>
            </div>
          </article>

          <!-- SMS Receive Guarantee -->
          <article class="theme-float rounded-[22px] border bg-card p-6">
            <div class="flex items-center gap-2.5">
              <span class="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-primary/15 text-primary">
                <Smartphone class="h-4 w-4" aria-hidden="true" />
              </span>
              <h3 class="text-base font-bold text-foreground">{{ t('guide.warranty.sms.title') }}</h3>
            </div>
            <ul class="mt-3.5 space-y-2 text-[13px] leading-relaxed text-muted-foreground">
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
          </article>

          <!-- Transparent Transaction -->
          <article class="theme-float rounded-[22px] border bg-card p-6">
            <div class="flex items-center gap-2.5">
              <span class="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-secondary text-foreground">
                <ReceiptText class="h-4 w-4" aria-hidden="true" />
              </span>
              <h3 class="text-base font-bold text-foreground">{{ t('guide.warranty.order.title') }}</h3>
            </div>
            <p class="mt-3.5 text-[13px] leading-relaxed text-muted-foreground">
              {{ t('guide.warranty.order.desc') }}
            </p>
            <div class="mt-4 flex flex-wrap gap-2">
              <router-link
                :to="ordersPath"
                class="inline-flex h-8 items-center gap-1.5 rounded-full bg-secondary px-3.5 text-xs font-semibold text-foreground transition-colors hover:bg-secondary/80"
              >
                <ClipboardList class="h-3.5 w-3.5" aria-hidden="true" />
                <span>{{ t('guide.session.openOrdersBtn') }}</span>
              </router-link>
            </div>
          </article>
        </div>
      </section>

      <!-- ==================== Section 3: Auto SMS 3-Step Guide ==================== -->
      <section id="sms-guide" class="mt-12 scroll-mt-24">
        <div class="mb-5">
          <h2 class="theme-section-heading text-[22px] sm:text-[26px]">
            {{ t('guide.sms.title') }}
          </h2>
          <p class="mt-1 text-sm text-muted-foreground">
            {{ t('guide.sms.subtitle') }}
          </p>
        </div>

        <div class="grid grid-cols-1 gap-3.5 sm:grid-cols-3">
          <div class="theme-float rounded-[20px] border bg-card p-5">
            <span class="inline-flex h-7 w-7 items-center justify-center rounded-full bg-foreground text-xs font-bold text-background">
              1
            </span>
            <h3 class="mt-3 text-[15px] font-bold text-foreground">{{ t('guide.sms.step1Title') }}</h3>
            <p class="mt-1.5 text-[13px] leading-relaxed text-muted-foreground">{{ t('guide.sms.step1Desc') }}</p>
          </div>
          <div class="theme-float rounded-[20px] border bg-card p-5">
            <span class="inline-flex h-7 w-7 items-center justify-center rounded-full bg-foreground text-xs font-bold text-background">
              2
            </span>
            <h3 class="mt-3 text-[15px] font-bold text-foreground">{{ t('guide.sms.step2Title') }}</h3>
            <p class="mt-1.5 text-[13px] leading-relaxed text-muted-foreground">{{ t('guide.sms.step2Desc') }}</p>
          </div>
          <div class="theme-float rounded-[20px] border bg-card p-5">
            <span class="inline-flex h-7 w-7 items-center justify-center rounded-full bg-foreground text-xs font-bold text-background">
              3
            </span>
            <h3 class="mt-3 text-[15px] font-bold text-foreground">{{ t('guide.sms.step3Title') }}</h3>
            <p class="mt-1.5 text-[13px] leading-relaxed text-muted-foreground">{{ t('guide.sms.step3Desc') }}</p>
          </div>
        </div>
      </section>

      <!-- ==================== Section 4: Full Pre-Purchase FAQ ==================== -->
      <div class="mt-12">
        <StorefrontFaqSection :compact="false" :show-header-link="false" />
      </div>
    </div>
  </div>
</template>

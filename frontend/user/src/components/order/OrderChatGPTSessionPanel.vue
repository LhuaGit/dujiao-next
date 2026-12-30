<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  AlertTriangle,
  ArrowUpRight,
  BookOpen,
  Check,
  CheckCircle2,
  Clock,
  Copy,
  KeyRound,
  RefreshCw,
  Send,
} from 'lucide-vue-next'
import { guestOrderAPI, userOrderAPI } from '../../api'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { useLocalized } from '../../composables/useProduct'
import { copyText } from '../../utils/clipboard'
import { toast } from '../../composables/useToast'
import { CHATGPT_LOGIN_URL, CHATGPT_SESSION_URL } from '../../utils/guideSupport'
import {
  collectChatGPTSessionItems,
  isPaidChatGPTPlan,
  parseChatGPTSession,
  type ChatGPTSessionOrderItemTarget,
} from '../../utils/chatgptSession'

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
const { getLocalizedText } = useLocalized()

const targets = computed(() => collectChatGPTSessionItems(props.order))
const shouldShow = computed(() => targets.value.length > 0)

const drafts = reactive<Record<string, string>>({})
const resubmittingMap = reactive<Record<string, boolean>>({})
const submittingKey = ref('')
const copiedLink = ref(false)

const planLabel = (planType?: string | null): string => {
  const normalized = String(planType || '').trim().toLowerCase()
  if (!normalized) return t('guide.checker.plans.unknown')
  const key = `guide.checker.plans.${normalized}`
  const translated = t(key)
  return translated === key ? normalized.toUpperCase() : translated
}

const formatTimestamp = (raw?: string | null): string => {
  if (!raw) return ''
  const d = new Date(raw)
  if (Number.isNaN(d.getTime())) return raw
  return d.toLocaleString()
}

const getPreview = (key: string) => {
  const raw = drafts[key] || ''
  if (!raw.trim()) return null
  return parseChatGPTSession(raw)
}

const parseErrorLabel = (code?: string): string => {
  if (!code) return ''
  const key = `guide.checker.errors.${code}`
  const translated = t(key)
  return translated === key ? t('guide.checker.errors.invalid_json') : translated
}

const handleCopySessionUrl = async () => {
  try {
    await copyText(CHATGPT_SESSION_URL)
    copiedLink.value = true
    toast.success(t('guide.session.copiedToast'))
    window.setTimeout(() => {
      copiedLink.value = false
    }, 1800)
  } catch {
    toast.error(t('guide.session.copyFailed'))
  }
}

const handleSubmit = async (target: ChatGPTSessionOrderItemTarget) => {
  if (!props.order?.order_no) return
  const raw = (drafts[target.key] || '').trim()
  const parsed = parseChatGPTSession(raw)
  if (!parsed.ok) {
    toast.error(parseErrorLabel(parsed.errorCode))
    return
  }

  submittingKey.value = target.key
  try {
    const payload = {
      child_order_no: target.childOrderNo || undefined,
      item_index: target.itemIndex,
      session_json: raw,
    }
    if (props.mode === 'guest') {
      await guestOrderAPI.submitChatGPTSession(props.order.order_no, {
        email: String(props.guestAuth?.email || '').trim(),
        order_password: String(props.guestAuth?.order_password || '').trim(),
        ...payload,
      })
    } else {
      await userOrderAPI.submitChatGPTSession(props.order.order_no, payload)
    }
    drafts[target.key] = ''
    resubmittingMap[target.key] = false
    toast.success(t('orderChatgptSession.submitSuccess'))
    emit('updated')
  } catch (err: any) {
    const msg = err?.response?.data?.message || err?.message
    toast.error(typeof msg === 'string' && msg.trim() ? msg.trim() : t('orderChatgptSession.submitFailed'))
  } finally {
    submittingKey.value = ''
  }
}

const isEditingForm = (target: ChatGPTSessionOrderItemTarget): boolean => {
  if (target.status === 'pending_submission') return true
  if (target.status === 'queued' && resubmittingMap[target.key]) return true
  return false
}
</script>

<template>
  <section
    v-if="shouldShow"
    id="chatgpt-session-panel"
    class="scroll-mt-24 rounded-2xl border border-primary/25 bg-card p-5 shadow-sm md:p-6"
  >
    <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
      <div class="flex items-center gap-2.5">
        <div class="flex h-10 w-10 items-center justify-center rounded-xl bg-primary/10 text-primary">
          <KeyRound class="h-5 w-5" aria-hidden="true" />
        </div>
        <div>
          <h2 class="text-base font-bold text-foreground">{{ t('orderChatgptSession.title') }}</h2>
          <p class="text-xs text-muted-foreground">{{ t('orderChatgptSession.subtitle') }}</p>
        </div>
      </div>

      <router-link
        to="/guide"
        class="inline-flex h-8 items-center gap-1.5 rounded-full border bg-secondary/70 px-3.5 text-xs font-medium text-foreground transition-colors hover:bg-secondary"
      >
        <BookOpen class="h-3.5 w-3.5" aria-hidden="true" />
        <span>{{ t('orderChatgptSession.viewGuide') }}</span>
      </router-link>
    </div>

    <div class="space-y-4">
      <div
        v-for="target in targets"
        :key="target.key"
        class="rounded-xl border border-border bg-secondary/30 p-4 space-y-4"
      >
        <!-- Item Header -->
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="min-w-0">
            <div class="text-sm font-semibold text-foreground">
              {{ getLocalizedText(target.title) }}
            </div>
            <div v-if="target.childOrderNo" class="mt-0.5 text-xs text-muted-foreground">
              {{ t('orderDetail.childOrderNo') }}：{{ target.childOrderNo }}
            </div>
          </div>

          <Badge
            v-if="target.status === 'queued'"
            variant="warning"
            size="sm"
            class="gap-1.5"
          >
            <span class="inline-block h-1.5 w-1.5 animate-pulse rounded-full bg-amber-500"></span>
            {{ t('orderChatgptSession.statusQueued') }}
          </Badge>
          <Badge
            v-else-if="target.status === 'completed'"
            variant="success"
            size="sm"
          >
            {{ t('orderChatgptSession.statusCompleted') }}
          </Badge>
          <Badge
            v-else
            variant="info"
            size="sm"
          >
            {{ t('orderChatgptSession.statusPending') }}
          </Badge>
        </div>

        <!-- Queued Status Card -->
        <div
          v-if="target.status === 'queued' && !resubmittingMap[target.key]"
          class="rounded-xl border border-amber-200 bg-amber-50/75 p-4 dark:border-amber-800/80 dark:bg-amber-950/30 space-y-3"
        >
          <div class="flex items-start gap-3">
            <div class="mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-amber-500/15 text-amber-700 dark:text-amber-300">
              <Clock class="h-4.5 w-4.5" aria-hidden="true" />
            </div>
            <div class="min-w-0 flex-1">
              <div class="text-sm font-bold text-amber-900 dark:text-amber-200">
                {{ t('orderChatgptSession.queuedTitle') }}
              </div>
              <p class="mt-1 text-xs leading-relaxed text-amber-800/90 dark:text-amber-300/90">
                {{ t('orderChatgptSession.queuedDesc') }}
              </p>
            </div>
          </div>

          <div
            v-if="target.summary"
            class="grid grid-cols-1 gap-2 rounded-xl border border-amber-200/70 bg-background/85 p-3 text-xs sm:grid-cols-3 dark:border-amber-800/50"
          >
            <div>
              <span class="text-muted-foreground">{{ t('guide.checker.emailLabel') }}</span>
              <div class="mt-0.5 truncate font-semibold text-foreground">{{ target.summary.email || '-' }}</div>
            </div>
            <div>
              <span class="text-muted-foreground">{{ t('guide.checker.planLabel') }}</span>
              <div class="mt-0.5 font-semibold text-foreground">{{ planLabel(target.summary.plan_type) }}</div>
            </div>
            <div>
              <span class="text-muted-foreground">{{ t('orderChatgptSession.submittedAtLabel') }}</span>
              <div class="mt-0.5 font-medium text-foreground">{{ formatTimestamp(target.summary.submitted_at) || '-' }}</div>
            </div>
          </div>

          <div class="flex flex-wrap items-center justify-between gap-2 pt-0.5">
            <span class="text-[11px] text-amber-800/80 dark:text-amber-300/80">
              {{ t('orderChatgptSession.resubmitHint') }}
            </span>
            <Button
              size="sm"
              variant="outline"
              class="h-8 rounded-full text-xs"
              @click="resubmittingMap[target.key] = true"
            >
              <RefreshCw class="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
              {{ t('orderChatgptSession.resubmitBtn') }}
            </Button>
          </div>
        </div>

        <!-- Completed Status Card -->
        <div
          v-else-if="target.status === 'completed'"
          class="rounded-xl border border-emerald-200 bg-emerald-50/80 p-4 dark:border-emerald-800 dark:bg-emerald-950/30"
        >
          <div class="flex items-start gap-2.5">
            <CheckCircle2 class="mt-0.5 h-4.5 w-4.5 shrink-0 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
            <div class="text-xs leading-relaxed text-emerald-800 dark:text-emerald-200">
              <div class="font-semibold">{{ t('orderChatgptSession.completedTitle') }}</div>
              <p class="mt-1">
                {{
                  target.summary?.email
                    ? t('orderChatgptSession.completedDescWithEmail', { email: target.summary.email })
                    : t('orderChatgptSession.completedDesc')
                }}
              </p>
            </div>
          </div>
        </div>

        <!-- Submission / Resubmission Form -->
        <div v-if="isEditingForm(target)" class="space-y-3">
          <div class="flex flex-wrap items-center gap-2 text-xs">
            <a
              :href="CHATGPT_LOGIN_URL"
              target="_blank"
              rel="noopener noreferrer"
              class="inline-flex h-8 items-center gap-1 rounded-full border bg-background px-3.5 font-medium text-foreground transition-colors hover:bg-secondary"
            >
              <span>{{ t('orderChatgptSession.step1Link') }}</span>
              <ArrowUpRight class="h-3.5 w-3.5 text-muted-foreground" aria-hidden="true" />
            </a>
            <a
              :href="CHATGPT_SESSION_URL"
              target="_blank"
              rel="noopener noreferrer"
              class="inline-flex h-8 items-center gap-1 rounded-full bg-foreground px-3.5 font-semibold text-background transition-opacity hover:opacity-90"
            >
              <span>{{ t('orderChatgptSession.step2Link') }}</span>
              <ArrowUpRight class="h-3.5 w-3.5" aria-hidden="true" />
            </a>
            <button
              type="button"
              class="inline-flex h-8 items-center gap-1 rounded-full border bg-background px-3 text-muted-foreground transition-colors hover:text-foreground"
              @click="handleCopySessionUrl"
            >
              <Check v-if="copiedLink" class="h-3.5 w-3.5 text-emerald-600" aria-hidden="true" />
              <Copy v-else class="h-3.5 w-3.5" aria-hidden="true" />
              <span>{{ copiedLink ? t('guide.session.linkCopied') : t('guide.session.copyLink') }}</span>
            </button>
          </div>

          <textarea
            v-model="drafts[target.key]"
            rows="4"
            class="w-full rounded-xl border bg-background p-3 font-mono text-xs text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-primary/30"
            :placeholder="t('orderChatgptSession.textareaPlaceholder')"
          ></textarea>

          <!-- Live Parse Preview -->
          <div v-if="getPreview(target.key)" class="text-xs">
            <div
              v-if="getPreview(target.key)?.ok && getPreview(target.key)?.data"
              class="rounded-xl border border-emerald-200 bg-emerald-50/70 p-3 dark:border-emerald-800/70 dark:bg-emerald-950/30 space-y-1.5"
            >
              <div class="flex flex-wrap items-center gap-2">
                <CheckCircle2 class="h-4 w-4 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                <span class="font-semibold text-foreground">
                  {{ getPreview(target.key)?.data?.email || getPreview(target.key)?.data?.accountId }}
                </span>
                <Badge
                  :variant="isPaidChatGPTPlan(getPreview(target.key)?.data?.planType) ? 'warning' : 'success'"
                  size="sm"
                >
                  {{ planLabel(getPreview(target.key)?.data?.planType) }}
                </Badge>
              </div>
              <p class="text-[11px] text-muted-foreground">
                {{
                  isPaidChatGPTPlan(getPreview(target.key)?.data?.planType)
                    ? t('guide.checker.paidPlanHint', { plan: planLabel(getPreview(target.key)?.data?.planType) })
                    : t('guide.checker.freePlanHint')
                }}
              </p>
            </div>
            <div
              v-else
              class="flex items-start gap-2 rounded-xl border border-destructive/30 bg-destructive/5 p-3 text-destructive"
            >
              <AlertTriangle class="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
              <span>{{ parseErrorLabel(getPreview(target.key)?.errorCode) }}</span>
            </div>
          </div>

          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="text-[11px] text-muted-foreground">
              {{ t('orderChatgptSession.securityNote') }}
            </span>
            <div class="flex items-center gap-2">
              <Button
                v-if="target.status === 'queued' && resubmittingMap[target.key]"
                size="sm"
                variant="ghost"
                @click="resubmittingMap[target.key] = false"
              >
                {{ t('common.cancel') }}
              </Button>
              <Button
                size="sm"
                class="rounded-full font-semibold"
                :disabled="submittingKey === target.key || !getPreview(target.key)?.ok"
                @click="handleSubmit(target)"
              >
                <Send class="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
                {{
                  submittingKey === target.key
                    ? t('orderChatgptSession.submitting')
                    : t('orderChatgptSession.submitBtn')
                }}
              </Button>
            </div>
          </div>
        </div>
      </div>
    </div>
  </section>
</template>

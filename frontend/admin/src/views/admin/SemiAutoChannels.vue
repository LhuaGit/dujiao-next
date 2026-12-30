<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { CheckCircle2, AlertTriangle, RefreshCw, ShieldCheck, KeyRound, ExternalLink } from 'lucide-vue-next'
import { adminAPI } from '@/api/admin'
import type { AdminSemiAutoChannel, AdminSemiAutoChannelTestResult } from '@/api/types'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { Checkbox } from '@/components/ui/checkbox'
import { Card, CardContent } from '@/components/ui/card'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { formatDate } from '@/utils/format'
import { notifyError, notifySuccess } from '@/utils/notify'

const { t } = useI18n()

interface ChannelFormState {
  name: string
  base_url: string
  user_agent: string
  status: string
  auto_deliver_on_verify: boolean
  cookie: string
  clear_cookie: boolean
}

const loading = ref(true)
const channels = ref<AdminSemiAutoChannel[]>([])
const forms = reactive<Record<string, ChannelFormState>>({})
const savingMap = reactive<Record<string, boolean>>({})
const testingMap = reactive<Record<string, boolean>>({})

const syncChannelForm = (ch: AdminSemiAutoChannel) => {
  forms[ch.channel_type] = {
    name: ch.name || '',
    base_url: ch.base_url || '',
    user_agent: ch.user_agent || '',
    status: ch.status || 'active',
    auto_deliver_on_verify: ch.auto_deliver_on_verify !== false,
    cookie: '',
    clear_cookie: false,
  }
}

const extractChannelItems = (raw: unknown): AdminSemiAutoChannel[] => {
  if (Array.isArray(raw)) {
    return raw as AdminSemiAutoChannel[]
  }
  if (raw && typeof raw === 'object' && Array.isArray((raw as { items?: unknown }).items)) {
    return (raw as { items: AdminSemiAutoChannel[] }).items
  }
  return []
}

const fetchChannels = async () => {
  loading.value = true
  try {
    const res = await adminAPI.getSemiAutoChannels()
    const list = extractChannelItems(res.data?.data)
    channels.value = list
    list.forEach(syncChannelForm)
  } catch (err: any) {
    channels.value = []
    notifyError(err?.response?.data?.msg || err?.response?.data?.message || err?.message || t('admin.semiAutoChannels.errors.fetchFailed'))
  } finally {
    loading.value = false
  }
}

const handleSave = async (channel: AdminSemiAutoChannel) => {
  const form = forms[channel.channel_type]
  if (!form) return
  if (!form.name.trim()) {
    notifyError(t('admin.semiAutoChannels.errors.nameRequired'))
    return
  }
  if (!form.base_url.trim()) {
    notifyError(t('admin.semiAutoChannels.errors.baseUrlRequired'))
    return
  }

  savingMap[channel.channel_type] = true
  try {
    const payload: Record<string, unknown> = {
      name: form.name.trim(),
      base_url: form.base_url.trim(),
      user_agent: form.user_agent.trim(),
      status: form.status,
      auto_deliver_on_verify: Boolean(form.auto_deliver_on_verify),
      clear_cookie: Boolean(form.clear_cookie),
    }
    if (form.cookie.trim()) {
      payload.cookie = form.cookie.trim()
      payload.clear_cookie = false
    }
    const res = await adminAPI.updateSemiAutoChannel(channel.channel_type, payload)
    const updated = res.data?.data as AdminSemiAutoChannel | undefined
    if (updated && updated.channel_type) {
      const idx = channels.value.findIndex((item) => item.channel_type === updated.channel_type)
      if (idx >= 0) {
        channels.value[idx] = updated
      }
      syncChannelForm(updated)
    } else {
      await fetchChannels()
    }
    notifySuccess(t('admin.semiAutoChannels.messages.saveSuccess'))
  } catch (err: any) {
    notifyError(err?.response?.data?.msg || err?.response?.data?.message || err?.message || t('admin.semiAutoChannels.errors.saveFailed'))
  } finally {
    savingMap[channel.channel_type] = false
  }
}

const handleTest = async (channel: AdminSemiAutoChannel) => {
  testingMap[channel.channel_type] = true
  try {
    const res = await adminAPI.testSemiAutoChannel(channel.channel_type)
    const data = res.data?.data as AdminSemiAutoChannelTestResult | undefined
    if (data?.ok) {
      notifySuccess(
        t('admin.semiAutoChannels.messages.testSuccess', {
          account: data.account || data.member_id || '-',
        }),
      )
    } else {
      notifyError(data?.message || t('admin.semiAutoChannels.errors.testFailed'))
    }
    await fetchChannels()
  } catch (err: any) {
    notifyError(err?.response?.data?.msg || err?.response?.data?.message || err?.message || t('admin.semiAutoChannels.errors.testFailed'))
    await fetchChannels()
  } finally {
    testingMap[channel.channel_type] = false
  }
}

onMounted(() => {
  fetchChannels()
})
</script>

<template>
  <div class="space-y-6">
    <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
      <div>
        <h1 class="text-2xl font-semibold">{{ t('admin.semiAutoChannels.title') }}</h1>
        <p class="mt-1 text-sm text-muted-foreground">{{ t('admin.semiAutoChannels.subtitle') }}</p>
      </div>
      <Button variant="outline" class="w-full sm:w-auto" :disabled="loading" @click="fetchChannels">
        <RefreshCw class="mr-1.5 h-4 w-4" :class="loading ? 'animate-spin' : ''" />
        {{ t('admin.common.refresh') }}
      </Button>
    </div>

    <Card class="rounded-xl border-teal-200/80 bg-teal-50/40 shadow-none dark:border-teal-800/60 dark:bg-teal-950/20">
      <CardContent class="p-4 space-y-2">
        <div class="flex items-center gap-2 text-sm font-semibold text-teal-900 dark:text-teal-200">
          <ShieldCheck class="h-4 w-4 shrink-0" />
          <span>{{ t('admin.semiAutoChannels.workflowTitle') }}</span>
        </div>
        <ol class="list-decimal space-y-1 pl-5 text-xs leading-relaxed text-muted-foreground">
          <li>{{ t('admin.semiAutoChannels.workflowStep1') }}</li>
          <li>{{ t('admin.semiAutoChannels.workflowStep2') }}</li>
          <li>{{ t('admin.semiAutoChannels.workflowStep3') }}</li>
        </ol>
      </CardContent>
    </Card>

    <div v-if="loading" class="space-y-4">
      <div class="h-64 animate-pulse rounded-xl border border-border bg-muted/40"></div>
    </div>

    <div v-else-if="!channels.length" class="rounded-xl border border-border bg-card p-8 text-center text-sm text-muted-foreground">
      {{ t('admin.semiAutoChannels.empty') }}
    </div>

    <div v-else class="space-y-6">
      <Card v-for="channel in channels" :key="channel.channel_type" class="rounded-xl border-border bg-card shadow-sm">
        <CardContent class="p-5 sm:p-6 space-y-5">
          <div class="flex flex-col gap-3 border-b border-border pb-4 sm:flex-row sm:items-start sm:justify-between">
            <div class="space-y-1.5">
              <div class="flex flex-wrap items-center gap-2">
                <h2 class="text-lg font-semibold text-foreground">{{ channel.name }}</h2>
                <span class="rounded-md border border-border bg-muted/50 px-2 py-0.5 font-mono text-xs text-muted-foreground">
                  {{ channel.channel_type }}
                </span>
                <span
                  class="rounded-full border px-2.5 py-0.5 text-xs font-medium"
                  :class="
                    channel.status === 'active'
                      ? 'border-emerald-200 bg-emerald-50 text-emerald-700'
                      : 'border-border bg-muted/40 text-muted-foreground'
                  "
                >
                  {{ channel.status === 'active' ? t('admin.semiAutoChannels.status.active') : t('admin.semiAutoChannels.status.disabled') }}
                </span>
                <span
                  class="inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-xs font-medium"
                  :class="
                    channel.has_cookie
                      ? 'border-sky-200 bg-sky-50 text-sky-700'
                      : 'border-amber-200 bg-amber-50 text-amber-700'
                  "
                >
                  <KeyRound class="h-3 w-3" />
                  {{ channel.has_cookie ? t('admin.semiAutoChannels.cookieBadge.saved') : t('admin.semiAutoChannels.cookieBadge.missing') }}
                </span>
              </div>

              <div v-if="channel.last_checked_at" class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                <span
                  class="inline-flex items-center gap-1 font-medium"
                  :class="channel.last_check_ok ? 'text-emerald-700 dark:text-emerald-400' : 'text-rose-600 dark:text-rose-400'"
                >
                  <CheckCircle2 v-if="channel.last_check_ok" class="h-3.5 w-3.5" />
                  <AlertTriangle v-else class="h-3.5 w-3.5" />
                  {{ channel.last_check_ok ? t('admin.semiAutoChannels.checkOk') : t('admin.semiAutoChannels.checkFailed') }}
                </span>
                <span v-if="channel.last_account">
                  {{ t('admin.semiAutoChannels.lastAccount') }}：<strong class="text-foreground">{{ channel.last_account }}</strong>
                </span>
                <span>{{ t('admin.semiAutoChannels.lastCheckedAt') }}：{{ formatDate(channel.last_checked_at) }}</span>
              </div>
              <div
                v-if="channel.last_error"
                class="mt-2 rounded-lg border border-rose-200 bg-rose-50/70 px-3 py-2 text-xs text-rose-700 dark:border-rose-800/60 dark:bg-rose-950/30 dark:text-rose-300"
              >
                {{ channel.last_error }}
              </div>
            </div>

            <a
              v-if="channel.base_url"
              :href="channel.base_url"
              target="_blank"
              rel="noopener noreferrer"
              class="inline-flex items-center gap-1 text-xs font-medium text-primary hover:underline"
            >
              <span>{{ t('admin.semiAutoChannels.openUpstream') }}</span>
              <ExternalLink class="h-3.5 w-3.5" />
            </a>
          </div>

          <form v-if="forms[channel.channel_type]" class="space-y-4" @submit.prevent="handleSave(channel)">
            <div class="grid grid-cols-1 gap-4 md:grid-cols-3">
              <div>
                <label class="mb-1.5 block text-xs font-medium text-muted-foreground">
                  {{ t('admin.semiAutoChannels.form.name') }}
                </label>
                <Input
                  v-model="forms[channel.channel_type]!.name"
                  :placeholder="t('admin.semiAutoChannels.form.namePlaceholder')"
                />
              </div>

              <div>
                <label class="mb-1.5 block text-xs font-medium text-muted-foreground">
                  {{ t('admin.semiAutoChannels.form.baseUrl') }}
                </label>
                <Input
                  v-model="forms[channel.channel_type]!.base_url"
                  :placeholder="t('admin.semiAutoChannels.form.baseUrlPlaceholder')"
                />
              </div>

              <div>
                <label class="mb-1.5 block text-xs font-medium text-muted-foreground">
                  {{ t('admin.semiAutoChannels.form.status') }}
                </label>
                <Select v-model="forms[channel.channel_type]!.status">
                  <SelectTrigger class="h-9 w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="active">{{ t('admin.semiAutoChannels.status.active') }}</SelectItem>
                    <SelectItem value="disabled">{{ t('admin.semiAutoChannels.status.disabled') }}</SelectItem>
                  </SelectContent>
                </Select>
              </div>
            </div>

            <div>
              <label class="mb-1.5 block text-xs font-medium text-muted-foreground">
                {{ t('admin.semiAutoChannels.form.cookie') }}
              </label>
              <Textarea
                v-model="forms[channel.channel_type]!.cookie"
                rows="3"
                class="font-mono text-xs"
                :placeholder="
                  channel.has_cookie
                    ? t('admin.semiAutoChannels.form.cookieSavedPlaceholder')
                    : t('admin.semiAutoChannels.form.cookieEmptyPlaceholder')
                "
              />
              <div class="mt-1.5 flex flex-wrap items-center justify-between gap-2">
                <p class="text-xs text-muted-foreground">{{ t('admin.semiAutoChannels.form.cookieTip') }}</p>
                <label v-if="channel.has_cookie" class="inline-flex cursor-pointer items-center gap-1.5 text-xs text-rose-600">
                  <Checkbox
                    :model-value="forms[channel.channel_type]!.clear_cookie"
                    @update:model-value="(val) => { forms[channel.channel_type]!.clear_cookie = Boolean(val) }"
                  />
                  <span>{{ t('admin.semiAutoChannels.form.clearCookie') }}</span>
                </label>
              </div>
            </div>

            <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
              <div>
                <label class="mb-1.5 block text-xs font-medium text-muted-foreground">
                  {{ t('admin.semiAutoChannels.form.userAgent') }}
                </label>
                <Input
                  v-model="forms[channel.channel_type]!.user_agent"
                  :placeholder="t('admin.semiAutoChannels.form.userAgentPlaceholder')"
                />
                <p class="mt-1 text-xs text-muted-foreground">{{ t('admin.semiAutoChannels.form.userAgentTip') }}</p>
              </div>

              <div class="rounded-lg border border-border bg-muted/20 p-3.5">
                <div class="flex items-center justify-between gap-3">
                  <Label :for="`auto-deliver-${channel.channel_type}`" class="text-xs font-semibold text-foreground cursor-pointer">
                    {{ t('admin.semiAutoChannels.form.autoDeliverOnVerify') }}
                  </Label>
                  <Switch
                    :id="`auto-deliver-${channel.channel_type}`"
                    v-model="forms[channel.channel_type]!.auto_deliver_on_verify"
                  />
                </div>
                <p class="mt-1.5 text-xs leading-relaxed text-muted-foreground">
                  {{ t('admin.semiAutoChannels.form.autoDeliverOnVerifyTip') }}
                </p>
              </div>
            </div>

            <div class="flex flex-col-reverse gap-2 border-t border-border pt-4 sm:flex-row sm:justify-end">
              <Button
                type="button"
                variant="outline"
                :disabled="testingMap[channel.channel_type] || savingMap[channel.channel_type]"
                @click="handleTest(channel)"
              >
                {{
                  testingMap[channel.channel_type]
                    ? t('admin.semiAutoChannels.actions.testing')
                    : t('admin.semiAutoChannels.actions.testCookie')
                }}
              </Button>
              <Button
                type="submit"
                :disabled="savingMap[channel.channel_type] || testingMap[channel.channel_type]"
              >
                {{
                  savingMap[channel.channel_type]
                    ? t('admin.common.saving')
                    : t('admin.semiAutoChannels.actions.save')
                }}
              </Button>
            </div>
          </form>
        </CardContent>
      </Card>
    </div>
  </div>
</template>

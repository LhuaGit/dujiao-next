<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useDebounceFn } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import { adminAPI, type AdminAffiliateSetting } from '@/api/admin'
import { AFFILIATE_PROFILE_STATUS_ACTIVE, AFFILIATE_PROFILE_STATUS_DISABLED } from '@/constants/affiliate'
import { useAdminAuthStore } from '@/stores/auth'
import IdCell from '@/components/IdCell.vue'
import ListPagination from '@/components/ListPagination.vue'
import TableSkeleton from '@/components/TableSkeleton.vue'
import AffiliateUserRateModal, { type AffiliateRateTarget } from '@/views/admin/components/AffiliateUserRateModal.vue'
import { useListRefresh, type ListFetchOptions } from '@/composables/useListRefresh'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { Switch } from '@/components/ui/switch'
import { Label } from '@/components/ui/label'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { adminUrl } from '@/utils/adminBase'
import { formatAffiliateRateValue, parseAffiliateRate } from '@/utils/affiliateRate'
import { confirmAction } from '@/utils/confirm'
import { formatDate } from '@/utils/format'
import { notifyError, notifySuccess } from '@/utils/notify'

const { t } = useI18n()
const authStore = useAdminAuthStore()
const loading = ref(false)

const form = reactive({
  enabled: false,
  commission_rate: 0,
  confirm_days: 0,
  min_withdraw_amount: 0,
  withdraw_channels_text: '',
})

const canViewCustomRates = computed(() => authStore.hasPermission('GET:/admin/affiliates/users'))
const canCreateCustomRate = computed(
  () => authStore.hasPermission('POST:/admin/affiliates/users/commission-rate') && authStore.hasPermission('GET:/admin/users'),
)
const canEditCustomRate = computed(() => authStore.hasPermission('PATCH:/admin/affiliates/users/1/commission-rate'))

const customRatesLoading = ref(false)
const { refreshing: customRatesRefreshing, refreshList: refreshCustomRatesList } = useListRefresh()
const customRateRows = ref<any[]>([])
const customRateKeyword = ref('')
const operatingProfileID = ref<number | null>(null)
const customRatePagination = ref({
  page: 1,
  page_size: 10,
  total: 0,
  total_page: 1,
})
const pageSizeOptions = [10, 20, 50]

const rateModalOpen = ref(false)
const rateModalMode = ref<'create' | 'edit'>('create')
const rateModalTarget = ref<AffiliateRateTarget | null>(null)

const normalizeNumber = (value: unknown, fallback: number) => {
  if (value === null || value === undefined || value === '') return fallback
  const parsed = Number(value)
  if (Number.isNaN(parsed)) return fallback
  return parsed
}

const clampNumber = (value: unknown, min: number, max: number, fallback: number) => {
  const parsed = normalizeNumber(value, fallback)
  if (parsed < min) return min
  if (parsed > max) return max
  return parsed
}

const splitChannels = (raw: string) => {
  return raw
    .split(/\r?\n|,/)
    .map((item) => item.trim())
    .filter((item) => item !== '')
}

const joinChannels = (items: unknown) => {
  if (!Array.isArray(items)) return ''
  return items
    .map((item) => String(item || '').trim())
    .filter((item) => item !== '')
    .join('\n')
}

const userDetailLink = (userId: number) => adminUrl(`/users/${userId}`)
const resolveProfileID = (row: Record<string, unknown>) => Number((row?.profile as Record<string, unknown>)?.id || row?.id || 0)
const resolveUserID = (row: Record<string, unknown>) => Number((row?.profile as Record<string, unknown>)?.user_id || row?.user_id || 0)
const resolveProfileStatus = (row: Record<string, unknown>) => String((row?.profile as Record<string, unknown>)?.status || row?.status || '').trim()
const resolveCustomRate = (row: Record<string, unknown>) =>
  parseAffiliateRate((row?.profile as Record<string, unknown>)?.commission_rate_percent ?? row?.commission_rate_percent)

const statusLabel = (status?: string) => {
  if (status === AFFILIATE_PROFILE_STATUS_ACTIVE) return t('admin.affiliatesUsers.status.active')
  if (status === AFFILIATE_PROFILE_STATUS_DISABLED) return t('admin.affiliatesUsers.status.disabled')
  return status || '-'
}

const statusClass = (status?: string) => {
  if (status === AFFILIATE_PROFILE_STATUS_ACTIVE) return 'border-emerald-200 bg-emerald-50 text-emerald-700'
  if (status === AFFILIATE_PROFILE_STATUS_DISABLED) return 'border-zinc-200 bg-zinc-50 text-zinc-700'
  return 'border-border bg-muted/30 text-muted-foreground'
}

const rateBadgeClass = (rate: number | null) => {
  if (rate === 0) return 'border-amber-200 bg-amber-50 text-amber-700'
  return 'border-sky-200 bg-sky-50 text-sky-700'
}

const rateBadgeText = (rate: number | null) => {
  if (rate === 0) return t('admin.affiliatesUsers.rate.customZero')
  return t('admin.affiliatesUsers.rate.custom', { rate: formatAffiliateRateValue(rate) })
}

const fetchSettings = async () => {
  loading.value = true
  try {
    const res = await adminAPI.getAffiliateSettings()
    if (res.data && res.data.data) {
      const data = res.data.data as AdminAffiliateSetting
      form.enabled = Boolean(data.enabled)
      form.commission_rate = clampNumber(data.commission_rate, 0, 100, 0)
      form.confirm_days = clampNumber(data.confirm_days, 0, 3650, 0)
      form.min_withdraw_amount = Math.max(normalizeNumber(data.min_withdraw_amount, 0), 0)
      form.withdraw_channels_text = joinChannels(data.withdraw_channels)
    }
  } catch (err: any) {
    notifyError(err?.response?.data?.message || t('admin.settings.alerts.loadFailed'))
  } finally {
    loading.value = false
  }
}

const saveSettings = async () => {
  loading.value = true
  try {
    const payload = {
      enabled: form.enabled,
      commission_rate: clampNumber(form.commission_rate, 0, 100, 0),
      confirm_days: clampNumber(form.confirm_days, 0, 3650, 0),
      min_withdraw_amount: Math.max(normalizeNumber(form.min_withdraw_amount, 0), 0),
      withdraw_channels: splitChannels(form.withdraw_channels_text),
    }
    const response = await adminAPI.updateAffiliateSettings(payload)
    const data = response.data?.data as AdminAffiliateSetting | undefined
    if (data) {
      form.enabled = Boolean(data.enabled)
      form.commission_rate = clampNumber(data.commission_rate, 0, 100, payload.commission_rate)
      form.confirm_days = clampNumber(data.confirm_days, 0, 3650, payload.confirm_days)
      form.min_withdraw_amount = Math.max(normalizeNumber(data.min_withdraw_amount, payload.min_withdraw_amount), 0)
      form.withdraw_channels_text = joinChannels(data.withdraw_channels)
    }
    notifySuccess(t('admin.settings.alerts.saveSuccess'))
  } catch (err: any) {
    notifyError(err?.response?.data?.message || t('admin.settings.alerts.saveFailed'))
  } finally {
    loading.value = false
  }
}

const fetchCustomRates = async (page = 1, options: ListFetchOptions = {}) => {
  if (!canViewCustomRates.value) return
  if (!options.preserveRows) customRatesLoading.value = true
  try {
    const res = await adminAPI.getAffiliateUsers({
      page,
      page_size: customRatePagination.value.page_size,
      keyword: customRateKeyword.value.trim() || undefined,
      has_custom_rate: true,
    })
    customRateRows.value = (res.data.data as any[]) || []
    customRatePagination.value = res.data.pagination || customRatePagination.value
  } catch {
    if (!options.preserveRows) {
      customRateRows.value = []
    }
  } finally {
    if (!options.preserveRows) customRatesLoading.value = false
  }
}

const handleCustomRateSearch = () => {
  fetchCustomRates(1, { preserveRows: true })
}
const debouncedCustomRateSearch = useDebounceFn(handleCustomRateSearch, 300)

const reloadCustomRates = () => fetchCustomRates(customRatePagination.value.page, { preserveRows: true })

const refreshCustomRates = () => {
  refreshCustomRatesList(reloadCustomRates)
}

const changeCustomRatePage = (page: number) => {
  if (page < 1 || page > customRatePagination.value.total_page) return
  fetchCustomRates(page)
}

const changeCustomRatePageSize = (size: number) => {
  if (size === customRatePagination.value.page_size) return
  customRatePagination.value.page_size = size
  fetchCustomRates(1)
}

const openCreateRateModal = () => {
  rateModalMode.value = 'create'
  rateModalTarget.value = null
  rateModalOpen.value = true
}

const openEditRateModal = (row: Record<string, any>) => {
  rateModalMode.value = 'edit'
  rateModalTarget.value = {
    profileId: resolveProfileID(row),
    userId: resolveUserID(row),
    code: String(row?.profile?.code || row?.profile?.affiliate_code || ''),
    displayName: row?.profile?.user?.display_name,
    email: row?.profile?.user?.email,
    commissionRatePercent: row?.profile?.commission_rate_percent ?? row?.commission_rate_percent,
  }
  rateModalOpen.value = true
}

const resetCustomRate = async (row: Record<string, any>) => {
  const profileID = resolveProfileID(row)
  if (profileID <= 0) return
  const confirmed = await confirmAction({
    description: t('admin.affiliatesUsers.actions.resetRateConfirm', { id: profileID }),
  })
  if (!confirmed) return

  operatingProfileID.value = profileID
  try {
    await adminAPI.updateAffiliateUserCommissionRate(profileID, { commission_rate_percent: null })
    notifySuccess(t('admin.affiliatesUsers.rateModal.resetSuccess'))
    await reloadCustomRates()
  } catch (err: any) {
    notifyError(err?.response?.data?.message || err?.message || t('admin.affiliatesUsers.rateModal.saveFailed'))
  } finally {
    operatingProfileID.value = null
  }
}

onMounted(() => {
  fetchSettings()
  fetchCustomRates()
})
</script>

<template>
  <div class="space-y-6">
    <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
      <h1 class="text-2xl font-semibold">{{ t('admin.settings.affiliate.title') }}</h1>
    </div>

    <div class="rounded-xl border border-border bg-card">
      <div class="border-b border-border bg-muted/40 px-6 py-4">
        <p class="text-sm text-muted-foreground">{{ t('admin.settings.affiliate.subtitle') }}</p>
      </div>
      <div class="space-y-6 p-6">
        <div class="flex flex-col gap-3 rounded-lg border border-border bg-muted/20 px-4 py-3 sm:flex-row sm:items-center">
          <Switch id="affiliate-enabled" v-model="form.enabled" />
          <Label for="affiliate-enabled" class="text-sm font-medium">{{ t('admin.settings.affiliate.enabled') }}</Label>
        </div>

        <div class="grid grid-cols-1 gap-6 md:grid-cols-3">
          <div class="space-y-2">
            <label class="text-xs font-medium text-muted-foreground">{{ t('admin.settings.affiliate.commissionRate') }}</label>
            <Input v-model.number="form.commission_rate" type="number" min="0" max="100" step="0.01" />
            <p class="text-xs text-muted-foreground">{{ t('admin.settings.affiliate.commissionRateHint') }}</p>
          </div>
          <div class="space-y-2">
            <label class="text-xs font-medium text-muted-foreground">{{ t('admin.settings.affiliate.confirmDays') }}</label>
            <Input v-model.number="form.confirm_days" type="number" min="0" max="3650" step="1" />
            <p class="text-xs text-muted-foreground">{{ t('admin.settings.affiliate.confirmDaysHint') }}</p>
          </div>
          <div class="space-y-2">
            <label class="text-xs font-medium text-muted-foreground">{{ t('admin.settings.affiliate.minWithdrawAmount') }}</label>
            <Input v-model.number="form.min_withdraw_amount" type="number" min="0" step="0.01" />
            <p class="text-xs text-muted-foreground">{{ t('admin.settings.affiliate.minWithdrawAmountHint') }}</p>
          </div>
        </div>

        <div class="space-y-2">
          <label class="text-xs font-medium text-muted-foreground">{{ t('admin.settings.affiliate.withdrawChannels') }}</label>
          <Textarea
            v-model="form.withdraw_channels_text"
            rows="5"
            :placeholder="t('admin.settings.affiliate.withdrawChannelsPlaceholder')"
          />
          <p class="text-xs text-muted-foreground">{{ t('admin.settings.affiliate.withdrawChannelsHint') }}</p>
        </div>

        <div class="flex justify-end pt-2">
          <Button class="w-full sm:w-auto" @click="saveSettings" :disabled="loading">
            {{ t('admin.settings.actions.save') }}
          </Button>
        </div>
      </div>
    </div>

    <!-- 用户独立返佣比例管理 -->
    <div v-if="canViewCustomRates" class="rounded-xl border border-border bg-card">
      <div class="flex flex-col gap-3 border-b border-border bg-muted/40 px-6 py-4 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h2 class="text-base font-semibold text-foreground">{{ t('admin.settings.affiliate.userRates.title') }}</h2>
          <p class="mt-1 text-xs text-muted-foreground">{{ t('admin.settings.affiliate.userRates.subtitle') }}</p>
        </div>
        <Button v-if="canCreateCustomRate" size="sm" @click="openCreateRateModal">
          {{ t('admin.settings.affiliate.userRates.add') }}
        </Button>
      </div>

      <div class="border-b border-border p-4">
        <div class="flex flex-wrap items-center gap-3">
          <div class="w-full md:w-64">
            <Input
              v-model="customRateKeyword"
              :placeholder="t('admin.settings.affiliate.userRates.searchPlaceholder')"
              @update:model-value="debouncedCustomRateSearch"
            />
          </div>
          <div class="flex-1"></div>
          <Button size="sm" variant="outline" :disabled="customRatesRefreshing" @click="refreshCustomRates">
            {{ t('admin.common.refresh') }}
          </Button>
        </div>
      </div>

      <div class="overflow-x-auto">
        <Table class="min-w-[820px]">
          <TableHeader class="border-b border-border bg-muted/40 text-xs uppercase text-muted-foreground">
            <TableRow>
              <TableHead class="px-6 py-3">{{ t('admin.affiliatesUsers.table.id') }}</TableHead>
              <TableHead class="min-w-[180px] px-6 py-3">{{ t('admin.affiliatesUsers.table.user') }}</TableHead>
              <TableHead class="min-w-[130px] px-6 py-3">{{ t('admin.affiliatesUsers.table.code') }}</TableHead>
              <TableHead class="min-w-[150px] px-6 py-3">{{ t('admin.affiliatesUsers.table.commissionRate') }}</TableHead>
              <TableHead class="min-w-[90px] px-6 py-3">{{ t('admin.affiliatesUsers.table.status') }}</TableHead>
              <TableHead class="min-w-[140px] px-6 py-3">{{ t('admin.settings.affiliate.userRates.updatedAt') }}</TableHead>
              <TableHead class="min-w-[180px] px-6 py-3 text-right">{{ t('admin.affiliatesUsers.table.action') }}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody class="divide-y divide-border">
            <TableRow v-if="customRatesLoading">
              <TableCell :colspan="7" class="p-0">
                <TableSkeleton :columns="7" :rows="4" />
              </TableCell>
            </TableRow>
            <TableRow v-else-if="customRateRows.length === 0">
              <TableCell :colspan="7" class="px-6 py-8 text-center text-sm text-muted-foreground">
                {{ t('admin.settings.affiliate.userRates.empty') }}
              </TableCell>
            </TableRow>
            <TableRow v-for="item in customRateRows" :key="resolveProfileID(item)" class="hover:bg-muted/30">
              <TableCell class="px-6 py-4">
                <IdCell :value="resolveProfileID(item)" />
              </TableCell>
              <TableCell class="min-w-[180px] px-6 py-4 text-xs text-muted-foreground">
                <div>
                  <a
                    v-if="resolveUserID(item) > 0"
                    :href="userDetailLink(resolveUserID(item))"
                    target="_blank"
                    rel="noopener"
                    class="font-mono text-primary underline-offset-4 hover:underline"
                  >
                    #{{ resolveUserID(item) }}
                  </a>
                  <span v-else class="text-foreground">-</span>
                </div>
                <div v-if="item?.profile?.user?.display_name" class="mt-0.5 break-words text-foreground">
                  {{ item.profile.user.display_name }}
                </div>
                <div v-if="item?.profile?.user?.email" class="mt-0.5 break-all">
                  {{ item.profile.user.email }}
                </div>
              </TableCell>
              <TableCell class="min-w-[130px] px-6 py-4">
                <span class="break-all rounded-md border border-border bg-muted/30 px-2 py-1 font-mono text-xs text-foreground">
                  {{ item?.profile?.code || item?.profile?.affiliate_code || '-' }}
                </span>
              </TableCell>
              <TableCell class="min-w-[150px] px-6 py-4 text-xs">
                <span class="inline-flex rounded-full border px-2.5 py-1 text-xs font-medium" :class="rateBadgeClass(resolveCustomRate(item))">
                  {{ rateBadgeText(resolveCustomRate(item)) }}
                </span>
              </TableCell>
              <TableCell class="min-w-[90px] px-6 py-4 text-xs">
                <span class="inline-flex rounded-full border px-2.5 py-1 text-xs" :class="statusClass(resolveProfileStatus(item))">
                  {{ statusLabel(resolveProfileStatus(item)) }}
                </span>
              </TableCell>
              <TableCell class="min-w-[140px] px-6 py-4 text-xs text-muted-foreground">
                {{ formatDate(item?.profile?.updated_at || item?.profile?.created_at) }}
              </TableCell>
              <TableCell class="min-w-[180px] px-6 py-4 text-right">
                <div v-if="canEditCustomRate" class="inline-flex items-center justify-end gap-2">
                  <Button
                    size="sm"
                    variant="outline"
                    :disabled="operatingProfileID === resolveProfileID(item)"
                    @click="openEditRateModal(item)"
                  >
                    {{ t('admin.affiliatesUsers.actions.editRate') }}
                  </Button>
                  <Button
                    size="sm"
                    variant="outline"
                    class="border-destructive/40 text-destructive hover:bg-destructive/10"
                    :disabled="operatingProfileID === resolveProfileID(item)"
                    @click="resetCustomRate(item)"
                  >
                    {{ t('admin.affiliatesUsers.actions.resetRate') }}
                  </Button>
                </div>
                <span v-else class="text-xs text-muted-foreground">-</span>
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>

        <ListPagination
          :page="customRatePagination.page"
          :total-page="customRatePagination.total_page"
          :total="customRatePagination.total"
          :page-size="customRatePagination.page_size"
          :page-size-options="pageSizeOptions"
          @change-page="changeCustomRatePage"
          @change-page-size="changeCustomRatePageSize"
        />
      </div>
    </div>

    <AffiliateUserRateModal
      v-model="rateModalOpen"
      :mode="rateModalMode"
      :target="rateModalTarget"
      :default-commission-rate="form.commission_rate"
      @success="reloadCustomRates"
    />
  </div>
</template>

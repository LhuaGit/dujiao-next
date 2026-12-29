<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useDebounceFn } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import { Search, X } from 'lucide-vue-next'
import { adminAPI } from '@/api/admin'
import type { AdminUser } from '@/api/types'
import { Button } from '@/components/ui/button'
import { Dialog, DialogHeader, DialogScrollContent, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { formatAffiliateRateValue, parseAffiliateRate, validateAffiliateRateInput } from '@/utils/affiliateRate'
import { notifyError, notifySuccess } from '@/utils/notify'

export interface AffiliateRateTarget {
  profileId: number
  userId: number
  code: string
  displayName?: string
  email?: string
  commissionRatePercent?: string | number | null
}

const props = defineProps<{
  modelValue: boolean
  mode: 'create' | 'edit' | 'batch'
  target?: AffiliateRateTarget | null
  batchProfileIds?: number[]
  defaultCommissionRate?: number | null
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  success: []
}>()

const { t } = useI18n()

const submitting = ref(false)
const formError = ref('')

// 用户搜索状态（仅 create 模式使用）
const userKeyword = ref('')
const userResults = ref<AdminUser[]>([])
const userSearching = ref(false)
const selectedUser = ref<AdminUser | null>(null)

const form = reactive({
  ruleMode: 'custom' as 'custom' | 'default',
  rate: '' as string | number,
})

const dialogTitle = computed(() => {
  if (props.mode === 'create') return t('admin.affiliatesUsers.rateModal.createTitle')
  if (props.mode === 'batch') return t('admin.affiliatesUsers.rateModal.batchTitle')
  return t('admin.affiliatesUsers.rateModal.editTitle')
})

const defaultRuleHint = computed(() => {
  const rate = parseAffiliateRate(props.defaultCommissionRate)
  if (rate !== null) {
    return t('admin.affiliatesUsers.rateModal.defaultRuleWithRate', { rate: formatAffiliateRateValue(rate) })
  }
  return t('admin.affiliatesUsers.rateModal.defaultRule')
})

const resetState = () => {
  formError.value = ''
  userKeyword.value = ''
  userResults.value = []
  selectedUser.value = null

  if (props.mode === 'edit' && props.target) {
    const parsed = parseAffiliateRate(props.target.commissionRatePercent)
    if (parsed !== null) {
      form.ruleMode = 'custom'
      form.rate = formatAffiliateRateValue(parsed)
    } else {
      form.ruleMode = 'default'
      form.rate = ''
    }
    return
  }

  form.ruleMode = 'custom'
  form.rate = ''
}

watch(
  () => [props.modelValue, props.mode, props.target?.profileId],
  ([open]) => {
    if (open) resetState()
  },
  { immediate: true },
)

const closeModal = () => {
  emit('update:modelValue', false)
  formError.value = ''
}

const handleOpenChange = (value: boolean) => {
  if (!value) closeModal()
}

const searchUsers = async () => {
  const keyword = userKeyword.value.trim()
  if (!keyword) {
    userResults.value = []
    return
  }
  userSearching.value = true
  try {
    const res = await adminAPI.getUsers({ page: 1, page_size: 8, keyword })
    userResults.value = (res.data.data as AdminUser[]) || []
  } catch (err: any) {
    notifyError(err?.response?.data?.message || err?.message || t('admin.settings.alerts.loadFailed'))
    userResults.value = []
  } finally {
    userSearching.value = false
  }
}
const debouncedSearchUsers = useDebounceFn(searchUsers, 300)

const userOptionLabel = (user: AdminUser) =>
  `#${user.id} ${user.email}${user.display_name ? ` (${user.display_name})` : ''}`

const pickUser = (user: AdminUser) => {
  selectedUser.value = user
  userKeyword.value = ''
  userResults.value = []
  formError.value = ''
}

const clearSelectedUser = () => {
  selectedUser.value = null
}

const handleSubmit = async () => {
  formError.value = ''

  let nextRate: number | null = null
  if (props.mode === 'create' || form.ruleMode === 'custom') {
    const checked = validateAffiliateRateInput(form.rate)
    if (!checked.valid) {
      formError.value = t('admin.affiliatesUsers.rateModal.rateInvalid')
      return
    }
    nextRate = checked.value
  }

  if (props.mode === 'create' && !selectedUser.value) {
    formError.value = t('admin.affiliatesUsers.rateModal.userRequired')
    return
  }
  if (props.mode === 'edit' && (!props.target || props.target.profileId <= 0)) {
    return
  }
  if (props.mode === 'batch' && (!props.batchProfileIds || props.batchProfileIds.length === 0)) {
    return
  }

  submitting.value = true
  try {
    if (props.mode === 'create' && selectedUser.value) {
      await adminAPI.upsertAffiliateUserCommissionRate({
        user_id: selectedUser.value.id,
        commission_rate_percent: nextRate,
      })
      notifySuccess(t('admin.affiliatesUsers.rateModal.createSuccess'))
    } else if (props.mode === 'edit' && props.target) {
      await adminAPI.updateAffiliateUserCommissionRate(props.target.profileId, {
        commission_rate_percent: nextRate,
      })
      notifySuccess(
        nextRate === null
          ? t('admin.affiliatesUsers.rateModal.resetSuccess')
          : t('admin.affiliatesUsers.rateModal.updateSuccess'),
      )
    } else if (props.mode === 'batch' && props.batchProfileIds) {
      await adminAPI.batchUpdateAffiliateUserCommissionRate({
        profile_ids: props.batchProfileIds,
        commission_rate_percent: nextRate,
      })
      notifySuccess(
        nextRate === null
          ? t('admin.affiliatesUsers.rateModal.batchResetSuccess', { count: props.batchProfileIds.length })
          : t('admin.affiliatesUsers.rateModal.batchUpdateSuccess', { count: props.batchProfileIds.length }),
      )
    }
    closeModal()
    emit('success')
  } catch (err: any) {
    formError.value = err?.response?.data?.message || err?.message || t('admin.affiliatesUsers.rateModal.saveFailed')
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <Dialog :open="modelValue" @update:open="handleOpenChange">
    <DialogScrollContent class="w-[calc(100vw-1rem)] max-w-lg p-4 sm:p-6">
      <DialogHeader>
        <DialogTitle>{{ dialogTitle }}</DialogTitle>
      </DialogHeader>

      <form class="space-y-4" @submit.prevent="handleSubmit">
        <p class="rounded-lg border border-border bg-muted/30 px-3 py-2 text-xs text-muted-foreground">
          {{ t('admin.affiliatesUsers.rateModal.priorityHint') }}
        </p>

        <!-- 新增模式：搜索选择任意注册用户 -->
        <div v-if="mode === 'create'" class="space-y-2">
          <label class="block text-xs font-medium text-muted-foreground">
            {{ t('admin.affiliatesUsers.rateModal.selectUser') }}
          </label>
          <div
            v-if="selectedUser"
            class="flex items-center justify-between gap-2 rounded-lg border border-primary/40 bg-primary/5 px-3 py-2 text-sm"
          >
            <span class="break-all text-foreground">{{ userOptionLabel(selectedUser) }}</span>
            <Button type="button" size="icon" variant="ghost" class="h-6 w-6 shrink-0" @click="clearSelectedUser">
              <X class="h-3.5 w-3.5" />
            </Button>
          </div>
          <div v-else class="relative">
            <Search class="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              v-model="userKeyword"
              class="pl-9"
              :placeholder="t('admin.affiliatesUsers.rateModal.userSearchPlaceholder')"
              @update:model-value="debouncedSearchUsers"
            />
            <div
              v-if="userSearching || userResults.length > 0 || userKeyword.trim() !== ''"
              class="mt-1.5 max-h-48 overflow-y-auto rounded-lg border border-border bg-popover p-1 shadow-md"
            >
              <div v-if="userSearching" class="px-3 py-2 text-xs text-muted-foreground">
                {{ t('admin.common.loading') }}
              </div>
              <div v-else-if="userResults.length === 0" class="px-3 py-2 text-xs text-muted-foreground">
                {{ t('admin.affiliatesUsers.rateModal.userSearchEmpty') }}
              </div>
              <button
                v-for="item in userResults"
                :key="item.id"
                type="button"
                class="flex w-full items-center justify-between rounded-md px-3 py-2 text-left text-xs hover:bg-muted"
                @click="pickUser(item)"
              >
                <span class="break-all text-foreground">{{ userOptionLabel(item) }}</span>
                <span v-if="item.status === 'disabled'" class="ml-2 shrink-0 text-destructive">
                  {{ t('admin.affiliatesUsers.status.disabled') }}
                </span>
              </button>
            </div>
          </div>
          <p class="text-xs text-muted-foreground">
            {{ t('admin.affiliatesUsers.rateModal.autoOpenHint') }}
          </p>
        </div>

        <!-- 单条编辑模式：展示当前用户 -->
        <div v-else-if="mode === 'edit' && target" class="rounded-lg border border-border bg-muted/20 px-3 py-2.5 text-xs">
          <div class="font-medium text-foreground">
            #{{ target.userId }}
            <span v-if="target.displayName" class="ml-1">{{ target.displayName }}</span>
            <span v-if="target.code" class="ml-2 font-mono text-muted-foreground">/ {{ target.code }}</span>
          </div>
          <div v-if="target.email" class="mt-0.5 break-all text-muted-foreground">{{ target.email }}</div>
        </div>

        <!-- 批量模式：展示选中数量 -->
        <div v-else-if="mode === 'batch'" class="rounded-lg border border-border bg-muted/20 px-3 py-2.5 text-xs text-foreground">
          {{ t('admin.affiliatesUsers.rateModal.batchTargetSummary', { count: batchProfileIds?.length || 0 }) }}
        </div>

        <!-- 规则模式（编辑与批量模式可切换自定义 / 恢复默认） -->
        <div v-if="mode !== 'create'" class="space-y-1.5">
          <label class="block text-xs font-medium text-muted-foreground">
            {{ t('admin.affiliatesUsers.rateModal.modeLabel') }}
          </label>
          <Select v-model="form.ruleMode">
            <SelectTrigger class="h-9 w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="custom">{{ t('admin.affiliatesUsers.rateModal.modeCustom') }}</SelectItem>
              <SelectItem value="default">{{ defaultRuleHint }}</SelectItem>
            </SelectContent>
          </Select>
        </div>

        <!-- 独立比例输入 -->
        <div v-if="mode === 'create' || form.ruleMode === 'custom'" class="space-y-1.5">
          <label class="block text-xs font-medium text-muted-foreground">
            {{ t('admin.affiliatesUsers.rateModal.rateLabel') }}
          </label>
          <Input
            v-model="form.rate"
            type="number"
            min="0"
            max="100"
            step="0.01"
            :placeholder="t('admin.affiliatesUsers.rateModal.ratePlaceholder')"
          />
          <p class="text-xs text-muted-foreground">
            {{ t('admin.affiliatesUsers.rateModal.rateHint') }}
          </p>
        </div>

        <div v-if="formError" class="rounded-lg border border-destructive/30 bg-destructive/10 p-3 text-xs text-destructive">
          {{ formError }}
        </div>

        <div class="flex flex-col-reverse gap-3 pt-2 sm:flex-row sm:justify-end">
          <Button type="button" variant="outline" class="w-full sm:w-auto" @click="closeModal">
            {{ t('admin.common.cancel') }}
          </Button>
          <Button type="submit" class="w-full sm:w-auto" :disabled="submitting">
            {{ submitting ? t('admin.common.loading') : t('admin.common.save') }}
          </Button>
        </div>
      </form>
    </DialogScrollContent>
  </Dialog>
</template>

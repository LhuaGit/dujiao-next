<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { AdminSMSPreset, AdminSMSProvider } from '@/api/types'
import IdCell from '@/components/IdCell.vue'
import TableSkeleton from '@/components/TableSkeleton.vue'
import ListPagination from '@/components/ListPagination.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Dialog, DialogScrollContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { formatDate } from '@/utils/format'
import { confirmAction } from '@/utils/confirm'
import { notifyError, notifySuccess } from '@/utils/notify'

const { t } = useI18n()

const loading = ref(true)
const saving = ref(false)
const providers = ref<AdminSMSProvider[]>([])
const presets = ref<AdminSMSPreset[]>([])
const testingId = ref<number | null>(null)
const showModal = ref(false)
const isEditing = ref(false)
const editingId = ref<number | null>(null)

const pagination = reactive({
  page: 1,
  page_size: 20,
  total: 0,
  total_page: 1,
})

const pageSizeOptions = [10, 20, 50, 100]

const form = reactive({
  name: '',
  preset: 'smsbower',
  protocol: 'sms_activate',
  base_url: 'https://smsbower.page/stubs/handler_api.php',
  api_key: '',
  status: 'active',
  exchange_rate: 1,
  price_markup_percent: 0,
  price_rounding_mode: 'none',
})

const selectedPreset = computed(() =>
  presets.value.find((item) => item.Key === form.preset) || null,
)

const isProtocolUnimplemented = computed(() => form.protocol === 'nexsms')

const fetchPresets = async () => {
  try {
    const res = await adminAPI.getSMSPresets()
    presets.value = (res.data.data as AdminSMSPreset[]) || []
  } catch {
    presets.value = []
  }
}

const fetchProviders = async (page = 1) => {
  loading.value = true
  try {
    const res = await adminAPI.getSMSProviders({
      page,
      page_size: pagination.page_size,
    })
    providers.value = (res.data.data as AdminSMSProvider[]) || []
    const p = res.data.pagination
    if (p) {
      pagination.page = p.page
      pagination.page_size = p.page_size
      pagination.total = p.total
      pagination.total_page = p.total_page
    }
  } catch {
    providers.value = []
  } finally {
    loading.value = false
  }
}

const changePage = (page: number) => {
  if (page < 1 || page > pagination.total_page) return
  fetchProviders(page)
}

const changePageSize = (size: number) => {
  if (size === pagination.page_size) return
  pagination.page_size = size
  fetchProviders(1)
}

const applyPreset = (presetKey: string) => {
  form.preset = presetKey
  const found = presets.value.find((item) => item.Key === presetKey)
  if (!found) return
  form.protocol = found.Protocol || 'sms_activate'
  if (found.DefaultEndpoint) {
    form.base_url = found.DefaultEndpoint
  } else if (presetKey === 'custom' && !isEditing.value) {
    form.base_url = ''
  }
  if (!isEditing.value && !form.name.trim() && presetKey !== 'custom') {
    form.name = found.Label
  }
}

const resetForm = () => {
  const defaultPreset = presets.value.find((item) => item.Implemented) || presets.value[0]
  Object.assign(form, {
    name: '',
    preset: defaultPreset?.Key || 'smsbower',
    protocol: defaultPreset?.Protocol || 'sms_activate',
    base_url: defaultPreset?.DefaultEndpoint || 'https://smsbower.page/stubs/handler_api.php',
    api_key: '',
    status: 'active',
    exchange_rate: 1,
    price_markup_percent: 0,
    price_rounding_mode: 'none',
  })
}

const openCreateModal = () => {
  isEditing.value = false
  editingId.value = null
  resetForm()
  showModal.value = true
}

const openEditModal = (provider: AdminSMSProvider) => {
  isEditing.value = true
  editingId.value = provider.id
  Object.assign(form, {
    name: provider.name || '',
    preset: provider.preset || 'custom',
    protocol: provider.protocol || 'sms_activate',
    base_url: provider.base_url || '',
    api_key: '',
    status: provider.status || 'active',
    exchange_rate: Number(provider.exchange_rate) || 1,
    price_markup_percent: Number(provider.price_markup_percent) || 0,
    price_rounding_mode: provider.price_rounding_mode || 'none',
  })
  showModal.value = true
}

const closeModal = () => {
  showModal.value = false
}

const handleSave = async () => {
  if (!form.name.trim()) {
    notifyError(t('admin.smsProviders.errors.nameRequired'))
    return
  }
  if (!form.base_url.trim()) {
    notifyError(t('admin.smsProviders.errors.baseUrlRequired'))
    return
  }
  if (!isEditing.value && !form.api_key.trim()) {
    notifyError(t('admin.smsProviders.errors.apiKeyRequired'))
    return
  }
  if (isProtocolUnimplemented.value) {
    notifyError(t('admin.smsProviders.errors.protocolNotImplemented'))
    return
  }

  saving.value = true
  try {
    const payload: Record<string, unknown> = {
      name: form.name.trim(),
      preset: form.preset,
      protocol: form.protocol,
      base_url: form.base_url.trim(),
      status: form.status,
      exchange_rate: Number(form.exchange_rate) || 1,
      price_markup_percent: Number(form.price_markup_percent) || 0,
      price_rounding_mode: form.price_rounding_mode || 'none',
    }
    if (form.api_key.trim()) {
      payload.api_key = form.api_key.trim()
    }
    if (isEditing.value && editingId.value) {
      await adminAPI.updateSMSProvider(editingId.value, payload)
      notifySuccess(t('admin.smsProviders.messages.updateSuccess'))
    } else {
      await adminAPI.createSMSProvider(payload)
      notifySuccess(t('admin.smsProviders.messages.createSuccess'))
    }
    showModal.value = false
    fetchProviders(pagination.page)
  } catch (err: any) {
    notifyError(err?.response?.data?.message || err?.message || t('admin.smsProviders.errors.saveFailed'))
  } finally {
    saving.value = false
  }
}

const handleTestBalance = async (provider: AdminSMSProvider) => {
  testingId.value = provider.id
  try {
    const res = await adminAPI.testSMSProvider(provider.id)
    const data = res.data.data as { balance?: string } | null
    notifySuccess(t('admin.smsProviders.messages.testSuccess', { balance: data?.balance || '0' }))
    fetchProviders(pagination.page)
  } catch (err: any) {
    notifyError(err?.response?.data?.message || err?.message || t('admin.smsProviders.errors.testFailed'))
  } finally {
    testingId.value = null
  }
}

const handleDelete = async (provider: AdminSMSProvider) => {
  const confirmed = await confirmAction({
    description: t('admin.smsProviders.messages.deleteConfirm', { name: provider.name }),
    confirmText: t('admin.common.delete'),
    variant: 'destructive',
  })
  if (!confirmed) return
  try {
    await adminAPI.deleteSMSProvider(provider.id)
    notifySuccess(t('admin.smsProviders.messages.deleteSuccess'))
    fetchProviders(pagination.page)
  } catch (err: any) {
    notifyError(err?.response?.data?.message || err?.message || t('admin.smsProviders.errors.deleteFailed'))
  }
}

const roundingLabel = (mode: string) => {
  switch (mode) {
    case 'ceil_int':
      return t('admin.smsProviders.rounding.ceil_int')
    case 'ceil_tenth':
      return t('admin.smsProviders.rounding.ceil_tenth')
    default:
      return t('admin.smsProviders.rounding.none')
  }
}

const presetLabel = (key: string) => {
  const found = presets.value.find((item) => item.Key === key)
  return found?.Label || key || 'custom'
}

onMounted(async () => {
  await fetchPresets()
  await fetchProviders(1)
})
</script>

<template>
  <div class="space-y-6">
    <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
      <div>
        <h1 class="text-2xl font-semibold">{{ t('admin.smsProviders.title') }}</h1>
        <p class="mt-1 text-sm text-muted-foreground">{{ t('admin.smsProviders.subtitle') }}</p>
      </div>
      <Button class="w-full sm:w-auto" @click="openCreateModal">
        {{ t('admin.smsProviders.create') }}
      </Button>
    </div>

    <div class="rounded-xl border border-border bg-card overflow-x-auto">
      <Table class="min-w-[960px]">
        <TableHeader class="border-b border-border bg-muted/40 text-xs uppercase text-muted-foreground">
          <TableRow>
            <TableHead class="px-6 py-3">{{ t('admin.smsProviders.table.id') }}</TableHead>
            <TableHead class="px-6 py-3">{{ t('admin.smsProviders.table.name') }}</TableHead>
            <TableHead class="px-6 py-3">{{ t('admin.smsProviders.table.endpoint') }}</TableHead>
            <TableHead class="px-6 py-3">{{ t('admin.smsProviders.table.pricing') }}</TableHead>
            <TableHead class="px-6 py-3">{{ t('admin.smsProviders.table.balance') }}</TableHead>
            <TableHead class="px-6 py-3">{{ t('admin.smsProviders.table.status') }}</TableHead>
            <TableHead class="px-6 py-3 text-right">{{ t('admin.smsProviders.table.action') }}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody class="divide-y divide-border">
          <TableRow v-if="loading">
            <TableCell :colspan="7" class="p-0">
              <TableSkeleton :columns="7" :rows="4" />
            </TableCell>
          </TableRow>
          <TableRow v-else-if="providers.length === 0">
            <TableCell :colspan="7" class="px-6 py-8 text-center text-muted-foreground">
              {{ t('admin.smsProviders.empty') }}
            </TableCell>
          </TableRow>
          <TableRow v-for="provider in providers" :key="provider.id" class="hover:bg-muted/30">
            <TableCell class="px-6 py-4">
              <IdCell :value="provider.id" />
            </TableCell>
            <TableCell class="px-6 py-4">
              <div class="font-medium text-foreground">{{ provider.name }}</div>
              <div class="mt-1 flex flex-wrap gap-1.5">
                <span class="rounded-full border border-cyan-200 bg-cyan-50 px-2 py-0.5 text-[11px] text-cyan-700">
                  {{ presetLabel(provider.preset) }}
                </span>
                <span class="rounded-full border border-border bg-muted/40 px-2 py-0.5 font-mono text-[11px] text-muted-foreground">
                  {{ provider.protocol }}
                </span>
              </div>
            </TableCell>
            <TableCell class="px-6 py-4">
              <div class="max-w-[280px] break-all font-mono text-xs text-muted-foreground">
                {{ provider.base_url }}
              </div>
            </TableCell>
            <TableCell class="px-6 py-4 text-xs text-muted-foreground space-y-1">
              <div>{{ t('admin.smsProviders.table.rateLabel', { rate: provider.exchange_rate }) }}</div>
              <div>{{ t('admin.smsProviders.table.markupLabel', { percent: provider.price_markup_percent }) }} · {{ roundingLabel(provider.price_rounding_mode) }}</div>
            </TableCell>
            <TableCell class="px-6 py-4">
              <div class="font-mono text-sm font-medium text-foreground">
                {{ provider.last_balance || '-' }}
              </div>
              <div v-if="provider.last_checked_at" class="mt-0.5 text-xs text-muted-foreground">
                <span :class="provider.last_check_ok ? 'text-emerald-600' : 'text-rose-600'">
                  {{ provider.last_check_ok ? t('admin.smsProviders.checkOk') : t('admin.smsProviders.checkFailed') }}
                </span>
                · {{ formatDate(provider.last_checked_at) }}
              </div>
            </TableCell>
            <TableCell class="px-6 py-4">
              <span
                class="inline-flex rounded-full border px-2.5 py-0.5 text-xs"
                :class="provider.status === 'active'
                  ? 'border-emerald-200 bg-emerald-50 text-emerald-700'
                  : 'border-border bg-muted/40 text-muted-foreground'"
              >
                {{ provider.status === 'active' ? t('admin.smsProviders.status.active') : t('admin.smsProviders.status.disabled') }}
              </span>
            </TableCell>
            <TableCell class="px-6 py-4 text-right">
              <div class="flex flex-wrap items-center justify-end gap-2">
                <Button
                  size="sm"
                  variant="outline"
                  :disabled="testingId === provider.id"
                  @click="handleTestBalance(provider)"
                >
                  {{ testingId === provider.id ? t('admin.smsProviders.actions.testing') : t('admin.smsProviders.actions.testBalance') }}
                </Button>
                <Button size="sm" variant="outline" @click="openEditModal(provider)">
                  {{ t('admin.common.edit') }}
                </Button>
                <Button size="sm" variant="destructive" @click="handleDelete(provider)">
                  {{ t('admin.common.delete') }}
                </Button>
              </div>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>

      <ListPagination
        :page="pagination.page"
        :total-page="pagination.total_page"
        :total="pagination.total"
        :page-size="pagination.page_size"
        :page-size-options="pageSizeOptions"
        @change-page="changePage"
        @change-page-size="changePageSize"
      />
    </div>

    <Dialog :open="showModal" @update:open="(val) => { if (!val) closeModal() }">
      <DialogScrollContent class="max-w-2xl">
        <DialogHeader>
          <DialogTitle>
            {{ isEditing ? t('admin.smsProviders.modal.editTitle') : t('admin.smsProviders.modal.createTitle') }}
          </DialogTitle>
        </DialogHeader>

        <div class="grid grid-cols-1 gap-4 py-2 sm:grid-cols-2">
          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-muted-foreground">
              {{ t('admin.smsProviders.form.preset') }}
            </label>
            <Select :model-value="form.preset" @update:model-value="(val) => applyPreset(String(val))">
              <SelectTrigger class="h-9 w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem v-for="preset in presets" :key="preset.Key" :value="preset.Key">
                  {{ preset.Label }}{{ preset.Implemented ? '' : ` (${t('admin.smsProviders.form.comingSoon')})` }}
                </SelectItem>
              </SelectContent>
            </Select>
            <p v-if="selectedPreset && !selectedPreset.Implemented" class="mt-1 text-xs text-amber-600">
              {{ t('admin.smsProviders.form.presetReservedHint') }}
            </p>
          </div>

          <div>
            <label class="mb-1.5 block text-xs font-medium text-muted-foreground">
              {{ t('admin.smsProviders.form.name') }}
            </label>
            <Input v-model="form.name" :placeholder="t('admin.smsProviders.form.namePlaceholder')" />
          </div>

          <div>
            <label class="mb-1.5 block text-xs font-medium text-muted-foreground">
              {{ t('admin.smsProviders.form.protocol') }}
            </label>
            <Select v-model="form.protocol">
              <SelectTrigger class="h-9 w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="sms_activate">sms_activate (SMS-Activate / SMSBower / HeroSMS / Grizzly)</SelectItem>
                <SelectItem value="nexsms">nexsms ({{ t('admin.smsProviders.form.comingSoon') }})</SelectItem>
              </SelectContent>
            </Select>
          </div>

          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-muted-foreground">
              {{ t('admin.smsProviders.form.baseUrl') }}
            </label>
            <Input v-model="form.base_url" :placeholder="t('admin.smsProviders.form.baseUrlPlaceholder')" />
          </div>

          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-muted-foreground">
              {{ t('admin.smsProviders.form.apiKey') }}
            </label>
            <Input
              v-model="form.api_key"
              type="password"
              autocomplete="new-password"
              :placeholder="isEditing ? t('admin.smsProviders.form.apiKeyEditPlaceholder') : t('admin.smsProviders.form.apiKeyPlaceholder')"
            />
          </div>

          <div>
            <label class="mb-1.5 block text-xs font-medium text-muted-foreground">
              {{ t('admin.smsProviders.form.exchangeRate') }}
            </label>
            <Input v-model.number="form.exchange_rate" type="number" step="0.0001" min="0.0001" />
            <p class="mt-1 text-xs text-muted-foreground">{{ t('admin.smsProviders.form.exchangeRateTip') }}</p>
          </div>

          <div>
            <label class="mb-1.5 block text-xs font-medium text-muted-foreground">
              {{ t('admin.smsProviders.form.markupPercent') }}
            </label>
            <Input v-model.number="form.price_markup_percent" type="number" step="0.1" min="0" />
            <p class="mt-1 text-xs text-muted-foreground">{{ t('admin.smsProviders.form.markupPercentTip') }}</p>
          </div>

          <div>
            <label class="mb-1.5 block text-xs font-medium text-muted-foreground">
              {{ t('admin.smsProviders.form.roundingMode') }}
            </label>
            <Select v-model="form.price_rounding_mode">
              <SelectTrigger class="h-9 w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="none">{{ t('admin.smsProviders.rounding.none') }}</SelectItem>
                <SelectItem value="ceil_tenth">{{ t('admin.smsProviders.rounding.ceil_tenth') }}</SelectItem>
                <SelectItem value="ceil_int">{{ t('admin.smsProviders.rounding.ceil_int') }}</SelectItem>
              </SelectContent>
            </Select>
          </div>

          <div>
            <label class="mb-1.5 block text-xs font-medium text-muted-foreground">
              {{ t('admin.smsProviders.form.status') }}
            </label>
            <Select v-model="form.status">
              <SelectTrigger class="h-9 w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="active">{{ t('admin.smsProviders.status.active') }}</SelectItem>
                <SelectItem value="disabled">{{ t('admin.smsProviders.status.disabled') }}</SelectItem>
              </SelectContent>
            </Select>
          </div>
        </div>

        <div class="mt-4 flex justify-end gap-2">
          <Button variant="outline" @click="closeModal">{{ t('admin.common.cancel') }}</Button>
          <Button :disabled="saving || isProtocolUnimplemented" @click="handleSave">
            {{ saving ? t('admin.common.saving') : t('admin.common.save') }}
          </Button>
        </div>
      </DialogScrollContent>
    </Dialog>
  </div>
</template>

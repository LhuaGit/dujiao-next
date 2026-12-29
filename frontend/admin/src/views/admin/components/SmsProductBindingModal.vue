<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type {
  AdminProduct,
  AdminSMSCountryOffer,
  AdminSMSProductBinding,
  AdminSMSProvider,
  AdminSMSSKUBinding,
} from '@/api/types'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Dialog, DialogScrollContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { getLocalizedText } from '@/utils/format'
import { notifyError, notifySuccess } from '@/utils/notify'

interface Props {
  modelValue: boolean
  product: AdminProduct | null
  siteCurrency: string
}

const props = defineProps<Props>()
const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
  (e: 'success'): void
}>()

const { t, locale } = useI18n()

const loading = ref(false)
const savingBinding = ref(false)
const loadingOffers = ref(false)
const syncing = ref(false)

const providers = ref<AdminSMSProvider[]>([])
const currentBinding = ref<AdminSMSProductBinding | null>(null)
const offers = ref<AdminSMSCountryOffer[]>([])
const selectedCodes = ref<Set<string>>(new Set())
const priceOverrides = reactive<Record<string, string>>({})
const countrySearch = ref('')
const onlyInStock = ref(true)
const onlySelected = ref(false)

const bindingForm = reactive({
  provider_id: '',
  service_code: '',
  cooldown_seconds: 120,
  timeout_seconds: 900,
  max_switches: 3,
  min_price: '',
  max_price: '',
})

const boundCodeMap = computed(() => {
  const map = new Map<string, AdminSMSSKUBinding>()
  for (const item of currentBinding.value?.sku_bindings || []) {
    map.set(item.country_code, item)
  }
  return map
})

const mergedRows = computed<AdminSMSCountryOffer[]>(() => {
  if (offers.value.length > 0) {
    return offers.value
  }
  // 尚未拉取实时报价时展示已绑定的国家，方便查看当前配置
  return (currentBinding.value?.sku_bindings || []).map((item) => ({
    country_code: item.country_code,
    country_name: item.country_name,
    name_zh: item.country_name_zh,
    min_price: item.upstream_price,
    total_count: item.upstream_stock,
    local_cost: '',
    local_price: '',
    provider_ids: item.provider_ids,
  }))
})

const filteredRows = computed(() => {
  const q = countrySearch.value.trim().toLowerCase()
  return mergedRows.value.filter((row) => {
    if (onlySelected.value && !selectedCodes.value.has(row.country_code)) return false
    if (onlyInStock.value && offers.value.length > 0 && row.total_count <= 0 && !selectedCodes.value.has(row.country_code)) {
      return false
    }
    if (!q) return true
    return (
      row.country_code.toLowerCase().includes(q) ||
      (row.country_name || '').toLowerCase().includes(q) ||
      (row.name_zh || '').toLowerCase().includes(q)
    )
  })
})

const allFilteredSelected = computed(() =>
  filteredRows.value.length > 0 && filteredRows.value.every((row) => selectedCodes.value.has(row.country_code)),
)

const toggleCountry = (code: string) => {
  const next = new Set(selectedCodes.value)
  if (next.has(code)) {
    next.delete(code)
  } else {
    next.add(code)
  }
  selectedCodes.value = next
}

const toggleSelectFiltered = () => {
  const next = new Set(selectedCodes.value)
  if (allFilteredSelected.value) {
    for (const row of filteredRows.value) next.delete(row.country_code)
  } else {
    for (const row of filteredRows.value) next.add(row.country_code)
  }
  selectedCodes.value = next
}

const clearSelected = () => {
  selectedCodes.value = new Set()
}

const closeModal = () => {
  emit('update:modelValue', false)
}

const resetState = () => {
  currentBinding.value = null
  offers.value = []
  selectedCodes.value = new Set()
  for (const key of Object.keys(priceOverrides)) delete priceOverrides[key]
  countrySearch.value = ''
  onlyInStock.value = true
  onlySelected.value = false
  Object.assign(bindingForm, {
    provider_id: '',
    service_code: '',
    cooldown_seconds: 120,
    timeout_seconds: 900,
    max_switches: 3,
    min_price: '',
    max_price: '',
  })
}

const loadInitialData = async () => {
  if (!props.product) return
  loading.value = true
  resetState()
  try {
    const [provRes, bindRes] = await Promise.all([
      adminAPI.getSMSProviders({ page: 1, page_size: 100 }),
      adminAPI.getSMSProductBinding(props.product.id),
    ])
    providers.value = (provRes.data.data as AdminSMSProvider[]) || []
    const binding = (bindRes.data.data as AdminSMSProductBinding | null) || null
    currentBinding.value = binding
    if (binding) {
      bindingForm.provider_id = String(binding.provider_id)
      bindingForm.service_code = binding.service_code || ''
      bindingForm.cooldown_seconds = binding.cooldown_seconds ?? 120
      bindingForm.timeout_seconds = binding.timeout_seconds ?? 900
      bindingForm.max_switches = binding.max_switches ?? 3
      bindingForm.min_price = binding.min_price || ''
      bindingForm.max_price = binding.max_price || ''
      const preselected = new Set<string>()
      for (const skuBind of binding.sku_bindings || []) {
        if (skuBind.is_active) {
          preselected.add(skuBind.country_code)
        }
      }
      selectedCodes.value = preselected
    } else if (providers.value.length > 0) {
      const activeProv = providers.value.find((p) => p.status === 'active') || providers.value[0]
      if (activeProv) bindingForm.provider_id = String(activeProv.id)
    }
  } catch (err: any) {
    notifyError(err?.response?.data?.message || err?.message || t('admin.smsBinding.errors.loadFailed'))
  } finally {
    loading.value = false
  }
}

const saveBinding = async (silent = false): Promise<boolean> => {
  if (!props.product) return false
  const providerId = Number(bindingForm.provider_id)
  if (!providerId) {
    notifyError(t('admin.smsBinding.errors.providerRequired'))
    return false
  }
  if (!bindingForm.service_code.trim()) {
    notifyError(t('admin.smsBinding.errors.serviceCodeRequired'))
    return false
  }
  savingBinding.value = true
  try {
    const res = await adminAPI.upsertSMSProductBinding(props.product.id, {
      provider_id: providerId,
      service_code: bindingForm.service_code.trim(),
      cooldown_seconds: Math.max(0, Number(bindingForm.cooldown_seconds) || 0),
      timeout_seconds: Math.max(60, Number(bindingForm.timeout_seconds) || 900),
      max_switches: Math.max(0, Number(bindingForm.max_switches) || 0),
      min_price: bindingForm.min_price.trim(),
      max_price: bindingForm.max_price.trim(),
    })
    currentBinding.value = {
      ...(res.data.data as AdminSMSProductBinding),
      sku_bindings: currentBinding.value?.sku_bindings || [],
    }
    if (!silent) {
      notifySuccess(t('admin.smsBinding.messages.bindingSaved'))
    }
    return true
  } catch (err: any) {
    notifyError(err?.response?.data?.message || err?.message || t('admin.smsBinding.errors.bindingSaveFailed'))
    return false
  } finally {
    savingBinding.value = false
  }
}

const fetchLiveOffers = async () => {
  const providerId = Number(bindingForm.provider_id)
  if (!providerId) {
    notifyError(t('admin.smsBinding.errors.providerRequired'))
    return
  }
  if (!bindingForm.service_code.trim()) {
    notifyError(t('admin.smsBinding.errors.serviceCodeRequired'))
    return
  }
  loadingOffers.value = true
  try {
    const res = await adminAPI.getSMSProviderCountries(providerId, {
      service_code: bindingForm.service_code.trim(),
    })
    offers.value = (res.data.data as AdminSMSCountryOffer[]) || []
    notifySuccess(t('admin.smsBinding.messages.offersLoaded', { count: offers.value.length }))
  } catch (err: any) {
    notifyError(err?.response?.data?.message || err?.message || t('admin.smsBinding.errors.offersLoadFailed'))
  } finally {
    loadingOffers.value = false
  }
}

const handleSyncSKUs = async () => {
  if (!props.product) return
  if (selectedCodes.value.size === 0) {
    notifyError(t('admin.smsBinding.errors.selectAtLeastOne'))
    return
  }
  // 先确保绑定配置已保存
  const saved = await saveBinding(true)
  if (!saved) return

  const byCode = new Map<string, AdminSMSCountryOffer>()
  for (const row of mergedRows.value) {
    byCode.set(row.country_code, row)
  }

  const countries: Record<string, unknown>[] = []
  for (const code of selectedCodes.value) {
    const row = byCode.get(code)
    if (!row) continue
    countries.push({
      country_code: row.country_code,
      country_name: row.country_name || row.country_code,
      country_name_zh: row.name_zh || row.country_name || row.country_code,
      upstream_price: row.min_price || '0',
      upstream_stock: row.total_count || 0,
      provider_ids: row.provider_ids || '',
      price_override: (priceOverrides[code] || '').trim(),
      is_active: true,
    })
  }

  syncing.value = true
  try {
    await adminAPI.syncSMSProductCountrySKUs(props.product.id, { countries })
    notifySuccess(t('admin.smsBinding.messages.syncSuccess', { count: countries.length }))
    emit('success')
    closeModal()
  } catch (err: any) {
    notifyError(err?.response?.data?.message || err?.message || t('admin.smsBinding.errors.syncFailed'))
  } finally {
    syncing.value = false
  }
}

const displayCountryName = (row: AdminSMSCountryOffer) => {
  const isEn = String(locale.value || '').toLowerCase().startsWith('en')
  if (isEn) return row.country_name || row.name_zh || row.country_code
  return row.name_zh || row.country_name || row.country_code
}

watch(
  () => props.modelValue,
  (open) => {
    if (open) {
      loadInitialData()
    }
  },
)
</script>

<template>
  <Dialog :open="modelValue" @update:open="(val) => { if (!val) closeModal() }">
    <DialogScrollContent class="max-w-5xl">
      <DialogHeader>
        <DialogTitle>
          {{ t('admin.smsBinding.title') }}
          <span v-if="product" class="ml-2 text-sm font-normal text-muted-foreground">
            — {{ getLocalizedText(product.title) }}
          </span>
        </DialogTitle>
      </DialogHeader>

      <div v-if="loading" class="py-10 text-center text-sm text-muted-foreground">
        {{ t('admin.common.loading') }}
      </div>

      <div v-else class="space-y-5">
        <!-- Step 1: Provider & Policy Binding -->
        <div class="rounded-xl border border-border bg-muted/20 p-4 space-y-4">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div>
              <h3 class="text-sm font-semibold text-foreground">{{ t('admin.smsBinding.step1Title') }}</h3>
              <p class="mt-0.5 text-xs text-muted-foreground">{{ t('admin.smsBinding.step1Tip') }}</p>
            </div>
            <Button size="sm" variant="outline" :disabled="savingBinding" @click="saveBinding(false)">
              {{ savingBinding ? t('admin.common.saving') : t('admin.smsBinding.actions.saveBinding') }}
            </Button>
          </div>

          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <div class="sm:col-span-2">
              <label class="mb-1 block text-xs font-medium text-muted-foreground">
                {{ t('admin.smsBinding.form.provider') }}
              </label>
              <Select v-model="bindingForm.provider_id">
                <SelectTrigger class="h-9 w-full">
                  <SelectValue :placeholder="t('admin.smsBinding.form.providerPlaceholder')" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem v-for="p in providers" :key="p.id" :value="String(p.id)">
                    {{ p.name }} ({{ p.protocol }}){{ p.status !== 'active' ? ` - ${t('admin.smsProviders.status.disabled')}` : '' }}
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>

            <div>
              <label class="mb-1 block text-xs font-medium text-muted-foreground">
                {{ t('admin.smsBinding.form.serviceCode') }}
              </label>
              <Input v-model="bindingForm.service_code" :placeholder="t('admin.smsBinding.form.serviceCodePlaceholder')" />
            </div>

            <div>
              <label class="mb-1 block text-xs font-medium text-muted-foreground">
                {{ t('admin.smsBinding.form.maxSwitches') }}
              </label>
              <Input v-model.number="bindingForm.max_switches" type="number" min="0" max="20" />
            </div>

            <div>
              <label class="mb-1 block text-xs font-medium text-muted-foreground">
                {{ t('admin.smsBinding.form.cooldownSeconds') }}
              </label>
              <Input v-model.number="bindingForm.cooldown_seconds" type="number" min="0" />
            </div>

            <div>
              <label class="mb-1 block text-xs font-medium text-muted-foreground">
                {{ t('admin.smsBinding.form.timeoutSeconds') }}
              </label>
              <Input v-model.number="bindingForm.timeout_seconds" type="number" min="60" />
            </div>

            <div>
              <label class="mb-1 block text-xs font-medium text-muted-foreground">
                {{ t('admin.smsBinding.form.minPrice') }}
              </label>
              <Input v-model="bindingForm.min_price" :placeholder="t('admin.smsBinding.form.optionalPlaceholder')" />
            </div>

            <div>
              <label class="mb-1 block text-xs font-medium text-muted-foreground">
                {{ t('admin.smsBinding.form.maxPrice') }}
              </label>
              <Input v-model="bindingForm.max_price" :placeholder="t('admin.smsBinding.form.optionalPlaceholder')" />
            </div>
          </div>
        </div>

        <!-- Step 2: Fetch Live Country Offers & Sync to SKUs -->
        <div class="rounded-xl border border-border bg-card p-4 space-y-4">
          <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <div>
              <h3 class="text-sm font-semibold text-foreground">{{ t('admin.smsBinding.step2Title') }}</h3>
              <p class="mt-0.5 text-xs text-muted-foreground">{{ t('admin.smsBinding.step2Tip') }}</p>
            </div>
            <Button size="sm" :disabled="loadingOffers" @click="fetchLiveOffers">
              {{ loadingOffers ? t('admin.smsBinding.actions.fetchingOffers') : t('admin.smsBinding.actions.fetchOffers') }}
            </Button>
          </div>

          <div class="flex flex-wrap items-center gap-3">
            <Input
              v-model="countrySearch"
              class="h-8 w-full sm:w-64 text-xs"
              :placeholder="t('admin.smsBinding.searchPlaceholder')"
            />
            <label class="inline-flex cursor-pointer items-center gap-1.5 text-xs text-muted-foreground">
              <Checkbox :model-value="onlyInStock" @update:model-value="(val) => { onlyInStock = Boolean(val) }" />
              <span>{{ t('admin.smsBinding.filters.onlyInStock') }}</span>
            </label>
            <label class="inline-flex cursor-pointer items-center gap-1.5 text-xs text-muted-foreground">
              <Checkbox :model-value="onlySelected" @update:model-value="(val) => { onlySelected = Boolean(val) }" />
              <span>{{ t('admin.smsBinding.filters.onlySelected') }}</span>
            </label>
            <div class="ml-auto flex items-center gap-2 text-xs text-muted-foreground">
              <span>{{ t('admin.smsBinding.selectedCount', { count: selectedCodes.size }) }}</span>
              <button
                v-if="selectedCodes.size > 0"
                type="button"
                class="text-primary hover:underline"
                @click="clearSelected"
              >
                {{ t('admin.smsBinding.actions.clearSelection') }}
              </button>
            </div>
          </div>

          <div class="max-h-[380px] overflow-y-auto rounded-lg border border-border">
            <Table>
              <TableHeader class="sticky top-0 z-10 bg-muted/80 backdrop-blur text-xs text-muted-foreground">
                <TableRow>
                  <TableHead class="w-10 px-3 py-2">
                    <Checkbox :model-value="allFilteredSelected" @update:model-value="toggleSelectFiltered" />
                  </TableHead>
                  <TableHead class="px-3 py-2">{{ t('admin.smsBinding.table.country') }}</TableHead>
                  <TableHead class="px-3 py-2">{{ t('admin.smsBinding.table.upstreamPrice') }}</TableHead>
                  <TableHead class="px-3 py-2">{{ t('admin.smsBinding.table.stock') }}</TableHead>
                  <TableHead class="px-3 py-2">{{ t('admin.smsBinding.table.localCost') }}</TableHead>
                  <TableHead class="px-3 py-2">{{ t('admin.smsBinding.table.recommendedPrice') }}</TableHead>
                  <TableHead class="px-3 py-2 w-36">{{ t('admin.smsBinding.table.priceOverride') }}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody class="divide-y divide-border text-xs">
                <TableRow v-if="filteredRows.length === 0">
                  <TableCell :colspan="7" class="px-4 py-8 text-center text-muted-foreground">
                    {{ offers.length === 0 ? t('admin.smsBinding.emptyBeforeFetch') : t('admin.smsBinding.emptyFiltered') }}
                  </TableCell>
                </TableRow>
                <TableRow
                  v-for="row in filteredRows"
                  :key="row.country_code"
                  class="hover:bg-muted/30"
                  :class="selectedCodes.has(row.country_code) ? 'bg-primary/5' : ''"
                >
                  <TableCell class="px-3 py-2">
                    <Checkbox
                      :model-value="selectedCodes.has(row.country_code)"
                      @update:model-value="() => toggleCountry(row.country_code)"
                    />
                  </TableCell>
                  <TableCell class="px-3 py-2">
                    <div class="flex items-center gap-1.5">
                      <span class="font-medium text-foreground">{{ displayCountryName(row) }}</span>
                      <span class="rounded border border-border px-1 py-0.5 font-mono text-[10px] text-muted-foreground">
                        #{{ row.country_code }}
                      </span>
                      <span
                        v-if="boundCodeMap.has(row.country_code)"
                        class="rounded-full border border-emerald-200 bg-emerald-50 px-1.5 py-0.5 text-[10px] text-emerald-700"
                      >
                        {{ t('admin.smsBinding.boundTag') }}
                      </span>
                    </div>
                    <div v-if="row.name_zh && row.country_name && row.name_zh !== row.country_name" class="text-[11px] text-muted-foreground">
                      {{ row.country_name }}
                    </div>
                  </TableCell>
                  <TableCell class="px-3 py-2 font-mono">{{ row.min_price || '-' }}</TableCell>
                  <TableCell class="px-3 py-2 font-mono">
                    <span :class="row.total_count > 0 ? 'text-emerald-700' : 'text-rose-600'">
                      {{ row.total_count }}
                    </span>
                  </TableCell>
                  <TableCell class="px-3 py-2 font-mono text-muted-foreground">
                    {{ row.local_cost ? `${row.local_cost} ${siteCurrency}` : '-' }}
                  </TableCell>
                  <TableCell class="px-3 py-2 font-mono font-medium text-foreground">
                    {{ row.local_price ? `${row.local_price} ${siteCurrency}` : '-' }}
                  </TableCell>
                  <TableCell class="px-3 py-2">
                    <Input
                      v-model="priceOverrides[row.country_code]"
                      type="number"
                      step="0.01"
                      min="0"
                      class="h-7 text-xs"
                      :placeholder="row.local_price || t('admin.smsBinding.table.autoPrice')"
                    />
                  </TableCell>
                </TableRow>
              </TableBody>
            </Table>
          </div>
        </div>

        <div class="flex flex-wrap items-center justify-between gap-2 pt-2">
          <p class="text-xs text-muted-foreground">
            {{ t('admin.smsBinding.syncNotice') }}
          </p>
          <div class="flex items-center gap-2">
            <Button variant="outline" @click="closeModal">{{ t('admin.common.cancel') }}</Button>
            <Button :disabled="syncing || selectedCodes.size === 0" @click="handleSyncSKUs">
              {{ syncing ? t('admin.smsBinding.actions.syncing') : t('admin.smsBinding.actions.syncSkus', { count: selectedCodes.size }) }}
            </Button>
          </div>
        </div>
      </div>
    </DialogScrollContent>
  </Dialog>
</template>

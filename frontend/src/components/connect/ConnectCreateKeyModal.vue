<template>
  <BaseDialog
    :show="show"
    :title="t('keys.createKey')"
    width="normal"
    @close="handleClose"
  >
    <form id="connect-create-key-form" @submit.prevent="handleSubmit" class="space-y-5">
      <div>
        <label class="input-label" for="connect-key-name">{{ t('keys.nameLabel') }}</label>
        <input
          id="connect-key-name"
          v-model="formData.name"
          type="text"
          required
          class="input"
          :placeholder="t('keys.namePlaceholder')"
        />
      </div>

      <fieldset>
        <legend class="input-label">{{ t('keys.providerLabel') }}</legend>
        <div class="grid grid-cols-2 gap-2 sm:grid-cols-4">
          <label
            v-for="provider in createProviderOptions"
            :key="provider.value"
            class="relative min-w-0"
            :class="provider.count === 0 ? 'cursor-not-allowed' : 'cursor-pointer'"
          >
            <input
              type="radio"
              name="connect-key-provider"
              :value="provider.value"
              :checked="createProvider === provider.value"
              :disabled="provider.count === 0"
              class="peer sr-only"
              @change="selectCreateProvider(provider.value)"
            />
            <span
              class="flex h-full flex-col items-center gap-2 rounded-xl border border-gray-200 bg-white px-2 py-3 text-center transition-colors peer-checked:border-primary-500 peer-checked:bg-primary-50/60 peer-checked:ring-1 peer-checked:ring-primary-500 peer-focus-visible:outline peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-primary-500 peer-disabled:opacity-40 dark:border-dark-600 dark:bg-dark-800 dark:peer-checked:border-primary-500 dark:peer-checked:bg-primary-500/10"
              :class="provider.count > 0 && 'hover:border-primary-300 dark:hover:border-primary-700'"
            >
              <span class="flex h-8 items-center justify-center gap-1.5" aria-hidden="true">
                <span
                  v-for="platform in KEY_GROUP_PROVIDER_ICONS[provider.value]"
                  :key="platform"
                  class="flex h-8 w-8 items-center justify-center rounded-lg"
                  :class="platformBadgeLightClass(platform)"
                >
                  <PlatformIcon :platform="platform" size="lg" />
                </span>
              </span>
              <span class="text-sm font-semibold text-gray-800 dark:text-gray-100">{{ provider.label }}</span>
            </span>
            <span
              v-if="createProvider === provider.value"
              class="absolute right-1.5 top-1.5 flex h-4 w-4 items-center justify-center rounded-full bg-primary-500 text-white"
              aria-hidden="true"
            >
              <Icon name="check" size="xs" :stroke-width="3" />
            </span>
          </label>
        </div>
        <p class="mt-2 text-xs leading-5 text-gray-500 dark:text-gray-400" aria-live="polite">
          {{ groups.length === 0 ? t('common.noGroupsAvailable') : t(`keys.providerHints.${createProvider}`) }}
        </p>
      </fieldset>

      <div>
        <label class="input-label" for="connect-key-form-group">{{ t('keys.groupLabel') }}</label>
        <Select
          :key="createProvider"
          id="connect-key-form-group"
          match-trigger-width
          :aria-label="t('keys.groupLabel')"
          v-model="formData.group_id"
          :options="formGroupOptions"
          :placeholder="t('keys.selectGroup')"
          :empty-text="t('common.noGroupsAvailable')"
          :searchable="true"
          :search-placeholder="t('keys.searchGroup')"
        >
          <template #selected="{ option }">
            <GroupBadge
              v-if="option"
              :name="(option as unknown as GroupOption).label"
              :platform="(option as unknown as GroupOption).platform"
              :subscription-type="(option as unknown as GroupOption).subscriptionType"
              :rate-multiplier="(option as unknown as GroupOption).rate"
              :user-rate-multiplier="(option as unknown as GroupOption).userRate"
              :peak-rate-enabled="(option as unknown as GroupOption).peakRateEnabled"
              :peak-start="(option as unknown as GroupOption).peakStart"
              :peak-end="(option as unknown as GroupOption).peakEnd"
              :peak-rate-multiplier="(option as unknown as GroupOption).peakRateMultiplier"
            />
            <span v-else class="text-gray-400">{{ t('keys.selectGroup') }}</span>
          </template>
          <template #option="{ option, selected }">
            <GroupOptionItem
              :name="(option as unknown as GroupOption).label"
              :platform="(option as unknown as GroupOption).platform"
              :subscription-type="(option as unknown as GroupOption).subscriptionType"
              :rate-multiplier="(option as unknown as GroupOption).rate"
              :user-rate-multiplier="(option as unknown as GroupOption).userRate"
              :peak-rate-enabled="(option as unknown as GroupOption).peakRateEnabled"
              :peak-start="(option as unknown as GroupOption).peakStart"
              :peak-end="(option as unknown as GroupOption).peakEnd"
              :peak-rate-multiplier="(option as unknown as GroupOption).peakRateMultiplier"
              :description="(option as unknown as GroupOption).description"
              :selected="selected"
            />
          </template>
        </Select>
        <KeyAdditionalGroups
          v-if="multiGroupEnabled"
          v-model="formData.group_ids"
          :groups="groups"
          :primary-group-id="formData.group_id"
          :user-rates="userGroupRates"
        />
        <p v-else class="input-hint">{{ t('keys.singleGroupHint') }}</p>
      </div>

      <!-- Custom Key -->
      <div class="space-y-3">
        <div class="flex items-center justify-between">
          <label class="input-label mb-0">{{ t('keys.customKeyLabel') }}</label>
          <button
            type="button"
            @click="formData.use_custom_key = !formData.use_custom_key"
            :class="[
              'relative inline-flex h-5 w-9 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none',
              formData.use_custom_key ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                formData.use_custom_key ? 'translate-x-4' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <div v-if="formData.use_custom_key">
          <input
            v-model="formData.custom_key"
            type="text"
            class="input font-mono"
            :placeholder="t('keys.customKeyPlaceholder')"
            :class="{ 'border-red-500 dark:border-red-500': customKeyError }"
          />
          <p v-if="customKeyError" class="mt-1 text-sm text-red-500">{{ customKeyError }}</p>
          <p v-else class="input-hint">{{ t('keys.customKeyHint') }}</p>
        </div>
      </div>

      <!-- IP Restriction -->
      <div class="space-y-3">
        <div class="flex items-center justify-between">
          <label class="input-label mb-0">{{ t('keys.ipRestriction') }}</label>
          <button
            type="button"
            @click="formData.enable_ip_restriction = !formData.enable_ip_restriction"
            :class="[
              'relative inline-flex h-5 w-9 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none',
              formData.enable_ip_restriction ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                formData.enable_ip_restriction ? 'translate-x-4' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <div v-if="formData.enable_ip_restriction" class="space-y-4 pt-2">
          <div>
            <label class="input-label">{{ t('keys.ipWhitelist') }}</label>
            <textarea
              v-model="formData.ip_whitelist"
              rows="3"
              class="input font-mono text-sm"
              :placeholder="t('keys.ipWhitelistPlaceholder')"
            />
            <p class="input-hint">{{ t('keys.ipWhitelistHint') }}</p>
          </div>
          <div>
            <label class="input-label">{{ t('keys.ipBlacklist') }}</label>
            <textarea
              v-model="formData.ip_blacklist"
              rows="3"
              class="input font-mono text-sm"
              :placeholder="t('keys.ipBlacklistPlaceholder')"
            />
            <p class="input-hint">{{ t('keys.ipBlacklistHint') }}</p>
          </div>
        </div>
      </div>

      <!-- Concurrency Limit -->
      <div>
        <label for="connect-key-concurrency" class="input-label">{{ t('keys.concurrencyLimit') }}</label>
        <input
          id="connect-key-concurrency"
          v-model.number="formData.concurrency_limit"
          type="number"
          min="0"
          step="1"
          placeholder="0"
          class="input"
          :class="{ 'border-red-500 dark:border-red-500': concurrencyLimitError }"
        />
        <p class="input-hint">{{ t('keys.concurrencyLimitHint') }}</p>
        <p v-if="concurrencyLimitError" class="mt-1 text-sm text-red-500" role="alert">
          {{ concurrencyLimitError }}
        </p>
      </div>

      <!-- Quota Limit -->
      <div class="space-y-2">
        <label class="input-label">{{ t('keys.quotaLimit') }}</label>
        <div class="relative">
          <span class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-500">$</span>
          <input
            v-model.number="formData.quota"
            type="number"
            step="0.01"
            min="0"
            class="input pl-7"
            :placeholder="t('keys.quotaAmountPlaceholder')"
          />
        </div>
        <p class="input-hint">{{ t('keys.quotaAmountHint') }}</p>
      </div>

      <!-- Daily Limit -->
      <div class="space-y-2">
        <label for="connect-key-daily-quota" class="input-label">{{ t('keys.rateLimit1d') }}</label>
        <div class="relative">
          <span class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-500">$</span>
          <input
            id="connect-key-daily-quota"
            v-model.number="formData.rate_limit_1d"
            type="number"
            step="any"
            min="0"
            class="input pl-7"
            placeholder="0"
          />
        </div>
        <p class="input-hint">{{ t('keys.dailyQuotaHint') }}</p>
      </div>

      <!-- Rate Limit Section -->
      <div class="space-y-3">
        <div class="flex items-center justify-between">
          <label class="input-label mb-0">{{ t('keys.rateLimitSection') }}</label>
          <button
            type="button"
            @click="formData.enable_rate_limit = !formData.enable_rate_limit"
            :class="[
              'relative inline-flex h-5 w-9 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none',
              formData.enable_rate_limit ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                formData.enable_rate_limit ? 'translate-x-4' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <div v-if="formData.enable_rate_limit" class="space-y-4 pt-2">
          <p class="input-hint -mt-2">{{ t('keys.rateLimitHint') }}</p>
          <div>
            <label class="input-label">{{ t('keys.rateLimit5h') }}</label>
            <div class="relative">
              <span class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-500">$</span>
              <input v-model.number="formData.rate_limit_5h" type="number" step="0.01" min="0" class="input pl-7" placeholder="0" />
            </div>
          </div>
          <div>
            <label class="input-label">{{ t('keys.rateLimit7d') }}</label>
            <div class="relative">
              <span class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-500">$</span>
              <input v-model.number="formData.rate_limit_7d" type="number" step="0.01" min="0" class="input pl-7" placeholder="0" />
            </div>
          </div>
        </div>
      </div>

      <!-- Expiration Section -->
      <div class="space-y-3">
        <div class="flex items-center justify-between">
          <label class="input-label mb-0">{{ t('keys.expiration') }}</label>
          <button
            type="button"
            @click="formData.enable_expiration = !formData.enable_expiration"
            :class="[
              'relative inline-flex h-5 w-9 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none',
              formData.enable_expiration ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                formData.enable_expiration ? 'translate-x-4' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <div v-if="formData.enable_expiration" class="space-y-4 pt-2">
          <div class="flex flex-wrap gap-2">
            <button
              v-for="days in ['7', '30', '90']"
              :key="days"
              type="button"
              @click="setExpirationDays(parseInt(days, 10))"
              :class="[
                'rounded-lg px-3 py-1.5 text-sm transition-colors',
                formData.expiration_preset === days
                  ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400'
                  : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-700 dark:text-gray-400 dark:hover:bg-dark-600'
              ]"
            >
              {{ t('keys.expiresInDays', { days }) }}
            </button>
            <button
              type="button"
              @click="formData.expiration_preset = 'custom'"
              :class="[
                'rounded-lg px-3 py-1.5 text-sm transition-colors',
                formData.expiration_preset === 'custom'
                  ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400'
                  : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-700 dark:text-gray-400 dark:hover:bg-dark-600'
              ]"
            >
              {{ t('keys.customDate') }}
            </button>
          </div>
          <div>
            <label class="input-label">{{ t('keys.expirationDate') }}</label>
            <input v-model="formData.expiration_date" type="datetime-local" class="input" />
            <p class="input-hint">{{ t('keys.expirationDateHint') }}</p>
          </div>
        </div>
      </div>
    </form>

    <template #footer>
      <div class="flex justify-end gap-3">
        <button type="button" class="btn btn-secondary" @click="handleClose">
          {{ t('common.cancel') }}
        </button>
        <button
          form="connect-create-key-form"
          type="submit"
          :disabled="submitting"
          class="btn btn-primary"
          data-testid="connect-create-key-submit"
        >
          {{ submitting ? t('common.creating') : t('common.create') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'
import GroupBadge from '@/components/common/GroupBadge.vue'
import GroupOptionItem from '@/components/common/GroupOptionItem.vue'
import KeyAdditionalGroups from '@/components/keys/KeyAdditionalGroups.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import { useAppStore } from '@/stores/app'
import { keysAPI } from '@/api/keys'
import { userGroupsAPI } from '@/api/groups'
import { platformBadgeLightClass } from '@/utils/platformColors'
import {
  KEY_GROUP_PROVIDERS,
  KEY_GROUP_PROVIDER_ICONS,
  getKeyGroupProvider,
  type KeyGroupProvider
} from '@/utils/keyGroupProviders'
import type { ApiKey, Group, GroupPlatform, SubscriptionType } from '@/types'

interface GroupOption {
  [key: string]: unknown
  value: number
  label: string
  description: string | null
  rate: number
  userRate: number | null
  peakRateEnabled: boolean
  peakStart: string
  peakEnd: string
  peakRateMultiplier: number
  subscriptionType: SubscriptionType
  platform: GroupPlatform
}

const props = defineProps<{
  show: boolean
  multiGroupEnabled: boolean
  initialProvider?: KeyGroupProvider
}>()

const emit = defineEmits<{
  (event: 'close'): void
  (event: 'created', key: ApiKey): void
}>()

const { t } = useI18n()
const appStore = useAppStore()

const groups = ref<Group[]>([])
const userGroupRates = ref<Record<number, number>>({})
const submitting = ref(false)
const createProvider = ref<KeyGroupProvider>(props.initialProvider || 'openai')
let loadGeneration = 0
let disposed = false

function defaultForm() {
  return {
    name: '',
    concurrency_limit: 0 as number | string,
    group_id: null as number | null,
    group_ids: [] as number[],
    use_custom_key: false,
    custom_key: '',
    enable_ip_restriction: false,
    ip_whitelist: '',
    ip_blacklist: '',
    quota: null as number | null,
    enable_rate_limit: false,
    rate_limit_5h: null as number | null,
    rate_limit_1d: null as number | null,
    rate_limit_7d: null as number | null,
    enable_expiration: false,
    expiration_preset: '30' as '7' | '30' | '90' | 'custom',
    expiration_date: ''
  }
}

const formData = ref(defaultForm())

const formatDateTimeLocal = (isoDate: string): string => {
  const date = new Date(isoDate)
  const pad = (n: number) => n.toString().padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`
}

const setExpirationDays = (days: number) => {
  formData.value.expiration_preset = String(days) as '7' | '30' | '90'
  const expDate = new Date()
  expDate.setDate(expDate.getDate() + days)
  formData.value.expiration_date = formatDateTimeLocal(expDate.toISOString())
}

const concurrencyLimitError = computed(() => {
  const limit = Number(formData.value.concurrency_limit)
  return Number.isSafeInteger(limit) && limit >= 0 ? '' : t('keys.concurrencyLimitInvalid')
})

const customKeyError = computed(() => {
  if (!formData.value.use_custom_key || !formData.value.custom_key) return ''
  const key = formData.value.custom_key
  if (key.length < 16) return t('keys.customKeyTooShort')
  if (!/^[a-zA-Z0-9_-]+$/.test(key)) return t('keys.customKeyInvalidChars')
  return ''
})

const groupOptions = computed<GroupOption[]>(() =>
  groups.value.map((group) => ({
    value: group.id,
    label: group.name,
    description: group.description,
    rate: group.rate_multiplier,
    userRate: userGroupRates.value[group.id] ?? null,
    peakRateEnabled: group.peak_rate_enabled,
    peakStart: group.peak_start,
    peakEnd: group.peak_end,
    peakRateMultiplier: group.peak_rate_multiplier,
    subscriptionType: group.subscription_type,
    platform: group.platform
  }))
)

const createProviderOptions = computed(() =>
  KEY_GROUP_PROVIDERS.map((value) => ({
    value,
    label: t(`keys.providers.${value}`),
    count: groups.value.filter((group) => getKeyGroupProvider(group.platform) === value).length
  }))
)

const formGroupOptions = computed(() =>
  groupOptions.value.filter((group) => getKeyGroupProvider(group.platform) === createProvider.value)
)

const selectCreateProvider = (provider: KeyGroupProvider) => {
  if (createProvider.value === provider) return
  createProvider.value = provider
  formData.value.group_id = null
}

const selectedFormGroupIDs = (): number[] => [
  ...new Set([
    ...(formData.value.group_id === null ? [] : [formData.value.group_id]),
    ...formData.value.group_ids.filter((id) => id !== formData.value.group_id)
  ])
]

async function loadGroups() {
  const gen = ++loadGeneration
  try {
    const [availableGroups, rates] = await Promise.all([
      userGroupsAPI.getAvailable(),
      userGroupsAPI.getUserGroupRates()
    ])
    if (disposed || gen !== loadGeneration) return
    groups.value = availableGroups
    userGroupRates.value = rates
  } catch {
    if (disposed || gen !== loadGeneration) return
    appStore.showError(t('keys.failedToLoad'))
  }
}

watch(
  () => props.show,
  (isOpen) => {
    if (!isOpen) return
    formData.value = defaultForm()
    createProvider.value = props.initialProvider || 'openai'
    void loadGroups()
  },
  { immediate: true }
)

watch([() => props.show, createProviderOptions], ([isOpen, providers], [wasOpen]) => {
  if (!isOpen) return
  const preferred = props.initialProvider || 'openai'
  if (!wasOpen) {
    const pick =
      providers.find((p) => p.value === preferred && p.count > 0)?.value ??
      providers.find((p) => p.count > 0)?.value ??
      preferred
    createProvider.value = pick
  } else if (!providers.some((p) => p.value === createProvider.value && p.count > 0)) {
    const fallback = providers.find((p) => p.count > 0)?.value
    if (fallback) selectCreateProvider(fallback)
  }
  if (!formGroupOptions.value.some((g) => g.value === formData.value.group_id)) {
    formData.value.group_id = null
  }
})

onUnmounted(() => {
  disposed = true
})

function handleClose() {
  formData.value = defaultForm()
  emit('close')
}

async function handleSubmit() {
  if (submitting.value) return
  if (concurrencyLimitError.value) {
    appStore.showError(concurrencyLimitError.value)
    return
  }
  const concurrencyLimit = Number(formData.value.concurrency_limit)

  if (formData.value.group_id === null) {
    appStore.showError(t('keys.groupRequired'))
    return
  }

  if (formData.value.use_custom_key) {
    if (!formData.value.custom_key) {
      appStore.showError(t('keys.customKeyRequired'))
      return
    }
    if (customKeyError.value) {
      appStore.showError(customKeyError.value)
      return
    }
  }

  const parseIPList = (text: string): string[] =>
    text
      .split('\n')
      .map((ip) => ip.trim())
      .filter((ip) => ip.length > 0)
  const ipWhitelist = formData.value.enable_ip_restriction ? parseIPList(formData.value.ip_whitelist) : []
  const ipBlacklist = formData.value.enable_ip_restriction ? parseIPList(formData.value.ip_blacklist) : []
  const quota = formData.value.quota && formData.value.quota > 0 ? formData.value.quota : 0

  let expiresInDays: number | undefined
  if (formData.value.enable_expiration && formData.value.expiration_date) {
    const expDate = new Date(formData.value.expiration_date)
    const diffDays = Math.ceil((expDate.getTime() - Date.now()) / (1000 * 60 * 60 * 24))
    expiresInDays = diffDays > 0 ? diffDays : 1
  }

  const { enable_rate_limit, rate_limit_5h, rate_limit_1d, rate_limit_7d } = formData.value
  const rateLimitData = {
    rate_limit_5h: enable_rate_limit ? rate_limit_5h || 0 : 0,
    rate_limit_1d: rate_limit_1d || 0,
    rate_limit_7d: enable_rate_limit ? rate_limit_7d || 0 : 0
  }

  submitting.value = true
  try {
    const customKey = formData.value.use_custom_key ? formData.value.custom_key : undefined
    const createdKey = await keysAPI.create(
      formData.value.name,
      formData.value.group_id,
      customKey,
      ipWhitelist,
      ipBlacklist,
      quota,
      expiresInDays,
      rateLimitData,
      concurrencyLimit,
      props.multiGroupEnabled ? selectedFormGroupIDs() : undefined
    )
    if (disposed) return
    appStore.showSuccess(t('keys.keyCreatedSuccess'))
    formData.value = defaultForm()
    emit('created', createdKey)
    emit('close')
  } catch (err: unknown) {
    if (disposed) return
    const detail = (err as { response?: { data?: { detail?: string } } })?.response?.data?.detail
    appStore.showError(detail || t('keys.failedToSave'))
  } finally {
    submitting.value = false
  }
}
</script>

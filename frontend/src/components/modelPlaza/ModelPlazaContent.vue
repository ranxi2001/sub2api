<template>
  <div class="space-y-5">
    <!-- 页头(独立形态下展示标题;后台形态 AppHeader 已有页面标题) -->
    <header v-if="isCatalog" class="catalog-header text-center" :class="{ 'pt-4 sm:pt-7': !embedded }">
      <h1 v-if="!embedded" class="text-3xl font-bold tracking-tight text-gray-950 dark:text-white sm:text-5xl">
        {{ t('modelPlaza.title') }}
      </h1>
      <p v-if="!loading && !error" class="text-sm text-gray-600 dark:text-dark-300" :class="{ 'mt-3': !embedded }">
        {{ t('modelPlaza.catalog.overview', { models: catalog.length, groups: populatedGroupCount }) }}
      </p>
      <label v-if="!loading && !error" class="relative mx-auto mt-5 block max-w-2xl">
        <Icon name="search" class="pointer-events-none absolute left-4 top-1/2 -translate-y-1/2 text-gray-400" />
        <input
          v-model="searchQuery" type="search"
          :placeholder="t('modelPlaza.catalog.search')" :aria-label="t('modelPlaza.catalog.search')"
          class="w-full rounded-2xl border border-gray-200 bg-white py-3.5 pl-12 pr-4 shadow-sm transition focus:border-primary-500 focus:outline-none focus:ring-4 focus:ring-primary-500/10 dark:border-dark-600 dark:bg-dark-800 dark:text-white"
        />
      </label>
    </header>
    <div v-else-if="!embedded">
      <h1 class="text-2xl font-bold tracking-tight text-gray-900 dark:text-white sm:text-3xl">{{ t('modelPlaza.title') }}</h1>
      <p class="mt-1.5 text-sm text-gray-500 dark:text-dark-400">{{ t('modelPlaza.description') }}</p>
    </div>

    <component
      :is="isCatalog ? 'details' : 'div'" v-if="!loading && !error && response"
      :class="isCatalog ? 'mx-auto max-w-3xl text-center text-xs text-gray-500 dark:text-dark-300' : 'rounded-2xl border border-gray-100 bg-white px-5 py-4 dark:border-dark-700 dark:bg-dark-800/50'"
      data-testid="plaza-currency"
    >
      <summary v-if="isCatalog" class="mb-2 cursor-pointer hover:text-primary-600">
        {{ t('modelPlaza.catalog.pricing', { currency: customerCurrency }) }}<span v-if="settlement"> · {{ t('modelPlaza.currency.settlementRate', { rate: settlementRateLabel }) }}</span>
      </summary>
      <div v-if="priceDisplay" class="flex flex-wrap items-center justify-between gap-3">
        <span class="text-sm font-medium text-gray-700 dark:text-dark-200">{{ settlement ? t('modelPlaza.catalog.sitePrice') + ' · ' + customerCurrency : t('modelPlaza.currency.customerLabel', { currency: customerCurrency }) }}</span>
        <span class="text-xs text-gray-500 dark:text-dark-400">{{ settlement ? t('modelPlaza.currency.settlementRate', { rate: settlementRateLabel }) : t('modelPlaza.currency.reference', { rate: exchangeRateLabel }) }}</span>
      </div>
      <p class="text-xs leading-5 text-gray-500 dark:text-dark-400" :class="{ 'mt-2': priceDisplay }">
        {{ currencyExplanation }}
      </p>
    </component>

    <!-- 全局价格说明(管理员配置,Markdown) -->
    <div
      v-if="descriptionHtml"
      class="plaza-description rounded-2xl border border-gray-100 bg-white px-5 py-4 text-sm shadow-card dark:border-dark-700/50 dark:bg-dark-800/50"
      v-html="descriptionHtml"
    ></div>

    <!-- 未登录提示 -->
    <p
      v-if="!isAuthenticated"
      :class="{ 'justify-center': isCatalog }"
      class="flex items-center gap-1.5 text-xs text-gray-400 dark:text-dark-500"
    >
      <Icon name="infoCircle" size="xs" class="h-3.5 w-3.5" />
      {{ t('modelPlaza.anonymousHint') }}
    </p>

    <!-- 加载/错误/空 -->
    <div v-if="loading" class="flex min-h-[240px] items-center justify-center">
      <div class="h-8 w-8 animate-spin rounded-full border-2 border-primary-600/25 border-t-primary-600 dark:border-primary-400/25 dark:border-t-primary-400"></div>
    </div>
    <div
      v-else-if="error"
      class="rounded-2xl border border-red-200 bg-red-50 px-5 py-8 text-center text-sm text-red-600 dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300"
    >
      {{ t('modelPlaza.loadFailed') }}
    </div>
    <PlazaCatalog
      v-else-if="isCatalog" v-model:search="searchQuery" v-model:query="query"
      :entries="catalog" :price-display="priceDisplay" :performance-enabled="response?.performance_enabled"
      :score-source="response?.score_source"
    />
    <template v-else>
      <!-- 筛选区:平台 → 分组 → 倍率 -->
      <PlazaFilterBar
        :platforms="platforms"
        :groups="groupOptions"
        :rates="rates"
        :platform="selectedPlatform"
        :group-id="selectedGroupId"
        :rate="selectedRate"
        :search="searchQuery"
        @update:platform="selectedPlatform = $event"
        @update:group-id="selectedGroupId = $event"
        @update:rate="selectedRate = $event"
        @update:search="searchQuery = $event"
      />

      <!-- 分组分节的模型清单(默认按生效倍率升序) -->
      <div v-if="filteredGroups.length > 0" class="space-y-5">
        <PlazaGroupSection v-for="g in filteredGroups" :key="g.id" :group="g" :price-display="priceDisplay" />
      </div>
      <div
        v-else
        class="rounded-2xl border border-dashed border-gray-300 px-5 py-12 text-center text-sm text-gray-500 dark:border-dark-600 dark:text-dark-400"
      >
        {{ searchActive ? t('modelPlaza.noSearchResult') : t('modelPlaza.empty') }}
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import Icon from '@/components/icons/Icon.vue'
import PlazaFilterBar from './PlazaFilterBar.vue'
import PlazaGroupSection from './PlazaGroupSection.vue'
import type { ModelPlazaGroup, ModelPlazaResponse } from '@/api/modelPlaza'
import { useAuthStore } from '@/stores/auth'
import { defaultPlazaCurrencySettings, hasPlazaCurrencyRates, plazaCustomerCurrency, type PlazaPriceDisplay } from '@/utils/plazaCurrency'
import { buildCatalog } from './plazaCatalog'
import type { PlazaQuery } from './plazaQuery'
import type { ModelPlazaMode } from '@/types'

const PlazaCatalog = defineAsyncComponent(() => import('./PlazaCatalog.vue'))

const props = defineProps<{
  mode?: ModelPlazaMode
  response: ModelPlazaResponse | null
  loading: boolean
  error?: boolean
  /** 后台内嵌形态(AppLayout 内):隐藏页头。 */
  embedded?: boolean
}>()

const query = defineModel<PlazaQuery>('query', { default: () => ({}) })
const { t } = useI18n()
const authStore = useAuthStore()
const isAuthenticated = computed(() => authStore.isAuthenticated)

const settlement = computed(() => props.response?.billing_settlement)
const priceDisplay = computed<PlazaPriceDisplay | undefined>(() => {
  const usdToCny = props.response?.usd_to_cny_rate
  const settings = props.response?.currency
  if (settlement.value) return { usdToCny: settlement.value.usd_to_cny_rate, settings: settings ?? defaultPlazaCurrencySettings(), settlement: settlement.value }
  if (!hasPlazaCurrencyRates(usdToCny, settings)) return undefined
  return { usdToCny: usdToCny!, settings: settings! }
})
const currencyExplanation = computed(() => {
  if (settlement.value) return t('modelPlaza.currency.settlementExplanation', { currency: settlement.value.currency })
  const settings = priceDisplay.value?.settings
  if (!settings) return t(isCatalog.value ? 'modelPlaza.catalog.unavailable' : 'modelPlaza.currency.unavailable')
  return t(isCatalog.value ? 'modelPlaza.catalog.explanation' : 'modelPlaza.currency.explanation', {
    value: settings.wallet_unit_value, currency: settings.wallet_currency
  })
})
const customerCurrency = computed(() => plazaCustomerCurrency(priceDisplay.value) ?? t('modelPlaza.currency.credits'))
const formatRate = (rate?: number) => rate?.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 6 })
const exchangeRateLabel = computed(() => formatRate(priceDisplay.value?.usdToCny))
const settlementRateLabel = computed(() => formatRate(settlement.value?.usd_to_cny_rate))

const selectedPlatform = ref<string>('all')
const selectedGroupId = ref<number | 'all'>('all')
const selectedRate = ref<number | 'all'>('all')
const searchQuery = ref(query.value.q ?? '')

const isCatalog = computed(() => props.mode === 'v2')
const populatedGroupCount = computed(() => props.response?.groups.filter(g => g.models.length).length ?? 0)
const catalog = computed(() => buildCatalog(props.response?.groups ?? [], props.response ?? {}))
const searchActive = computed(() => searchQuery.value.trim() !== '')

const descriptionHtml = computed(() => {
  const md = props.response?.description?.trim()
  if (!md) return ''
  return DOMPurify.sanitize(marked.parse(md) as string)
})

/** 生效倍率 = 用户专属倍率 ?? 分组默认倍率。 */
function effectiveRate(g: ModelPlazaGroup): number {
  return g.user_rate_multiplier ?? g.rate_multiplier
}

const platforms = computed(() =>
  [...new Set((props.response?.groups ?? []).map((g) => g.platform).filter(Boolean))].sort()
)

const groupOptions = computed(() =>
  (props.response?.groups ?? []).map((g) => ({
    id: g.id,
    name: g.name,
    platform: g.platform,
    rate: effectiveRate(g)
  }))
)

/** 全量生效倍率;当前组合下不可用的项由 FilterBar 置灰而非隐藏。 */
const rates = computed(() =>
  [...new Set((props.response?.groups ?? []).map(effectiveRate))].sort((a, b) => a - b)
)

/** 数据刷新后选中的倍率可能不复存在,重置为全部。 */
watch(rates, (list) => {
  if (selectedRate.value !== 'all' && !list.includes(selectedRate.value)) {
    selectedRate.value = 'all'
  }
})

const filteredGroups = computed(() => {
  let groups = (props.response?.groups ?? []).flatMap(group => {
    if (!group.models.some(model => model.profile?.status === 'hidden')) return [group]
    const models = group.models.filter(model => model.profile?.status !== 'hidden')
    return models.length ? [{ ...group, models }] : []
  })
  if (selectedPlatform.value !== 'all') {
    groups = groups.filter((g) => g.platform === selectedPlatform.value)
  }
  if (selectedGroupId.value !== 'all') {
    groups = groups.filter((g) => g.id === selectedGroupId.value)
  }
  if (selectedRate.value !== 'all') {
    groups = groups.filter((g) => effectiveRate(g) === selectedRate.value)
  }
  // 模型名搜索:分组内只留命中的模型,整组无命中则隐藏该分组。
  const q = searchQuery.value.trim().toLowerCase()
  if (q) {
    groups = groups
      .map((g) => ({ ...g, models: g.models.filter((m) => [m.name, m.profile?.display_name || '', m.provider || '', ...(m.profile?.tags || []), ...(m.profile?.endpoints || [])].some(value => value.toLowerCase().includes(q))) }))
      .filter((g) => g.models.length > 0)
  }
  // 专属倍率会改变生效值,不能只依赖后端按默认倍率的排序。
  return [...groups].sort(
    (a, b) => effectiveRate(a) - effectiveRate(b) || a.name.localeCompare(b.name)
  )
})
</script>

<style scoped>
.catalog-header {
  position: relative;
  isolation: isolate;
}

.catalog-header::before {
  content: '';
  position: absolute;
  z-index: -1;
  inset: -1.5rem 0 -6rem;
  mask-image: radial-gradient(ellipse closest-side, black 60%, transparent);
  pointer-events: none;
  background: radial-gradient(ellipse at 34% 32%, rgb(96 165 250 / 15%), transparent 48%),
              radial-gradient(ellipse at 67% 30%, rgb(45 212 191 / 15%), transparent 44%);
}

.plaza-description {
  line-height: 1.7;
  overflow-wrap: anywhere;
}

.plaza-description :deep(h1),
.plaza-description :deep(h2),
.plaza-description :deep(h3) {
  @apply mb-2 mt-3 font-semibold text-gray-900 first:mt-0 dark:text-white;
}

.plaza-description :deep(p) {
  @apply mb-2 text-gray-700 last:mb-0 dark:text-dark-200;
}

.plaza-description :deep(a) {
  @apply text-primary-600 underline underline-offset-4 hover:text-primary-700 dark:text-primary-300;
}

.plaza-description :deep(ul) {
  @apply mb-2 list-disc pl-5;
}

.plaza-description :deep(ol) {
  @apply mb-2 list-decimal pl-5;
}

.plaza-description :deep(li) {
  @apply mb-0.5 text-gray-700 dark:text-dark-200;
}

.plaza-description :deep(code) {
  @apply rounded bg-gray-100 px-1.5 py-0.5 font-mono text-xs dark:bg-dark-800;
}

.plaza-description :deep(blockquote) {
  @apply my-2 border-l-4 border-gray-300 pl-3 text-gray-600 dark:border-dark-600 dark:text-dark-300;
}
</style>

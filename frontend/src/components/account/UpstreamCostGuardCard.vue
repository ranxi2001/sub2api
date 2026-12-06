<template>
  <section class="space-y-3 rounded-xl border border-gray-200 p-4 dark:border-dark-600" data-testid="cost-guard-card">
    <div class="flex items-center gap-2">
      <h3 class="text-sm font-semibold text-gray-900 dark:text-gray-100">{{ t('admin.accounts.costGuard.title') }}</h3>
      <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.upstreamCostGuard" :user-id="userId" />
    </div>
    <p class="text-xs text-gray-600 dark:text-gray-300">{{ t('admin.accounts.costGuard.hint') }}</p>
    <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
    <template v-if="view && config">
      <fieldset :disabled="busy" class="space-y-3">
        <label class="flex items-center gap-2 text-sm"><input :form="controlForm" v-model="config.enabled" type="checkbox" data-testid="cost-guard-enable" />{{ t('admin.accounts.costGuard.enabled') }}</label>
        <div v-if="config.enabled" class="grid gap-3 sm:grid-cols-3">
          <label class="text-xs">{{ t('admin.accounts.costGuard.threshold') }}<input :form="controlForm" v-model.number="config.max_rate_multiplier" class="input mt-1" type="number" min="0.0001" max="1000" step="any" data-testid="cost-guard-threshold" /></label>
          <label class="text-xs">{{ t('admin.accounts.costGuard.age') }}<input :form="controlForm" v-model.number="config.max_age_seconds" class="input mt-1" type="number" min="60" max="3600" /></label>
          <label class="text-xs">{{ t('admin.accounts.costGuard.hysteresis') }}<input :form="controlForm" v-model.number="config.hysteresis_percent" class="input mt-1" type="number" min="0.1" max="50" step="0.1" /></label>
        </div>
        <label v-if="config.enabled" class="flex items-center gap-2 text-xs"><input :form="controlForm" v-model="config.auto_resume" type="checkbox" />{{ t('admin.accounts.costGuard.resume') }}</label>
      </fieldset>
      <div class="rounded-lg bg-gray-50 p-3 text-xs dark:bg-dark-800" role="status">
        <p class="font-medium">{{ t(`admin.accounts.costGuard.states.${view.evaluation.status}`) }} · {{ t(`admin.accounts.costGuard.reasons.${view.evaluation.reason}`) }}</p>
        <p>{{ t('admin.accounts.costGuard.applied') }}: {{ t(view.state?.held ? 'admin.accounts.costGuard.held' : 'admin.accounts.costGuard.notHeld') }}</p>
        <p v-if="view.evaluation.rate != null">{{ t('admin.accounts.costGuard.rate') }}: {{ view.evaluation.rate }}×</p>
        <p>{{ t('admin.accounts.costGuard.source') }}: {{ view.evaluation.source }}</p>
        <p>{{ t('admin.accounts.costGuard.observed') }}: {{ view.evaluation.observed_at || '—' }}</p>
      </div>
      <p class="text-xs text-amber-700 dark:text-amber-300">{{ t('admin.accounts.costGuard.boundary') }}</p>
      <div class="flex gap-2">
        <button type="button" class="btn btn-primary" :disabled="busy || !valid" data-testid="cost-guard-save" @click="save">{{ t('admin.accounts.costGuard.save') }}</button>
        <button type="button" class="btn btn-secondary dark:bg-dark-700 dark:text-gray-200" :disabled="busy" @click="load">{{ t('admin.accounts.costGuard.reload') }}</button>
      </div>
    </template>
    <button v-else type="button" class="btn btn-secondary dark:bg-dark-700 dark:text-gray-200" :disabled="busy" @click="load">{{ t('admin.accounts.costGuard.reload') }}</button>
  </section>
</template>
<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { getCostGuard, saveCostGuard, type CostGuardConfig, type CostGuardView } from '@/api/admin/costGuard'
const props = defineProps<{ accountId: number; userId?: number }>()
const { t } = useI18n()
// This card saves independently inside the account editor's outer form.
// An explicit non-existent form owner keeps draft constraints off that form.
const controlForm = computed(() => `cost-guard-independent-${props.accountId}`)
const view = ref<CostGuardView | null>(null)
const config = ref<CostGuardConfig | null>(null)
const busy = ref(false)
const error = ref('')
let request: AbortController | undefined
const valid = computed(() => {
  const c = config.value
  return c && (!c.enabled || (Number.isFinite(c.max_rate_multiplier) && c.max_rate_multiplier > 0 && c.max_rate_multiplier <= 1000)) &&
    Number.isInteger(c.max_age_seconds) && c.max_age_seconds >= 60 && c.max_age_seconds <= 3600 &&
    Number.isFinite(c.hysteresis_percent) && c.hysteresis_percent > 0 && c.hysteresis_percent <= 50
})
async function run(save: boolean) {
  request?.abort()
  const controller = new AbortController()
  request = controller
  busy.value = true
  error.value = ''
  try {
    const result = save && config.value && view.value
      ? await saveCostGuard(props.accountId, { ...config.value }, view.value.revision, controller.signal)
      : await getCostGuard(props.accountId, controller.signal)
    if (request !== controller) return
    if (!result?.config || !result.evaluation || typeof result.revision !== 'string' ||
      typeof result.config.enabled !== 'boolean' || typeof result.evaluation.status !== 'string') {
      throw new Error('Incomplete cost guard response')
    }
    view.value = result
    config.value = { ...result.config }
  } catch {
    if (request === controller && !controller.signal.aborted) error.value = t('admin.accounts.costGuard.failed')
  } finally {
    if (request === controller) busy.value = false
  }
}
const load = () => run(false)
const save = () => run(true)
watch(() => props.accountId, () => { view.value = null; config.value = null; void load() }, { immediate: true })
onBeforeUnmount(() => { request?.abort(); request = undefined })
</script>

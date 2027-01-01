<template>
  <div
    class="relative rounded-lg border bg-white dark:bg-dark-700"
    :class="needsAttention && revealed ? 'border-amber-400 dark:border-amber-500' : 'border-gray-200 dark:border-dark-600'"
    :data-testid="'temp-unsched-rule'"
    :data-expanded="expanded ? 'true' : 'false'"
    :data-incomplete="needsAttention && revealed ? 'true' : undefined"
  >
    <div ref="actions" class="absolute right-2 top-1.5 flex items-center gap-1">
      <button
        type="button"
        :disabled="index === 0"
        :aria-label="t('admin.accounts.tempUnschedulable.moveRuleUp', { index: index + 1 })"
        :title="t('admin.accounts.tempUnschedulable.moveRuleUp', { index: index + 1 })"
        data-testid="temp-unsched-rule-up"
        class="rounded p-1 text-gray-400 transition-colors hover:text-gray-600 disabled:cursor-not-allowed disabled:opacity-40 dark:hover:text-gray-200"
        @click="emit('move', -1)"
      >
        <Icon name="chevronUp" size="sm" :stroke-width="2" />
      </button>
      <button
        type="button"
        :disabled="index === total - 1"
        :aria-label="t('admin.accounts.tempUnschedulable.moveRuleDown', { index: index + 1 })"
        :title="t('admin.accounts.tempUnschedulable.moveRuleDown', { index: index + 1 })"
        data-testid="temp-unsched-rule-down"
        class="rounded p-1 text-gray-400 transition-colors hover:text-gray-600 disabled:cursor-not-allowed disabled:opacity-40 dark:hover:text-gray-200"
        @click="emit('move', 1)"
      >
        <Icon name="chevronDown" size="sm" :stroke-width="2" />
      </button>
      <button
        type="button"
        :aria-label="t('admin.accounts.tempUnschedulable.removeRule', { index: index + 1 })"
        :title="t('admin.accounts.tempUnschedulable.removeRule', { index: index + 1 })"
        data-testid="temp-unsched-rule-remove"
        class="rounded p-1 text-red-500 transition-colors hover:text-red-600"
        @click="emit('remove')"
      >
        <Icon name="x" size="sm" :stroke-width="2" />
      </button>
    </div>
    <div class="px-3 py-2">
      <button
        type="button"
        class="flex w-full min-w-0 items-start gap-2 rounded text-left focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500"
        :aria-expanded="expanded"
        :aria-controls="bodyId"
        :title="expanded ? t('admin.accounts.tempUnschedulable.collapseRule', { index: index + 1 }) : t('admin.accounts.tempUnschedulable.expandRule', { index: index + 1 })"
        data-testid="temp-unsched-rule-toggle"
        @click="emit('toggle')"
      >
        <Icon :name="expanded ? 'chevronDown' : 'chevronRight'" size="sm" class="mt-0.5 shrink-0 text-gray-400" :stroke-width="2" />
        <span class="min-w-0 flex-1" data-testid="temp-unsched-rule-summary">
          <!-- The headline yields to the action cluster's measured size (44px touch buttons or 24px icons, any viewport). -->
          <span
            ref="headline"
            class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-sm text-gray-700 dark:text-gray-200"
            :style="headlineStyle"
          >
            <span
              class="shrink-0 rounded bg-gray-100 px-1.5 py-0.5 text-xs font-medium text-gray-600 dark:bg-dark-600 dark:text-gray-300"
              data-testid="temp-unsched-rule-index"
            >
              {{ t('admin.accounts.tempUnschedulable.ruleIndex', { index: index + 1 }) }}
            </span>
            <span class="min-w-0 break-words font-mono font-semibold text-gray-900 dark:text-white" data-testid="temp-unsched-rule-code">{{ codeLabel }}</span>
            <span class="hidden min-w-0 truncate sm:block sm:min-w-[6rem] sm:flex-1" :title="rule.keywords">{{ keywordsLabel }}</span>
          </span>
          <!-- Phones: keywords get their own full-width row below the action cluster instead of a narrow column. -->
          <span class="mt-0.5 block truncate text-sm text-gray-700 dark:text-gray-200 sm:hidden" :title="rule.keywords">{{ keywordsLabel }}</span>
          <span class="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-gray-500 dark:text-gray-400">
            <span>{{ triggerLabel }} · {{ cooldownLabel }}</span>
            <span>{{ scopeLabel }} · {{ timingLabel }}</span>
            <span
              v-if="needsAttention"
              class="rounded bg-amber-100 px-1.5 py-0.5 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300"
              :title="t('admin.accounts.tempUnschedulable.ruleIncompleteHint')"
            >
              {{ t('admin.accounts.tempUnschedulable.ruleIncomplete') }}
            </span>
          </span>
        </span>
      </button>
    </div>
    <div
      v-show="expanded"
      :id="bodyId"
      class="border-t border-gray-200 px-3 pb-3 pt-3 dark:border-dark-600"
      data-testid="temp-unsched-rule-fields"
    >
      <TempUnschedRuleFields :rule="rule" :user-id="userId" @choose-timing="emit('choose-timing', $event)" />
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { TempUnschedulableStreamTiming } from '@/types'
import TempUnschedRuleFields from './TempUnschedRuleFields.vue'
import {
  hasTempUnschedRangeIssue,
  isTempUnschedRuleComplete,
  splitTempUnschedKeywords,
  tempUnschedScopeLabel,
  tempUnschedStreamTimingLabel,
  tempUnschedSummaryNumber,
  type TempUnschedRuleForm
} from './tempUnschedRuleForm'

const props = defineProps<{
  rule: TempUnschedRuleForm
  index: number
  total: number
  expanded: boolean
  // Set after a failed submit so incomplete rules are highlighted and opened.
  revealed: boolean
  userId?: number | null
}>()

const emit = defineEmits<{
  toggle: []
  move: [direction: number]
  remove: []
  'choose-timing': [value: TempUnschedulableStreamTiming]
}>()

const { t } = useI18n()
const bodyId = useId()

// The action cluster is positioned over the card's top-right corner. Its real size depends on
// the pointer type (44px touch targets or 24px icons), so the headline reads it back instead
// of guessing a padding per breakpoint: text never runs under the buttons and the rows below
// start once the cluster ends.
const actions = ref<HTMLElement | null>(null)
const headline = ref<HTMLElement | null>(null)
const reserve = ref({ right: 8, height: 0 })
let observer: ResizeObserver | undefined
const measureReserve = () => {
  const cluster = actions.value?.getBoundingClientRect()
  const row = headline.value?.getBoundingClientRect()
  if (!cluster || !row || (cluster.width === 0 && row.width === 0)) return
  reserve.value = {
    right: Math.max(8, Math.ceil(row.right - cluster.left + 8)),
    height: Math.max(0, Math.ceil(cluster.bottom - row.top + 2))
  }
}
const headlineStyle = computed(() => ({ paddingRight: `${reserve.value.right}px`, minHeight: `${reserve.value.height}px` }))
onMounted(() => {
  measureReserve()
  if (typeof ResizeObserver === 'undefined') return
  observer = new ResizeObserver(measureReserve)
  if (actions.value) observer.observe(actions.value)
  if (headline.value) observer.observe(headline.value)
})
onBeforeUnmount(() => observer?.disconnect())

const incomplete = computed(() => !isTempUnschedRuleComplete(props.rule))
// Range violations (count 0/1001, window 0) are what the native inputs reject; they stay visible
// instead of being shown with their clamped save values.
const needsAttention = computed(() => incomplete.value || hasTempUnschedRangeIssue(props.rule))
const codeLabel = computed(() => {
  // v-model.number yields '' for an emptied input although the form type says number | null.
  const raw = props.rule.error_code as number | string | null
  const code = Number(raw)
  // An emptied input must read as missing, never as 0.
  return raw != null && raw !== '' && Number.isFinite(code) ? String(Math.trunc(code)) : t('admin.accounts.tempUnschedulable.noErrorCode')
})
const keywordsLabel = computed(() => {
  const keywords = splitTempUnschedKeywords(props.rule.keywords)
  return keywords.length > 0 ? keywords.join(', ') : t('admin.accounts.tempUnschedulable.noKeywords')
})
const triggerLabel = computed(() =>
  t('admin.accounts.tempUnschedulable.summaryTrigger', {
    count: tempUnschedSummaryNumber(props.rule.trigger_count, 1),
    window: tempUnschedSummaryNumber(props.rule.trigger_window_minutes, 1)
  })
)
const cooldownLabel = computed(() =>
  t('admin.accounts.tempUnschedulable.summaryCooldown', { minutes: tempUnschedSummaryNumber(props.rule.duration_minutes, '—') })
)
const scopeLabel = computed(() => tempUnschedScopeLabel(t, props.rule.scope))
const timingLabel = computed(() => {
  const timing = tempUnschedStreamTimingLabel(t, props.rule.stream_timing)
  // Legacy rules show the current backend behaviour but are not rewritten until the operator picks a timing.
  return props.rule.stream_timing_explicit === false
    ? t('admin.accounts.tempUnschedulable.streamTimingLegacy', { timing })
    : timing
})
</script>

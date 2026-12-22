<template>
  <div class="card p-5" data-testid="ticket-ai-review">
    <div class="flex items-center justify-between gap-3">
      <h3 class="flex items-center gap-2 text-sm font-semibold text-gray-900 dark:text-white">
        {{ t('supportTickets.aiReview.title') }}
        <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.supportTicketAIReview" :user-id="authStore.user?.id" />
      </h3>
      <button
        type="button"
        class="btn btn-secondary btn-sm"
        :disabled="busy || review?.status === 'pending'"
        data-testid="ticket-ai-rereview"
        @click="$emit('reReview')"
      >
        {{ review ? t('supportTickets.aiReview.reReview') : t('supportTickets.aiReview.reviewNow') }}
      </button>
    </div>

    <p v-if="!review" class="mt-3 text-sm text-gray-500 dark:text-gray-400">
      {{ t('supportTickets.aiReview.empty') }}
    </p>
    <p v-else-if="review.status === 'pending'" class="mt-3 flex items-center gap-2 text-sm text-gray-500 dark:text-gray-400">
      <Icon name="refresh" size="sm" class="animate-spin" />
      {{ t('supportTickets.aiReview.pending') }}
    </p>
    <div v-else-if="review.status === 'failed'" class="mt-3">
      <p class="text-sm text-red-600 dark:text-red-400">{{ t('supportTickets.aiReview.failed') }}</p>
      <p v-if="review.error" class="mt-1 break-words text-xs text-gray-500 dark:text-gray-400">{{ review.error }}</p>
    </div>
    <div v-else class="mt-3 space-y-3">
      <p class="text-sm leading-relaxed text-gray-800 dark:text-gray-100" data-testid="ticket-ai-summary">{{ review.summary }}</p>

      <div class="space-y-2">
        <div v-for="score in scores" :key="score.key" class="flex items-center gap-2 text-xs">
          <span class="w-14 shrink-0 text-gray-500 dark:text-gray-400">{{ t(`supportTickets.aiReview.scores.${score.key}`) }}</span>
          <div class="h-1.5 flex-1 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700">
            <div class="h-full rounded-full" :class="score.barClass" :style="{ width: `${score.value}%` }"></div>
          </div>
          <span class="w-8 shrink-0 text-right font-medium text-gray-700 dark:text-gray-200">{{ score.value }}</span>
        </div>
      </div>

      <div class="flex flex-wrap items-center gap-1.5 text-xs">
        <span
          v-if="review.injection_risk"
          class="rounded-md px-1.5 py-0.5 ring-1 ring-inset"
          :class="riskClasses[review.injection_risk]"
          data-testid="ticket-ai-risk"
        >
          {{ t('supportTickets.aiReview.risk') }}：{{ t(`supportTickets.aiReview.risks.${review.injection_risk}`) }}
        </span>
        <span v-if="review.suggested_category" class="rounded-md bg-gray-100 px-1.5 py-0.5 text-gray-600 dark:bg-dark-700 dark:text-gray-300">
          {{ t('supportTickets.aiReview.suggestedCategory') }}：{{ review.suggested_category }}
        </span>
        <span v-if="review.suggested_priority" class="rounded-md bg-gray-100 px-1.5 py-0.5 text-gray-600 dark:bg-dark-700 dark:text-gray-300">
          {{ t('supportTickets.aiReview.suggestedPriority') }}：{{ t(`supportTickets.aiReview.priorities.${review.suggested_priority}`) }}
        </span>
      </div>

      <p class="text-xs text-gray-400">
        {{ t('supportTickets.aiReview.meta', { model: review.model || '—', time: formatDateTimeToMinute(review.updated_at) }) }}
      </p>
    </div>
    <p v-if="review" class="mt-3 border-t border-gray-100 pt-2 text-[11px] leading-relaxed text-gray-400 dark:border-dark-700">
      {{ t('supportTickets.aiReview.adminOnlyHint') }}
    </p>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import { formatDateTimeToMinute } from '@/utils/format'
import type { SupportTicketAIReview, SupportTicketAIReviewRisk } from '@/api/supportTickets'

const props = defineProps<{
  review?: SupportTicketAIReview
  busy?: boolean
}>()

defineEmits<{ reReview: [] }>()

const { t } = useI18n()
const authStore = useAuthStore()

const riskClasses: Record<SupportTicketAIReviewRisk, string> = {
  none: 'bg-gray-50 text-gray-600 ring-gray-500/20 dark:bg-dark-700 dark:text-gray-300 dark:ring-white/10',
  low: 'bg-sky-50 text-sky-700 ring-sky-600/20 dark:bg-sky-900/30 dark:text-sky-300 dark:ring-sky-400/20',
  medium: 'bg-amber-50 text-amber-700 ring-amber-600/20 dark:bg-amber-900/30 dark:text-amber-300 dark:ring-amber-400/20',
  high: 'bg-red-50 text-red-700 ring-red-600/20 dark:bg-red-900/30 dark:text-red-300 dark:ring-red-400/20',
}

function urgencyBar(value: number): string {
  if (value >= 70) return 'bg-red-500'
  if (value >= 40) return 'bg-amber-500'
  return 'bg-emerald-500'
}

function qualityBar(value: number): string {
  if (value >= 70) return 'bg-emerald-500'
  if (value >= 40) return 'bg-amber-500'
  return 'bg-red-500'
}

const scores = computed(() => {
  const review = props.review
  if (!review || review.status !== 'success') return []
  const rows: { key: string; value: number; barClass: string }[] = []
  if (review.urgency_score != null) rows.push({ key: 'urgency', value: review.urgency_score, barClass: urgencyBar(review.urgency_score) })
  if (review.authenticity_score != null) rows.push({ key: 'authenticity', value: review.authenticity_score, barClass: qualityBar(review.authenticity_score) })
  if (review.relevance_score != null) rows.push({ key: 'relevance', value: review.relevance_score, barClass: qualityBar(review.relevance_score) })
  return rows
})
</script>

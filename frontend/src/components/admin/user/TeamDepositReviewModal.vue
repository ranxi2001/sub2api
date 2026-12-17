<template>
  <BaseDialog
    :show="true" :title="label('title')" width="wide" :show-close-button="!saving"
    :close-on-escape="!saving" @close="!saving && emit('close')"
  >
    <div class="space-y-4 text-sm">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="min-w-0 break-all font-medium">{{ user.email }} <span class="text-gray-500 dark:text-gray-400">#{{ user.id }}</span></div>
        <button v-if="!action" type="button" class="text-primary-700 dark:text-primary-300 hover:underline" :disabled="loading"
          data-testid="review-refresh" @click="load()">{{ label('refresh') }}</button>
      </div>
      <p v-if="loading" role="status">{{ t('common.loading') }}</p>
      <p v-if="notice" role="status" class="rounded-lg bg-emerald-50 p-3 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-200">{{ notice }}</p>
      <p v-if="error" role="alert" class="text-red-600 dark:text-red-300">{{ error }}</p>
      <template v-if="preview && !action">
        <dl class="grid grid-cols-3 gap-2 rounded-xl bg-slate-50 dark:bg-dark-700 px-3 py-3">
          <div v-for="[key, count] in summary" :key="key">
            <dt class="text-xs text-gray-500 dark:text-gray-400">{{ label(key) }}</dt>
            <dd class="mt-1 text-lg font-semibold tabular-nums">{{ count }}</dd>
          </div>
        </dl>
        <p v-if="preview.funds_pending" role="alert" class="text-amber-800 dark:text-amber-300">{{ label('pending') }}</p>
        <section v-if="preview.candidates.length" class="space-y-2">
          <h4 class="font-semibold">{{ label('candidates') }}</h4>
          <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ label('hint') }}</p>
          <div class="overflow-hidden rounded-lg border border-gray-200 dark:border-dark-600">
            <label class="flex cursor-pointer items-center gap-2 bg-slate-50 dark:bg-dark-700 px-3 py-2 text-xs">
              <input type="checkbox" :checked="allSelected" :indeterminate="!!selected.length && !allSelected"
                :disabled="!canSelect" data-testid="review-all" @change="selectAll" />
              {{ label('all') }}
              <span class="ml-auto font-medium">{{ label('selected', { count: selected.length }) }}</span>
            </label>
            <ul class="max-h-56 divide-y divide-gray-100 overflow-auto dark:divide-dark-700">
              <li v-for="row in preview.candidates" :key="row.id">
                <label class="flex cursor-pointer items-center gap-2 px-3 py-2 hover:bg-slate-50 dark:hover:bg-dark-700">
                  <input v-model="selected" type="checkbox" :value="row.id" :disabled="!canSelect" data-testid="review-item" />
                  <span class="flex min-w-0 flex-1 flex-wrap items-center justify-between gap-x-3 gap-y-1 text-xs">
                    <span class="tabular-nums"><span class="sr-only">{{ label('time') }}</span>{{ formatDateTime(row.created_at) }}</span>
                    <span class="break-all font-mono text-gray-500 dark:text-gray-400"><span class="sr-only">{{ label('record') }}</span>{{ row.id }}</span>
                  </span>
                </label>
              </li>
            </ul>
          </div>
          <p v-if="preview.has_more" class="text-xs text-gray-500 dark:text-gray-400">{{ label('more') }}</p>
        </section>
        <p v-else class="text-gray-500 dark:text-gray-400">{{ label('none') }}</p>
        <p v-if="other > 0 && !preview.has_more" class="text-xs text-gray-500 dark:text-gray-400">{{ label('other', { count: other }) }}</p>
        <details v-if="preview.traces?.length" class="rounded-lg border border-gray-200 dark:border-dark-600 text-xs">
          <summary class="cursor-pointer px-3 py-2 font-medium">{{ label('traceSummary', { count: preview.traces.length }) }}</summary>
          <ul class="max-h-48 divide-y divide-gray-100 overflow-auto dark:divide-dark-700">
            <li v-for="trace in preview.traces" :key="trace.id" class="space-y-1 break-all px-3 py-2">
              <p>{{ formatDateTime(trace.created_at) }} · {{ label('origin', { key: trace.api_key_id ?? '—', turn: trace.turn ?? '—' }) }}</p>
              <p class="text-gray-500 dark:text-gray-400">{{ label('record') }} <code>{{ trace.id }}</code></p>
              <p v-if="trace.client_request_id" class="text-gray-500 dark:text-gray-400">{{ label('client') }} <code>{{ trace.client_request_id }}</code></p>
            </li>
          </ul>
        </details>
        <section v-if="preview.history.length" class="space-y-2 border-t border-gray-200 dark:border-dark-600 pt-3">
          <h4 class="font-medium">{{ label('history') }}</h4>
          <article v-for="entry in preview.history" :key="entry.batch_id" class="rounded-lg bg-slate-50 dark:bg-dark-700 px-3 py-2 text-xs">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <span class="font-medium">{{ label('reviewed', { actor: entry.reviewed_by, count: entry.count }) }}</span>
              <button v-if="!entry.revoked_at" type="button" class="text-primary-700 dark:text-primary-300 hover:underline" data-testid="review-undo" @click="start(entry)">
                {{ label('undo') }}
              </button>
            </div>
            <p class="mt-1 break-all text-gray-500 dark:text-gray-400">{{ formatDateTime(entry.reviewed_at) }} · {{ label('batch', { batch: entry.batch_id.slice(0, 8) }) }}</p>
            <p class="mt-1 break-words">{{ entry.reason }}</p>
            <p v-if="entry.revoked_at" class="mt-1 break-words text-gray-500 dark:text-gray-400">
              {{ label('revoked', { actor: entry.revoked_by ?? '' }) }} · {{ formatDateTime(entry.revoked_at) }} · {{ entry.revoke_reason }}
            </p>
          </article>
        </section>
      </template>
      <form v-if="preview && action" id="team-hold-review" class="space-y-4" @submit.prevent="submit">
        <div class="space-y-1 rounded-lg bg-amber-50 p-3 text-amber-900 dark:bg-amber-950/50 dark:text-amber-200">
          <h4 class="font-semibold">{{ label(undo ? 'revokeAction' : 'action', { count: undo?.count ?? selected.length }) }}</h4>
          <p v-if="undo" class="break-words text-xs">{{ label('batch', { batch: undo.batch_id.slice(0, 8) }) }} · {{ undo.reason }}</p>
          <p>{{ label('scope') }}</p>
          <p v-if="!undo" class="text-xs">{{ label('noChange') }}</p>
        </div>
        <label class="block">
          {{ label('reason') }}
          <textarea v-model="reason" rows="2" maxlength="240" required class="input mt-1 w-full" :disabled="saving" :placeholder="label('reasonHint')" />
        </label>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ label('password') }}</p>
        <KeyFactorVerification ref="verification" :disabled="saving" :factors="factors" />
        <label class="flex cursor-pointer items-start gap-2">
          <input v-model="confirmed" type="checkbox" class="mt-1 shrink-0" required :disabled="saving" data-testid="review-confirm" />
          {{ label(undo ? 'undoAck' : 'ack') }}
        </label>
      </form>
    </div>
    <template #footer>
      <div class="flex w-full flex-wrap justify-end gap-2">
        <button type="button" :disabled="saving" class="btn btn-secondary" @click="action ? reset() : emit('close')">
          {{ action ? label('back') : t('common.close') }}
        </button>
        <button v-if="!action && preview?.candidates.length" type="button" class="btn btn-primary"
          :disabled="!canSelect || !selected.length" data-testid="review-continue" @click="start()">{{ label('continue') }}</button>
        <button v-if="action" type="submit" form="team-hold-review" class="btn btn-primary" data-testid="review-submit"
          :disabled="saving || !confirmed || !reason.trim()">{{ saving ? t('common.loading') : label(undo ? 'undo' : 'approve') }}</button>
      </div>
    </template>
  </BaseDialog>
  <TotpStepUpDialog :controller="stepUp" />
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import KeyFactorVerification from '@/components/teams/KeyFactorVerification.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { isStepUpBlocked, isStepUpCancelled, useStepUp } from '@/composables/useStepUp'
import { changeTransferReview, getTransferReview, type TransferDecision, type TransferReview, type TransferReviewChange } from '@/api/admin/teamDepositReview'
import type { AdminUser } from '@/types'
import { formatDateTime } from '@/utils/format'
import { extractTeamErrorMessage } from '@/utils/teamFormat'

const props = defineProps<{ user: Pick<AdminUser, 'id' | 'email'> }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const label = (key: string, args: Record<string, number | string> = {}) => t(`teams.billing.holdReview.${key}`, args)
const stepUp = useStepUp()
const preview = ref<TransferReview | null>(null)
const loading = ref(false)
const saving = ref(false)
const notice = ref('')
const error = ref('')
const selected = ref<string[]>([])
const action = ref<'approve' | 'revoke' | null>(null)
const undo = ref<TransferDecision | null>(null)
const reason = ref('')
const confirmed = ref(false)
const verification = ref<InstanceType<typeof KeyFactorVerification> | null>(null)
const factors = ref({ required: true, available_methods: ['password'], totp_enabled: false })
let controller: AbortController | undefined

const summary = computed<[string, number][]>(() => [
  ['review', preview.value?.review_requests ?? 0],
  ['legacy', preview.value?.legacy_review_requests ?? 0],
  ['waiting', preview.value?.waiting_requests ?? 0],
])
const other = computed(() => preview.value ? preview.value.review_requests - preview.value.candidates.length : 0)
const canSelect = computed(() => !!preview.value?.snapshot && !preview.value.funds_pending && !loading.value && !saving.value)
const allSelected = computed(() => !!selected.value.length && selected.value.length === preview.value?.candidates.length)

function selectAll() {
  selected.value = canSelect.value && !allSelected.value ? preview.value!.candidates.map(row => row.id) : []
}

function reset() {
  verification.value?.reset()
  confirmed.value = false
  reason.value = ''
  undo.value = null
  action.value = null
  error.value = ''
  notice.value = ''
}

async function load(message = '', stale = false) {
  controller?.abort()
  const request = new AbortController()
  controller = request
  reset()
  selected.value = []
  preview.value = null
  loading.value = true
  const id = props.user.id
  try {
    const data = await getTransferReview(id, request.signal)
    if (request.signal.aborted) return
    if (data.user_id !== id) throw new Error('Unexpected review subject')
    preview.value = data
    notice.value = message
    if (stale) error.value = label('stale')
  } catch {
    if (!request.signal.aborted) error.value = label(message ? 'savedFailedRefresh' : 'failed')
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}

function start(entry?: TransferDecision) {
  if (!entry && (!canSelect.value || !selected.value.length)) return
  reset()
  undo.value = entry ?? null
  action.value = entry ? 'revoke' : 'approve'
}

async function submit() {
  const p = preview.value
  if (!p || p.user_id !== props.user.id || !action.value || saving.value || !reason.value.trim() || !confirmed.value) return
  if (!undo.value && (!canSelect.value || !selected.value.length)) return
  const proof = verification.value?.buildVerification()
  if (!proof) return
  const fields = { reason: reason.value.trim(), confirmed: true, verification: proof }
  const payload: TransferReviewChange = undo.value
    ? { ...fields, action: 'revoke', batch_id: undo.value.batch_id }
    : { ...fields, action: 'approve', lease_ids: [...selected.value], snapshot: p.snapshot }
  error.value = ''
  saving.value = true
  let awaitingCode = false
  try {
    const decision = await stepUp.run(async () => {
      if (p !== preview.value || p.user_id !== props.user.id) throw new Error('Review closed')
      return changeTransferReview(p.user_id, payload)
    })
    if (p === preview.value) {
      await load(label(payload.action === 'revoke' ? 'undone' : 'done', { count: decision.count }))
    }
  } catch (e) {
    if (p !== preview.value || isStepUpCancelled(e)) return
    const problem = e as { reason?: string; status?: number }
    if (problem.status === 409) {
      await load('', true)
    } else if (isStepUpBlocked(e)) {
      error.value = t('stepUp.notEnabled')
    } else if (problem.status === 403 && problem.reason === 'TEAM_TOTP_REQUIRED') {
      awaitingCode = true
      factors.value.totp_enabled = true
      error.value = label('codeRequired')
    } else if (problem.status === 403 || problem.status === 400 || problem.status === 429) {
      error.value = extractTeamErrorMessage(e, label('saveFailed'))
    } else {
      // A missing response can be a committed decision. Require a fresh read.
      reset()
      preview.value = null
      error.value = label('saveFailed')
    }
  } finally {
    if (!awaitingCode) verification.value?.reset()
    saving.value = false
  }
}

watch(() => props.user.id, () => { stepUp.onCancel(); void load() }, { immediate: true })
onBeforeUnmount(() => {
  controller?.abort()
  stepUp.onCancel()
  preview.value = null
  reset()
})
</script>

<template>
  <BaseDialog show :title="e(existing ? 'editTitle' : 'newTitle')" width="full" :close-on-escape="false" @close="close">
    <div class="grid gap-6 text-sm lg:grid-cols-2 lg:gap-8">
      <form id="custom-api-form" ref="form" class="min-w-0 space-y-6" novalidate @submit.prevent="save">
        <div v-if="!existing" class="flex flex-wrap items-center gap-1.5" data-testid="api-examples">
          <span class="text-gray-500 dark:text-dark-300">{{ e('startFrom') }}</span>
          <button v-for="(_, example) in apiExamples" :key="example" type="button" class="chip" :data-testid="'example-' + example" @click="useExample(example)">{{ e('examples.' + example) }}</button>
        </div>

        <section class="space-y-3">
          <h3 class="heading">{{ e('basics') }}</h3>
          <div class="grid gap-3 sm:grid-cols-2">
            <label>
              {{ e('name') }}
              <input v-model="draft.name" maxlength="40" class="input mt-1 w-full" :class="wrong('name')" :placeholder="e('namePlaceholder')" data-testid="api-name" @input="nameChanged" />
            </label>
            <label>
              {{ e('id') }}
              <input v-model.trim="draft.id" maxlength="40" class="input mt-1 w-full font-mono" :class="wrong('id')" :readonly="!!existing" spellcheck="false" placeholder="seedance" data-testid="api-id" @input="ownId = true" />
            </label>
          </div>
          <p class="hint">{{ e('customerAddress') }} <code class="break-all text-gray-700 dark:text-dark-100" data-testid="api-address">{{ root }}/apis/{{ draft.id || '…' }}</code></p>
          <div class="grid gap-3 sm:grid-cols-3">
            <label :class="{ 'sm:col-span-3': draft.auth.in === 'bearer' || draft.auth.in === 'none' }">
              {{ e('auth') }}
              <select v-model="draft.auth.in" class="input mt-1 w-full" data-testid="api-auth">
                <option v-for="way in (['bearer', 'header', 'query', 'none'] as const)" :key="way" :value="way">{{ e('authWays.' + way) }}</option>
              </select>
            </label>
            <label v-if="draft.auth.in === 'header' || draft.auth.in === 'query'" :class="{ 'sm:col-span-2': draft.auth.in === 'query' }">
              {{ e(draft.auth.in === 'header' ? 'headerName' : 'queryName') }}
              <input v-model.trim="draft.auth.name" class="input mt-1 w-full font-mono" :class="wrong('auth_name')" :placeholder="draft.auth.in === 'header' ? 'x-api-key' : 'key'" data-testid="api-auth-name" />
            </label>
            <label v-if="draft.auth.in === 'header'">
              {{ e('authPrefix') }}
              <input v-model.trim="draft.auth.prefix" class="input mt-1 w-full font-mono" :placeholder="e('optional')" />
            </label>
          </div>
          <details :open="draft.headers.length > 0 || !!draft.note">
            <summary class="summary">{{ e('moreBasics') }}</summary>
            <div class="mt-2 space-y-2">
              <div v-for="(header, index) in draft.headers" :key="header.key" class="flex gap-2">
                <input v-model.trim="header.name" class="input min-w-0 flex-1 font-mono text-xs" :class="wrong('headers')" :placeholder="e('headerName')" :aria-label="e('headerName')" />
                <input v-model.trim="header.value" class="input min-w-0 flex-1 font-mono text-xs" :class="wrong('headers')" :placeholder="e('headerValue')" :aria-label="e('headerValue')" />
                <button type="button" class="remove" :aria-label="t('common.delete')" @click="draft.headers.splice(index, 1)"><Icon name="x" size="sm" aria-hidden="true" /></button>
              </div>
              <button type="button" class="link" @click="draft.headers.push(draftHeader())">+ {{ e('addHeader') }}</button>
              <label class="block">
                {{ e('note') }}
                <textarea v-model="draft.note" rows="2" maxlength="600" class="input mt-1 w-full" />
              </label>
            </div>
          </details>
        </section>

        <section class="space-y-3">
          <h3 class="heading">{{ e('calls') }}</h3>
          <div>
            <span id="submit-label">{{ e('submit') }}</span>
            <div class="mt-1 flex gap-2">
              <select v-model="draft.submit.method" class="input !w-28 shrink-0" :aria-label="e('method')"><option v-for="method in submitMethods" :key="method">{{ method }}</option></select>
              <input v-model.trim="draft.submit.path" class="input min-w-0 flex-1 font-mono text-xs" :class="wrong('submit')" aria-labelledby="submit-label" placeholder="/v1/videos" spellcheck="false" data-testid="api-submit" @change="tidyPath(draft.submit)" />
            </div>
            <p class="hint mt-1">{{ e('submitHint') }}</p>
          </div>
          <div class="grid gap-3 sm:grid-cols-2">
            <FieldPath v-bind="fieldProps('model_param')" v-model="draft.model_param" placeholder="model" :hint="e('modelHint')" />
            <label class="min-w-0">
              {{ e('model') }}
              <input v-model.trim="draft.model" class="input mt-1 w-full font-mono text-xs" :placeholder="e('optional')" spellcheck="false" data-testid="api-model" />
              <span class="hint mt-1 block">{{ e('modelDefaultHint') }}</span>
            </label>
          </div>
          <fieldset>
            <legend class="mb-1">{{ e('answerKind') }}</legend>
            <div class="grid gap-2 sm:grid-cols-2">
              <label v-for="kind in [true, false]" :key="String(kind)" class="choice" :class="{ selected: draft.async === kind }">
                <input v-model="draft.async" type="radio" :value="kind" :data-testid="kind ? 'api-async' : 'api-direct'" />
                <span>{{ e(kind ? 'async' : 'direct') }}<span class="hint block">{{ e(kind ? 'asyncHint' : 'directHint') }}</span></span>
              </label>
            </div>
          </fieldset>
          <template v-if="draft.async">
            <div>
              <span id="query-label">{{ e('query') }}</span>
              <div class="mt-1 flex gap-2">
                <select v-model="draft.query.method" class="input !w-28 shrink-0" :aria-label="e('method')"><option v-for="method in methods" :key="method">{{ method }}</option></select>
                <input v-model.trim="draft.query.path" class="input min-w-0 flex-1 font-mono text-xs" :class="wrong('query')" aria-labelledby="query-label" placeholder="/v1/videos/{task_id}" spellcheck="false" data-testid="api-query" @change="tidyPath(draft.query)" />
              </div>
              <p class="hint mt-1">{{ t('customUpstream.editor.queryHint', { task: '{task_id}' }) }}</p>
              <textarea v-if="hasBody(draft.query)" v-model="draft.query.body" rows="2" class="input mt-2 w-full font-mono text-xs" :class="wrong('query_body')" :aria-label="e('queryBody')" :placeholder="taskBody" spellcheck="false" data-testid="api-query-body" />
            </div>
            <details :open="draft.others.length > 0">
              <summary class="summary">{{ e('others') }}</summary>
              <div class="mt-2 space-y-2">
                <p class="hint">{{ e('othersHint') }}</p>
                <div v-for="(call, index) in draft.others" :key="call.key" class="flex gap-2">
                  <select v-model="call.method" class="input !w-28 shrink-0" :aria-label="e('method')"><option v-for="method in methods" :key="method">{{ method }}</option></select>
                  <input v-model.trim="call.path" class="input min-w-0 flex-1 font-mono text-xs" :class="wrong('others')" placeholder="/v1/videos/{task_id}/cancel" :aria-label="e('others')" spellcheck="false" @change="tidyPath(call)" />
                  <button type="button" class="remove" :aria-label="t('common.delete')" @click="draft.others.splice(index, 1)"><Icon name="x" size="sm" aria-hidden="true" /></button>
                </div>
                <button type="button" class="link" @click="draft.others.push(draftCall('DELETE'))">+ {{ e('addOther') }}</button>
              </div>
            </details>
          </template>
        </section>

        <section class="space-y-3">
          <h3 class="heading">{{ e('response') }}</h3>
          <p class="hint">{{ e('responseHint') }}</p>
          <div class="grid gap-3 sm:grid-cols-2">
            <FieldPath v-if="draft.async" v-bind="fieldProps('task_id')" v-model="draft.response.task_id" placeholder="id" />
            <FieldPath v-bind="fieldProps('result')" v-model="draft.response.result" placeholder="data.video_url" />
            <FieldPath v-bind="fieldProps('status')" v-model="draft.response.status" placeholder="status" :hint="draft.async ? undefined : e('directStatusHint')" />
            <FieldPath v-bind="fieldProps('error')" v-model="draft.response.error" placeholder="error.message" />
          </div>
          <div v-if="draft.response.status" class="grid gap-3 sm:grid-cols-2">
            <label>
              {{ e('succeeded') }}
              <input v-model="draft.response.succeeded" class="input mt-1 w-full font-mono text-xs" :class="wrong('succeeded')" placeholder="succeeded, success" data-testid="api-succeeded" />
            </label>
            <label>
              {{ e('failed') }}
              <input v-model="draft.response.failed" class="input mt-1 w-full font-mono text-xs" :class="wrong('failed')" placeholder="failed, cancelled" data-testid="api-failed" />
            </label>
            <p class="hint sm:col-span-2">{{ e(draft.async ? 'statusHint' : 'directOtherHint') }}</p>
          </div>
        </section>

        <TaskPricesEditor v-model="draft.task_prices" :user-id="auth.user?.id" :problem="taskPriceProblem" @sample="trial?.show('request')" />

        <section class="space-y-3">
          <h3 class="heading">{{ e('usage') }}</h3>
          <div class="grid gap-2 sm:grid-cols-3" role="radiogroup" :aria-label="e('usage')">
            <label v-for="kind in (['units', 'request', 'tokens'] as const)" :key="kind" class="choice" :class="{ selected: draft.usage.kind === kind }">
              <input v-model="draft.usage.kind" type="radio" :value="kind" :data-testid="'usage-' + kind" />
              <span>{{ e('usageKinds.' + kind) }}</span>
            </label>
          </div>
          <template v-if="draft.usage.kind === 'units'">
            <div class="grid gap-3 sm:grid-cols-2">
              <label>
                {{ e('unit') }}
                <select v-model="draft.usage.unit" class="input mt-1 w-full" data-testid="api-unit"><option v-for="unit in units" :key="unit" :value="unit">{{ t('customUpstream.units.' + unit) }}</option></select>
              </label>
              <label>
                {{ e('defaultQuantity') }}
                <input v-model="draft.usage.default" type="number" min="0" step="any" class="input mt-1 w-full" :class="wrong('default')" :placeholder="e('optional')" data-testid="api-default" />
              </label>
            </div>
            <div v-for="side in quantitySides" :key="side.path" class="grid grid-cols-[minmax(0,1fr)_6rem] gap-3">
              <FieldPath v-bind="fieldProps(side.path)" v-model="draft.usage[side.path]" :placeholder="side.example" :hint="side.path === 'request_path' ? e('requestQuantityHint') : undefined" />
              <label>
                {{ e('divide') }}
                <input v-model="draft.usage[side.divide]" type="number" min="0" step="any" class="input mt-1 w-full" :class="wrong(side.divide)" :disabled="!draft.usage[side.path]" placeholder="1" :data-testid="'api-' + side.divide" />
              </label>
            </div>
            <p class="hint">{{ e('divideHint') }}</p>
          </template>
          <div v-else-if="draft.usage.kind === 'tokens'" class="grid gap-3 sm:grid-cols-2">
            <FieldPath v-bind="fieldProps('output_path')" v-model="draft.usage.output_path" placeholder="usage.completion_tokens" />
            <FieldPath v-bind="fieldProps('input_path')" v-model="draft.usage.input_path" placeholder="usage.prompt_tokens" />
            <FieldPath v-bind="fieldProps('cached_path')" v-model="draft.usage.cached_path" placeholder="usage.cached_tokens" :hint="e('cachedHint')" />
          </div>
          <p class="hint">{{ e('priceHint') }}</p>
          <div>
            <span class="flex items-center gap-2">{{ e('usageProfiles') }} <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.customUsageProfiles" :user-id="auth.user?.id" /></span>
            <CustomUsageProfiles v-model="draft.usage_profiles" class="mt-2" />
          </div>
        </section>
      </form>

      <CustomApiTrial
        ref="trial" v-model:samples="samples" :draft="draft" :uses="uses" :picking="picking" class="min-w-0 lg:sticky lg:top-0 lg:max-h-[calc(90vh-11rem)] lg:overflow-y-auto lg:pr-1"
        @pick="fill" @guess="guess" @classify="classify"
      />
    </div>
    <template #footer>
      <p v-if="problem || error" role="alert" class="mr-auto min-w-0 text-sm text-red-600 dark:text-red-300" data-testid="api-problem">{{ problem ? t((taskPriceProblem ? 'taskPrices.problems.' : 'customUpstream.problems.') + problem.code) : error }}</p>
      <button type="button" class="btn btn-secondary" :disabled="busy" @click="close">{{ t('common.cancel') }}</button>
      <button type="submit" form="custom-api-form" class="btn btn-primary" :disabled="busy" data-testid="api-save">{{ t(busy ? 'common.saving' : 'common.save') }}</button>
    </template>
  </BaseDialog>
  <ConfirmDialog :show="leaving" :title="e('discardTitle')" :message="e('discardText')" :confirm-text="e('discard')" :cancel-text="e('keepEditing')" danger @confirm="emit('close')" @cancel="leaving = false" />
</template>

<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { CustomApi } from '@/api/admin/customUpstream'
import BaseDialog from '@/components/common/BaseDialog.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import CustomApiTrial from './CustomApiTrial.vue'
import TaskPricesEditor from './TaskPricesEditor.vue'
import CustomUsageProfiles from './CustomUsageProfiles.vue'
import FieldPath from './FieldPath.vue'
import type { FieldUse } from './SampleBox.vue'
import { apiExamples, type ApiExample, type ApiExampleName } from './customApiExamples'
import {
  addToList, ApiProblem, draftCall, draftHeader, fromApiDraft, methods, pathOnly, removeFromList, submitMethods, suggestId, toApiDraft, units,
  type DraftCall, type PathField, type SampleName
} from './customApiDraft'
import { guessFields, parseJson, readPath, shownValue, type GuessedFields } from './jsonFields'
import { TaskPriceDraftProblem } from './taskPriceDraft'

const props = defineProps<{
  /** The interface to edit. Without it a new one starts. */
  existing?: CustomApi
  /** A new interface that starts as a copy. */
  copy?: CustomApi
  taken: string[]
  root: string
  busy: boolean
  error: string
}>()
const emit = defineEmits<{ save: [api: CustomApi]; close: [] }>()
const { t } = useI18n()
const auth = useAuthStore()
const e = (key: string) => t('customUpstream.editor.' + key)

const start = toApiDraft(props.existing ?? props.copy)
if (props.copy) Object.assign(start, { id: suggestId(props.copy.id, props.taken), name: '' })
const draft = reactive(start)
const samples = reactive<Record<SampleName, string>>({ request: '', submitted: '', queried: '' })
const taskBody = '{"task_id": "{task_id}"}'
const hasBody = (call: DraftCall) => !['GET', 'DELETE'].includes(call.method)
const tidyPath = (call: DraftCall) => { call.path = pathOnly(call.path) }

const ownId = ref(!!props.existing || !!props.copy)
function nameChanged() {
  if (!ownId.value) draft.id = draft.name.trim() ? suggestId(draft.name, props.taken) : ''
}
function useExample(name: ApiExampleName) {
  const { api, samples: answers }: ApiExample = apiExamples[name]
  Object.assign(draft, toApiDraft(api), { name: draft.name || api.name || '', disabled: false, task_prices: draft.task_prices })
  draft.id = api.id ? suggestId(api.id, props.taken) : ''
  ownId.value = !!api.id && !draft.name
  if (!api.id) nameChanged()
  const text = (value: unknown) => value === undefined ? '' : JSON.stringify(value, null, 2)
  Object.assign(samples, { request: text(answers.request), submitted: text(answers.submitted), queried: text(answers.queried) })
  problem.value = null
}

const groups: Record<PathField, 'response' | 'usage' | 'draft'> = {
  model_param: 'draft', task_id: 'response', status: 'response', result: 'response', error: 'response',
  response_path: 'usage', request_path: 'usage', input_path: 'usage', cached_path: 'usage', output_path: 'usage'
}
const holder = (field: PathField) => (groups[field] === 'draft' ? draft : draft[groups[field] as 'response']) as unknown as Record<PathField, string>
const final = computed<SampleName>(() => draft.async ? 'queried' : 'submitted')
const sampleOf = (field: PathField): SampleName =>
  field === 'model_param' || field === 'request_path' ? 'request' : field === 'task_id' ? 'submitted' : final.value
const parsed = computed(() => ({ request: parseJson(samples.request), submitted: parseJson(samples.submitted), queried: parseJson(samples.queried) }))

const quantitySides = [
  { path: 'response_path', divide: 'divide', example: 'data.duration' }, { path: 'request_path', divide: 'request_divide', example: 'duration' }
] as const
const usageFields = computed<PathField[]>(() =>
  draft.usage.kind === 'units' ? ['response_path', 'request_path'] : draft.usage.kind === 'tokens' ? ['output_path', 'input_path', 'cached_path'] : [])
const uses = computed(() => {
  const out: Record<SampleName, FieldUse[]> = { request: [], submitted: [], queried: [] }
  const fields: PathField[] = ['model_param', ...(draft.async ? ['task_id' as const] : []), 'status', 'result', 'error', ...usageFields.value]
  for (const field of fields) {
    out[sampleOf(field)].push({ field, label: e('fields.' + field), path: holder(field)[field], counts: field === 'response_path' || field === 'request_path' })
  }
  return out
})
function fieldProps(field: PathField) {
  const path = holder(field)[field]
  const sample = parsed.value[sampleOf(field)]
  const value = path && sample ? shownValue(readPath(sample.value, path)) : ''
  return { field, label: e('fields.' + field), value, missing: !!path && !!sample && !value, picking: picking.value === field, wrong: problem.value?.field === field, onPick: startPicking, onInput: stopPicking }
}

const picking = ref<PathField>()
const stopPicking = () => { picking.value = undefined }
const trial = ref<InstanceType<typeof CustomApiTrial>>()
function startPicking(field: PathField) {
  picking.value = picking.value === field ? undefined : field
  if (picking.value) trial.value?.show(sampleOf(field))
}
function fill(field: PathField, path: string) {
  holder(field)[field] = path
  picking.value = undefined
}

// Usual names are filled in at once. The administrator sees what they read.
function guess(name: SampleName) {
  const sample = parsed.value[name]
  if (!sample) return
  const wanted: Partial<Record<keyof GuessedFields, PathField>> = name === 'request'
    ? { ...(draft.usage.kind === 'units' ? { units: 'request_path' } : {}) }
    : {
        ...(name === 'submitted' && draft.async ? { task_id: 'task_id' } : {}),
        ...(name === final.value ? {
          ...(draft.async ? { status: 'status' } : {}), result: 'result', error: 'error',
          ...(draft.usage.kind === 'units' ? { units: 'response_path' } : draft.usage.kind === 'tokens' ? { input: 'input_path', output: 'output_path', cached: 'cached_path' } : {})
        } : {})
      }
  const found = guessFields(sample.value, Object.keys(wanted) as (keyof GuessedFields)[])
  for (const [use, field] of Object.entries(wanted) as [keyof GuessedFields, PathField][]) {
    if (found[use] && !holder(field)[field]) holder(field)[field] = found[use]
  }
}
function classify(value: string, state: 'succeeded' | 'failed') {
  const other = state === 'failed' ? 'succeeded' : 'failed'
  draft.response[state] = addToList(draft.response[state], value)
  draft.response[other] = removeFromList(draft.response[other], value)
}

const form = ref<HTMLFormElement>()
const problem = ref<ApiProblem | TaskPriceDraftProblem | null>(null)
const taskPriceProblem = computed(() => problem.value instanceof TaskPriceDraftProblem ? problem.value : undefined)
const wrong = (field: string) => problem.value?.field === field ? '!border-red-400' : ''
watch(draft, () => { problem.value = null })
async function save() {
  if (props.busy) return
  try {
    const api = fromApiDraft(draft)
    if (!props.existing && props.taken.includes(api.id)) throw new ApiProblem('basics', 'id', 'id_taken')
    emit('save', api)
  } catch (error) {
    if (!(error instanceof ApiProblem || error instanceof TaskPriceDraftProblem)) throw error
    problem.value = error
    if (error instanceof TaskPriceDraftProblem) return
    await nextTick()
    const input = form.value?.querySelector<HTMLElement>('.\\!border-red-400')
    input?.closest('details')?.setAttribute('open', '')
    input?.focus()
  }
}

const initial = JSON.stringify(draft)
const leaving = ref(false)
function close() {
  if (props.busy) return
  if (JSON.stringify(draft) === initial) emit('close')
  else leaving.value = true
}
</script>

<style scoped>
.heading { @apply font-semibold; }
.hint { @apply text-xs leading-5 text-gray-500 dark:text-dark-300; }
.link { @apply text-xs font-medium text-primary-700 hover:underline dark:text-primary-300; }
.summary { @apply cursor-pointer text-xs text-gray-600 dark:text-dark-200; }
.chip { @apply rounded-lg border border-gray-200 px-2.5 py-1.5 text-xs transition hover:border-primary-400 hover:text-primary-700 dark:border-dark-600 dark:hover:text-primary-200; }
.choice { @apply flex cursor-pointer items-start gap-2 rounded-xl border border-gray-200 px-3 py-2.5 transition hover:border-primary-300 dark:border-dark-600; }
.choice.selected { @apply border-primary-500 bg-primary-50/60 dark:bg-primary-500/10; }
.choice input { @apply mt-1; }
.remove { @apply flex h-10 w-8 shrink-0 items-center justify-center rounded-lg text-gray-400 hover:bg-gray-100 hover:text-red-600 dark:hover:bg-dark-700; }
</style>

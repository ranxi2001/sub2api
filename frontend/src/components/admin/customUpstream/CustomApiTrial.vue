<template>
  <div class="space-y-3 text-sm" data-testid="api-trial">
    <div>
      <h3 class="font-semibold">{{ e('title') }}</h3>
      <p class="mt-1 text-xs leading-5 text-gray-500 dark:text-dark-300">{{ e('hint') }}</p>
    </div>
    <SampleBox
      v-model="samples.request" name="request" :title="e('request')" :placeholder="requestPlaceholder" :uses="uses.request" :picking="picking"
      @pick="(field, path) => emit('pick', field, path)" @changed="emit('guess', 'request')"
    />
    <div class="space-y-2 rounded-xl bg-gray-50 p-3 dark:bg-dark-900/50">
      <div class="flex flex-wrap items-center gap-2">
        <AccountSearch v-if="!account" class="min-w-48 flex-1" :placeholder="e('account')" platform="openai" type="apikey" @choose="found => account = found" />
        <span v-else class="flex min-w-0 flex-1 items-center gap-1.5">
          <span class="truncate" data-testid="trial-account">{{ account.name }}</span>
          <button type="button" class="link" @click="account = undefined">{{ e('changeAccount') }}</button>
        </span>
        <button type="button" class="btn btn-secondary btn-sm" :disabled="!account || !!sending" data-testid="trial-send" @click="send(false)">{{ e(sending === 'submitted' ? 'sending' : 'send') }}</button>
      </div>
      <label v-if="needsPath" class="block text-xs">
        {{ e('path') }}
        <input v-model.trim="path" class="input mt-1 w-full font-mono text-xs" :placeholder="draft.submit.path" spellcheck="false" data-testid="trial-path" />
      </label>
      <p class="text-xs text-amber-700 dark:text-amber-300">{{ e('charges') }}</p>
      <p v-if="failure" role="alert" class="text-xs text-red-600 dark:text-red-300" data-testid="trial-failure">{{ failure }}</p>
    </div>
    <SampleBox
      v-model="samples.submitted" name="submitted" :title="e(draft.async ? 'submitted' : 'answer')" :placeholder="e('paste')" :uses="uses.submitted" :picking="picking"
      @pick="(field, path) => emit('pick', field, path)" @changed="emit('guess', 'submitted')"
    ><template #actions><span v-if="statuses.submitted" class="code">HTTP {{ statuses.submitted }}</span></template></SampleBox>
    <SampleBox
      v-if="draft.async" v-model="samples.queried" name="queried" :title="e('queried')" :placeholder="e('paste')" :uses="uses.queried" :picking="picking"
      @pick="(field, path) => emit('pick', field, path)" @changed="emit('guess', 'queried')"
    >
      <template #actions>
        <span v-if="statuses.queried" class="code">HTTP {{ statuses.queried }}</span>
        <button v-if="waiting" type="button" class="link" data-testid="trial-stop" @click="stop">{{ e('stop') }}</button>
        <template v-else-if="account && taskId">
          <button type="button" class="link" :disabled="!!sending" data-testid="trial-query" @click="send(true)">{{ e(sending === 'queried' ? 'sending' : 'queryOnce') }}</button>
          <button type="button" class="link" :disabled="!!sending" data-testid="trial-wait" @click="wait">{{ e('queryUntilDone') }}</button>
        </template>
      </template>
    </SampleBox>

    <section class="rounded-xl border border-gray-200 p-3 dark:border-dark-700" data-testid="trial-reading" aria-live="polite">
      <h4 class="font-medium">{{ e('reading') }}</h4>
      <p v-if="!rows.length" class="mt-1 text-xs text-gray-500 dark:text-dark-300">{{ e('nothingYet') }}</p>
      <dl v-else class="mt-2 grid grid-cols-[5.5rem_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-xs">
        <template v-for="row in rows" :key="row.name">
          <dt class="text-gray-500 dark:text-dark-300">{{ row.label }}</dt>
          <dd class="min-w-0 break-words" :class="row.tone" :data-testid="'reading-' + row.name">
            {{ row.text }}
            <span v-if="row.name === 'status' && unclear" class="ml-1 inline-flex gap-1.5">
              <button type="button" class="link" data-testid="classify-succeeded" @click="emit('classify', reading!.status!, 'succeeded')">{{ e('asSucceeded') }}</button>
              <button type="button" class="link" data-testid="classify-failed" @click="emit('classify', reading!.status!, 'failed')">{{ e('asFailed') }}</button>
            </span>
            <RouterLink v-if="row.name === 'price' && reading?.price == null" to="/admin/price-catalog" target="_blank" class="link ml-1">{{ e('setPrice') }}</RouterLink>
          </dd>
        </template>
      </dl>
      <TaskPriceResult v-if="reading?.state !== 'failed' && reading?.meter.task_price" :result="reading.meter.task_price" :price="reading.price" :currency="reading.currency" :estimate-retained="reading.meter.estimate_retained" />
      <p v-if="readError" class="mt-2 text-xs text-red-600 dark:text-red-300">{{ readError }}</p>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { customUpstreamAPI as api, type CustomApi, type CustomApiReading } from '@/api/admin/customUpstream'
import AccountSearch, { type FoundAccount } from './AccountSearch.vue'
import SampleBox, { type FieldUse } from './SampleBox.vue'
import TaskPriceResult from './TaskPriceResult.vue'
import { ApiProblem, fromApiDraft, pathParts, splitList, type ApiDraft, type PathField, type SampleName } from './customApiDraft'
import { parseJson, readPath, shownValue } from './jsonFields'
import { meterText, moneyText, upstreamErrorText } from './customApiText'
import { TaskPriceDraftProblem } from './taskPriceDraft'

const samples = defineModel<Record<SampleName, string>>('samples', { required: true })
const props = defineProps<{ draft: ApiDraft; uses: Record<SampleName, FieldUse[]>; picking?: PathField }>()
const emit = defineEmits<{
  pick: [field: PathField, path: string]
  guess: [name: SampleName]
  classify: [value: string, state: 'succeeded' | 'failed']
}>()
const { t, locale } = useI18n()
const e = (key: string) => t('customUpstream.trial.' + key)
const requestPlaceholder = '{\n  "model": "…",\n  "prompt": "…"\n}'

const account = ref<FoundAccount>()
const path = ref('')
const needsPath = computed(() => pathParts(props.draft.submit.path).length > 0)
const statuses = reactive<Partial<Record<SampleName, number>>>({})
const failure = ref('')
const sending = ref<'submitted' | 'queried'>()
const waiting = ref(false)
const parts = ref<Record<string, string>>()
const taskId = computed(() => {
  const sample = parseJson(samples.value.submitted)
  return sample ? shownValue(readPath(sample.value, props.draft.response.task_id.trim())) : ''
})

async function send(query: boolean): Promise<CustomApiReading | undefined> {
  const request = samples.value.request.trim() ? parseJson(samples.value.request) : { value: undefined }
  if (!request || !account.value) {
    failure.value = e('badRequest')
    return undefined
  }
  let draft: CustomApi
  try {
    draft = fromApiDraft(props.draft, false)
  } catch (error) {
    failure.value = error instanceof TaskPriceDraftProblem ? t('taskPrices.problems.' + error.code) : e('badBody')
    return undefined
  }
  const name = query ? 'queried' : 'submitted'
  sending.value = name
  failure.value = ''
  try {
    const answer = await api.test({
      api: draft, request: request.value, account_id: account.value.id, path: needsPath.value ? path.value : undefined,
      ...(query ? { task_id: taskId.value, parts: parts.value } : {})
    })
    statuses[name] = answer.http_status
    samples.value[name] = pretty(answer.answer ?? '')
    if (!query) {
      parts.value = answer.parts
      samples.value.queried = ''
      delete statuses.queried
    }
    emit('guess', name)
    return answer
  } catch (error) {
    failure.value = upstreamErrorText(error, t)
    return undefined
  } finally {
    sending.value = undefined
  }
}
const pretty = (text: string) => {
  const found = parseJson(text)
  return found ? JSON.stringify(found.value, null, 2) : text
}

let pause: ReturnType<typeof setTimeout> | undefined
async function wait() {
  waiting.value = true
  // Ten minutes at most, so that a forgotten page stops asking.
  for (let round = 0; waiting.value && round < 120; round++) {
    const answer = await send(true)
    if (!answer || answer.state !== 'running') break
    await new Promise<void>(resolve => { pause = setTimeout(resolve, 5000) })
  }
  waiting.value = false
}
function stop() {
  waiting.value = false
}

// Every change of the settings or samples is read again.
const final = computed<SampleName>(() => props.draft.async ? 'queried' : 'submitted')
const reading = ref<CustomApiReading>()
const readError = ref('')
let timer: ReturnType<typeof setTimeout> | undefined
let round = 0
watch([() => props.draft, samples, path], () => {
  round++
  clearTimeout(timer)
  if (reading.value?.meter.task_price) reading.value = undefined
  timer = setTimeout(read, 300)
}, { deep: true, immediate: true })
async function read() {
  const current = round
  const answer = parseJson(samples.value[final.value])
  if (!answer || !props.draft.submit.path || props.draft.async && !props.draft.query.path) {
    reading.value = undefined
    readError.value = ''
    return
  }
  try {
    const draft = fromApiDraft(props.draft, false)
    const request = parseJson(samples.value.request)
    if (samples.value.request.trim() && !request) {
      reading.value = undefined
      readError.value = e('badRequest')
      return
    }
    const result = await api.read({ api: draft, request: request?.value, response: answer.value, ...(path.value && needsPath.value ? { path: path.value } : {}) })
    if (current !== round) return
    reading.value = result
    readError.value = ''
  } catch (error) {
    if (current !== round) return
    reading.value = undefined
    if (error instanceof ApiProblem) readError.value = t('customUpstream.problems.' + error.code)
    else readError.value = error instanceof TaskPriceDraftProblem ? t('taskPrices.problems.' + error.code) : upstreamErrorText(error, t)
  }
}
onBeforeUnmount(() => {
  waiting.value = false
  clearTimeout(timer)
  clearTimeout(pause)
  round++
})

const unclear = computed(() => {
  const status = reading.value?.status?.toLowerCase()
  const { succeeded, failed } = props.draft.response
  return !!status && !splitList(succeeded + ',' + failed).some(value => value.toLowerCase() === status)
})
const rows = computed(() => {
  const out: { name: string; label: string; text: string; tone?: string }[] = []
  const add = (name: string, text: string, tone?: string) => out.push({ name, label: e('rows.' + name), text, tone })
  const muted = 'text-amber-700 dark:text-amber-300'
  if (props.draft.async && parseJson(samples.value.submitted)) add('task_id', taskId.value || e('noTaskId'), taskId.value ? undefined : muted)
  const current = reading.value
  if (!current) return out
  const state = t('customUpstream.states.' + current.state)
  add('status', current.status ? t('customUpstream.trial.statusIs', { status: current.status, state }) : state,
    current.state === 'succeeded' ? 'text-emerald-700 dark:text-emerald-300' : current.state === 'failed' ? 'text-red-600 dark:text-red-300' : undefined)
  if (current.result) add('result', current.result)
  if (current.error) add('error', current.error)
  if (current.state === 'failed') {
    add('usage', e('failedFree'))
    return out
  }
  if (current.meter.task_price) {
    if (current.model) add('model', current.model)
    return out
  }
  const usage = meterText(current.meter, t, locale.value)
  add('usage', usage || e('noUsage'), usage ? undefined : muted)
  if (!current.model) add('model', e('noModel'), muted)
  else {
    add('model', current.model)
    if (usage) add('price', current.price == null ? e('noPrice') : moneyText(current.price, current.currency, locale.value) + (current.rule ? ` · ${current.rule}` : ''), current.price == null ? muted : 'font-medium')
  }
  return out
})

function show(name: SampleName) {
  document.querySelector(`[data-testid="sample-${name}"]`)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
}
defineExpose({ show })
</script>

<style scoped>
.link { @apply text-xs font-medium text-primary-700 hover:underline disabled:opacity-50 dark:text-primary-300; }
.code { @apply rounded bg-gray-100 px-1.5 text-xs tabular-nums text-gray-600 dark:bg-dark-700 dark:text-dark-200; }
</style>

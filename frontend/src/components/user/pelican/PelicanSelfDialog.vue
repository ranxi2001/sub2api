<template>
  <BaseDialog
    show :title="t(source ? 'pelicanTests.self.repeat' : 'pelicanTests.self.start')"
    :show-close-button="!submitting" :close-on-escape="!submitting" @close="!submitting && emit('close')"
  >
    <div class="space-y-4 text-sm text-gray-700 dark:text-gray-200">
      <p v-if="source" class="rounded-xl bg-primary-50 px-4 py-3 dark:bg-primary-900/30">
        <strong>{{ source.group }} · {{ source.item.model_id }}</strong>
        <span class="mt-1 block text-xs">{{ t('pelicanTests.self.locked', { effort: source.item.reasoning_effort }) }}</span>
      </p>
      <fieldset v-else class="space-y-3" :disabled="submitting || saving">
        <div class="grid grid-cols-3 gap-1 rounded-xl bg-gray-100 p-1 dark:bg-dark-900">
          <button v-for="tab in modes" :key="tab" type="button" class="rounded-lg px-1 py-2 text-sm font-medium"
            :class="mode === tab ? 'bg-white text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-300' : 'text-gray-500 dark:text-gray-400'"
            :aria-pressed="mode === tab" :data-testid="'self-mode-' + tab" @click="mode = tab">
            {{ t('pelicanTests.self.' + tab) }}
          </button>
        </div>
        <p v-if="mode === 'siteBank'" class="text-xs text-gray-500 dark:text-gray-400">{{ t('pelicanTests.self.random') }}</p>
        <template v-else>
          <template v-if="mode === 'myBank'">
            <select v-if="bank?.questions.length" v-model="selected" class="input w-full" data-testid="self-question" :aria-label="t('pelicanTests.self.question')">
              <option :value="-1">{{ t('pelicanTests.self.randomMine', { count: bank.questions.length }) }}</option>
              <option v-for="(text, i) in bank.questions" :key="i" :value="i">{{ text.slice(0, 55) }}</option>
            </select>
            <p v-else-if="bank" class="text-sm text-gray-500">{{ t('pelicanTests.self.noQuestions') }}</p>
            <p v-else-if="!bankError" role="status">{{ t('common.loading') }}</p>
          </template>
          <template v-if="mode === 'write' || selected >= 0">
            <textarea v-model="draft" rows="3" class="input w-full resize-y" data-testid="self-prompt"
              :aria-label="t('pelicanTests.bank.prompt')" :placeholder="t('pelicanTests.self.placeholder')" />
            <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
              <span class="text-gray-500 dark:text-gray-400">{{ t('pelicanTests.self.onlyMe') }}</span>
              <div class="flex gap-3">
                <button v-if="mode === 'myBank'" type="button" class="text-red-600" @click="deleting = true">{{ t('common.delete') }}</button>
                <button type="button" class="font-medium text-primary-700 disabled:opacity-40 dark:text-primary-300" data-testid="self-save-question"
                  :disabled="!bank || !draft.trim() || (mode === 'myBank' && draft.trim() === bank.questions[selected])" @click="savePrompt(false)">
                  {{ t(mode === 'write' ? 'pelicanTests.self.addQuestion' : 'common.save') }}
                </button>
              </div>
            </div>
          </template>
          <p v-if="bankError" role="alert" class="text-sm text-red-600">{{ bankError }}</p>
        </template>
      </fieldset>
      <p v-if="!options && !error" role="status">{{ t('common.loading') }}</p>
      <p v-else-if="options && !options.groups.length">{{ t('pelicanTests.self.noGroups') }}</p>
      <fieldset v-if="options && group" :disabled="submitting" class="space-y-4">
        <div class="grid gap-4 sm:grid-cols-2">
          <label class="min-w-0">{{ t('pelicanTests.self.group') }}
            <select v-model="input.group_id" class="input mt-1.5 w-full" data-testid="self-group">
              <option v-for="g in options.groups" :key="g.id" :value="g.id">{{ g.name }}</option>
            </select>
          </label>
          <label class="min-w-0">{{ t('pelicanTests.self.model') }}
            <select v-model="input.model_id" class="input mt-1.5 w-full" data-testid="self-model">
              <option v-for="id in Object.keys(group.models)" :key="id" :value="id">{{ id }}</option>
            </select>
          </label>
          <label>{{ t('pelicanTests.self.effort') }}
            <select v-model="input.reasoning_effort" class="input mt-1.5 w-full" :disabled="!!source" data-testid="self-effort">
              <option v-for="value in source ? [source.item.reasoning_effort] : efforts" :key="value" :value="value">{{ value }}</option>
            </select>
          </label>
          <label>{{ t('pelicanTests.self.count') }}
            <select v-model="input.count" class="input mt-1.5 w-full" data-testid="self-count">
              <option v-for="n in options.max_count" :key="n" :value="n">{{ n }}</option>
            </select>
          </label>
        </div>
        <div class="rounded-xl bg-gray-50 p-4 dark:bg-dark-900">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span>{{ t('pelicanTests.self.estimate') }}</span>
            <strong class="text-base tabular-nums">{{ quote?.estimated != null ? '$' + quote.estimated.toFixed(5) : '—' }}</strong>
          </div>
          <p v-if="quote?.question && quote.question !== '—'" class="mt-1">{{ quote.question }}</p>
          <p class="mt-1 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('pelicanTests.self.estimateHint') }}</p>
          <p v-if="retentionDays" class="mt-1 text-xs">{{ t('pelicanTests.self.retention', { days: retentionDays }) }}</p>
        </div>
        <label class="flex cursor-pointer items-start gap-2 leading-6">
          <input v-model="accepted" type="checkbox" class="mt-1 h-4 w-4 shrink-0 rounded border-gray-300 text-primary-600" data-testid="self-accept">
          <span>{{ t(personal ? 'pelicanTests.self.personalConsent' : 'pelicanTests.self.consent') }}</span>
        </label>
      </fieldset>
      <p v-if="error" role="alert" class="text-red-600 dark:text-red-400">{{ error }}</p>
    </div>
    <template #footer>
      <button type="button" class="btn btn-secondary" :disabled="submitting" @click="emit('close')">{{ t('common.cancel') }}</button>
      <button type="button" class="btn btn-primary" :disabled="!canSubmit" data-testid="self-submit" @click="submit">
        {{ t(submitting ? 'pelicanTests.self.submitting' : 'pelicanTests.self.confirm') }}
      </button>
    </template>
  </BaseDialog>
  <ConfirmDialog :show="deleting" :title="t('pelicanTests.bank.delete')" :message="t('pelicanTests.bank.deleteHint')" :confirm-text="t('common.delete')" danger @cancel="deleting = false" @confirm="savePrompt(true)" />
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { pelicanSelf, type PersonalBank, type SelfInput, type SelfOptions, type SelfQuote, type SelfSource } from '@/api/pelicanSelf'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { extractApiErrorCode, extractApiErrorMessage } from '@/utils/apiError'

const props = defineProps<{ source?: SelfSource; retentionDays?: number }>()
const emit = defineEmits<{ close: []; submitted: [] }>()
const { t, te } = useI18n()
const input = reactive<SelfInput>({
  group_id: 0, model_id: '', count: 1, reasoning_effort: 'high',
  source_kind: props.source?.kind, source_id: props.source?.item.id,
})
const options = ref<SelfOptions>()
const group = computed(() => options.value?.groups.find(g => g.id === input.group_id))
const efforts = computed(() => group.value?.models[input.model_id] ?? [])
const quote = ref<SelfQuote>()
const accepted = ref(false)
const submitting = ref(false)
const error = ref('')
let batchId = ''
let revision = 0

const modes = ['siteBank', 'myBank', 'write'] as const
const mode = ref<typeof modes[number]>('siteBank')
const bank = ref<PersonalBank>()
const bankError = ref('')
const saving = ref(false)
const deleting = ref(false)
const selected = ref(-1)
const custom = ref('')
const edited = ref('')
const draft = computed({
  get: () => mode.value === 'write' ? custom.value : edited.value,
  set: (s: string) => { if (mode.value === 'write') custom.value = s; else edited.value = s },
})
const personal = computed(() => props.source ? props.source.kind === 'mine' : mode.value !== 'siteBank')
const randomMine = computed(() => mode.value === 'myBank' && selected.value < 0)
const ready = computed(() => !personal.value || !!props.source || (randomMine.value ? !!bank.value?.questions.length : !!draft.value.trim()))
const canSubmit = computed(() => ready.value && !!quote.value && accepted.value && !submitting.value && !saving.value)

watch(mode, async value => {
  bankError.value = ''
  if (value === 'siteBank' || bank.value) return
  try { bank.value = await pelicanSelf.questions() }
  catch (e) { bankError.value = message(e) }
})
watch(selected, i => { edited.value = bank.value?.questions[i] ?? '' })
watch([mode, selected, draft], () => { accepted.value = false; batchId = ''; bankError.value = '' })

async function savePrompt(remove: boolean) {
  deleting.value = false
  if (!bank.value || saving.value) return
  const questions = bank.value.questions.slice()
  const i = mode.value === 'write' ? questions.length : selected.value
  if (remove) questions.splice(i, 1)
  else questions[i] = draft.value.trim()
  saving.value = true
  bankError.value = ''
  try {
    bank.value = await pelicanSelf.saveQuestions({ revision: bank.value.revision, questions })
    if (mode.value === 'write') custom.value = ''
    mode.value = 'myBank'
    selected.value = remove ? -1 : i
    edited.value = bank.value.questions[selected.value] ?? ''
    accepted.value = false
    batchId = ''
  } catch (e) { bankError.value = message(e) }
  finally { saving.value = false }
}

function message(err: unknown) {
  const key = 'pelicanTests.self.errors.' + extractApiErrorCode(err)
  return te(key) ? t(key) : extractApiErrorMessage(err, t('pelicanShowcase.loadError'))
}
onMounted(async () => {
  try {
    const data = await pelicanSelf.options()
    options.value = data
    const alternative = data.groups.find(g => g.id !== props.source?.item.group_id && (!props.source || g.models[props.source.item.model_id]?.includes(props.source.item.reasoning_effort)))
    input.group_id = (alternative || data.groups[0])?.id ?? 0
  } catch (err) { error.value = message(err) }
})

watch(group, g => {
  if (!g) return
  const preferred = props.source?.item.model_id || input.model_id
  input.model_id = g.models[preferred] ? preferred : Object.keys(g.models)[0]
}, { flush: 'sync' })
watch(efforts, levels => {
  if (props.source) input.reasoning_effort = props.source.item.reasoning_effort
  else if (!levels.includes(input.reasoning_effort)) input.reasoning_effort = levels[0] || ''
}, { flush: 'sync' })

watch(input, async () => {
  const current = ++revision
  quote.value = undefined
  accepted.value = false
  batchId = ''
  error.value = ''
  if (!group.value) return
  if (!efforts.value.includes(input.reasoning_effort)) { error.value = t('pelicanTests.self.errors.PELICAN_PARAMETERS'); return }
  try {
    const result = await pelicanSelf.quote({ ...input })
    if (current === revision) quote.value = result
  } catch (err) { if (current === revision) error.value = message(err) }
})
onBeforeUnmount(() => { revision++ })

async function submit() {
  if (!canSubmit.value) return
  submitting.value = true
  error.value = ''
  try {
    // Keep this ID across transport failures. Retrying the same submission is safe.
    batchId ||= crypto.randomUUID()
    const data = { ...input }
    if (randomMine.value) data.personal_random = true
    else if (personal.value && !props.source) data.prompt = draft.value.trim()
    await pelicanSelf.start(data, batchId)
    emit('submitted')
  } catch (err) { error.value = message(err) }
  finally { submitting.value = false }
}
</script>

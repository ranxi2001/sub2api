<template>
  <section class="rewrite-layout grid gap-6">
    <div class="min-w-0 space-y-4">
      <p class="max-w-3xl text-sm text-gray-600 dark:text-dark-200">{{ e('intro') }}</p>
      <div class="flex flex-wrap items-center gap-1.5">
        <button type="button" class="chip strong" :disabled="!revision" data-testid="rule-new" @click="add()">+ {{ e('add') }}</button>
        <span class="ml-2 text-xs text-gray-500 dark:text-dark-300">{{ e('examplesLabel') }}</span>
        <button v-for="(_, example) in rewriteExamples" :key="example" type="button" class="chip" :disabled="!revision" :data-testid="'rewrite-example-' + example" @click="add(example)">{{ e('examples.' + example) }}</button>
      </div>
      <p v-if="error" role="alert" class="alert-error" data-testid="rewrite-error">{{ error }}</p>
      <p v-if="revision && !rules.length" class="card px-6 py-10 text-center text-sm text-gray-500 dark:text-dark-300">{{ e('empty') }}</p>
      <p v-else-if="rules.length > 1" class="text-xs text-gray-500 dark:text-dark-300">{{ e('order') }}</p>
      <article v-for="(rule, index) in rules" :key="rule.id" class="card" :class="{ '!border-red-300 dark:!border-red-700': problem?.rule === index }" data-testid="rewrite-rule">
        <header class="flex items-center gap-2 px-4 py-3">
          <button type="button" class="min-w-0 flex-1 text-left" :aria-expanded="opened.has(rule.id)" data-testid="rewrite-open" @click="toggle(rule.id)">
            <span class="block truncate font-medium" :class="{ 'text-gray-400 dark:text-dark-400': !rule.enabled }">{{ rule.name || e('unnamed') }}</span>
            <span class="mt-0.5 block text-xs text-gray-500 dark:text-dark-300">{{ describe(rule) }}</span>
          </button>
          <button type="button" class="icon" :disabled="!index" :aria-label="e('moveUp')" :title="e('moveUp')" @click="moveRule(rules, index, -1)"><Icon name="chevronUp" size="sm" aria-hidden="true" /></button>
          <button type="button" class="icon" :disabled="index === rules.length - 1" :aria-label="e('moveDown')" :title="e('moveDown')" @click="moveRule(rules, index, 1)"><Icon name="chevronDown" size="sm" aria-hidden="true" /></button>
          <button type="button" class="icon hover:text-red-600" :aria-label="t('common.delete')" :title="t('common.delete')" data-testid="rewrite-remove" @click="rules.splice(index, 1)"><Icon name="trash" size="sm" aria-hidden="true" /></button>
          <Toggle v-model="rule.enabled" :aria-label="e('switch')" />
        </header>
        <div v-if="opened.has(rule.id)" class="space-y-4 border-t border-gray-100 px-4 py-4 text-sm dark:border-dark-700">
          <label class="block sm:w-2/3">
            {{ e('name') }}
            <input v-model="rule.name" maxlength="40" class="input mt-1 w-full" data-testid="rewrite-name" />
          </label>
          <div>
            <h3 class="mb-2 font-medium">{{ e('conditions') }}</h3>
            <PriceConditions v-model="rule.when" :only="rewriteFields" />
          </div>
          <div>
            <h3 class="mb-2 font-medium">{{ e('changes') }}</h3>
            <RewriteChanges v-model="rule.changes" />
          </div>
          <details :open="scoped(rule)">
            <summary class="cursor-pointer font-medium">{{ e('scope') }}<span v-if="!scoped(rule)" class="ml-2 text-xs font-normal text-gray-500 dark:text-dark-300">{{ e('everywhere') }}</span></summary>
            <div class="mt-3 grid gap-3 sm:grid-cols-2">
              <label>
                {{ e('models') }}
                <input v-model="rule.models" class="input mt-1 w-full font-mono text-xs" placeholder="gpt-5*, o3" spellcheck="false" data-testid="rewrite-models" />
              </label>
              <label>
                {{ e('hosts') }}
                <input v-model="rule.hosts" class="input mt-1 w-full font-mono text-xs" placeholder="api.example.com, *.example.org" spellcheck="false" data-testid="rewrite-hosts" />
              </label>
              <div>
                {{ e('accounts') }}
                <div v-if="rule.accounts.length" class="my-1 flex flex-wrap gap-1.5">
                  <span v-for="id in rule.accounts" :key="id" class="tag">{{ accountNames[id] ?? '#' + id }}<button type="button" :aria-label="t('common.delete')" @click="rule.accounts = rule.accounts.filter(other => other !== id)">×</button></span>
                </div>
                <AccountSearch class="mt-1" :placeholder="e('accountSearch')" :exclude="rule.accounts" @choose="account => { accountNames[account.id] = account.name; rule.accounts.push(account.id) }" />
              </div>
              <div>
                {{ e('groups') }}
                <div v-if="rule.groups.length" class="my-1 flex flex-wrap gap-1.5">
                  <span v-for="id in rule.groups" :key="id" class="tag">{{ groupName(id) }}<button type="button" :aria-label="t('common.delete')" @click="rule.groups = rule.groups.filter(other => other !== id)">×</button></span>
                </div>
                <select class="input mt-1 w-full" :aria-label="e('groups')" @change="addGroup(rule, $event.target as HTMLSelectElement)">
                  <option value="">{{ e('groupAdd') }}</option>
                  <option v-for="group in groups.filter(item => !rule.groups.includes(item.id))" :key="group.id" :value="group.id">{{ group.name }}</option>
                </select>
              </div>
            </div>
          </details>
          <p v-if="problem?.rule === index" class="text-xs text-red-600 dark:text-red-300">{{ problemText(problem.code) }}</p>
        </div>
      </article>
      <div v-if="dirty" class="sticky bottom-3 z-10 flex flex-wrap items-center gap-3 rounded-xl border border-gray-200 bg-white px-4 py-3 text-sm shadow-lg dark:border-dark-600 dark:bg-dark-800" data-testid="rewrite-bar">
        <span class="mr-auto">{{ e('unsaved') }}</span>
        <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="reset">{{ e('discard') }}</button>
        <button type="button" class="btn btn-primary btn-sm" :disabled="busy" data-testid="rewrite-save" @click="save">{{ t(busy ? 'common.saving' : 'common.save') }}</button>
      </div>
    </div>

    <aside class="min-w-0">
      <div class="card space-y-3 p-4 text-sm lg:sticky lg:top-4" data-testid="rewrite-preview">
        <div>
          <h2 class="font-semibold">{{ e('previewTitle') }}</h2>
          <p class="mt-1 text-xs leading-5 text-gray-500 dark:text-dark-300">{{ e('previewHint') }}</p>
        </div>
        <label class="block text-xs">
          {{ e('sampleHeaders') }}
          <textarea v-model="sample.headers" rows="2" class="input mt-1 w-full font-mono text-xs" placeholder="x-priority: fast" spellcheck="false" data-testid="preview-headers" />
        </label>
        <label class="block text-xs">
          {{ e('sampleBody') }}
          <textarea v-model="sample.body" rows="6" class="input mt-1 w-full font-mono text-xs" spellcheck="false" data-testid="preview-body" />
        </label>
        <label class="block text-xs">
          {{ e('sampleHost') }}
          <input v-model.trim="sample.host" class="input mt-1 w-full font-mono text-xs" placeholder="api.example.com" spellcheck="false" />
        </label>
        <div class="border-t border-gray-100 pt-3 dark:border-dark-700">
          <h3 class="text-xs font-medium">{{ e('result') }}</h3>
          <p v-if="previewProblem" class="mt-1 text-xs text-amber-700 dark:text-amber-300" data-testid="preview-problem">{{ previewProblem }}</p>
          <template v-else-if="preview">
            <p class="mt-1 text-xs text-gray-500 dark:text-dark-300" data-testid="preview-matched">{{ preview.matched.length ? t('customUpstream.rewrite.matched', { names: preview.matched.join('、') }) : e('noneMatched') }}</p>
            <pre class="mt-2 max-h-80 overflow-auto rounded-lg bg-gray-50 py-2 font-mono text-xs leading-5 dark:bg-dark-900/60"><span v-for="(line, index) in resultLines" :key="index" class="block px-3" :class="line.change" :data-testid="line.change && line.change + '-line'">{{ line.text || ' ' }}</span></pre>
          </template>
        </div>
      </div>
    </aside>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { onBeforeRouteLeave } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { customUpstreamAPI, type RewritePreview, type RewriteRule } from '@/api/admin/customUpstream'
import { getAll as allGroups } from '@/api/admin/groups'
import { getById as accountById } from '@/api/admin/accounts'
import Toggle from '@/components/common/Toggle.vue'
import Icon from '@/components/icons/Icon.vue'
import { useAppStore } from '@/stores/app'
import { describeConditions } from '@/utils/priceRules'
import PriceConditions from '../priceRules/PriceConditions.vue'
import { moveRule } from '../priceRules/rulesDraft'
import AccountSearch from './AccountSearch.vue'
import RewriteChanges from './RewriteChanges.vue'
import { upstreamErrorText } from './customApiText'
import { parseJson } from './jsonFields'
import { buildRules, changedLines, draftRule, rewriteExamples, rewriteFields, RewriteProblem, type ChangedLine, type DraftRule, type RewriteExampleName } from './rewriteDraft'

const { t, te, locale } = useI18n()
const e = (key: string) => t('customUpstream.rewrite.' + key)
const appStore = useAppStore()
const revision = ref('')
const saved = ref<RewriteRule[]>([])
const rules = ref<DraftRule[]>([])
const opened = reactive(new Set<number>())
const busy = ref(false)
const error = ref('')
const problem = ref<RewriteProblem | null>(null)
const groups = ref<{ id: number; name: string }[]>([])
const accountNames = reactive<Record<number, string>>({})
const groupName = (id: number) => groups.value.find(group => group.id === id)?.name ?? '#' + id

// Ids of the draft change with every load, so only the content counts.
const content = (list: DraftRule[]) => JSON.stringify(list, (key, value) => key === 'id' ? undefined : value)
const clean = ref(content([]))
const dirty = computed(() => content(rules.value) !== clean.value)
const scoped = (rule: DraftRule) => !!(rule.models || rule.hosts || rule.accounts.length || rule.groups.length)

function reset() {
  rules.value = saved.value.map(rule => draftRule(rule))
  clean.value = content(rules.value)
  opened.clear()
  problem.value = null
  error.value = ''
}
function toggle(id: number) {
  if (!opened.delete(id)) opened.add(id)
}
function add(example?: RewriteExampleName) {
  const rule = draftRule(example ? { ...rewriteExamples[example], name: e('examples.' + example) } : {})
  rules.value.push(rule)
  opened.add(rule.id)
  if (example === 'priority' && !sample.headers) sample.headers = 'x-priority: fast'
}
function addGroup(rule: DraftRule, select: HTMLSelectElement) {
  if (select.value) rule.groups.push(Number(select.value))
  select.value = ''
}

function describe(rule: DraftRule): string {
  let when = e('always')
  let built: RewriteRule | undefined
  try {
    built = buildRules([rule])[0]
    if (built.when) when = describeConditions(built.when, t, locale.value)
  } catch {
    return e('incomplete')
  }
  const changes = built.changes.map(({ target, action, key, value, to }) => t('customUpstream.rewrite.does.' + action, {
    key: target === 'header' ? t('customUpstream.rewrite.headerNamed', { key }) : key, to, value: typeof value === 'string' ? value : JSON.stringify(value)
  }))
  return t('customUpstream.rewrite.sentence', { when, changes: changes.join(e('separator')) })
}
function problemText(code: string): string {
  const own = 'customUpstream.rewrite.problems.' + code
  return te(own) ? t(own) : t('priceCatalog.rules.problems.' + code)
}

async function save() {
  error.value = ''
  problem.value = null
  let items: RewriteRule[]
  try {
    items = buildRules(rules.value)
  } catch (failure) {
    if (!(failure instanceof RewriteProblem)) throw failure
    problem.value = failure
    opened.add(rules.value[failure.rule].id)
    error.value = t('customUpstream.rewrite.problemIn', { number: failure.rule + 1, text: problemText(failure.code) })
    return
  }
  busy.value = true
  try {
    const result = await customUpstreamAPI.saveRewrites({ revision: revision.value, items })
    revision.value = result.revision
    saved.value = result.items
    clean.value = content(rules.value)
    appStore.showSuccess(e('saved'))
  } catch (failure) {
    const { metadata } = (failure ?? {}) as { metadata?: { index?: string } }
    error.value = upstreamErrorText(failure, t)
    if (metadata?.index !== undefined) error.value = t('customUpstream.rewrite.problemIn', { number: Number(metadata.index) + 1, text: error.value })
  } finally {
    busy.value = false
  }
}

const sample = reactive({ headers: '', host: '', body: JSON.stringify({ model: 'gpt-5.4', input: 'Hello', stream: true }, null, 2) })
const preview = ref<RewritePreview>()
const previewProblem = ref('')
function sampleHeaders(): Record<string, string> {
  const out: Record<string, string> = {}
  for (const line of sample.headers.split('\n')) {
    const at = line.indexOf(':')
    if (at > 0) out[line.slice(0, at).trim()] = line.slice(at + 1).trim()
  }
  return out
}
// The gateway names only the headers that a rule sets. Others go upstream as usual.
const resultLines = computed<ChangedLine[]>(() => {
  const { headers = {}, body } = preview.value ?? {}
  const set = Object.entries(headers).map(([key, value]): ChangedLine => ({ text: `${key}: ${value}`, change: 'added' })).sort((a, b) => a.text.localeCompare(b.text))
  const before = parseJson(sample.body)
  const lines = body === undefined ? [] : changedLines(before ? JSON.stringify(before.value, null, 2) : '', JSON.stringify(body, null, 2))
  return set.length && lines.length ? [...set, { text: '' }, ...lines] : [...set, ...lines]
})
let timer: ReturnType<typeof setTimeout> | undefined
let round = 0
watch([rules, sample], () => {
  clearTimeout(timer)
  timer = setTimeout(async () => {
    const current = ++round
    const body = sample.body.trim() ? parseJson(sample.body) : { value: undefined }
    if (!body) {
      previewProblem.value = e('badSample')
      return
    }
    // Rules that are still being written are left out.
    const ready = rules.value.flatMap(rule => {
      try {
        return buildRules([rule])
      } catch {
        return []
      }
    })
    try {
      const result = await customUpstreamAPI.previewRewrites({
        rules: ready.map(rule => ({ ...rule, accounts: undefined, groups: undefined })), headers: sampleHeaders(), body: body.value, host: sample.host || undefined
      })
      if (current !== round) return
      preview.value = result
      previewProblem.value = ''
    } catch (failure) {
      if (current === round) previewProblem.value = upstreamErrorText(failure, t)
    }
  }, 350)
}, { deep: true })

onMounted(async () => {
  const [current, named] = await Promise.allSettled([customUpstreamAPI.rewrites(), allGroups()])
  if (named.status === 'fulfilled') groups.value = named.value.map(({ id, name }) => ({ id, name }))
  if (current.status === 'rejected') {
    error.value = upstreamErrorText(current.reason, t)
    return
  }
  revision.value = current.value.revision
  saved.value = current.value.items
  reset()
  const ids = new Set(saved.value.flatMap(rule => rule.accounts ?? []))
  for (const id of [...ids].slice(0, 50)) accountById(id).then(account => { accountNames[id] = account.name }, () => undefined)
})
const leave = (event: BeforeUnloadEvent) => { if (dirty.value) event.preventDefault() }
window.addEventListener('beforeunload', leave)
onBeforeRouteLeave(() => !dirty.value || window.confirm(e('leave')))
onBeforeUnmount(() => {
  window.removeEventListener('beforeunload', leave)
  clearTimeout(timer)
  round++
})
defineExpose({ dirty })
</script>

<style scoped>
/* The global sidebar and the page tabs both reduce the editor's available width. */
@container (min-width: 50rem) {
  .rewrite-layout { grid-template-columns: minmax(0, 1fr) 24rem; }
}
.alert-error { @apply rounded-lg bg-red-50 p-3 text-sm text-red-700 dark:bg-red-950 dark:text-red-200; }
.chip { @apply rounded-lg border border-gray-200 px-2.5 py-1.5 text-xs transition hover:border-primary-400 hover:text-primary-700 disabled:opacity-40 dark:border-dark-600 dark:hover:text-primary-200; }
.chip.strong { @apply border-primary-300 bg-primary-50 font-medium text-primary-700 dark:border-primary-700 dark:bg-primary-500/10 dark:text-primary-200; }
.icon { @apply flex h-9 w-8 shrink-0 items-center justify-center rounded-lg text-gray-500 hover:bg-gray-100 disabled:opacity-30 disabled:hover:bg-transparent dark:text-dark-300 dark:hover:bg-dark-700; }
.tag { @apply inline-flex items-center gap-1 rounded-md bg-gray-100 px-2 py-0.5 text-xs dark:bg-dark-700; }
.added { @apply bg-emerald-100/80 text-emerald-900 dark:bg-emerald-500/20 dark:text-emerald-100; }
.removed { @apply bg-red-50 text-red-800 line-through dark:bg-red-500/15 dark:text-red-200; }
</style>

<template>
  <div class="space-y-2 rounded-xl bg-gray-50 p-3 dark:bg-dark-900/50">
    <label class="block font-medium" for="price-expression">{{ t('priceCatalog.expression') }}</label>
    <div class="flex flex-wrap gap-x-3 gap-y-1">
      <button type="button" class="link" @click="expression = 'choose(hour<8,base*0.5,base)'">{{ t('priceCatalog.peakTemplate') }}</button>
      <button v-for="sample in samples" :key="sample.name" type="button" class="link" :data-testid="'expression-' + sample.name" @click="expression = sample.text">{{ r('samples.' + sample.name) }}</button>
    </div>
    <NewApiExpressionImport v-model="expression" :timezone="timezone" :currency="currency" />
    <textarea
      id="price-expression" ref="field" v-model="expression" data-testid="tariff-expression" class="input w-full font-mono text-xs leading-5" :class="{ '!border-red-400': problem }"
      :rows="Math.min(16, Math.max(4, expression.split('\n').length + 1))" spellcheck="false" maxlength="8192" :aria-invalid="!!problem"
      :aria-describedby="problem ? 'price-expression-problem' : undefined"
    />
    <p v-if="problem" id="price-expression-problem" class="text-xs text-red-600 dark:text-red-300" data-testid="expression-problem">
      {{ problem.text }}
      <button v-if="problem.position != null" type="button" class="ml-1 font-medium underline" @click="locate">{{ r('locate') }}</button>
    </p>
    <details class="text-xs">
      <summary class="cursor-pointer text-gray-600 dark:text-dark-200">{{ r('reference') }}</summary>
      <dl class="mt-2 space-y-2">
        <div v-for="group in reference" :key="group.name">
          <dt class="text-gray-500 dark:text-dark-300">{{ r('referenceGroups.' + group.name) }}</dt>
          <dd class="mt-1 flex flex-wrap gap-1">
            <button v-for="item in group.items" :key="item" type="button" class="rounded bg-white px-1.5 py-0.5 font-mono hover:text-primary-700 dark:bg-dark-700 dark:hover:text-primary-200" @click="insert(item)">{{ item }}</button>
          </dd>
        </div>
      </dl>
      <p class="mt-2 leading-5 text-gray-500 dark:text-dark-300">{{ t('priceCatalog.expressionHelp') }} {{ t('priceCatalog.otherCacheWrite') }}</p>
    </details>
  </div>
</template>

<script setup lang="ts">
import { nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import NewApiExpressionImport from './NewApiExpressionImport.vue'
import type { ExpressionProblem } from './priceErrors'

const expression = defineModel<string>({ required: true })
const props = defineProps<{ problem: ExpressionProblem | null; timezone: string; currency: string }>()
const { t } = useI18n()
const r = (key: string) => t('priceCatalog.rules.' + key)
const field = ref<HTMLTextAreaElement>()
const samples = [
  { name: 'longContext', text: 'choose(ctx > 200000, label("long", (p * 2 + c * 6) / 1000000), base)' },
  { name: 'request', text: 'base * choose(param("thinking.type") == "enabled", 1.2, 1)\n  + choose(has(param("tools.*.type"), "web_search"), 0.01, 0) * requests' }
]
const reference = [
  { name: 'amounts', items: ['base', 'ctx', 'out', 'p', 'c', 'cr', 'cc', 'cc5m', 'cc30m', 'cc1h', 'cc12h', 'img', 'ic', 'io', 'ai', 'ac', 'ao', 'requests'] },
  { name: 'clock', items: ['hour', 'minute', 'weekday', 'month', 'day', 'time_between("23:00", "08:00")', 'date_between("2026-01-01", "2026-01-07")'] },
  { name: 'request', items: ['service_tier', 'effort', 'param("thinking.type")', 'header("x-plan")', 'has(param("tools.*.type"), "web_search")', 'exists(param("tools"))'] },
  { name: 'math', items: ['choose(ctx > 200000, base * 2, base)', 'label("name", base)', 'min(base, 1)', 'max(base, 0.01)', 'abs(base)', 'floor(base)', 'ceil(base)', 'round(base)'] }
]
function insert(text: string) {
  const at = field.value?.selectionStart ?? expression.value.length
  const end = field.value?.selectionEnd ?? at
  expression.value = expression.value.slice(0, at) + text + expression.value.slice(end)
  void nextTick(() => {
    field.value?.focus()
    field.value?.setSelectionRange(at + text.length, at + text.length)
  })
}
function locate() {
  const at = props.problem?.position
  if (at == null) return
  field.value?.focus()
  field.value?.setSelectionRange(at, Math.min(expression.value.length, at + Math.max(1, props.problem?.length ?? 1)))
}
</script>

<style scoped>
.link { @apply text-xs font-medium text-primary-700 hover:underline dark:text-primary-300; }
</style>

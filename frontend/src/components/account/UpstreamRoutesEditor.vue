<template>
  <div class="space-y-3" data-testid="upstream-routes">
    <div>
      <div class="flex items-center gap-2">
        <span class="input-label mb-0">{{ t('admin.accounts.upstreamRoutes.title') }}</span>
        <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.upstreamRoutes" :user-id="userId" />
      </div>
      <p class="input-hint">{{ t('admin.accounts.upstreamRoutes.hint') }}</p>
    </div>

    <div class="flex flex-wrap items-center gap-2">
      <select
        v-model="template"
        class="input min-w-0 flex-1 basis-60"
        :aria-label="t('admin.accounts.upstreamRoutes.template')"
        data-testid="upstream-routes-template"
      >
        <option value="">{{ t('admin.accounts.upstreamRoutes.chooseTemplate') }}</option>
        <option v-for="key in templateKeys" :key="key" :value="key">
          {{ t(`admin.accounts.upstreamRoutes.templates.${key}`) }}
        </option>
      </select>
      <button type="button" class="btn btn-secondary btn-sm" :disabled="!template" data-testid="upstream-routes-replace" @click="applyTemplate(false)">
        {{ t(modelValue.length ? 'admin.accounts.upstreamRoutes.replace' : 'admin.accounts.upstreamRoutes.use') }}
      </button>
      <button v-if="modelValue.length" type="button" class="btn btn-secondary btn-sm" :disabled="!template || full" data-testid="upstream-routes-append" @click="applyTemplate(true)">
        {{ t('admin.accounts.upstreamRoutes.append') }}
      </button>
    </div>

    <ol v-if="modelValue.length" class="space-y-3">
      <li
        v-for="(row, index) in modelValue"
        :key="getRowKey(row)"
        class="space-y-3 rounded-lg border p-3"
        :class="problem?.index === index ? 'border-red-300 dark:border-red-700' : 'border-gray-200 dark:border-dark-600'"
        :data-testid="`upstream-route-${index}`"
      >
        <div class="flex items-center justify-between gap-2">
          <span class="text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('admin.accounts.upstreamRoutes.rule', { n: index + 1 }) }}</span>
          <div class="flex items-center gap-1">
            <button type="button" class="route-action" :disabled="index === 0" :aria-label="t('admin.accounts.upstreamRoutes.moveUp')" :title="t('admin.accounts.upstreamRoutes.moveUp')" @click="move(index, -1)">
              <Icon name="arrowUp" size="sm" />
            </button>
            <button type="button" class="route-action" :disabled="index === modelValue.length - 1" :aria-label="t('admin.accounts.upstreamRoutes.moveDown')" :title="t('admin.accounts.upstreamRoutes.moveDown')" @click="move(index, 1)">
              <Icon name="arrowDown" size="sm" />
            </button>
            <button type="button" class="route-action text-red-500 hover:text-red-600" :aria-label="t('admin.accounts.upstreamRoutes.remove')" :title="t('admin.accounts.upstreamRoutes.remove')" @click="emit('update:modelValue', modelValue.filter((_, i) => i !== index))">
              <Icon name="trash" size="sm" />
            </button>
          </div>
        </div>

        <fieldset>
          <legend class="mb-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.upstreamRoutes.from') }}</legend>
          <div class="flex flex-wrap gap-1.5">
            <button type="button" class="route-chip" :class="!row.from.length && 'route-chip-on'" :aria-pressed="!row.from.length" @click="row.from = []">
              {{ t('admin.accounts.upstreamRoutes.anyFormat') }}
            </button>
            <button
              v-for="format in API_FORMATS"
              :key="format"
              type="button"
              class="route-chip"
              :class="row.from.includes(format) && 'route-chip-on'"
              :aria-pressed="row.from.includes(format)"
              :title="API_FORMAT_PATHS[format]"
              :data-testid="`upstream-route-${index}-from-${format}`"
              @click="toggleFormat(row, format)"
            >
              {{ API_FORMAT_LABELS[format] }}
            </button>
          </div>
        </fieldset>

        <div class="grid gap-3 sm:grid-cols-2">
          <label class="block">
            <span class="mb-1 block text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.upstreamRoutes.models') }}</span>
            <input v-model="row.models" type="text" class="input font-mono text-sm" :placeholder="t('admin.accounts.upstreamRoutes.modelsPlaceholder')" :data-testid="`upstream-route-${index}-models`" />
          </label>
          <label class="block">
            <span class="mb-1 block text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.upstreamRoutes.to') }}</span>
            <select v-model="row.to" class="input" :data-testid="`upstream-route-${index}-to`">
              <option value="same">{{ t('admin.accounts.upstreamRoutes.same') }}</option>
              <option v-for="format in API_FORMATS" :key="format" :value="format">{{ API_FORMAT_LABELS[format] }}</option>
            </select>
          </label>
        </div>

        <details :open="Boolean(row.url || row.auth)">
          <summary class="cursor-pointer text-xs text-gray-500 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200">
            {{ t('admin.accounts.upstreamRoutes.advanced') }}
          </summary>
          <div class="mt-2 grid gap-3 sm:grid-cols-2">
            <label class="block">
              <span class="mb-1 block text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.upstreamRoutes.url') }}</span>
              <input v-model="row.url" type="text" class="input font-mono text-sm" :placeholder="row.to === 'same' ? '/v1/…' : API_FORMAT_EXAMPLES[row.to]" :data-testid="`upstream-route-${index}-url`" />
              <span class="input-hint block">{{ t('admin.accounts.upstreamRoutes.urlHint', { model: '{model}' }) }}</span>
            </label>
            <label class="block">
              <span class="mb-1 block text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.upstreamRoutes.auth') }}</span>
              <select v-model="row.auth" class="input" :data-testid="`upstream-route-${index}-auth`">
                <option v-for="style in UPSTREAM_ROUTE_AUTH_STYLES" :key="style.value" :value="style.value">
                  {{ style.label || t('admin.accounts.upstreamRoutes.authDefault') }}
                </option>
              </select>
            </label>
          </div>
        </details>

        <p v-if="problem?.index === index" class="text-xs text-red-600 dark:text-red-400" role="alert">
          {{ t(`admin.accounts.upstreamRoutes.problems.${problem.problem}`) }}
        </p>
        <p v-else-if="shadowed[index].length" class="text-xs text-amber-700 dark:text-amber-300" :data-testid="`upstream-route-${index}-shadowed`">
          {{ t('admin.accounts.upstreamRoutes.shadowed', { formats: shadowed[index].map(format => API_FORMAT_LABELS[format]).join(', ') }) }}
        </p>
      </li>
    </ol>
    <p v-else class="rounded-lg border border-dashed border-gray-200 px-3 py-2 text-xs text-gray-500 dark:border-dark-600 dark:text-gray-400">
      {{ t('admin.accounts.upstreamRoutes.empty') }}
    </p>

    <button
      type="button"
      class="w-full rounded-lg border-2 border-dashed border-gray-300 px-4 py-2 text-gray-600 transition-colors hover:border-gray-400 hover:text-gray-700 disabled:opacity-50 dark:border-dark-500 dark:text-gray-400 dark:hover:border-dark-400 dark:hover:text-gray-300"
      :disabled="full"
      data-testid="upstream-routes-add"
      @click="emit('update:modelValue', [...modelValue, emptyUpstreamRoute()])"
    >
      {{ t('admin.accounts.upstreamRoutes.add') }}
    </button>

    <div v-if="modelValue.length" class="rounded-lg bg-gray-50 p-3 text-xs dark:bg-dark-800/60" data-testid="upstream-routes-result">
      <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
        <p class="font-medium text-gray-700 dark:text-gray-300">{{ t('admin.accounts.upstreamRoutes.result') }}</p>
        <input
          v-model="previewModel"
          type="text"
          class="input w-full py-1.5 font-mono text-xs sm:w-64"
          :placeholder="t('admin.accounts.upstreamRoutes.previewModel')"
          :aria-label="t('admin.accounts.upstreamRoutes.previewModel')"
          data-testid="upstream-routes-preview-model"
        />
      </div>
      <dl class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1">
        <template v-for="item in results" :key="item.from">
          <dt class="text-gray-600 dark:text-gray-300">{{ API_FORMAT_LABELS[item.from] }}</dt>
          <dd class="text-gray-900 dark:text-gray-100">
            <template v-if="!item.route">{{ t('admin.accounts.upstreamRoutes.resultDefault') }}</template>
            <template v-else>
              {{ item.route.to === item.from ? t('admin.accounts.upstreamRoutes.resultSame') : t('admin.accounts.upstreamRoutes.resultConvert', { format: API_FORMAT_LABELS[item.route.to] }) }}
              <span class="ml-1 text-gray-400 dark:text-gray-500">{{ t('admin.accounts.upstreamRoutes.rule', { n: item.route.index + 1 }) }}</span>
            </template>
          </dd>
        </template>
      </dl>
      <p v-if="hiddenRules" class="mt-2 text-gray-500 dark:text-gray-400">{{ t('admin.accounts.upstreamRoutes.previewHint') }}</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { createStableObjectKeyResolver } from '@/utils/stableObjectKey'
import {
  API_FORMATS,
  API_FORMAT_LABELS,
  API_FORMAT_PATHS,
  MAX_UPSTREAM_ROUTES,
  UPSTREAM_ROUTE_AUTH_STYLES,
  UPSTREAM_ROUTE_TEMPLATES,
  emptyUpstreamRoute,
  findUpstreamRouteProblem,
  resolveUpstreamRoute,
  shadowedFormats,
  type APIFormat,
  type UpstreamRouteRow
} from '@/utils/upstreamRoutes'

const props = defineProps<{ modelValue: UpstreamRouteRow[]; userId?: number | null }>()
const emit = defineEmits<{ 'update:modelValue': [rows: UpstreamRouteRow[]] }>()
const { t } = useI18n()

const API_FORMAT_EXAMPLES: Record<APIFormat, string> = {
  chat_completions: '/v1/chat/completions',
  responses: '/v1/responses',
  anthropic: '/v1/messages',
  gemini: '/v1beta/models/{model}:generateContent',
  openai_images: '/v1/images/generations'
}
const templateKeys = Object.keys(UPSTREAM_ROUTE_TEMPLATES)
const template = ref('')
const getRowKey = createStableObjectKeyResolver<UpstreamRouteRow>('upstream-route')
const full = computed(() => props.modelValue.length >= MAX_UPSTREAM_ROUTES)
const problem = computed(() => findUpstreamRouteProblem(props.modelValue))
const shadowed = computed(() => props.modelValue.map((_, index) => shadowedFormats(props.modelValue, index)))
const previewModel = ref('')
const results = computed(() => API_FORMATS.map(from => ({ from, route: resolveUpstreamRoute(props.modelValue, from, previewModel.value) })))
const hiddenRules = computed(() => !previewModel.value.trim() && props.modelValue.some(row => row.models.trim()))

function applyTemplate(append: boolean) {
  const rows = UPSTREAM_ROUTE_TEMPLATES[template.value]?.()
  if (!rows) return
  emit('update:modelValue', append ? [...props.modelValue, ...rows].slice(0, MAX_UPSTREAM_ROUTES) : rows)
  template.value = ''
}

function toggleFormat(row: UpstreamRouteRow, format: APIFormat) {
  row.from = row.from.includes(format) ? row.from.filter(item => item !== format) : [...row.from, format]
}

function move(index: number, step: number) {
  const rows = [...props.modelValue]
  const [row] = rows.splice(index, 1)
  rows.splice(index + step, 0, row)
  emit('update:modelValue', rows)
}
</script>

<style scoped>
.route-chip {
  @apply rounded-full border border-gray-200 px-2.5 py-1 text-xs text-gray-600 transition-colors hover:border-gray-300 dark:border-dark-600 dark:text-gray-400 dark:hover:border-dark-500;
}
.route-chip-on {
  @apply border-primary-300 bg-primary-50 text-primary-700 dark:border-primary-700 dark:bg-primary-900/30 dark:text-primary-300;
}
.route-action {
  @apply rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-gray-100 disabled:opacity-30 dark:text-gray-400 dark:hover:bg-dark-700;
}
</style>

<template>
  <BaseDialog :show="!!draft" :title="w(draft?.action === 'reset' ? 'resetSelected' : 'copySelected')" @close="close">
    <form v-if="draft" id="catalog-batch-form" class="space-y-4" @submit.prevent="submit">
      <label v-if="draft.action === 'copy'" class="block space-y-1 text-sm font-medium">
        <span>{{ w('copyFrom') }}</span>
        <input v-model.trim="query" list="batch-price-sources" class="input w-full" type="search" autocomplete="off"
          :placeholder="w('copySearch')" :disabled="busy" data-testid="batch-source" />
        <datalist id="batch-price-sources">
          <option v-for="row in suggestions" :key="row.model" :value="row.model">{{ row.profile?.display_name }}</option>
        </datalist>
        <span v-if="source" class="block text-xs font-normal text-gray-500 dark:text-dark-300">
          {{ modelCurrency(source) }} · {{ p(modeLabels[modelMode(source)]) }}
        </span>
      </label>
      <p class="text-sm text-gray-600 dark:text-dark-300">
        {{ w(draft.action === 'reset' ? 'resetExplanation' : 'copyExplanation') }}
      </p>
      <div class="rounded-lg border border-gray-200 dark:border-dark-700">
        <h3 class="border-b border-gray-200 px-3 py-2 text-sm font-medium dark:border-dark-700">{{ w('targets', { n: targets.length }) }}</h3>
        <ul class="max-h-48 overflow-auto px-3 py-2">
          <li v-for="target in targets" :key="target.model" class="break-all py-0.5 font-mono text-xs">{{ target.model }}</li>
          <li v-if="!targets.length" class="py-0.5 text-xs text-gray-500">{{ w('noTargets') }}</li>
        </ul>
      </div>
    </form>
    <template #footer>
      <button type="button" class="btn btn-secondary" :disabled="busy" @click="close">{{ p('cancel') }}</button>
      <button type="submit" form="catalog-batch-form" class="btn btn-primary" :disabled="busy || !canSubmit" data-testid="batch-confirm">
        {{ busy ? w('saving') : w(draft?.action === 'reset' ? 'confirmReset' : 'confirmCopy') }}
      </button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import type { PriceRow } from '@/api/admin/priceCatalog'
import { modeLabels, modelCurrency, modelMode, type BatchPriceAction } from './catalogWorkspace'

type BatchDraft = { action: BatchPriceAction['action']; targets: PriceRow[]; revision: number; source?: string }
const props = defineProps<{ draft: BatchDraft | null; rows: PriceRow[]; busy: boolean }>()
const emit = defineEmits<{ run: [batch: BatchPriceAction]; close: [] }>()
const { t } = useI18n()
const p = (key: string) => t('priceCatalog.' + key)
const w = (key: string, values: Record<string, number> = {}) => t('priceCatalog.workbench.' + key, values)
const query = ref('')
const available = computed(() => props.rows.filter(row => !row.image_only))
const source = computed(() => available.value.find(row => row.model.toLowerCase() === query.value.toLowerCase()))
const suggestions = computed(() => available.value.filter(row =>
  !query.value || [row.model, row.profile?.display_name, row.profile?.provider].join(' ').toLowerCase().includes(query.value.toLowerCase()),
).slice(0, 120))
const targets = computed(() => props.draft?.targets.filter(row => props.draft?.action !== 'copy' || row.model !== source.value?.model) ?? [])
const canSubmit = computed(() => targets.value.length > 0 && (props.draft?.action === 'reset' || Boolean(source.value)))

watch(() => props.draft, draft => { query.value = draft?.source ?? '' })

function close() {
  if (!props.busy) emit('close')
}

function submit() {
  const draft = props.draft
  if (!draft || props.busy || !canSubmit.value) return
  const { revision } = draft
  if (draft.action === 'reset') emit('run', { action: 'reset', targets: targets.value, revision })
  else if (source.value) emit('run', { action: 'copy', source: source.value, targets: targets.value, revision })
}
</script>

<template>
  <div class="space-y-2">
    <div v-for="(change, index) in changes" :key="change.id" class="flex items-start gap-2" data-testid="rewrite-change">
      <div class="flex min-w-0 flex-1 flex-wrap items-start gap-2">
        <select v-model="change.target" class="input !w-28 shrink-0" :aria-label="e('target')" data-testid="change-target" @change="retarget(change)">
          <option v-for="target in (['param', 'header'] as const)" :key="target" :value="target">{{ e('targets.' + target) }}</option>
        </select>
        <select v-model="change.action" class="input !w-36 shrink-0" :aria-label="e('action')" data-testid="change-action">
          <option v-for="action in actionsOf(change)" :key="action" :value="action">{{ e('actions.' + action) }}</option>
        </select>
        <input
          v-model.trim="change.key" class="input min-w-36 flex-1 font-mono" :placeholder="change.target === 'param' ? 'service_tier' : 'x-priority'"
          :aria-label="e(change.target === 'param' ? 'paramName' : 'headerName')" spellcheck="false" data-testid="change-key"
        />
        <input v-if="change.action === 'rename'" v-model.trim="change.to" class="input min-w-36 flex-1 font-mono" :placeholder="e('newName')" :aria-label="e('newName')" spellcheck="false" data-testid="change-to" />
        <div v-else-if="needsValue(change)" class="flex min-w-48 flex-1 gap-1.5">
          <input v-model="change.text" class="input min-w-0 flex-1 font-mono" :placeholder="e('value')" :aria-label="e('value')" spellcheck="false" data-testid="change-value" @input="typed(change)" />
          <select v-if="change.target === 'param'" v-model="change.kind" class="input !w-20 shrink-0 !px-2 text-xs" :aria-label="e('valueKind')" :title="e('valueKind')" data-testid="change-kind" @change="chosen.add(change.id)">
            <option v-for="kind in (['text', 'number', 'boolean', 'json'] as const)" :key="kind" :value="kind">{{ e('kinds.' + kind) }}</option>
          </select>
        </div>
      </div>
      <button v-if="changes.length > 1" type="button" class="remove" :aria-label="t('common.delete')" :title="t('common.delete')" @click="changes.splice(index, 1)"><Icon name="x" size="sm" aria-hidden="true" /></button>
    </div>
    <div class="flex flex-wrap items-baseline gap-x-4 gap-y-1">
      <button v-if="changes.length < 30" type="button" class="text-xs font-medium text-primary-700 hover:underline dark:text-primary-300" data-testid="add-change" @click="changes.push(draftChange())">+ {{ e('addChange') }}</button>
      <span class="text-xs text-gray-500 dark:text-dark-300">{{ templateHint }}</span>
    </div>
    <p v-if="changesTier" class="rounded-lg bg-amber-50 px-3 py-2 text-xs leading-relaxed text-amber-900 dark:bg-amber-500/10 dark:text-amber-200" data-testid="tier-hint">{{ e('tierHint') }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { draftChange, guessKind, headerActions, needsValue, paramActions, type DraftChange } from './rewriteDraft'

const changes = defineModel<DraftChange[]>({ required: true })
const { t } = useI18n()
const e = (key: string) => t('customUpstream.rewrite.' + key)
// The braces cannot stand in the template itself.
const templateHint = computed(() => t('customUpstream.rewrite.templateHint', { header: '{{header.x-id}}', param: '{{param.user}}' }))
// These two decide the price as well, so a price rule for the same header would charge twice.
const changesTier = computed(() => changes.value.some(change => change.target === 'param' && change.action !== 'remove' && ['service_tier', 'speed'].includes(change.action === 'rename' ? change.to : change.key)))
const actionsOf = (change: DraftChange) => change.target === 'param' ? paramActions : headerActions
function retarget(change: DraftChange) {
  if (!actionsOf(change).includes(change.action)) change.action = 'set'
}
// The kind follows the text until someone chooses one.
const chosen = new Set(changes.value.filter(change => change.text && change.kind !== guessKind(change.text)).map(change => change.id))
function typed(change: DraftChange) {
  if (!chosen.has(change.id)) change.kind = guessKind(change.text)
}
</script>

<style scoped>
.remove { @apply flex h-10 w-8 shrink-0 items-center justify-center rounded-lg text-gray-400 hover:bg-gray-100 hover:text-red-600 dark:hover:bg-dark-700; }
</style>

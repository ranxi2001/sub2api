<template>
  <div ref="root" class="space-y-2" role="group" :aria-label="t('admin.accounts.tempUnschedulable.title')" data-testid="temp-unsched-rule-list" @invalid.capture="onInvalid">
    <p class="text-xs text-gray-500 dark:text-gray-400" data-testid="temp-unsched-rule-count">
      {{ t('admin.accounts.tempUnschedulable.rulesCount', { count: rules.length }) }}
    </p>
    <TempUnschedRuleItem
      v-for="(rule, index) in rules"
      :key="keyOf(rule)"
      :rule="rule"
      :index="index"
      :total="rules.length"
      :expanded="expandedKeys.has(keyOf(rule))"
      :revealed="revealed"
      :user-id="userId"
      @toggle="toggle(keyOf(rule))"
      @move="emit('move', index, $event)"
      @remove="emit('remove', index)"
      @choose-timing="emit('choose-timing', rule, $event)"
    />
  </div>
</template>

<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { TempUnschedulableStreamTiming } from '@/types'
import { createStableObjectKeyResolver } from '@/utils/stableObjectKey'
import TempUnschedRuleItem from './TempUnschedRuleItem.vue'
import { hasTempUnschedRangeIssue, isTempUnschedRuleComplete, type TempUnschedRuleForm } from './tempUnschedRuleForm'

const props = defineProps<{
  rules: TempUnschedRuleForm[]
  userId?: number | null
}>()

// Set by the owner when a submit found invalid rows while the list might not be mounted
// (the OAuth exchange runs on another step); consumed once the rows are shown.
const revealRequested = defineModel<boolean>('reveal', { default: false })

const emit = defineEmits<{
  move: [index: number, direction: number]
  remove: [index: number]
  'choose-timing': [rule: TempUnschedRuleForm, value: TempUnschedulableStreamTiming]
}>()

const { t } = useI18n()
const root = ref<HTMLElement | null>(null)
// Expansion follows the rule object, so moving a rule keeps it open while a
// reloaded list (another account, a reset form) starts fully collapsed.
const keyOf = createStableObjectKeyResolver<TempUnschedRuleForm>('temp-unsched-rule')
const expandedKeys = ref(new Set<string>())
const revealed = ref(false)

const toggle = (key: string) => {
  const next = new Set(expandedKeys.value)
  if (next.has(key)) {
    next.delete(key)
  } else {
    next.add(key)
  }
  expandedKeys.value = next
}

let watchedRules: TempUnschedRuleForm[] = props.rules

watch(
  () => props.rules,
  (rules) => {
    watchedRules = rules
    expandedKeys.value = new Set()
    revealed.value = false
  }
)

watch(
  () => props.rules.length,
  (length, previous) => {
    // A replaced array is handled above; only appends to the same list are considered.
    if (props.rules !== watchedRules) {
      watchedRules = props.rules
      return
    }
    if (length <= previous) return
    // Presets arrive complete and stay folded so a batch of them never recreates the long
    // form; only an incomplete (blank custom) rule opens, and only the newest one.
    const newest = props.rules[length - 1]!
    if (length - previous === 1 && !isTempUnschedRuleComplete(newest)) {
      const next = new Set(expandedKeys.value)
      next.add(keyOf(newest))
      expandedKeys.value = next
    }
  }
)

const needsAttention = (rule: TempUnschedRuleForm) => !isTempUnschedRuleComplete(rule) || hasTempUnschedRangeIssue(rule)

/** Opens and highlights every rule that needs attention, scrolling to the first one. */
const revealIncomplete = async () => {
  revealed.value = true
  const next = new Set(expandedKeys.value)
  let first = false
  for (const rule of props.rules) {
    if (!needsAttention(rule)) continue
    next.add(keyOf(rule))
    first = true
  }
  expandedKeys.value = next
  if (!first) return
  await nextTick()
  const items = root.value?.querySelectorAll('[data-testid="temp-unsched-rule"][data-incomplete="true"]')
  items?.[0]?.scrollIntoView?.({ block: 'nearest' })
}

watch(
  revealRequested,
  (requested) => {
    if (!requested) return
    void revealIncomplete()
    revealRequested.value = false
  },
  { immediate: true }
)

// Native constraint validation runs before the form's submit handler. A collapsed rule's
// number input (status 99, trigger count 1001) cannot be focused while display:none, so the
// browser would swallow the submit silently: open that rule, then let the focus land on it.
// One submit fires `invalid` for every bad input; they all open, but only the first in
// document order is focused, and a later attempt locates again.
let invalidTargets: HTMLElement[] = []
let invalidFocus: Promise<void> | null = null
const onInvalid = (event: Event) => {
  const target = event.target as HTMLElement | null
  const item = target?.closest?.('[data-testid="temp-unsched-rule"]')
  if (!target || !item) return
  const index = Array.from(root.value?.querySelectorAll('[data-testid="temp-unsched-rule"]') ?? []).indexOf(item)
  const rule = index >= 0 ? props.rules[index] : undefined
  if (!rule) return
  revealed.value = true
  const next = new Set(expandedKeys.value)
  next.add(keyOf(rule))
  expandedKeys.value = next
  invalidTargets.push(target)
  invalidFocus ??= nextTick().then(() => {
    const first = invalidTargets.sort((a, b) => (a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1))[0]
    invalidTargets = []
    invalidFocus = null
    first?.focus()
    first?.scrollIntoView?.({ block: 'nearest' })
  })
}

defineExpose({ revealIncomplete })
</script>

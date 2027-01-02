import type { TempUnschedulableScope, TempUnschedulableStreamTiming } from '@/types'

/**
 * Form shape shared by the temp-unschedulable rule editor in the create and
 * edit account modals. The compact rule list only reads/writes this shape; the
 * save-time serialization stays in each modal.
 */
export interface TempUnschedRuleForm {
  error_code: number | null
  keywords: string
  duration_minutes: number | null
  description: string
  // 作用范围：account 暂停整个账号，model 只冷却本次请求的模型。
  scope: TempUnschedulableScope
  stream_timing: TempUnschedulableStreamTiming
  // 旧规则没有 stream_timing。表单可以按历史行为回显，但只有操作者改过这个选项，
  // 或规则本来就写了明确值，保存时才把 stream_timing 写回去。
  stream_timing_explicit?: boolean
  trigger_count: number
  trigger_window_minutes: number
}

export interface TempUnschedRuleChoice<T> {
  value: T
  label: string
  description: string
}

type Translate = (key: string, named?: Record<string, unknown>) => string

export const tempUnschedScopeOptions = (t: Translate): Array<TempUnschedRuleChoice<TempUnschedulableScope>> => [
  {
    value: 'model',
    label: t('admin.accounts.tempUnschedulable.scopeModel'),
    description: t('admin.accounts.tempUnschedulable.scopeModelDesc')
  },
  {
    value: 'account',
    label: t('admin.accounts.tempUnschedulable.scopeAccount'),
    description: t('admin.accounts.tempUnschedulable.scopeAccountDesc')
  }
]

export const tempUnschedStreamTimingOptions = (
  t: Translate
): Array<TempUnschedRuleChoice<TempUnschedulableStreamTiming>> => [
  {
    value: 'before_stream',
    label: t('admin.accounts.tempUnschedulable.streamTimingBefore'),
    description: t('admin.accounts.tempUnschedulable.streamTimingBeforeDesc')
  },
  {
    value: 'after_stream',
    label: t('admin.accounts.tempUnschedulable.streamTimingAfter'),
    description: t('admin.accounts.tempUnschedulable.streamTimingAfterDesc')
  }
]

export const tempUnschedStreamTimingLabel = (t: Translate, timing: TempUnschedulableStreamTiming) =>
  tempUnschedStreamTimingOptions(t).find((option) => option.value === timing)?.label ?? timing

export const tempUnschedScopeLabel = (t: Translate, scope: TempUnschedulableScope) =>
  tempUnschedScopeOptions(t).find((option) => option.value === scope)?.label ?? scope

export const splitTempUnschedKeywords = (value: string): string[] => {
  return value
    .split(/[,;]/)
    .map((item) => item.trim())
    .filter((item) => item.length > 0)
}

/**
 * Mirrors the save filter in buildTempUnschedRules: a rule is only kept with a
 * 1xx–5xx error code, a positive duration and at least one keyword. The list
 * uses it to reveal incomplete rules on a failed submit instead of silently
 * dropping them.
 */
export const isTempUnschedRuleComplete = (rule: TempUnschedRuleForm): boolean => {
  const errorCode = Number(rule.error_code)
  const duration = Number(rule.duration_minutes)
  return (
    Number.isFinite(errorCode) &&
    errorCode >= 100 &&
    errorCode <= 599 &&
    Number.isFinite(duration) &&
    duration > 0 &&
    splitTempUnschedKeywords(rule.keywords).length > 0
  )
}

const isBlank = (value: unknown) => value == null || value === ''

/**
 * Trigger count (1–1000) and window (≥1) the number inputs enforce with min/max. A blank
 * keeps the original default; any other value is reported as typed so the summary never
 * dresses 0 or 1001 up as a normal 1. Save-time clamping is untouched.
 */
export const hasTempUnschedRangeIssue = (rule: TempUnschedRuleForm): boolean => {
  const count = rule.trigger_count
  const window = rule.trigger_window_minutes
  if (!isBlank(count)) {
    const num = Number(count)
    if (!Number.isFinite(num) || num < 1 || num > 1000) return true
  }
  if (!isBlank(window)) {
    const num = Number(window)
    if (!Number.isFinite(num) || num < 1) return true
  }
  return false
}

/** Blank keeps the saved default; anything else is shown exactly as typed. */
export const tempUnschedSummaryNumber = (value: unknown, fallback: number | string): number | string => {
  if (isBlank(value)) return fallback
  const num = Number(value)
  return Number.isFinite(num) ? num : '—'
}

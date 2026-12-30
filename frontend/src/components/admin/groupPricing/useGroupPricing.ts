import { computed, ref, watch } from 'vue'
import { adminAPI } from '@/api/admin'
import type { AdminGroup, GroupPlatform } from '@/types'
import { GROUP_PLATFORM_OPTIONS } from '@/constants/platforms'
import { draftFor, modelOptions, pending, pricingIssue, replaceRule, validModel, type PriceDraft } from './groupPrice'

export interface PricingRow {
  group: AdminGroup
  draft: PriceDraft
  failure: '' | 'conflict' | 'saveError'
}

export function useGroupPricing(onSaved: () => void) {
  const show = ref(false)
  const loading = ref(false)
  const failed = ref(false)
  const saving = ref(false)
  const refreshing = ref(false)
  const busy = computed(() => saving.value || refreshing.value)
  const saved = ref(0)
  const refreshFailed = ref(false)
  const rows = ref<PricingRow[]>([])
  const model = ref('')
  const groupFilter = ref('')
  const platform = ref<GroupPlatform | ''>('')
  const selectedId = ref<number>()
  const suggested = ref<string[]>([])
  let loadId = 0
  let suggestionId = 0

  const platforms = computed(() => GROUP_PLATFORM_OPTIONS.filter(p => rows.value.some(row => row.group.platform === p.value)))
  const choices = computed(() => {
    const names = modelOptions(rows.value.map(row => row.group))
    return [...new Set([...names, ...suggested.value])].map(value => ({ value, label: value }))
  })
  const filtered = computed(() => {
    const text = groupFilter.value.trim().toLowerCase()
    return rows.value.filter(({group}) => (!platform.value || group.platform === platform.value) &&
      (!text || group.name.toLowerCase().includes(text) || String(group.id) === text))
  })
  const selected = computed(() => filtered.value.find(row => row.group.id === selectedId.value) ?? filtered.value[0])
  const changes = computed(() => rows.value.filter(row => pending(row.draft)))
  const canSave = computed(() => !busy.value && changes.value.length > 0 &&
    changes.value.every(row => !pricingIssue(row.draft) && row.failure !== 'conflict'))

  watch(platform, async value => {
    const id = ++suggestionId
    suggested.value = []
    if (!value) return
    try {
      const names = await adminAPI.groups.getModelAllowlistCandidates(0, value)
      if (id === suggestionId) suggested.value = names.filter(validModel)
    } catch {
      // Suggestions are optional. Exact names and configured models remain available.
    }
  })

  function choose(value: unknown) {
    if (busy.value || changes.value.length) return
    refreshFailed.value = false
    model.value = String(value ?? '').trim()
    saved.value = 0
    for (const row of rows.value) {
      row.draft = draftFor(row.group, model.value)
      row.failure = ''
    }
    // Group order stays stable while editing. Keep explicitly priced groups first.
    rows.value.sort((a, b) => Number(!!b.draft.rule) - Number(!!a.draft.rule))
    selectedId.value = filtered.value[0]?.group.id
  }

  async function open(initialPlatform: GroupPlatform | '') {
    const id = ++loadId
    show.value = loading.value = true
    rows.value = []
    model.value = groupFilter.value = ''
    platform.value = initialPlatform
    failed.value = refreshFailed.value = false
    saved.value = 0
    try {
      const groups = await adminAPI.groups.getAllIncludingInactive()
      if (id !== loadId) return
      rows.value = groups.map(group => ({group, draft: draftFor(group, ''), failure: ''}))
      if (!platforms.value.some(p => p.value === platform.value)) platform.value = ''
      choose(modelOptions(filtered.value.map(row => row.group))[0])
    } catch {
      if (id === loadId) failed.value = true
    } finally {
      if (id === loadId) loading.value = false
    }
  }

  function close() {
    if (busy.value) return
    loadId++
    show.value = false
    platform.value = ''
    rows.value = []
  }

  function reveal(row: PricingRow) {
    refreshFailed.value = false
    if (!filtered.value.includes(row)) {
      platform.value = ''
      groupFilter.value = ''
    }
    selectedId.value = row.group.id
  }

  function change(row: PricingRow, draft: PriceDraft) {
    row.draft = draft
    if (row.failure !== 'conflict') row.failure = ''
    saved.value = 0
  }

  async function reload(row: PricingRow) {
    if (busy.value) return
    refreshing.value = true
    refreshFailed.value = false
    try {
      const group = await adminAPI.groups.getById(row.group.id)
      row.group = group
      row.draft = draftFor(group, model.value)
      row.failure = ''
      return group
    } catch {
      refreshFailed.value = true
    } finally {
      refreshing.value = false
    }
  }

  async function save() {
    if (!canSave.value) return
    refreshFailed.value = false
    saving.value = true
    saved.value = 0
    let firstFailed: PricingRow | undefined
    try {
      for (const row of changes.value) {
        try {
          const current = await adminAPI.groups.getById(row.group.id)
          const pricing = replaceRule(row.group, current, model.value, row.draft)
          const group = await adminAPI.groups.update(current.id, { model_pricing: pricing })
          row.group = group
          row.draft = draftFor(group, model.value)
          row.failure = ''
          saved.value++
        } catch (error) {
          row.failure = error instanceof Error && error.message === 'conflict' ? 'conflict' : 'saveError'
          firstFailed ??= row
        }
      }
      if (firstFailed) reveal(firstFailed)
      if (saved.value) onSaved()
      return firstFailed
    } finally {
      saving.value = false
    }
  }

  return { show, loading, failed, saving, refreshing, busy, saved, rows, model, groupFilter, platform, platforms, choices,
    filtered, selected, changes, canSave, open, choose, close, reveal, change, save, reload, refreshFailed }
}

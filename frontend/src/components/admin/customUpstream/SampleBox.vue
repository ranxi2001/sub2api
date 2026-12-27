<template>
  <section class="rounded-xl border border-gray-200 dark:border-dark-700" :data-testid="'sample-' + name">
    <header class="flex flex-wrap items-center gap-2 border-b border-gray-100 px-3 py-2 dark:border-dark-700">
      <h4 class="text-sm font-medium">{{ title }}</h4>
      <span class="ml-auto" />
      <button v-if="parsed" type="button" class="link" data-testid="sample-toggle" @mousedown.prevent @click="editing = !editing">{{ e(editing ? 'showFields' : 'editText') }}</button>
      <slot name="actions" />
    </header>
    <textarea
      v-if="editing || !parsed" v-model="text" rows="5" spellcheck="false" class="block w-full resize-y border-0 bg-transparent px-3 py-2 font-mono text-xs focus:outline-none focus:ring-0"
      :placeholder="placeholder" :aria-label="title" data-testid="sample-text" @focus="editing = true" @blur="finish" @paste="pasted"
    />
    <ul v-else class="max-h-72 overflow-y-auto py-1 font-mono text-xs" data-testid="sample-fields">
      <li v-for="row in rows" :key="row.path + row.depth" :style="{ paddingLeft: 0.75 + row.depth * 1 + 'rem' }" class="pr-3">
        <component
          :is="usesOf(row).length ? 'button' : 'div'" :type="usesOf(row).length ? 'button' : undefined" class="row" :class="{ chosen: open === row.path }"
          :data-path="row.path" @click="choose(row)"
        >
          <span class="text-gray-500 dark:text-dark-300">{{ row.key }}</span>
          <span v-if="row.kind === 'value'" class="min-w-0 truncate" :class="typeof row.value === 'string' ? 'text-emerald-700 dark:text-emerald-300' : 'text-sky-700 dark:text-sky-300'">{{ JSON.stringify(row.value) }}</span>
          <span v-else class="text-gray-400 dark:text-dark-400">{{ sizeOf(row) }}</span>
          <span v-for="mark in marksOf(row)" :key="mark" class="mark">{{ mark }}</span>
        </component>
        <div v-if="open === row.path" class="flex flex-wrap items-center gap-1.5 py-1.5 font-sans" data-testid="use-as">
          <span class="text-gray-500 dark:text-dark-300">{{ e('useAs') }}</span>
          <button v-for="use in usesOf(row)" :key="use.field" type="button" class="use" :data-testid="'use-' + use.field" @click="pick(row, use.field)">{{ use.label }}</button>
        </div>
      </li>
    </ul>
    <p v-if="text.trim() && !parsed" class="px-3 pb-2 text-xs text-red-600 dark:text-red-300">{{ e('notJson') }}</p>
    <slot />
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PathField, SampleName } from './customApiDraft'
import { jsonRows, parseJson, type JsonRow } from './jsonFields'

export interface FieldUse {
  field: PathField
  label: string
  path: string
  /** Lists can be counted. */
  counts?: boolean
}
const text = defineModel<string>({ required: true })
const props = defineProps<{
  name: SampleName
  title: string
  placeholder: string
  uses: FieldUse[]
  /** A click fills in this field at once. */
  picking?: PathField
}>()
const emit = defineEmits<{ pick: [field: PathField, path: string]; changed: [] }>()
const { t } = useI18n()
const e = (key: string) => t('customUpstream.editor.' + key)

const editing = ref(false)
const open = ref('')
const parsed = computed(() => {
  const found = parseJson(text.value)
  return typeof found?.value === 'object' && found.value !== null ? found : undefined
})
const rows = computed(() => parsed.value ? jsonRows(parsed.value.value) : [])
const active = computed(() => props.uses.find(use => use.field === props.picking))
watch(active, use => { if (use) editing.value = false })

const usesOf = (row: JsonRow) => !row.pickable || row.kind === 'object' ? [] : props.uses.filter(use => row.kind === 'value' || use.counts)
// Two closing braces in a row would end the expression in the template.
const sizeOf = (row: JsonRow) => row.kind === 'array' ? `[${row.size}]` : `{${row.size}}`
const pathOf = (row: JsonRow) => row.kind === 'array' ? row.path + '.#' : row.path
const marksOf = (row: JsonRow) => props.uses.filter(use => use.path && use.path === pathOf(row)).map(use => use.label)

function choose(row: JsonRow) {
  const uses = usesOf(row)
  if (!uses.length) return
  if (active.value && uses.includes(active.value)) pick(row, active.value.field)
  else open.value = open.value === row.path ? '' : row.path
}
function pick(row: JsonRow, field: PathField) {
  open.value = ''
  emit('pick', field, pathOf(row))
}
// The fields replace the text once someone is done with it, never while typing.
let known = text.value
function finish() {
  if (!parsed.value) return
  editing.value = false
  if (text.value === known) return
  known = text.value
  emit('changed')
}
async function pasted() {
  await nextTick()
  finish()
}
</script>

<style scoped>
.link { @apply text-xs font-medium text-primary-700 hover:underline dark:text-primary-300; }
.row { @apply flex w-full min-w-0 items-baseline gap-2 rounded px-1 py-0.5 text-left; }
button.row { @apply hover:bg-primary-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 dark:hover:bg-primary-500/10; }
.row.chosen { @apply bg-primary-50 dark:bg-primary-500/10; }
.mark { @apply shrink-0 rounded bg-primary-100 px-1.5 font-sans text-[11px] text-primary-800 dark:bg-primary-500/20 dark:text-primary-200; }
.use { @apply rounded-md border border-gray-200 px-2 py-0.5 text-xs hover:border-primary-400 hover:text-primary-700 dark:border-dark-600 dark:hover:text-primary-200; }
</style>

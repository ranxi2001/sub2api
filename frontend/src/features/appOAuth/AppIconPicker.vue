<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import AppIcon from './AppIcon.vue'
import { builtin, colors, convertIcon, groups, isIconURL, uploadPrefix } from './appIcons'

const { t } = useI18n()
const value = defineModel<string>({ default: '' })
const modes = ['icons', 'upload', 'url'] as const
const mode = ref<typeof modes[number]>('icons')
const open = ref(false)
const query = ref('')
const name = ref('sparkles')
const color = ref(colors[0])
const url = ref('')
const upload = ref('')
const input = ref<HTMLInputElement>()
const failed = ref(false)
const invalid = ref(false)
const busy = ref(false)
let sequence = 0
const draft = computed(() => {
  if (mode.value === 'upload') return upload.value
  if (mode.value === 'url') return isIconURL(url.value) ? url.value : ''
  return `builtin:${name.value}:${color.value}`
})
watch(draft, () => { failed.value = false })
const results = computed(() => Object.entries(groups).map(([key, icons]) => {
  const title = t(`apps.iconGroups.${key}`)
  return { title, items: icons.filter(id => `${title} ${id}`.toLowerCase().includes(query.value.trim().toLowerCase())) }
}).filter(group => group.items.length))

function edit() {
  sequence++
  busy.value = invalid.value = failed.value = false
  query.value = ''
  const current = builtin(value.value)
  name.value = current?.name ?? 'sparkles'
  color.value = current?.color ?? colors[0]
  url.value = isIconURL(value.value) ? value.value : ''
  upload.value = value.value.startsWith(uploadPrefix) ? value.value : ''
  mode.value = url.value ? 'url' : upload.value ? 'upload' : 'icons'
  open.value = true
}
async function receive(file?: File) {
  if (!file) return
  const id = ++sequence
  busy.value = true
  invalid.value = false
  upload.value = ''
  try {
    const result = await convertIcon(file)
    if (id === sequence) upload.value = result
  } catch {
    if (id === sequence) invalid.value = true
  } finally {
    if (id === sequence) busy.value = false
  }
}
watch(open, (shown, _, onCleanup) => {
  if (!shown) return
  function paste(event: ClipboardEvent) {
    const file = event.clipboardData?.files[0]
    if (!file || mode.value !== 'upload') return
    event.preventDefault()
    void receive(file)
  }
  document.addEventListener('paste', paste)
  onCleanup(() => document.removeEventListener('paste', paste))
})
</script>

<template>
  <div>
    <span class="mb-1.5 flex items-center gap-2 font-medium">{{ t('apps.icon') }}<slot /></span>
    <div class="flex items-center gap-3">
      <button type="button" class="flex items-center gap-3 text-primary-600 dark:text-primary-400" @click="edit">
        <AppIcon :value="value" />{{ t('apps.chooseIcon') }}<Icon name="edit" size="sm" />
      </button>
      <button v-if="value" type="button" class="p-1 text-gray-500 hover:text-red-600" :title="t('common.remove')" @click="value = ''"><Icon name="trash" size="sm" /></button>
    </div>
    <BaseDialog v-if="open" show :z-index="60" :title="t('apps.chooseIcon')" @close="open = false">
      <div class="space-y-4 text-sm text-gray-900 dark:text-gray-100">
        <div class="grid grid-cols-3 rounded-lg bg-gray-100 p-1 dark:bg-dark-900">
          <button v-for="key in modes" :key="key" type="button" :aria-pressed="mode === key" :data-source="key"
            class="rounded-md py-2 font-medium" :class="mode === key ? 'bg-white text-primary-600 shadow-sm dark:bg-dark-700 dark:text-primary-300' : 'text-gray-500'"
            @click="mode = key">{{ t(`apps.icon_modes.${key}`) }}</button>
        </div>
        <div class="flex items-center gap-4">
          <AppIcon :value="draft" size="lg" @failed="failed = true" />
          <div v-if="mode === 'icons'" class="space-y-2">
            <p class="text-xs text-gray-500">{{ t('apps.iconColor') }}</p>
            <div class="grid grid-cols-3 gap-2 sm:grid-cols-6">
              <button v-for="swatch in colors" :key="swatch" type="button" :aria-label="swatch" :aria-pressed="color === swatch"
                class="flex h-8 w-8 items-center justify-center rounded-full text-white" :style="{ backgroundColor: swatch }"
                @click="color = swatch"><Icon v-if="color === swatch" name="check" size="sm" /></button>
            </div>
          </div>
          <p v-else class="text-xs leading-5 text-gray-500 dark:text-dark-300">{{ t(mode === 'upload' ? 'apps.iconUploadHelp' : 'apps.iconLinkHelp') }}</p>
        </div>
        <template v-if="mode === 'icons'">
          <input v-model="query" type="search" class="input" :placeholder="t('apps.searchIcons')" :aria-label="t('apps.searchIcons')">
          <div class="space-y-2">
            <div v-for="group in results" :key="group.title">
              <p class="mb-1 text-xs text-gray-500 dark:text-dark-400">{{ group.title }}</p>
              <div class="grid grid-cols-8 gap-1">
                <button v-for="id in group.items" :key="id" type="button" :title="id" :aria-pressed="name === id"
                  class="flex h-9 !min-w-0 items-center justify-center rounded-md hover:bg-gray-100 dark:hover:bg-dark-700"
                  :style="name === id ? { backgroundColor: color, color: 'white' } : {}" @click="name = id"><Icon :name="id" /></button>
              </div>
            </div>
            <p v-if="!results.length" class="py-3 text-center text-gray-500">{{ t('apps.empty') }}</p>
          </div>
        </template>
        <template v-else-if="mode === 'upload'">
          <input ref="input" type="file" hidden accept="image/png,image/jpeg,image/webp" @change="receive(input?.files?.[0]); input!.value = ''">
          <button type="button" class="flex w-full flex-col items-center gap-3 rounded-lg border-2 border-dashed border-primary-300 bg-primary-50 py-10 text-primary-700 dark:bg-dark-800 dark:text-primary-300"
            :aria-busy="busy" @click="input?.click()" @dragover.prevent @drop.prevent="receive($event.dataTransfer?.files[0])">
            <Icon name="upload" size="xl" />{{ t('apps.dropIcon') }}
          </button>
          <p v-if="invalid" role="alert" class="text-red-600">{{ t('apps.iconUploadInvalid') }}</p>
        </template>
        <template v-else>
          <input v-model.trim="url" type="url" class="input" :aria-label="t('apps.icon_modes.url')" :placeholder="t('apps.iconUrlPlaceholder')">
          <p v-if="url && !draft" role="alert" class="text-red-600">{{ t('apps.invalidIconURL') }}</p>
        </template>
        <p v-if="failed" role="status" class="text-amber-600">{{ t('apps.iconLoadFailed') }}</p>
      </div>
      <template #footer>
        <button type="button" class="btn btn-secondary" @click="open = false">{{ t('common.cancel') }}</button>
        <button type="button" class="btn btn-primary" :disabled="!draft" @click="value = draft; open = false">{{ t('apps.applyIconUrl') }}</button>
      </template>
    </BaseDialog>
  </div>
</template>

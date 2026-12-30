<template>
  <div ref="root" :class="hideTrigger ? 'contents' : 'relative'" @keydown.esc="closeAndFocus">
    <button v-if="!hideTrigger" ref="trigger" type="button" class="btn-ghost btn-icon" :aria-label="label" :title="label" :aria-expanded="open" aria-controls="customer-theme-picker" @click="toggle">
      <Icon name="sun" size="md" />
    </button>
    <div v-if="open" id="customer-theme-picker" class="fixed right-2 top-16 z-50 mt-2 w-72 sm:absolute sm:right-0 sm:top-full max-w-[calc(100vw-1rem)] rounded-xl border border-gray-200 bg-white p-4 shadow-xl dark:border-dark-700 dark:bg-dark-900">
      <fieldset>
        <legend class="mb-3 font-semibold">{{ label }}</legend>
        <label class="mb-3 flex cursor-pointer items-center gap-2 text-sm">
          <input type="radio" name="customer-preset" :checked="preset === null" @change="setPreset(null)">
          {{ zh ? '跟随站点主题' : 'Site default' }}
        </label>
        <div class="grid grid-cols-2 gap-2">
          <label v-for="item in THEME_PRESETS" :key="item.id" class="flex min-h-11 cursor-pointer items-center gap-2 rounded-lg border border-gray-200 p-2 text-sm dark:border-dark-700" :style="{ borderColor: preset === item.id ? swatch(item) : undefined }">
            <input type="radio" name="customer-preset" :value="item.id" :checked="preset === item.id" @change="setPreset(item.id)">
            <span class="h-3 w-3 shrink-0 rounded-full" :style="{ background: swatch(item) }" aria-hidden="true" />
            {{ zh ? item.zh : item.en }}
          </label>
        </div>
      </fieldset>
      <fieldset class="mt-4 border-t border-gray-200 pt-3 dark:border-dark-700">
        <legend class="px-1 text-sm">{{ zh ? '明暗模式' : 'Color mode' }}</legend>
        <div class="flex flex-wrap gap-3">
          <label class="flex min-h-10 cursor-pointer items-center gap-1 text-sm">
            <input type="radio" name="customer-mode" :checked="override === null" @change="setPreference(null)">
            {{ zh ? '站点默认' : 'Site default' }}
          </label>
          <label v-for="mode in modes" :key="mode.id" class="flex min-h-10 cursor-pointer items-center gap-1 text-sm">
            <input type="radio" name="customer-mode" :checked="override === mode.id" @change="setPreference(mode.id)">
            {{ zh ? mode.zh : mode.en }}
          </label>
        </div>
      </fieldset>
      <p class="mt-2 text-xs text-gray-500 dark:text-gray-400">{{ zh ? '仅保存在当前浏览器。可随时恢复站点主题。' : 'Saved in this browser. Restore the site theme at any time.' }}</p>
    </div>
  </div>
</template>
<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { THEME_PRESETS, useSiteColorMode, useSiteTheme } from '@/composables/useSiteTheme'
import { paletteHex } from '@/theme/palettes'
const props = withDefaults(defineProps<{ hideTrigger?: boolean }>(), { hideTrigger: false })
const { locale } = useI18n()
const zh = computed(() => locale.value.startsWith('zh'))
const label = computed(() => zh.value ? '外观与主题' : 'Appearance and themes')
const { preset, setPreset } = useSiteTheme()
const { override, setPreference } = useSiteColorMode()
const open = ref(false)
const root = ref<HTMLElement | null>(null)
const trigger = ref<HTMLButtonElement | null>(null)
const modes = [{ id: 'light', zh: '浅色', en: 'Light' }, { id: 'dark', zh: '深色', en: 'Dark' }, { id: 'system', zh: '系统', en: 'System' }] as const
const swatch = (item: typeof THEME_PRESETS[number]) => paletteHex(item.primary === 'black' ? 'neutral' : item.primary, 600)
async function openPicker() {
  open.value = true
  await nextTick()
  root.value?.querySelector<HTMLInputElement>('input:checked')?.focus()
}
async function toggle() {
  open.value = !open.value
  if (open.value) { await nextTick(); root.value?.querySelector<HTMLInputElement>('input:checked')?.focus() }
}
function closeAndFocus() { open.value = false; if (!props.hideTrigger) trigger.value?.focus() }
function outside(event: PointerEvent) { if (open.value && !root.value?.contains(event.target as Node)) open.value = false }
onMounted(() => document.addEventListener('pointerdown', outside))
onBeforeUnmount(() => document.removeEventListener('pointerdown', outside))
defineExpose({ openPicker, toggle })
</script>

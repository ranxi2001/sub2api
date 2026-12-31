<template>
  <div
    class="mt-3 rounded-lg border border-gray-200/80 bg-gray-50/70 p-3.5 dark:border-dark-600/80 dark:bg-dark-800/60"
    :data-testid="`site-theme-custom-${kind}`"
  >
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex items-center gap-2">
        <span class="text-xs font-medium text-gray-800 dark:text-gray-200">
          {{ t(kind === 'primary' ? 'admin.settings.siteTheme.customPrimaryTitle' : 'admin.settings.siteTheme.customNeutralTitle') }}
        </span>
        <span
          v-if="isCustom"
          class="inline-flex items-center gap-1 rounded px-1.5 py-0.5 font-mono text-[11px] font-medium bg-gray-200/80 text-gray-800 dark:bg-dark-700 dark:text-gray-100"
        >
          {{ t('admin.settings.siteTheme.customActive') }} · {{ activeHex }}
        </span>
      </div>

      <div class="flex items-center gap-2">
        <label class="site-theme-native-picker" :title="t('admin.settings.siteTheme.pickColor')">
          <input
            type="color"
            :value="activeHex"
            :disabled="disabled"
            :aria-label="t(kind === 'primary' ? 'admin.settings.siteTheme.customPrimaryPicker' : 'admin.settings.siteTheme.customNeutralPicker')"
            :data-testid="`site-theme-color-input-${kind}`"
            class="site-theme-native-color-input"
            @input="onNativeColorInput"
          />
          <span
            class="site-theme-native-swatch"
            :style="{ backgroundColor: activeHex }"
            aria-hidden="true"
          />
        </label>

        <input
          type="text"
          :value="hexText"
          :disabled="disabled"
          maxlength="7"
          spellcheck="false"
          autocomplete="off"
          inputmode="text"
          placeholder="#685aa6"
          :aria-label="t(kind === 'primary' ? 'admin.settings.siteTheme.customPrimaryHex' : 'admin.settings.siteTheme.customNeutralHex')"
          :aria-invalid="hexInvalid ? 'true' : undefined"
          :data-testid="`site-theme-hex-input-${kind}`"
          class="w-24 rounded-md border px-2 py-1 font-mono text-xs transition-colors bg-white text-gray-900 dark:bg-dark-900 dark:text-gray-100"
          :class="hexInvalid
            ? 'border-red-500 focus:border-red-500 dark:border-red-400'
            : 'border-gray-300 focus:border-gray-900 dark:border-dark-600 dark:focus:border-white'"
          @input="onHexTextInput"
          @blur="onHexTextBlur"
          @keydown.enter.prevent="commitHexText"
        />
      </div>
    </div>

    <div class="mt-3 grid gap-2.5 sm:grid-cols-2" :class="kind === 'primary' ? 'lg:grid-cols-3' : ''">
      <div class="space-y-1">
        <div class="flex items-center justify-between text-[11px] text-gray-600 dark:text-gray-300">
          <label :for="`site-theme-hue-${kind}`">{{ t('admin.settings.siteTheme.hue') }}</label>
          <span class="font-mono tabular-nums">{{ hue }}°</span>
        </div>
        <input
          :id="`site-theme-hue-${kind}`"
          type="range"
          min="0"
          max="360"
          step="1"
          :value="hue"
          :disabled="disabled"
          :aria-valuetext="`${hue}°`"
          :data-testid="`site-theme-hue-${kind}`"
          class="site-theme-slider site-theme-slider-hue"
          :style="{ '--thumb-color': hslCss(hue, Math.max(sat, 65), 50) }"
          @input="onHueInput"
        />
      </div>

      <div class="space-y-1">
        <div class="flex items-center justify-between text-[11px] text-gray-600 dark:text-gray-300">
          <label :for="`site-theme-sat-${kind}`">
            {{ t(kind === 'primary' ? 'admin.settings.siteTheme.saturation' : 'admin.settings.siteTheme.tintStrength') }}
          </label>
          <span class="font-mono tabular-nums">{{ sat }}%</span>
        </div>
        <input
          :id="`site-theme-sat-${kind}`"
          type="range"
          min="0"
          max="100"
          step="1"
          :value="sat"
          :disabled="disabled"
          :aria-valuetext="`${sat}%`"
          :data-testid="`site-theme-sat-${kind}`"
          class="site-theme-slider"
          :style="{
            '--slider-track-bg': `linear-gradient(to right, ${hslCss(hue, 0, kind === 'primary' ? light : 50)}, ${hslCss(hue, 100, kind === 'primary' ? light : 50)})`,
            '--thumb-color': hslCss(hue, sat, kind === 'primary' ? light : 50)
          }"
          @input="onSatInput"
        />
      </div>

      <div v-if="kind === 'primary'" class="space-y-1">
        <div class="flex items-center justify-between text-[11px] text-gray-600 dark:text-gray-300">
          <label :for="`site-theme-light-${kind}`">{{ t('admin.settings.siteTheme.lightness') }}</label>
          <span class="font-mono tabular-nums">{{ light }}%</span>
        </div>
        <input
          :id="`site-theme-light-${kind}`"
          type="range"
          min="18"
          max="82"
          step="1"
          :value="light"
          :disabled="disabled"
          :aria-valuetext="`${light}%`"
          :data-testid="`site-theme-light-${kind}`"
          class="site-theme-slider"
          :style="{
            '--slider-track-bg': `linear-gradient(to right, ${hslCss(hue, sat, 18)}, ${hslCss(hue, sat, 50)}, ${hslCss(hue, sat, 82)})`,
            '--thumb-color': hslCss(hue, sat, light)
          }"
          @input="onLightInput"
        />
      </div>
    </div>

    <div class="mt-3">
      <div class="flex items-center justify-between text-[11px] text-gray-500 dark:text-gray-400">
        <span>{{ t('admin.settings.siteTheme.generatedScale') }}</span>
        <span v-if="kind === 'primary'" class="font-mono tabular-nums">
          {{ t('admin.settings.siteTheme.contrastBadge', { ratio: lightButtonContrast }) }}
        </span>
        <span v-else>{{ t('admin.settings.siteTheme.neutralTintHint') }}</span>
      </div>
      <div
        class="mt-1.5 grid grid-cols-11 overflow-hidden rounded-md border border-gray-200 dark:border-dark-600"
        :data-testid="`site-theme-scale-${kind}`"
      >
        <div
          v-for="item in shadePreview"
          :key="item.shade"
          class="site-theme-scale-cell h-4"
          :style="{ backgroundColor: item.hex }"
          :title="`${item.shade}: ${item.hex}`"
        />
      </div>
      <div class="mt-1 flex justify-between font-mono text-[10px] text-gray-400 dark:text-gray-500" aria-hidden="true">
        <span>50</span>
        <span>400</span>
        <span>700</span>
        <span>950</span>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  PALETTE_SHADES,
  hexToHsl,
  hslToHex,
  isHexColor,
  normalizeHexColor,
  paletteHex,
  wcagContrastRatio,
  type HexColor,
  type PaletteColorRef,
  type PaletteKind
} from '@/theme/palettes'

const props = defineProps<{
  modelValue: PaletteColorRef
  fallbackSeed: HexColor
  kind: PaletteKind
  disabled?: boolean
}>()

const emit = defineEmits<{
  'update:modelValue': [value: HexColor]
}>()

const { t } = useI18n()

const isCustom = computed(() => isHexColor(props.modelValue))
const activeHex = computed<HexColor>(() => (isHexColor(props.modelValue) ? normalizeHexColor(props.modelValue)! : props.fallbackSeed))

const initialHsl = hexToHsl(activeHex.value)
const hue = ref(initialHsl[0])
const sat = ref(initialHsl[1])
const light = ref(Math.min(82, Math.max(18, initialHsl[2])))
const hexText = ref<string>(activeHex.value)
const hexInvalid = ref(false)
let lastEmittedHex: HexColor | null = null

watch(
  activeHex,
  (next) => {
    hexText.value = next
    hexInvalid.value = false
    if (next === lastEmittedHex) return
    const [h, s, l] = hexToHsl(next)
    if (s > 0) hue.value = h
    sat.value = s
    light.value = Math.min(82, Math.max(18, l))
  },
  { immediate: true }
)

const previewRef = computed<PaletteColorRef>(() => (isCustom.value ? activeHex.value : props.modelValue))

const shadePreview = computed(() =>
  PALETTE_SHADES.map((shade) => ({
    shade,
    hex: paletteHex(previewRef.value, shade, props.kind)
  }))
)

const lightButtonContrast = computed(() => {
  const shade700 = paletteHex(previewRef.value, 700, 'primary')
  return wcagContrastRatio(shade700, '#ffffff').toFixed(1)
})

function hslCss(h: number, s: number, l: number): string {
  return `hsl(${h} ${s}% ${l}%)`
}

function emitHex(hex: HexColor) {
  lastEmittedHex = hex
  hexText.value = hex
  hexInvalid.value = false
  emit('update:modelValue', hex)
}

function emitFromSliders() {
  const targetLight = props.kind === 'primary' ? light.value : 50
  emitHex(hslToHex(hue.value, sat.value, targetLight))
}

function onHueInput(event: Event) {
  hue.value = Number((event.target as HTMLInputElement).value)
  if (sat.value === 0) sat.value = props.kind === 'primary' ? 50 : 35
  emitFromSliders()
}

function onSatInput(event: Event) {
  sat.value = Number((event.target as HTMLInputElement).value)
  emitFromSliders()
}

function onLightInput(event: Event) {
  light.value = Number((event.target as HTMLInputElement).value)
  emitFromSliders()
}

function onNativeColorInput(event: Event) {
  const normalized = normalizeHexColor((event.target as HTMLInputElement).value)
  if (!normalized) return
  const [h, s, l] = hexToHsl(normalized)
  if (s > 0) hue.value = h
  sat.value = s
  light.value = Math.min(82, Math.max(18, l))
  emitHex(normalized)
}

function parseUserHex(raw: string): HexColor | null {
  const trimmed = raw.trim()
  const candidate = trimmed.startsWith('#') ? trimmed : `#${trimmed}`
  return normalizeHexColor(candidate)
}

function onHexTextInput(event: Event) {
  const raw = (event.target as HTMLInputElement).value
  hexText.value = raw
  const normalized = parseUserHex(raw)
  if (normalized) {
    const [h, s, l] = hexToHsl(normalized)
    if (s > 0) hue.value = h
    sat.value = s
    light.value = Math.min(82, Math.max(18, l))
    emitHex(normalized)
  } else {
    hexInvalid.value = raw.trim().length > 0
  }
}

function commitHexText() {
  const normalized = parseUserHex(hexText.value)
  if (normalized) {
    const [h, s, l] = hexToHsl(normalized)
    if (s > 0) hue.value = h
    sat.value = s
    light.value = Math.min(82, Math.max(18, l))
    emitHex(normalized)
  } else {
    hexText.value = activeHex.value
    hexInvalid.value = false
  }
}

function onHexTextBlur() {
  commitHexText()
}
</script>

<style>
.site-theme-native-picker {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.875rem;
  height: 1.75rem;
  cursor: pointer;
}
.site-theme-native-color-input {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  opacity: 0;
  cursor: pointer;
}
.site-theme-native-color-input:disabled {
  cursor: not-allowed;
}
.site-theme-native-swatch {
  display: block;
  width: 1.75rem;
  height: 1.75rem;
  border-radius: 0.375rem;
  border: 1px solid rgb(0 0 0 / 0.16);
  forced-color-adjust: none;
  pointer-events: none;
}
.dark .site-theme-native-swatch {
  border-color: rgb(255 255 255 / 0.22);
}
.site-theme-native-color-input:focus-visible + .site-theme-native-swatch {
  outline: 2px solid var(--ui-primary, #0f766e);
  outline-offset: 2px;
}

.site-theme-slider {
  --slider-track-size: 0.5rem;
  --slider-thumb-size: 1rem;
  --slider-track-bg: #d4d4d8;
  --thumb-color: #685aa6;

  appearance: none;
  -webkit-appearance: none;
  width: 100%;
  height: 1.75rem;
  margin: 0;
  padding: 0;
  border: 0;
  background: transparent;
  cursor: pointer;
  forced-color-adjust: none;
}
.site-theme-slider:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
.site-theme-slider-hue {
  --slider-track-bg: linear-gradient(
    to right,
    #e11d48 0%,
    #ea580c 14%,
    #eab308 26%,
    #16a34a 40%,
    #06b6d4 54%,
    #2563eb 68%,
    #7c3aed 82%,
    #db2777 92%,
    #e11d48 100%
  );
}

/* WebKit/Blink slider rules (kept separate from Firefox per spec). */
.site-theme-slider::-webkit-slider-runnable-track {
  height: var(--slider-track-size);
  border-radius: 9999px;
  background: var(--slider-track-bg);
  box-shadow: inset 0 0 0 1px rgb(0 0 0 / 0.12);
}
.site-theme-slider::-webkit-slider-thumb {
  -webkit-appearance: none;
  appearance: none;
  width: var(--slider-thumb-size);
  height: var(--slider-thumb-size);
  margin-top: calc((var(--slider-track-size) - var(--slider-thumb-size)) / 2);
  border-radius: 9999px;
  border: 2px solid #ffffff;
  background: var(--thumb-color);
  box-shadow: 0 1px 3px rgb(0 0 0 / 0.35);
}

/* Firefox slider rules. */
.site-theme-slider::-moz-range-track {
  height: var(--slider-track-size);
  border: 0;
  border-radius: 9999px;
  background: var(--slider-track-bg);
  box-shadow: inset 0 0 0 1px rgb(0 0 0 / 0.12);
}
.site-theme-slider::-moz-range-thumb {
  width: var(--slider-thumb-size);
  height: var(--slider-thumb-size);
  border-radius: 9999px;
  border: 2px solid #ffffff;
  background: var(--thumb-color);
  box-shadow: 0 1px 3px rgb(0 0 0 / 0.35);
}

.site-theme-slider:focus-visible {
  outline: 2px solid var(--ui-primary, #0f766e);
  outline-offset: 2px;
  border-radius: 0.375rem;
}

.site-theme-scale-cell {
  forced-color-adjust: none;
}
</style>

<template>
  <div class="connect-release space-y-2.5 border-t border-gray-200/80 pt-3 dark:border-dark-600/80" aria-live="polite">
    <p class="text-xs font-semibold text-gray-900 dark:text-gray-100">{{ t('connectHub.chooseComputer') }}</p>

    <div class="flex flex-wrap gap-2">
      <button
        v-for="variant in orderedVariants"
        :key="variant.id"
        type="button"
        :aria-pressed="variant.id === activeVariant.id"
        class="inline-flex min-h-[34px] items-center gap-1.5 rounded-full border px-3 py-1.5 text-xs transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500"
        :class="
          variant.id === activeVariant.id
            ? 'border-primary-500 bg-primary-50 text-primary-800 dark:bg-primary-900/25 dark:text-primary-200'
            : 'border-gray-200 bg-white text-gray-700 hover:border-primary-400 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-200'
        "
        @click="emit('select-variant', variant.id)"
      >
        <span>{{ t(variant.labelKey) }}</span>
        <span
          v-if="!isPreviewOs && autoVariant && variant.id === autoVariant.id"
          class="rounded-full bg-primary-500/15 px-1.5 py-0.5 text-[10px] font-semibold leading-none text-primary-700 dark:bg-primary-400/20 dark:text-primary-200"
        >
          {{ t('connectHub.localBadge') }}
        </span>
      </button>
    </div>

    <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">
      {{ prefixText }}「{{ t(activeVariant.labelKey) }}」· {{ t(activeVariant.descKey) }}
    </p>

    <template v-if="!release.data">
      <div
        v-if="release.error"
        class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-800/70 dark:bg-amber-950/30 dark:text-amber-200"
      >
        <span>{{ t('connectHub.releases.error') }}</span>
        <button
          type="button"
          class="font-medium text-primary-700 underline dark:text-primary-300"
          :disabled="release.busy"
          @click="emit('retry')"
        >
          {{ t('connectHub.retry') }}
        </button>
      </div>
      <p v-else class="text-xs text-gray-500 dark:text-gray-400">{{ t('connectHub.releases.loading') }}</p>
      <a
        :href="fallbackUrl"
        target="_blank"
        rel="noopener noreferrer"
        :class="release.error ? 'btn btn-secondary min-h-10 text-sm' : 'inline-block text-xs text-primary-600 underline dark:text-primary-400'"
      >
        {{ t('connectHub.releases.goLatest') }}
      </a>
    </template>

    <template v-else>
      <div class="rounded-lg border border-gray-200/90 bg-white px-3.5 py-2.5 text-xs dark:border-dark-600 dark:bg-dark-800">
        <div class="flex flex-wrap items-baseline justify-between gap-2">
          <span class="font-semibold tabular-nums text-gray-900 dark:text-gray-100">{{ release.data.tag_name }}</span>
          <span class="text-gray-500 dark:text-gray-400">{{ publishedText }}</span>
        </div>
        <div v-if="matchedAsset" class="mt-1 flex flex-wrap items-baseline justify-between gap-2 text-gray-500 dark:text-gray-400">
          <span class="break-all">
            {{ matchedAsset.displayName || matchedAsset.name
            }}{{ target === 'codex' && /\.zip$/i.test(matchedAsset.name) ? ` · ${t('connectHub.releases.backupZip')}` : '' }}
          </span>
          <span v-if="target !== 'claude'" class="font-semibold tabular-nums text-gray-700 dark:text-gray-200">
            {{ (matchedAsset.size / 1048576).toFixed(2) }} MB
          </span>
        </div>
        <p v-else class="mt-1.5 text-amber-700 dark:text-amber-300">
          {{ t('connectHub.releases.noMatchAsset') }}
        </p>
      </div>

      <div class="flex flex-wrap items-center gap-3">
        <a
          v-if="matchedAsset"
          :href="matchedAsset.browser_download_url"
          target="_blank"
          rel="noopener noreferrer"
          class="btn btn-secondary min-h-10 text-sm"
        >
          {{ downloadButtonLabel }}
        </a>
        <template v-if="release.staticOfficial && release.extraLinks?.length">
          <a
            v-for="link in release.extraLinks"
            :key="link.href"
            :href="link.href"
            target="_blank"
            rel="noopener noreferrer"
            class="text-sm text-primary-600 underline hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300"
          >
            {{ t(link.labelKey) }}
          </a>
        </template>
        <a
          v-else
          :href="release.data.html_url"
          target="_blank"
          rel="noopener noreferrer"
          class="text-sm text-primary-600 underline hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300"
        >
          {{ t('connectHub.releases.allFiles') }}
        </a>
      </div>

      <p
        v-if="!release.staticOfficial && primaryRepo && release.repo && release.repo !== primaryRepo"
        class="text-xs text-gray-500 dark:text-gray-400"
      >
        {{ t('connectHub.releases.fallbackRepoNote', { repo: release.repo }) }}
      </p>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  GITHUB_RELEASE_REPOS,
  orderVariants,
  resolvePreferredVariant,
  type DetectedArch,
  type DetectedOs,
  type DownloadTarget,
  type ReleaseState
} from '@/data/connectHubDownloads'

const props = defineProps<{
  target: DownloadTarget
  release: ReleaseState
  selectedVariantId?: string
  activeOs: DetectedOs
  activeArch: DetectedArch
  isPreviewOs: boolean
}>()

const emit = defineEmits<{
  (event: 'select-variant', variantId: string): void
  (event: 'retry'): void
}>()

const { t, locale } = useI18n()

const autoVariant = computed(() =>
  resolvePreferredVariant(props.target, props.activeOs, props.activeArch)
)

const orderedVariants = computed(() =>
  orderVariants(props.target, autoVariant.value?.id, props.activeOs)
)

const activeVariant = computed(
  () =>
    orderedVariants.value.find((v) => v.id === props.selectedVariantId) ||
    autoVariant.value ||
    orderedVariants.value[0]
)

const isManualSelection = computed(
  () => !!props.selectedVariantId && props.selectedVariantId !== autoVariant.value?.id
)

const prefixText = computed(() => {
  if (isManualSelection.value) return t('connectHub.prefixManual')
  if (autoVariant.value) {
    return props.isPreviewOs ? t('connectHub.prefixPreview') : t('connectHub.prefixAuto')
  }
  return t('connectHub.prefixPick')
})

const primaryRepo = computed(() =>
  props.target === 'codex' || props.target === 'magpie' || props.target === 'ccswitch'
    ? GITHUB_RELEASE_REPOS[props.target][0]
    : undefined
)

const fallbackUrl = computed(() => {
  if (props.release.staticOfficial && props.release.portalUrl) return props.release.portalUrl
  return primaryRepo.value ? `https://github.com/${primaryRepo.value}/releases/latest` : '#'
})

const matchedAsset = computed(() => {
  const assets = props.release.data?.assets
  if (!assets?.length) return undefined
  for (const pattern of activeVariant.value.patterns) {
    const found = assets.find((asset) => pattern.test(asset.name))
    if (found) return found
  }
  return undefined
})

const publishedText = computed(() => {
  if (props.release.staticOfficial && props.release.publishedLabelKey) {
    return t(props.release.publishedLabelKey)
  }
  if (!props.release.data?.published_at) return ''
  const formatted = new Date(props.release.data.published_at).toLocaleString(
    locale.value === 'zh' ? 'zh-CN' : 'en-US',
    { hour12: false }
  )
  return t('connectHub.releases.publishedAt', { time: formatted })
})

const downloadButtonLabel = computed(() => {
  if (props.release.staticOfficial && props.release.buttonLabelKey) {
    return t(props.release.buttonLabelKey)
  }
  if (props.target === 'magpie') return t('connectHub.releases.downloadMagpieLatest')
  if (props.target === 'ccswitch') return t('connectHub.releases.downloadCcsLatest')
  return t('connectHub.releases.downloadSuitable')
})
</script>

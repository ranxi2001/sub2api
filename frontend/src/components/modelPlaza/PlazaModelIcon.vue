<template>
  <span
    class="inline-grid shrink-0 place-items-center" aria-hidden="true"
    :class="badge ? ['h-10 w-10 rounded-xl', platformBadgeLightClass(brand)] : platformTextClass(brand)"
  >
    <PlatformIcon v-if="brand" :platform="brand as GroupPlatform" size="lg" />
    <span v-else class="text-xs font-bold">{{ initials }}</span>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import { isKnownPlatform } from '@/constants/platformCatalog'
import { platformBadgeLightClass, platformTextClass } from '@/utils/platformColors'
import type { GroupPlatform } from '@/types'

const props = defineProps<{ platform: string; vendor?: string; icon?: string; badge?: boolean }>()
// Manufacturer names from model facts need not be gateway platform IDs.
const aliases = new Map([
  ['google', 'gemini'], ['googledeepmind', 'gemini'], ['xai', 'grok'], ['spacexai', 'grok'],
  ['moonshotai', 'kimi'], ['alibaba', 'qwen'], ['alibabacloud', 'qwen'], ['bytedance', 'doubao'],
  ['bytedanceseed', 'doubao'], ['zai', 'zhipu'], ['mistralai', 'mistral'],
  ['tencent', 'hunyuan'], ['xiaomi', 'mimo'],
])
const explicit = computed(() => /^[a-z][a-z0-9_-]{0,39}$/i.test(props.icon ?? '') ? props.icon : '')
const name = computed(() => explicit.value || props.vendor?.trim() || props.platform)
const brand = computed(() => {
  const raw = name.value.toLowerCase()
  if (isKnownPlatform(raw)) return raw
  if (explicit.value) return ''
  const key = raw.replace(/[ ._-]/g, '')
  const id = aliases.get(key) ?? key
  return isKnownPlatform(id) ? id : ''
})
const initials = computed(() => Array.from(name.value).slice(0, 3).join('').toUpperCase())
</script>

<template>
  <PlatformIcon v-if="!initials" :platform="resolved as GroupPlatform" size="lg" />
  <span v-else class="text-xs font-bold" aria-hidden="true">{{ initials }}</span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import { isKnownPlatform } from '@/constants/platformCatalog'
import type { GroupPlatform } from '@/types'

const props = defineProps<{ platform: string; vendor?: string; icon?: string }>()
const aliases: Record<string, string> = {
  google: 'gemini', googledeepmind: 'gemini', xai: 'grok', moonshotai: 'kimi',
  alibaba: 'qwen', alibabacloud: 'qwen', bytedance: 'doubao', zai: 'zhipu',
  mistralai: 'mistral', tencent: 'hunyuan', xiaomi: 'mimo',
}
const manufacturer = computed(() => {
  const name = props.vendor?.toLowerCase().replace(/[ ._-]/g, '') ?? ''
  const id = Object.prototype.hasOwnProperty.call(aliases, name) ? aliases[name] : name
  return id && isKnownPlatform(id) ? id : props.platform
})
const resolved = computed(() => props.icon && isKnownPlatform(props.icon.toLowerCase())
  ? props.icon.toLowerCase() : manufacturer.value)
const initials = computed(() => props.icon && !isKnownPlatform(props.icon.toLowerCase()) &&
  /^[a-z][a-z0-9_-]{0,39}$/i.test(props.icon) ? props.icon.slice(0, 3).toUpperCase() : '')
</script>

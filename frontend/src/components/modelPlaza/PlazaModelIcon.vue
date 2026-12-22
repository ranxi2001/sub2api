<template>
  <PlatformIcon v-if="!initials" :platform="resolved as GroupPlatform" size="lg" />
  <span v-else class="text-xs font-bold" aria-hidden="true">{{ initials }}</span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import { isKnownPlatform } from '@/constants/platformCatalog'
import type { GroupPlatform } from '@/types'

const props = defineProps<{ platform: string; icon?: string }>()
const resolved = computed(() => props.icon && isKnownPlatform(props.icon.toLowerCase())
  ? props.icon.toLowerCase() : props.platform)
const initials = computed(() => props.icon && !isKnownPlatform(props.icon.toLowerCase()) &&
  /^[a-z][a-z0-9_-]{0,39}$/i.test(props.icon) ? props.icon.slice(0, 3).toUpperCase() : '')
</script>

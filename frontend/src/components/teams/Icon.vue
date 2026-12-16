<template><Icon :name="resolved" size="sm" aria-hidden="true" /></template>
<script setup lang="ts">
import { computed } from 'vue'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{ name?: string; size?: string }>()
const icons: Record<string, InstanceType<typeof Icon>['$props']['name']> = {
  activity: 'monitorPulse', 'arrow-down-to-line': 'download', 'arrow-up-from-line': 'upload',
  'arrow-left': 'arrowLeft', 'arrow-right': 'arrowRight', 'arrow-up-right': 'externalLink',
  ban: 'ban', 'bar-chart-3': 'chartBar', check: 'check', 'check-circle-2': 'checkCircle',
  'circle-alert': 'exclamationCircle', 'circle-check': 'checkCircle', 'circle-pause': 'clock',
  'circle-slash': 'ban', copy: 'copy', 'file-text': 'document', 'key-round': 'key', layers: 'grid',
  link: 'link', 'link-2': 'link', mail: 'mail', 'mail-plus': 'mail', pencil: 'edit', plus: 'plus',
  'receipt-text': 'document', 'refresh-cw': 'refresh', 'rotate-ccw': 'sync', shield: 'shield',
  'square-terminal': 'terminal', 'trash-2': 'trash', 'triangle-alert': 'exclamationTriangle',
  user: 'user', 'user-minus': 'xCircle', 'user-plus': 'userPlus', users: 'users',
  'users-round': 'users', wallet: 'creditCard',
}
const resolved = computed(() => icons[(props.name ?? '').replace(/^i-lucide-/, '')] ?? 'infoCircle')
</script>

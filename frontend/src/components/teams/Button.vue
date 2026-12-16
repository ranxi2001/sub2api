<template>
  <component
    :is="to && !disabled && !loading ? RouterLink : 'button'"
    :to="to && !disabled && !loading ? to : undefined"
    :aria-busy="loading ? 'true' : undefined"
    :type="to && !disabled && !loading ? undefined : type"
    class="btn"
    :class="[tone, size === 'xs' || size === 'sm' ? 'btn-sm' : '', square || (icon && !label && !$slots.default) ? 'btn-icon' : '']"
    :disabled="disabled || loading"

  >
    <Icon v-if="icon && !loading" :name="icon" />
    <span v-if="loading" aria-hidden="true" class="h-4 w-4 animate-spin rounded-full border-2 border-current border-r-transparent motion-reduce:animate-none"></span>
    <slot>{{ label }}</slot>
  </component>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink, type RouteLocationRaw } from 'vue-router'
import Icon from './Icon.vue'
const props = withDefaults(defineProps<{
  to?: RouteLocationRaw
  type?: 'button' | 'submit' | 'reset'
  label?: string
  color?: string
  variant?: string
  icon?: string
  size?: string
  square?: boolean
  loading?: boolean
  disabled?: boolean
  ui?: unknown
}>(), { type: 'button' })
const tone = computed(() => {
  if (props.variant === 'ghost') {
    if (props.color === 'error') return 'text-red-600 hover:bg-red-50 dark:text-red-300 dark:hover:bg-red-900/30'
    if (props.color === 'warning') return 'text-amber-700 hover:bg-amber-50 dark:text-amber-300 dark:hover:bg-amber-900/30'
    return 'btn-ghost'
  }
  if (props.variant === 'outline') return 'btn-secondary'
  if (props.color === 'error') return 'btn-danger'
  if (props.color === 'warning') return 'bg-amber-700 text-white hover:bg-amber-800'
  if (props.color === 'primary') return 'btn-primary'
  return 'btn-secondary'
})
</script>

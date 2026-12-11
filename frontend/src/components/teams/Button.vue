<template>
  <component
    :is="to && !disabled && !loading ? RouterLink : 'button'"
    :to="to"
    :type="to && !disabled && !loading ? undefined : type"
    class="btn"
    :class="color === 'primary' ? 'btn-primary' : 'btn-secondary'"
    :disabled="disabled || loading"
    v-bind="$attrs"
  >
    <Icon v-if="icon && !loading" :name="icon" />
    <span v-if="loading" aria-hidden="true">…</span>
    <slot>{{ label }}</slot>
  </component>
</template>
<script setup lang="ts">
import { RouterLink, type RouteLocationRaw } from 'vue-router'
import Icon from './Icon.vue'
withDefaults(defineProps<{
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
</script>

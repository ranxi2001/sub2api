<template>
  <div class="flex min-w-0 flex-col gap-5 lg:flex-row lg:gap-7">
    <aside class="min-w-0 border-b border-gray-200 pb-3 dark:border-dark-700 lg:w-52 lg:shrink-0 lg:border-b-0 lg:border-r lg:pb-0 lg:pr-4 dark:lg:border-dark-700">
      <nav :aria-label="ariaLabel" role="tablist" class="flex gap-1 overflow-x-auto pb-1 lg:flex-col lg:overflow-visible">
        <button
          v-for="(item, index) in items"
          :id="`${idPrefix}-tab-${item.key}`"
          :key="item.key"
          type="button"
          role="tab"
          :tabindex="modelValue === item.key ? 0 : -1"
          @keydown="onTabKey($event, index)"
          :aria-label="item.label"
          :data-testid="item.testid"
          :aria-controls="`${idPrefix}-panel-${item.key}`"
          class="flex min-h-9 shrink-0 items-center gap-2 whitespace-nowrap rounded-md px-2.5 text-left text-sm transition-colors hover:bg-gray-100 dark:hover:bg-dark-800 lg:w-full"
          :class="modelValue === item.key ? 'bg-primary-50 font-medium text-primary-700 dark:bg-primary-950/40 dark:text-primary-300' : 'text-gray-600 dark:text-gray-300'"
          :aria-current="modelValue === item.key ? 'page' : undefined"
          :aria-selected="modelValue === item.key"
          @click="$emit('update:modelValue', item.key)"
        >
          <Icon v-if="item.icon" :name="item.icon" size="sm" aria-hidden="true" />
          <span class="min-w-0 flex-1">{{ item.label }}</span>
          <span v-if="item.badge != null && item.badge > 0" class="ml-auto inline-flex min-w-5 items-center justify-center rounded-full bg-red-600 px-1.5 py-0.5 text-xs font-semibold leading-none text-white">{{ item.badge }}</span>
        </button>
      </nav>
    </aside>
    <div class="min-w-0 flex-1"><slot /></div>
  </div>
</template>

<script setup lang="ts">
import Icon from '@/components/icons/Icon.vue'

const props = withDefaults(defineProps<{
  items: { key: string; label: string; icon?: InstanceType<typeof Icon>['$props']['name']; badge?: number; testid?: string }[]
  modelValue: string
  ariaLabel?: string
  idPrefix?: string
}>(), { idPrefix: 'ops' })

const emit = defineEmits<{ 'update:modelValue': [key: string] }>()

function onTabKey(event: KeyboardEvent, index: number) {
  const count = props.items.length
  let target: number
  switch (event.key) {
    case 'Home': target = 0; break
    case 'End': target = count - 1; break
    case 'ArrowLeft':
    case 'ArrowUp': target = (index + count - 1) % count; break
    case 'ArrowRight':
    case 'ArrowDown': target = (index + 1) % count; break
    default: return
  }
  event.preventDefault()
  const button = event.currentTarget as HTMLButtonElement
  emit('update:modelValue', props.items[target]!.key)
  button.parentElement?.querySelectorAll<HTMLButtonElement>('[role="tab"]')[target]?.focus()
}
</script>

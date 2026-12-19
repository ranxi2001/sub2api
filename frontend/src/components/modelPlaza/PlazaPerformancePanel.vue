<template>
  <div class="border-b border-gray-100 px-4 py-3 text-xs text-gray-600 dark:border-dark-700 dark:text-dark-300 sm:px-5" data-plaza-panel>
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div v-if="model" class="inline-flex rounded-lg bg-gray-100 p-0.5 dark:bg-dark-900">
        <button
          v-for="scope in ['group', 'model'] as const" :key="scope" type="button"
          :aria-pressed="scope === selected" :data-scope="scope"
          class="rounded-md px-2.5 py-1 font-medium aria-pressed:bg-white aria-pressed:text-gray-900 aria-pressed:shadow-sm dark:aria-pressed:bg-dark-700 dark:aria-pressed:text-white"
          @click="selected = scope"
        >{{ t('modelPlaza.performance.' + scope) }}</button>
      </div>
      <div class="ml-auto flex items-center gap-1">
        {{ t('modelPlaza.performance.window') }}
        <button
          type="button" :aria-label="t('modelPlaza.performance.refresh')" :disabled="loading"
          class="rounded p-1 hover:text-primary-600 dark:hover:text-primary-300" @click="refresh++"
        ><Icon name="refresh" size="sm" :class="{ 'animate-spin': loading }" /></button>
      </div>
    </div>
    <div v-if="loading" role="status" class="py-6 text-center">{{ t('modelPlaza.performance.loading') }}</div>
    <div v-else-if="!data" role="status" class="py-6 text-center">
      {{ t('modelPlaza.performance.failed') }}
      <button type="button" class="ml-2 text-primary-600 underline dark:text-primary-300" @click="refresh++">
        {{ t('modelPlaza.performance.retry') }}
      </button>
    </div>
    <p v-else-if="data.summary.success_rate == null" role="status" class="py-6 text-center">
      {{ t('modelPlaza.performance.empty') }}
    </p>
    <PlazaPerformanceChart v-else :data="data" />
  </div>
</template>

<script setup lang="ts">
import { ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { getPlazaPerformance, type PlazaModel, type PlazaPerformance } from '@/api/modelPlaza'
import PlazaPerformanceChart from './PlazaPerformanceChart.vue'

const props = defineProps<{ groupId: number; model?: Pick<PlazaModel, 'name' | 'platform'> }>()
const { t } = useI18n()
const selected = ref<'group' | 'model'>('group')
const refresh = ref(0)
const data = shallowRef<PlazaPerformance>()
const loading = ref(false)

watch([() => props.groupId, () => props.model?.platform, () => props.model?.name, selected, refresh],
  async (_, __, onCleanup) => {
    const controller = new AbortController()
    onCleanup(() => controller.abort())
    loading.value = true
    data.value = undefined
    try {
      const response = await getPlazaPerformance(
        props.groupId, selected.value === 'model' ? props.model : undefined, controller.signal
      )
      if (!controller.signal.aborted) data.value = response
    } catch {
      // Keep pricing usable and let the visitor retry this group independently.
    } finally {
      if (!controller.signal.aborted) loading.value = false
    }
  }, { immediate: true })
</script>

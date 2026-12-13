import { computed, ref, watch, type ComputedRef } from 'vue'

// Each table pages its filtered snapshot independently. Keep selection outside the page.
export function useDiscountPage<T>(rows: ComputedRef<T[]>) {
  const page = ref(1)
  const size = ref(10)
  const items = computed(() => rows.value.slice((page.value - 1) * size.value, page.value * size.value))
  watch([rows, size], () => { page.value = 1 })
  return { page, size, items }
}

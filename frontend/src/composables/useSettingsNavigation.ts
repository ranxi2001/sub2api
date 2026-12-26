import { nextTick, ref, watch, type Ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores'
import { settingsLocation, type SettingsTab } from '@/utils/settingsSearch'

function reveal(target: HTMLElement) {
  const details = target.closest('details')
  if (details) details.open = true
  if (target.checkVisibility?.() === false) return false
  if (target.tabIndex < 0) target.tabIndex = -1
  target.focus({ preventScroll: true })
  target.scrollIntoView({ block: 'center', behavior: 'instant' })
  return true
}

export function focusSettingsLocation(tab: unknown, hash: string, field?: unknown, onHidden?: () => void) {
  const location = settingsLocation(tab, hash)
  if (!location.linked) return
  const tabButton = document.getElementById(`settings-tab-${location.tab}`)
  const form = tabButton?.closest('form')
  const lookup = (id: unknown) => typeof id === 'string' && /^[\w.-]+$/.test(id)
    ? form?.querySelector<HTMLElement>(`[data-settings-field="${id}"]`)
    : null
  const panel = lookup(hash.match(/^#settings-field-(.+)$/)?.[1])
  const target = lookup(field)
  if (target && reveal(target)) return
  const fallback = (location.anchor && document.getElementById(location.anchor)) || panel || tabButton
  if (fallback) reveal(fallback)
  if (!field || !form || !onHidden) return

  // A child panel can finish loading after the form. Never enable a switch to expose a field.
  const observer = new MutationObserver(() => {
    const label = lookup(field)
    if (document.activeElement !== fallback || (label && reveal(label))) stop()
  })
  const timer = window.setTimeout(() => {
    stop()
    if (document.activeElement === fallback) onHidden()
  }, 1500)
  function stop() {
    observer.disconnect()
    window.clearTimeout(timer)
  }
  observer.observe(form, { childList: true, subtree: true })
  return stop
}

export function useSettingsNavigation(loading: Ref<boolean>, loadFailed: Ref<boolean>) {
  const route = useRoute()
  const router = useRouter()
  const app = useAppStore()
  const { t } = useI18n()
  const activeTab = ref<SettingsTab>('general')

  watch(() => [route.query.tab, route.query.field, route.hash, loading.value] as const, async (_, __, onCleanup) => {
    const location = settingsLocation(route.query.tab, route.hash)
    activeTab.value = location.tab
    if (loading.value || loadFailed.value || !location.linked) return
    let cancelled = false
    onCleanup(() => { cancelled = true })
    await nextTick()
    if (cancelled) return
    const stop = focusSettingsLocation(route.query.tab, route.hash, route.query.field,
      () => app.showInfo(t('common.featureSearch.fieldHidden')))
    if (stop) onCleanup(stop)
  }, { immediate: true, flush: 'post' })

  function selectSettingsTab(tab: SettingsTab) {
    activeTab.value = tab
    // Clear the old anchor so selecting the same search result works again.
    void router.replace({ query: { ...route.query, tab, field: undefined }, hash: '' })
  }

  return { activeTab, selectSettingsTab }
}

import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { isStepUpBlocked, isStepUpCancelled, stepUpBlockReason, useStepUp } from '@/composables/useStepUp'

export function useSupplierMutation() {
  const stepUp = useStepUp()
  const busy = ref(false)
  const app = useAppStore()
  const { t } = useI18n()

  async function run(action: () => Promise<unknown>) {
    if (busy.value) return false
    busy.value = true
    try {
      await stepUp.run(action)
      return true
    } catch (error) {
      if (isStepUpCancelled(error)) return false
      if (isStepUpBlocked(error)) {
        app.showError(t(stepUpBlockReason(error) === 'STEP_UP_ADMIN_API_KEY_FORBIDDEN'
          ? 'stepUp.adminApiKeyForbidden' : 'stepUp.notEnabled'))
      } else {
        app.showError(t('supplierPortal.actionError'))
      }
      return false
    } finally {
      busy.value = false
    }
  }

  return { stepUp, busy, run }
}

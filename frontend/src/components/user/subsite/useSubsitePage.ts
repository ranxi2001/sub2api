import { onMounted, reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import { subsitesAPI, type Subsite } from '@/api/subsites'
import { extractTeamErrorMessage } from '@/utils/teamFormat'
import { useAppStore } from '@/stores'

export function useSubsitePage(load: (site: Subsite | null) => Promise<void>) {
  const { t } = useI18n()
  const app = useAppStore()
  const page = reactive({ site: null as Subsite | null, loading: true, error: '', busy: false })

  async function refresh() {
    if (page.busy) return
    page.loading = true
    page.error = ''
    try {
      page.site = (await subsitesAPI.list())[0] ?? null
      await load(page.site)
    } catch (error) {
      page.error = extractTeamErrorMessage(error, t('common.error'))
    } finally {
      page.loading = false
    }
  }

  async function action(task: (id: number) => Promise<void>, notify = true) {
    if (!page.site || page.busy || page.loading) return
    page.busy = true
    try {
      await task(page.site.id)
      if (notify) app.showSuccess(t('common.saved'))
    } catch (error) {
      app.showError(extractTeamErrorMessage(error, t('common.error')))
    } finally {
      page.busy = false
    }
  }

  onMounted(refresh)
  return { page, refresh, action }
}

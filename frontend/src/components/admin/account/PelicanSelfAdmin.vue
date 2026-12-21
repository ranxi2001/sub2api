<template>
  <BaseDialog show width="extra-wide" :title="t('pelicanTests.self.admin')" @close="emit('close')">
    <div class="mb-5 flex flex-wrap items-center gap-2">
      <button v-for="tab in ['settings', 'records']" :key="tab" class="btn" :class="view === tab ? 'btn-primary' : 'btn-secondary'" @click="view = tab">
        {{ t('pelicanTests.self.' + tab) }}
      </button>
      <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.pelicanSelfTests" :user-id="auth.user?.id" />
    </div>
    <PelicanSelfWorks v-if="view === 'records'" scope="admin" :groups="groups" />
    <form v-else-if="draft" id="pelican-self-admin" class="space-y-5 text-sm" @submit.prevent="save">
      <div class="flex items-center justify-between gap-3">
        <div>
          <strong>{{ t('pelicanTests.self.enable') }}</strong>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('pelicanTests.self.adminHint') }}</p>
        </div>
        <Toggle v-model="draft.enabled" :aria-label="t('pelicanTests.self.enable')" />
      </div>
      <p v-if="!galleryEnabled" class="text-amber-600">{{ t('pelicanTests.self.requiresGallery') }}</p>
      <fieldset>
        <legend class="mb-2 font-medium">{{ t('pelicanTests.self.groups') }}</legend>
        <div class="grid max-h-60 gap-2 overflow-auto sm:grid-cols-2">
          <label v-for="g in eligible" :key="g.id" class="flex min-w-0 cursor-pointer items-center gap-3 rounded-lg border px-3 py-2.5" :class="draft.group_ids.includes(g.id) ? 'border-primary-300 bg-primary-50 dark:border-primary-700 dark:bg-primary-900/30' : 'border-gray-200 dark:border-dark-600'">
            <input v-model="draft.group_ids" type="checkbox" :value="g.id" class="rounded text-primary-600">
            <span class="truncate">{{ g.name }}</span>
            <span class="ml-auto text-xs text-gray-500">{{ g.platform }}</span>
          </label>
        </div>
        <p v-if="!eligible.length" class="text-gray-500">{{ t('pelicanTests.self.noGroups') }}</p>
      </fieldset>
    </form>
    <p v-if="error" role="alert" class="mt-3 text-sm text-red-600">{{ error }}</p>
    <template #footer>
      <button type="button" class="btn btn-secondary" @click="emit('close')">{{ t('common.close') }}</button>
      <button v-if="view === 'settings' && draft" class="btn btn-primary" type="submit" form="pelican-self-admin" :disabled="saving || (draft.enabled && !selected.length)">{{ t('common.save') }}</button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Toggle from '@/components/common/Toggle.vue'
import PelicanSelfWorks from '@/components/user/pelican/PelicanSelfWorks.vue'
import { pelicanSelf, type SelfSettings } from '@/api/pelicanSelf'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import type { AdminGroup } from '@/types'

const props = defineProps<{ groups: AdminGroup[]; galleryEnabled?: boolean }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const app = useAppStore()
const auth = useAuthStore()
const view = ref('settings')
const error = ref('')
const draft = ref<SelfSettings>()
const saving = ref(false)
const eligible = computed(() => props.groups.filter(g => !g.codex_cli_only && ['openai', 'anthropic', 'grok', 'kimi', 'zhipu', 'deepseek', 'minimax', 'opencode_go'].includes(g.platform)))
const selected = computed(() => eligible.value.filter(g => draft.value?.group_ids.includes(g.id)).map(g => g.id))

onMounted(async () => {
  try { draft.value = await pelicanSelf.settings() }
  catch { error.value = t('pelicanShowcase.loadError') }
})

async function save() {
  if (!draft.value || saving.value) return
  saving.value = true
  try {
    await pelicanSelf.save({ ...draft.value, group_ids: selected.value })
    app.showSuccess(t('pelicanTests.showcase.saved'))
    emit('close')
  } catch { error.value = t('pelicanTests.showcase.saveFailed') }
  finally { saving.value = false }
}
</script>

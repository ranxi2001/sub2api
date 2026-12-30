<template>
  <section class="space-y-3 rounded-xl border border-gray-200 p-4 dark:border-dark-700" data-testid="catalog-profile-editor">
    <h2 class="font-semibold">{{ e('publicProfile') }}</h2>
    <div v-if="initialProfile" class="flex flex-wrap items-center justify-between gap-2">
      <strong class="font-medium">{{ p('savedProfile') }}</strong>
      <button type="button" class="link" data-testid="clear-profile" @click="profileEnabled = !profileEnabled">{{ p(profileEnabled ? 'removeProfile' : 'undoRemoval') }}</button>
    </div>
    <label v-else class="flex items-center gap-2 font-medium">
      <input v-model="profileEnabled" type="checkbox" />{{ p('profileEnable') }}
    </label>
    <p class="hint">{{ p('profileHint') }}</p>
    <div v-if="profileEnabled" class="grid gap-3 sm:grid-cols-2">
      <CatalogOverrideField v-model="profile.display_name" :label="p('displayName')" data-testid="profile-name" maxlength="128"
        :saved="initialProfile?.display_name" :fallback="form.model" :source="p('model')" />
      <CatalogOverrideField v-model="profile.provider" :label="p('displayProvider')" data-testid="profile-provider" maxlength="128"
        :saved="initialProfile?.provider" :fallback="automatic.vendor || form.provider" :source="automatic.vendor ? p('factsAuto') : p('provider')" />
      <label>
        {{ p('icon') }}
        <div class="mt-1 flex items-center gap-2">
          <PlazaModelIcon :platform="form.provider" :vendor="profile.provider || automatic.vendor" :icon="profile.icon" class="shrink-0" />
          <input v-model.trim="profile.icon" data-testid="profile-icon" list="catalog-icons" class="input min-w-0 flex-1" maxlength="40" />
        </div>
        <datalist id="catalog-icons"><option v-for="icon in platformOptions" :key="icon.id" :value="icon.id">{{ icon.display_name }}</option></datalist>
      </label>
      <label>
        {{ p('profileStatus') }}
        <select v-model="profile.status" class="input mt-1 w-full">
          <option value="active">{{ p('profileActive') }}</option>
          <option value="preview">{{ p('profilePreview') }}</option>
          <option value="hidden">{{ p('profileHidden') }}</option>
        </select>
      </label>
      <label>
        {{ p('tags') }}
        <input v-model="profileTags" class="input mt-1 w-full" />
      </label>
      <label>
        {{ p('endpoints') }}
        <input v-model="profileEndpoints" class="input mt-1 w-full" placeholder="/v1/responses, /v1/messages" />
      </label>
      <label class="sm:col-span-2">
        {{ p('description') }}
        <textarea v-model="profile.description" class="input mt-1 w-full" rows="3" maxlength="4096" />
      </label>
      <details class="space-y-3 border-t border-gray-100 pt-4 sm:col-span-2 dark:border-dark-700" data-testid="catalog-facts">
        <summary class="cursor-pointer font-medium">
          {{ p('factsTitle') }}
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.modelPlazaDetails" :user-id="auth.user?.id" class="ml-1 align-middle" />
        </summary>
        <p class="hint clear-both">{{ p('factsHint') }}</p>
        <div class="grid gap-3 sm:grid-cols-2">
          <CatalogOverrideField
            v-for="key in limitKeys" :key="key" v-model="limits[key]" :label="p(limitLabels[key])" :data-testid="'profile-' + key"
            type="number" min="1" max="1000000000" step="1" :saved="initialProfile?.[key]" :fallback="automatic[key]" :placeholder="p('factsUnknown')"
          />
        </div>
        <div v-for="list in factLists" :key="list.key" role="group" :aria-label="p(list.label)">
          <div class="flex items-center gap-2">
            <span>{{ p(list.label) }}</span>
            <button v-if="choices[list.key].length" type="button" class="link !text-xs" :data-testid="'profile-reset-' + list.key" @click="choices[list.key] = []">{{ p('factsReset') }}</button>
            <span v-else class="hint">{{ p(automatic[list.key]?.length ? 'factsAuto' : 'factsUnknown') }}</span>
          </div>
          <div class="mt-1.5 flex flex-wrap gap-1.5">
            <button
              v-for="value in list.values" :key="value" type="button" :data-testid="'profile-' + list.key + '-' + value"
              class="rounded-lg border border-gray-200 px-2.5 py-1 text-xs transition hover:border-primary-400 aria-pressed:border-primary-500 aria-pressed:bg-primary-50 aria-pressed:font-medium aria-pressed:text-primary-700 dark:border-dark-600 dark:aria-pressed:bg-primary-500/15 dark:aria-pressed:text-primary-200"
              :aria-pressed="chosen(list.key).includes(value)" @click="toggleFact(list.key, value)"
            >{{ t('modelPlaza.facts.' + list.texts + '.' + value) }}</button>
          </div>
        </div>
      </details>
    </div>
  </section>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import PlazaModelIcon from '@/components/modelPlaza/PlazaModelIcon.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { listPlatforms } from '@/constants/platformCatalog'
import { useAuthStore } from '@/stores/auth'
import CatalogOverrideField from '../CatalogOverrideField.vue'
import type { CatalogProfileDraft } from './useCatalogProfileDraft'

const props = defineProps<{ draft: CatalogProfileDraft; form: { model: string; provider: string } }>()
const { t } = useI18n()
const p = (key: string) => t('priceCatalog.' + key)
const e = (key: string) => t('priceCatalog.editorWorkspace.' + key)
const auth = useAuthStore()
const platformOptions = listPlatforms()
const { initialProfile, profileEnabled, profile, profileTags, profileEndpoints, automatic, limitKeys, limitLabels,
  limits, factLists, choices, chosen, toggleFact } = props.draft
</script>

<style scoped>
.hint { @apply text-xs leading-5 text-gray-500 dark:text-dark-300; }
.link { @apply text-sm font-medium text-primary-700 hover:underline dark:text-primary-300; }
</style>

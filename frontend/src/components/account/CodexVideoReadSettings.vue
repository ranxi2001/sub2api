<template>
  <div class="space-y-3 border-t border-gray-200 pt-4 dark:border-dark-600">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div class="min-w-0 flex-1 basis-52">
        <div class="flex flex-wrap items-center gap-2">
          <label :id="scope + '-video-read-label'" class="input-label mb-0 flex items-center gap-2">
            <input
              v-if="scope === 'bulk'"
              id="bulk-edit-codex-video-read-bridge-enabled"
              v-model="applyBridge"
              type="checkbox"
              class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
            />
            {{ t(prefix + 'codexVideoReadBridge') }}
          </label>
          <NewFeatureBadge
            v-if="userId != null"
            :notice-id="apiKey ? NEW_FEATURE_NOTICES.apiKeyVideoRead : NEW_FEATURE_NOTICES.codexVideoReadBridge"
            :user-id="userId"
          />
        </div>
        <p v-if="apiKey" class="mt-1 text-xs leading-5 text-gray-500 dark:text-gray-400">
          {{ t(prefix + (auto ? 'videoProbeHint' : 'codexVideoReadBridgeApiKeyDesc')) }}
          <NewFeatureBadge
            v-if="userId != null"
            :notice-id="NEW_FEATURE_NOTICES.apiKeyVideoReadProbe"
            :user-id="userId"
          />
        </p>
        <p v-else class="mt-1 text-xs leading-5 text-gray-500 dark:text-gray-400">
          {{ t(prefix + (scope === 'channel' ? 'codexVideoReadBridgeHint' : 'codexVideoReadBridgeDesc')) }}
        </p>
      </div>
      <div class="w-44 shrink-0">
        <Select
          v-model="mode"
          :aria-label="t(prefix + 'codexVideoReadBridge')"
          :data-testid="scope + '-codex-video-read-bridge-select'"
          :disabled="scope === 'bulk' && !applyBridge"
          :options="options"
        />
      </div>
    </div>
    <template v-if="scope !== 'channel' && !apiKey">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="min-w-0 flex-1 basis-52">
          <div class="flex flex-wrap items-center gap-2">
            <label :id="scope + '-video-audio-label'" class="input-label mb-0 flex items-center gap-2">
              <input
                v-if="scope === 'bulk'"
                id="bulk-edit-codex-video-read-audio-enabled"
                v-model="applyAudio"
                type="checkbox"
                class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
              />
              {{ t('admin.accounts.openai.codexVideoReadAudio') }}
            </label>
            <NewFeatureBadge
              v-if="userId != null"
              :notice-id="NEW_FEATURE_NOTICES.codexVideoReadAudio"
              :user-id="userId"
            />
          </div>
          <p class="mt-1 text-xs leading-5 text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.openai.codexVideoReadAudioDesc') }}
          </p>
          <div class="mt-1 flex items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.openai.codexVideoReadAutoHint') }}
            <NewFeatureBadge
              v-if="userId != null"
              :notice-id="NEW_FEATURE_NOTICES.codexVideoAutoAudio"
              :user-id="userId"
            />
          </div>
        </div>
        <div class="w-44 shrink-0">
          <Select
            v-model="audio"
            :aria-label="t('admin.accounts.openai.codexVideoReadAudio')"
            :data-testid="scope + '-codex-video-read-audio'"
            :disabled="scope === 'bulk' && !applyAudio"
            :options="audioOptions"
          />
        </div>
      </div>
    </template>
    <div
      v-if="auto && (scope !== 'bulk' || applyBridge)"
      class="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-gray-50 px-3 py-2.5 text-xs dark:bg-dark-800"
    >
      <div class="min-w-0 flex-1 basis-52" role="status">
        <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
          <span class="inline-flex items-center gap-1.5 font-medium" :class="statusColor">
            <span class="h-1.5 w-1.5 rounded-full bg-current"></span>
            {{ statusLabel }}
          </span>
          <span v-if="probe?.checked_at" class="text-gray-500 dark:text-gray-400">
            {{ t(prefix + 'videoProbeChecked', { time: formatDateTimeToMinute(new Date(probe.checked_at * 1000)) }) }}
          </span>
        </div>
        <p v-if="message" class="mt-1 leading-5 text-gray-500 dark:text-gray-400">{{ message }}</p>
      </div>
      <button
        v-if="account && scope === 'edit' && !connectionChanged"
        type="button"
        class="inline-flex items-center gap-1.5 rounded-md px-2 py-1.5 font-medium text-primary-700 hover:bg-primary-50 disabled:opacity-60 dark:text-primary-400 dark:hover:bg-primary-900/20"
        :disabled="checking"
        @click="checkNow"
      >
        <Icon name="refresh" size="xs" :class="{ 'animate-spin': checking }" />
        {{ t(prefix + (checking ? 'videoProbeRunning' : 'videoProbeNow')) }}
      </button>
    </div>
    <p v-else-if="scope !== 'channel'" class="text-xs font-medium text-gray-600 dark:text-gray-300" role="status">
      {{ summary }}
    </p>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { probeVideoRead, type VideoReadProbeResult } from '@/api/admin/accounts'
import Icon from '@/components/icons/Icon.vue'
import type { Account } from '@/types'
import { formatDateTimeToMinute } from '@/utils/format'
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import Select from '@/components/common/Select.vue'
import type { VideoReadMode, VideoAudioMode } from '@/utils/codexVideoRead'

const props = defineProps<{
  scope: 'create' | 'edit' | 'bulk' | 'channel'
  userId?: number | null
  apiKey?: boolean
  account?: Pick<Account, 'id' | 'extra'> | null
  connectionChanged?: boolean
}>()
const mode = defineModel<VideoReadMode>('mode', { required: true })
const audio = defineModel<VideoAudioMode>('audio', { default: 'frames' })
const applyBridge = defineModel<boolean>('applyBridge', { default: false })
const applyAudio = defineModel<boolean>('applyAudio', { default: false })
const { t } = useI18n()
const prefix = computed(() => props.scope === 'channel' ? 'admin.channels.form.' : 'admin.accounts.openai.')
const auto = computed(() => props.apiKey && mode.value === 'auto')
const checking = ref(false)
const checkFailed = ref(false)
const latest = ref<VideoReadProbeResult>()
const savedAuto = computed(() => !props.connectionChanged && props.account?.extra?.codex_video_read_bridge === 'auto')
const probe = computed(() => props.connectionChanged ? undefined
  : latest.value ?? (props.account?.extra?.codex_video_read_probe as VideoReadProbeResult | undefined))
const statusColor = computed(() => {
  if (probe.value?.error || checkFailed.value) return 'text-amber-700 dark:text-amber-400'
  if (probe.value?.supported) return 'text-emerald-700 dark:text-emerald-400'
  return 'text-gray-600 dark:text-gray-300'
})
const statusLabel = computed(() => {
  if (props.connectionChanged) return t(prefix.value + 'videoProbeOnSave')
  if (!checkFailed.value && probe.value?.error === 'network') return t(prefix.value + 'videoProbeNetwork')
  if (checkFailed.value || probe.value?.error) return t(prefix.value + 'videoProbeUnknown')
  if (!probe.value) return t(prefix.value + (savedAuto.value ? 'videoProbePending' : 'videoProbeOnSave'))
  return t(prefix.value + (probe.value.supported ? 'videoProbeAvailable' : 'videoProbeUnavailable'))
})
const message = computed(() => {
  if (props.connectionChanged) return ''
  if (checkFailed.value) return t(prefix.value + 'videoProbeFailed')
  if (probe.value?.error === 'configuration') return t(prefix.value + 'videoProbeConfig')
  if (latest.value && !savedAuto.value) return t(prefix.value + 'videoProbePreview')
  if (!probe.value?.error) return ''
  const last = probe.value.supported
  const reason = probe.value.error === 'unexpected' ? `HTTP ${probe.value.http_status} · ` : ''
  return reason + t(prefix.value + (last === undefined ? 'videoProbeRetry' : last ? 'videoProbeKeepOn' : 'videoProbeKeepOff'))
})

async function checkNow() {
  if (!props.account || checking.value || props.connectionChanged) return
  checking.value = true
  checkFailed.value = false
  try {
    latest.value = await probeVideoRead(props.account.id)
  } catch {
    checkFailed.value = true
  } finally {
    checking.value = false
  }
}

const options = computed(() => props.apiKey
  ? [
      { value: 'disabled', label: t(prefix.value + 'codexVideoReadBridgeDisabled') },
      { value: 'auto', label: t(prefix.value + 'videoProbeAuto') },
      { value: 'enabled', label: t(prefix.value + 'codexVideoReadBridgeEnabled') },
    ]
  : [
      { value: 'inherit', label: t(prefix.value + 'codexVideoReadBridgeInherit') },
      { value: 'enabled', label: t(prefix.value + 'codexVideoReadBridgeEnabled') },
      { value: 'disabled', label: t(prefix.value + 'codexVideoReadBridgeDisabled') },
    ])
const audioOptions = computed(() => [
  { value: 'frames', label: t('admin.accounts.openai.codexVideoReadFramesOnly') },
  { value: 'auto', label: t('admin.accounts.openai.codexVideoReadAutoAudio') },
  { value: 'required', label: t('admin.accounts.openai.codexVideoReadWithAudio') },
])
const summary = computed(() => {
  const bulk = props.scope === 'bulk'
  const bridge = bulk && !applyBridge.value ? t('admin.accounts.openai.codexVideoReadBridgeUnchanged')
    : mode.value === 'inherit' ? t('admin.accounts.openai.codexVideoReadBridgeBadgeInherit')
    : mode.value === 'enabled' ? t('admin.accounts.openai.codexVideoReadBridgeBadgeEnabled')
    : t('admin.accounts.openai.codexVideoReadBridgeBadgeDisabled')
  if (props.apiKey) return bridge
  const track = bulk && !applyAudio.value ? t('admin.accounts.openai.codexVideoReadAudioUnchanged')
    : audioOptions.value.find(option => option.value === audio.value)?.label
  return [bridge, track].join(' · ')
})
</script>

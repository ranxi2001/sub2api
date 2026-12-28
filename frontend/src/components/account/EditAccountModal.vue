<template>
  <BaseDialog
    :show="show"
    :title="t('admin.accounts.editAccount')"
    width="wide"
    @close="handleClose"
  >
    <form
      v-if="editingAccount"
      id="edit-account-form"
      @submit.prevent="handleSubmit"
      class="space-y-5"
    >
      <div data-testid="edit-account-platform-section">
        <label class="input-label flex items-center gap-2" for="edit-account-platform">
          {{ t('admin.accounts.platform') }}
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.accountEditPlatform" :user-id="authStore.user?.id" />
        </label>
        <Select
          id="edit-account-platform"
          data-testid="edit-account-platform"
          :model-value="editingAccount.platform"
          :options="platformOptions"
          :aria-label="t('admin.accounts.platform')"
          aria-describedby="edit-account-platform-hint"
          :disabled="platformOptions.length < 2 || submitting"
          @update:model-value="changePlatform"
        />
        <p id="edit-account-platform-hint" class="input-hint">{{ t(platformOptions.length < 2 ? 'admin.accounts.platformSwitch.boundCredentials' : 'admin.accounts.platformSwitch.hint') }}</p>
        <p v-if="platformChanged" class="mt-2 text-sm text-amber-600 dark:text-amber-400" role="status">
          {{ t('admin.accounts.platformSwitch.resetHint') }}
        </p>
      </div>
      <GatewayAccountFields v-if="editingAccount.type === 'gateway'" v-model:kind="gatewayKind" v-model:base-url="editBaseUrl"
        v-model:api-key="editApiKey" v-model:probe="upstreamBillingAutoProbeEnabled" editing />
      <GatewayModelSettings v-if="editingAccount.type === 'gateway'" v-model:models="allowedModels" v-model:mappings="modelMappings"
        :sync-credentials="supplier ? undefined : gatewaySyncCredentials" />
      <QwenPlatformNotice v-if="editingAccount?.platform === 'qwen'" :user-id="authStore.user?.id" />
      <NativeCNPlatformsNotice :user-id="authStore.user?.id" />
      <div v-if="supportsDomesticRouteProbe" class="rounded-lg border border-gray-200 p-3 dark:border-dark-600">
        <div class="flex items-center gap-2">
          <label class="flex items-center gap-2 text-sm">
            <input v-model="domesticRouteAutoSchedule" type="checkbox" data-testid="domestic-route-auto-schedule" />
            {{ t('admin.accounts.domesticRouteAutoSchedule') }}
          </label>
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.domesticRouteAutoSchedule" :user-id="authStore.user?.id" />
        </div>
        <p class="input-hint">{{ t('admin.accounts.domesticRouteAutoScheduleHint') }}</p>
      </div>
      <QwenCacheSettings v-if="editingAccount.platform === 'qwen' && editingAccount.type === 'apikey'" v-model:session-cache="qwenSessionCache" v-model:strict-affinity="qwenStrictAffinity" :user-id="authStore.user?.id" @base-url="setQwenBaseUrl" />
      <div v-if="editingAccount.credentials?.oauth_initial_selected_models != null" data-testid="initial-model-scope-snapshot" class="rounded-lg bg-amber-50 p-3 text-sm text-amber-800 dark:bg-amber-950/30 dark:text-amber-200">
        <div class="flex items-start gap-2"><p>{{ t('autoConfig.selection.accountHint') }}</p><NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.oauthInitialModelSelection" :user-id="authStore.user?.id" /></div>
        <label class="mt-2 flex items-center gap-2"><input v-model="releaseInitialModelSelection" data-testid="release-initial-model-selection" type="checkbox" />{{ t('autoConfig.selection.takeOver') }}</label>
      </div>
      <AccountUpstreamChannelBinding v-if="show && !supplier" :account-ids="[editingAccount.id]" />
      <div>
        <div class="mb-1 flex flex-wrap items-center justify-between gap-2">
          <label class="input-label mb-0">{{ t('common.name') }}</label>
          <UpstreamGroupSyncButton
            :user-id="authStore.user?.id"
            v-if="!supplier && (editingAccount.type === 'apikey' || (editingAccount.platform === 'antigravity' && editingAccount.type === 'upstream'))"
            v-model:name="form.name"
            v-model:notes="form.notes"
            :source="upstreamGroupSource"
            :allow-auto="editingAccount.type === 'apikey'"
            :auto="upstreamGroupSyncEnabled"
            @update:auto="setUpstreamGroupSync"
          />
        </div>
        <input v-model="form.name" type="text" required class="input" data-tour="edit-account-form-name" />
        <p v-if="editingAccount.type === 'apikey' && upstreamGroupSyncEnabled" class="input-hint">
          {{ t('admin.accounts.upstreamBilling.autoSyncGroupHint') }}
        </p>
      </div>
      <div>
        <label class="input-label">{{ t('admin.accounts.notes') }}</label>
        <textarea
          v-model="form.notes"
          rows="3"
          class="input"
          :placeholder="t('admin.accounts.notesPlaceholder')"
        ></textarea>
        <p class="input-hint">{{ t('admin.accounts.notesHint') }}</p>
      </div>
      <div class="flex items-start justify-between gap-4">
        <div>
          <label class="input-label">{{ t('admin.accounts.streamOnly') }}</label>
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.accountAntiDistillation" :user-id="authStore.user?.id" />
          <p class="input-hint">{{ t('admin.accounts.streamOnlyHint') }}</p>
        </div>
        <Toggle data-testid="edit-stream-only" :aria-label="t('admin.accounts.streamOnly')" v-model="form.stream_only" />
      </div>
      <AccountAntiDistillationSettings :account-id="editingAccount.id" :user-id="authStore.user?.id" :active="show" />

      <OpenAIAuthConnections v-if="editingAccount.platform === 'openai' && editingAccount.type === 'oauth' && !isSparkShadow"
        :account-id="editingAccount.id" :account-type="editingAccount.type" :active="show" />

      <SIWCAccountSettings v-if="editingAccount.platform === 'openai' && editingAccount.type === 'oauth' && !isSparkShadow"
        v-model:enabled="siwcEnabled" :account-id="editingAccount.id" :active="show" />

      <div v-if="editingAccount.platform === 'openai' && editingAccount.type === 'oauth' && !isSparkShadow" class="rounded-lg bg-gray-50 p-3 dark:bg-dark-800">
        <label class="flex items-center gap-2 text-sm"><input v-model="openaiModelAliases" type="checkbox" data-testid="openai-model-aliases" />{{ t('priorityScheduling.modelAliases') }}</label>
        <p class="input-hint">{{ t('priorityScheduling.modelAliasesHint') }}</p>
      </div>

      <div
        v-if="editingAccount.platform === 'openai' && editingAccount.type === 'oauth' && !isSparkShadow && globalPrismEnabled"
        class="rounded-lg border border-gray-200 p-3 dark:border-dark-600"
        data-testid="openai-prism-browser-oauth-settings"
      >
        <label class="flex items-center gap-2 text-sm">
          <input v-model="prismBrowserEnabled" type="checkbox" data-testid="openai-prism-browser-oauth-toggle" />
          <span>{{ t('admin.accounts.openai.prismBrowser') }}</span>
        </label>
        <p class="input-hint">{{ t('admin.accounts.openai.prismBrowserDesc') }}</p>
        <fieldset v-if="prismBrowserEnabled" class="mt-3" data-testid="prism-model-scope">
          <legend class="input-label">{{ t('admin.accounts.openai.prismBrowserModels') }}</legend>
          <div class="grid grid-cols-2 gap-2">
            <label v-for="model in prismSupportedModels" :key="model" class="flex items-center gap-2 text-sm">
              <input v-model="prismBrowserModels" type="checkbox" :value="model" :data-testid="`prism-model-${model}`" />
              <span>{{ model }}</span>
            </label>
          </div>
          <p class="input-hint">{{ t('admin.accounts.openai.prismBrowserModelsHint') }}</p>
          <p class="mt-2 text-xs text-primary-600 dark:text-primary-400">{{ t('admin.accounts.openai.prismBrowserManagedEndpoint') }}</p>
        </fieldset>
      </div>

      <!-- API Key fields (only for apikey type) -->
      <div v-if="editingAccount.type === 'apikey'" class="space-y-4">
        <GeminiUpstreamProtocolSettings v-if="editingAccount.platform === 'gemini'" v-model="geminiUpstreamProtocol" v-model:urls="geminiUpstreamURLs" :user-id="authStore.user?.id" />
        <div v-if="(!isCNApiKeyAccount || editApiProtocol !== 'adaptive') && !(editingAccount.platform === 'gemini' && geminiUpstreamProtocol === 'adaptive')">
          <label class="input-label">{{ t('admin.accounts.baseUrl') }}</label>
          <input
            v-model="editBaseUrl"
            type="text"
            class="input"
            :placeholder="
              editingAccount.platform === 'openai'
                ? 'https://api.openai.com'
                : editingAccount.platform === 'gemini'
                  ? 'https://generativelanguage.googleapis.com'
                  : editingAccount.platform === 'antigravity'
                    ? 'https://cloudcode-pa.googleapis.com'
                    : editingAccount.platform === 'grok'
                      ? 'https://api.x.ai/v1'
                      : 'https://api.anthropic.com'
            "
          />
          <p v-if="baseUrlHint" class="input-hint">{{ baseUrlHint }}</p>
          <GrokBaseUrlPresets
            v-if="editingAccount.platform === 'grok'"
            class="mt-2"
            @select="editBaseUrl = $event"
          />
          <CnBaseUrlPresets
            v-if="isCNApiKeyAccount && isCNProviderPlatform(editingAccount.platform)"
            class="mt-2"
            :platform="cnPresetPlatform"
            :mode="cnPresetMode"
            :protocol="editApiProtocol"
            :current-url="editBaseUrl"
            @select="onCnPresetSelect"
          />
        </div>
        <div v-else-if="editingAccount.platform !== 'gemini'">
          <label class="input-label">{{ t('admin.accounts.cnProviders.apiProtocol.endpoints') }}</label>
          <div class="mt-2 space-y-3">
            <div v-for="item in editAdaptiveProtocolOptions" :key="item.value">
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                {{ t(`admin.accounts.cnProviders.apiProtocol.${item.labelKey}`) }}
              </label>
              <input v-model="editAdaptiveBaseUrls[item.value]" type="text" class="input" />
            </div>
          </div>
          <p v-if="!cnSupportsNativeResponses(editingAccount.platform, currentOpenCodeOrCNMode())" class="input-hint">
            {{ t('admin.accounts.cnProviders.apiProtocol.responsesFallbackDesc') }}
          </p>
        </div>
        <!-- OpenCode Zen vs GO -->
        <div v-if="isCNApiKeyAccount && editingAccount.platform === 'opencode_go'">
          <label class="input-label">{{ t('admin.accounts.cnProviders.accountMode.title') }}</label>
          <div class="mt-2 grid grid-cols-1 gap-3 sm:grid-cols-2">
            <button
              type="button"
              @click="editOpenCodeAccountMode = 'zen'"
              :class="[
                'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
                editOpenCodeAccountMode === 'zen'
                  ? 'border-amber-500 bg-amber-50 dark:bg-amber-900/20'
                  : 'border-gray-200 hover:border-gray-400 dark:border-dark-600 dark:hover:border-gray-600'
              ]"
            >
              <div
                :class="[
                  'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                  editOpenCodeAccountMode === 'zen' ? 'bg-amber-500 text-white' : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
                ]"
              >
                <Icon name="creditCard" size="sm" />
              </div>
              <div>
                <span class="block text-sm font-medium text-gray-900 dark:text-white">{{ t('admin.accounts.opencodeGo.accountMode.zen') }}</span>
                <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.opencodeGo.accountMode.zenDesc') }}</span>
              </div>
            </button>
            <button
              type="button"
              @click="editOpenCodeAccountMode = 'go'"
              :class="[
                'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
                editOpenCodeAccountMode === 'go'
                  ? 'border-amber-500 bg-amber-50 dark:bg-amber-900/20'
                  : 'border-gray-200 hover:border-gray-400 dark:border-dark-600 dark:hover:border-gray-600'
              ]"
            >
              <div
                :class="[
                  'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                  editOpenCodeAccountMode === 'go' ? 'bg-amber-500 text-white' : 'bg-gray-100 text-gray-500 dark:bg-dark-600 dark:text-gray-400'
                ]"
              >
                <Icon name="bolt" size="sm" />
              </div>
              <div>
                <span class="block text-sm font-medium text-gray-900 dark:text-white">{{ t('admin.accounts.opencodeGo.accountMode.go') }}</span>
                <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.opencodeGo.accountMode.goDesc') }}</span>
              </div>
            </button>
          </div>
        </div>
        <!-- Account Mode Selection (providers using the generic form) -->
        <div v-if="isGenericMultiProtocolAccount && genericAccountModes.length > 1" data-testid="edit-generic-account-mode">
          <label class="input-label">{{ t('admin.accounts.cnProviders.accountMode.title') }}</label>
          <div class="mt-2 flex flex-wrap gap-2">
            <button
              v-for="mode in genericAccountModes"
              :key="mode"
              type="button"
              :class="[
                'rounded-lg border-2 px-3 py-1.5 text-xs transition-all',
                editAccountMode === mode
                  ? 'border-primary-500 bg-primary-50 font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
                  : 'border-gray-200 text-gray-700 hover:border-gray-400 dark:border-dark-600 dark:text-gray-300 dark:hover:border-gray-600'
              ]"
              @click="editAccountMode = mode"
            >
              {{ providerModeLabel(mode, t) }}
            </button>
          </div>
        </div>
        <!-- Ollama Cloud credits 模式的月度信用额度（USD）：额度分母 -->
        <div v-if="isOllamaCreditsAccount" data-testid="edit-ollama-monthly-credit">
          <label class="input-label">{{ t('admin.accounts.ollamaCloud.accountMode.monthlyCreditUsd') }}</label>
          <input
            v-model="editOllamaMonthlyCreditUsd"
            type="number"
            min="0"
            step="any"
            class="input"
            :placeholder="t('admin.accounts.ollamaCloud.accountMode.monthlyCreditUsdPlaceholder')"
            data-testid="edit-ollama-monthly-credit-usd"
          />
        </div>
        <!-- Account Mode Selection (CN providers) -->
        <div v-if="isCNApiKeyAccount && isCNProviderPlatform(editingAccount.platform)">
          <label class="input-label">{{ t('admin.accounts.cnProviders.accountMode.title') }}</label>
          <div class="mt-2 flex flex-wrap gap-2">
            <button
              v-for="opt in cnAccountModeOptions"
              :key="opt.value"
              type="button"
              :class="[
                'rounded-lg border-2 px-3 py-1.5 text-xs transition-all',
                editAccountMode === opt.value
                  ? 'border-primary-500 bg-primary-50 font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
                  : 'border-gray-200 text-gray-700 hover:border-gray-400 dark:border-dark-600 dark:text-gray-300 dark:hover:border-gray-600'
              ]"
              @click="editAccountMode = opt.value"
            >
              {{ t(`admin.accounts.cnProviders.accountMode.${opt.labelKey}`) }}
            </button>
          </div>
          <p class="input-hint">{{ t(`admin.accounts.cnProviders.accountMode.${editAccountMode}Desc`) }}</p>
        </div>
        <!-- API Protocol Selection (CN providers / OpenCode) -->
        <div v-if="isCNApiKeyAccount">
          <label class="input-label">{{ t('admin.accounts.cnProviders.apiProtocol.title') }}</label>
          <div class="mt-2 flex flex-wrap gap-2">
            <button
              v-for="opt in cnProtocolOptions"
              :key="opt.value"
              type="button"
              :class="[
                'rounded-lg border-2 px-3 py-1.5 text-xs transition-all',
                editApiProtocol === opt.value
                  ? 'border-primary-500 bg-primary-50 font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
                  : 'border-gray-200 text-gray-700 hover:border-gray-400 dark:border-dark-600 dark:text-gray-300 dark:hover:border-gray-600'
              ]"
              @click="editApiProtocol = opt.value"
            >
              {{ t(`admin.accounts.cnProviders.apiProtocol.${opt.labelKey}`) }}
            </button>
          </div>
          <p class="input-hint">{{ t(`admin.accounts.cnProviders.apiProtocol.${cnProtocolDescKey}Desc`) }}</p>
        </div>
        <OpenCodeGoProtocolRulesEditor
          v-if="isCNApiKeyAccount && providerRoutesByModel(editingAccount.platform) && editApiProtocol === 'adaptive'"
          v-model:rows="editOpenCodeGoProtocolRules"
          :platform="editingAccount.platform"
          :plan="currentOpenCodeOrCNMode()"
        />
        <!-- Zhipu 团队版 Coding Plan：组织/项目 ID（可选，填写后用量查询走团队版端点） -->
        <div v-if="editingAccount.platform === 'zhipu' && editAccountMode === 'coding'">
          <div class="flex items-center">
            <label class="input-label">{{ t('admin.accounts.cnProviders.zhipuTeam.title') }}</label>
            <HelpTooltip trigger="click" width-class="w-80">
              <p class="mb-1 font-medium">{{ t('admin.accounts.cnProviders.zhipuTeam.help.title') }}</p>
              <ol class="list-decimal space-y-1 pl-4">
                <li>{{ t('admin.accounts.cnProviders.zhipuTeam.help.step1') }}</li>
                <li>{{ t('admin.accounts.cnProviders.zhipuTeam.help.step2') }}</li>
                <li>{{ t('admin.accounts.cnProviders.zhipuTeam.help.step3') }}</li>
                <li>{{ t('admin.accounts.cnProviders.zhipuTeam.help.step4') }}</li>
              </ol>
              <p class="mt-2 break-all rounded bg-black/20 p-1.5 font-mono text-[11px] leading-relaxed">
                {{ t('admin.accounts.cnProviders.zhipuTeam.help.example') }}
              </p>
            </HelpTooltip>
          </div>
          <div class="mt-2 grid gap-4 sm:grid-cols-2">
            <div>
              <label class="input-label">{{ t('admin.accounts.cnProviders.zhipuTeam.organization') }}</label>
              <input v-model="editZhipuOrganization" type="text" class="input" :placeholder="t('admin.accounts.cnProviders.zhipuTeam.organizationPlaceholder')" />
            </div>
            <div>
              <label class="input-label">{{ t('admin.accounts.cnProviders.zhipuTeam.project') }}</label>
              <input v-model="editZhipuProject" type="text" class="input" :placeholder="t('admin.accounts.cnProviders.zhipuTeam.projectPlaceholder')" />
            </div>
          </div>
          <p class="input-hint mt-2">{{ t('admin.accounts.cnProviders.zhipuTeam.hint') }}</p>
        </div>
        <div>
          <label class="input-label">{{ t('admin.accounts.apiKey') }}</label>
          <input
            v-model="editApiKey"
            type="password"
            class="input font-mono"
            autocomplete="new-password"
            data-1p-ignore
            data-lpignore="true"
            data-bwignore="true"
            :placeholder="
              editingAccount.platform === 'openai'
                ? 'sk-proj-...'
                : editingAccount.platform === 'gemini'
                  ? 'AQ.Ab...'
                  : editingAccount.platform === 'antigravity'
                    ? 'sk-...'
                    : editingAccount.platform === 'grok'
                      ? 'xai-...'
                      : editingAccount.platform === 'mistral'
                        ? 'API Key'
                        : 'sk-ant-...'
            "
          />
          <p class="input-hint">{{ t('admin.accounts.leaveEmptyToKeep') }}</p>
        </div>

        <!-- Model Restriction Section (不适用于 Antigravity) -->
        <div
          v-if="editingAccount.platform !== 'antigravity'"
          class="border-t border-gray-200 pt-4 dark:border-dark-600"
          :data-testid="editingAccount.platform === 'grok' ? 'grok-model-settings' : undefined"
        >
          <label class="input-label">{{ t('admin.accounts.modelRestriction') }}</label>

          <div
            v-if="isOpenAIModelRestrictionDisabled"
            class="mb-3 rounded-lg bg-amber-50 p-3 dark:bg-amber-900/20"
          >
            <p class="text-xs text-amber-700 dark:text-amber-400">
              {{ t('admin.accounts.openai.modelRestrictionDisabledByPassthrough') }}
            </p>
          </div>

          <template v-else>
            <!-- Mode Toggle -->
            <div
              :data-testid="editingAccount.platform === 'grok' ? 'grok-model-mode-tabs' : undefined"
              :class="editingAccount.platform === 'grok'
                ? 'mb-4 flex gap-1 rounded-xl bg-gray-100 p-1 dark:bg-dark-900'
                : 'mb-4 flex gap-2'"
            >
              <button
                type="button"
                @click="modelRestrictionMode = 'whitelist'"
                :aria-pressed="editingAccount.platform === 'grok' ? modelRestrictionMode === 'whitelist' : undefined"
                :class="editingAccount.platform === 'grok'
                  ? [
                      'rounded-lg px-3 py-2 text-sm',
                      modelRestrictionMode === 'whitelist'
                        ? 'bg-white text-cyan-700 shadow-sm dark:bg-dark-800 dark:text-cyan-300'
                        : 'text-gray-600 hover:text-gray-900 dark:text-gray-300 dark:hover:text-gray-100'
                    ]
                  : [
                      'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                      modelRestrictionMode === 'whitelist'
                        ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400'
                        : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
                    ]"
              >
                <svg
                  v-if="editingAccount.platform !== 'grok'"
                  class="mr-1.5 inline h-4 w-4"
                  fill="none"
                  viewBox="0 0 24 24"
                  stroke="currentColor"
                >
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-width="2"
                    d="M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z"
                  />
                </svg>
                {{ t('admin.accounts.modelWhitelist') }}
              </button>
              <button
                type="button"
                @click="modelRestrictionMode = 'mapping'"
                :aria-pressed="editingAccount.platform === 'grok' ? modelRestrictionMode === 'mapping' : undefined"
                :class="editingAccount.platform === 'grok'
                  ? [
                      'rounded-lg px-3 py-2 text-sm',
                      modelRestrictionMode === 'mapping'
                        ? 'bg-white text-purple-700 shadow-sm dark:bg-dark-800 dark:text-purple-300'
                        : 'text-gray-600 hover:text-gray-900 dark:text-gray-300 dark:hover:text-gray-100'
                    ]
                  : [
                      'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                      modelRestrictionMode === 'mapping'
                        ? 'bg-purple-100 text-purple-700 dark:bg-purple-900/30 dark:text-purple-400'
                        : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
                    ]"
              >
                <svg
                  v-if="editingAccount.platform !== 'grok'"
                  class="mr-1.5 inline h-4 w-4"
                  fill="none"
                  viewBox="0 0 24 24"
                  stroke="currentColor"
                >
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-width="2"
                    d="M8 7h12m0 0l-4-4m4 4l-4 4m0 6H4m0 0l4 4m-4-4l4-4"
                  />
                </svg>
                {{ t('admin.accounts.modelMapping') }}
              </button>
            </div>

            <GrokModelDiagnosticsPanel
              v-if="editingAccount.platform === 'grok'"
              :key="'grok-diagnostics-' + editingAccount.id"
              :diagnostics="grokDiagnostics"
              :loading="diagnosticsLoading"
              :dirty="grokDiagnosticsDirty"
              :refresh-failed="diagnosticsRefreshFailed"
              :can-sync="!supplier && !platformChanged && Boolean(editingAccount.id)"
              :syncing="isGrokCatalogSyncing"
              @sync="requestGrokCatalogSync"
            />

            <ModelWhitelistSelector
              ref="grokApiKeyWhitelistRef"
              v-show="modelRestrictionMode === 'whitelist'"
              v-model="allowedModels"
              v-model:model-mappings="modelMappings"
              :platform="editingAccount?.platform || 'anthropic'"
              :account-id="platformChanged ? undefined : editingAccount?.id"
              :show-sync-button="!supplier && (editingAccount.platform !== 'grok' || !editingAccount.id)"
              @upstream-sync-finished="refreshGrokDiagnostics"
            />

            <!-- Whitelist Mode -->
            <div v-if="modelRestrictionMode === 'whitelist'">
              <p class="text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.selectedModels', { count: allowedModels.length }) }}
                <span v-if="allowedModels.length === 0 && modelMappings.length === 0">{{
                  t('admin.accounts.supportsAllModels')
                }}</span>
              </p>
            </div>

            <!-- Mapping Mode -->
            <div v-else :data-testid="editingAccount.platform === 'grok' ? 'grok-model-mapping-editor' : undefined">
              <div :class="editingAccount.platform === 'grok' ? 'mb-3' : 'mb-3 rounded-lg bg-purple-50 p-3 dark:bg-purple-900/20'">
                <p :class="editingAccount.platform === 'grok' ? 'text-xs text-gray-500 dark:text-dark-400' : 'text-xs text-purple-700 dark:text-purple-400'">
                  <svg
                    v-if="editingAccount.platform !== 'grok'"
                    class="mr-1 inline h-4 w-4"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                  >
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      stroke-width="2"
                      d="M13 16h-1v-4h-1m1-4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z"
                    />
                  </svg>
                  {{ t('admin.accounts.mapRequestModels') }}
                </p>
              </div>

              <div
                v-if="editingAccount.platform === 'grok'"
                class="mb-1.5 grid grid-cols-[minmax(0,1fr)_1rem_minmax(0,1.2fr)_2rem] gap-1.5 text-xs text-gray-500 dark:text-dark-400 sm:gap-2"
              >
                <span>{{ t('admin.accounts.grokModelDiagnostics.requestColumn') }}</span>
                <span></span>
                <span>{{ t('admin.accounts.grokModelDiagnostics.targetColumn') }}</span>
              </div>

            <!-- Model Mapping List -->
            <div v-if="modelMappings.length > 0" class="mb-3 space-y-2">
              <div
                v-for="(mapping, index) in modelMappings"
                :key="getModelMappingKey(mapping)"
                :data-testid="editingAccount.platform === 'grok' ? 'grok-model-mapping-row' : undefined"
                :class="editingAccount.platform === 'grok'
                  ? 'grid grid-cols-[minmax(0,1fr)_1rem_minmax(0,1.2fr)_2rem] items-center gap-1.5 sm:gap-2'
                  : 'flex items-center gap-2'"
              >
                <input
                  v-model="mapping.from"
                  type="text"
                  :aria-label="editingAccount.platform === 'grok' ? t('admin.accounts.grokModelDiagnostics.mappingFromAria', { index: index + 1 }) : undefined"
                  :class="editingAccount.platform === 'grok' ? 'input min-w-0 w-full font-mono text-xs' : 'input flex-1'"
                  :placeholder="t('admin.accounts.requestModel')"
                />
                <Icon
                  v-if="editingAccount.platform === 'grok'"
                  name="arrowRight"
                  size="sm"
                  aria-hidden="true"
                  class="w-4 shrink-0 text-gray-400"
                />
                <svg
                  v-else
                  class="h-4 w-4 flex-shrink-0 text-gray-400"
                  fill="none"
                  viewBox="0 0 24 24"
                  stroke="currentColor"
                >
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-width="2"
                    d="M14 5l7 7m0 0l-7 7m7-7H3"
                  />
                </svg>
                <input
                  v-model="mapping.to"
                  type="text"
                  :aria-label="editingAccount.platform === 'grok' ? t('admin.accounts.grokModelDiagnostics.mappingTargetAria', { index: index + 1 }) : undefined"
                  :class="editingAccount.platform === 'grok' ? 'input min-w-0 w-full font-mono text-xs' : 'input flex-1'"
                  :placeholder="t('admin.accounts.actualModel')"
                />
                <button
                  type="button"
                  @click="removeModelMapping(index)"
                  :aria-label="editingAccount.platform === 'grok' ? t('admin.accounts.grokModelDiagnostics.removeMappingAria', { index: index + 1 }) : undefined"
                  :class="editingAccount.platform === 'grok'
                    ? 'rounded-lg p-1.5 text-gray-500 hover:bg-gray-100 focus-visible:ring-2 focus-visible:ring-primary-500 dark:text-gray-400 dark:hover:bg-dark-700'
                    : 'rounded-lg p-2 text-red-500 transition-colors hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20'"
                >
                  <Icon v-if="editingAccount.platform === 'grok'" name="trash" size="sm" aria-hidden="true" />
                  <svg v-else class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      stroke-width="2"
                      d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16"
                    />
                  </svg>
                </button>
              </div>
            </div>

            <button
              type="button"
              @click="addModelMapping"
              :data-testid="editingAccount.platform === 'grok' ? 'grok-model-mapping-add' : undefined"
              :class="editingAccount.platform === 'grok'
                ? 'mb-3 inline-flex items-center gap-1 py-2 text-xs text-primary-700 dark:text-primary-300'
                : 'mb-3 w-full rounded-lg border-2 border-dashed border-gray-300 px-4 py-2 text-gray-600 transition-colors hover:border-gray-400 hover:text-gray-700 dark:border-dark-500 dark:text-gray-400 dark:hover:border-dark-400 dark:hover:text-gray-300'"
            >
              <svg
                class="mr-1 inline h-4 w-4"
                fill="none"
                viewBox="0 0 24 24"
                stroke="currentColor"
              >
                <path
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  stroke-width="2"
                  d="M12 4v16m8-8H4"
                />
              </svg>
              {{ t('admin.accounts.addMapping') }}
            </button>

              <!-- Quick Add Buttons -->
              <div class="flex flex-wrap gap-2">
                <button
                  v-for="preset in presetMappings"
                  :key="preset.label"
                  type="button"
                  @click="addPresetMapping(preset.from, preset.to)"
                  :class="['rounded-lg px-3 py-1 text-xs transition-colors', preset.color]"
                >
                  + {{ preset.label }}
                </button>
              </div>
            </div>
          </template>
        </div>

        <!-- Pool Mode Section -->
        <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
          <div class="mb-3 flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.poolMode') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.poolModeHint') }}
              </p>
            </div>
            <button
              type="button"
              @click="poolModeEnabled = !poolModeEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                poolModeEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  poolModeEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <div v-if="poolModeEnabled" class="rounded-lg bg-blue-50 p-3 dark:bg-blue-900/20">
            <p class="text-xs text-blue-700 dark:text-blue-400">
              <Icon name="exclamationCircle" size="sm" class="mr-1 inline" :stroke-width="2" />
              {{ t('admin.accounts.poolModeInfo') }}
            </p>
          </div>
          <div v-if="poolModeEnabled" class="mt-3">
            <label class="input-label">{{ t('admin.accounts.poolModeRetryCount') }}</label>
            <input
              v-model.number="poolModeRetryCount"
              type="number"
              min="0"
              :max="MAX_POOL_MODE_RETRY_COUNT"
              step="1"
              class="input"
            />
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{
                t('admin.accounts.poolModeRetryCountHint', {
                  default: DEFAULT_POOL_MODE_RETRY_COUNT,
                  max: MAX_POOL_MODE_RETRY_COUNT
                })
              }}
            </p>
          </div>
          <PoolErrorGuardFields v-if="poolModeEnabled" v-model="poolErrorGuard" :user-id="authStore.user?.id" />
          <div v-if="poolModeEnabled" class="mt-3">
            <label class="input-label">{{ t('admin.accounts.poolModeRetryStatusCodes') }}</label>
            <input
              v-model="poolModeRetryStatusCodesInput"
              type="text"
              class="input"
              :placeholder="DEFAULT_POOL_MODE_RETRY_STATUS_CODES.join(', ')"
            />
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.poolModeRetryStatusCodesHint', { default: DEFAULT_POOL_MODE_RETRY_STATUS_CODES.join(', ') }) }}
            </p>
          </div>
        </div>

        <!-- Gemini 显式缓存上游开关：仅自定义地址的 Gemini API Key 账号 -->
        <div
          v-if="editingAccount.platform === 'gemini' && geminiUpstreamProtocol === 'gemini' && !isOfficialGeminiBaseUrl(editBaseUrl)"
          class="border-t border-gray-200 pt-4 dark:border-dark-600"
          data-testid="explicit-cache-upstream-section"
        >
          <div class="flex items-center justify-between gap-4">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.explicitCacheUpstream') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.explicitCacheUpstreamHint') }}
              </p>
            </div>
            <Toggle
              v-model="explicitCacheUpstreamEnabled"
              data-testid="explicit-cache-upstream-toggle"
              :aria-label="t('admin.accounts.explicitCacheUpstream')"
            />
          </div>
          <div v-if="explicitCacheUpstreamEnabled" class="mt-3 rounded-lg bg-blue-50 p-3 dark:bg-blue-900/20">
            <p class="text-xs text-blue-700 dark:text-blue-400">
              <Icon name="exclamationCircle" size="sm" class="mr-1 inline" :stroke-width="2" />
              {{ t('admin.accounts.explicitCacheUpstreamInfo') }}
            </p>
          </div>
          <div v-if="explicitCacheUpstreamEnabled" class="mt-3">
            <label class="input-label">{{ t('admin.accounts.explicitCacheUpstreamMaxTTL') }}</label>
            <input
              v-model="explicitCacheUpstreamMaxTTL"
              data-testid="explicit-cache-upstream-max-ttl"
              type="number"
              min="1"
              step="1"
              class="input"
              placeholder="86400"
            />
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.explicitCacheUpstreamMaxTTLHint') }}
            </p>
          </div>
        </div>

        <!-- Custom Error Codes Section -->
        <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
          <div class="mb-3 flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.customErrorCodes') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.customErrorCodesHint') }}
              </p>
            </div>
            <button
              type="button"
              @click="customErrorCodesEnabled = !customErrorCodesEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                customErrorCodesEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  customErrorCodesEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>

          <div v-if="customErrorCodesEnabled" class="space-y-3">
            <div class="rounded-lg bg-amber-50 p-3 dark:bg-amber-900/20">
              <p class="text-xs text-amber-700 dark:text-amber-400">
                <Icon name="exclamationTriangle" size="sm" class="mr-1 inline" :stroke-width="2" />
                {{ t('admin.accounts.customErrorCodesWarning') }}
              </p>
            </div>

            <!-- Error Code Buttons -->
            <div class="flex flex-wrap gap-2">
              <button
                v-for="code in commonErrorCodes"
                :key="code.value"
                type="button"
                @click="toggleErrorCode(code.value)"
                :class="[
                  'rounded-lg px-3 py-1.5 text-sm font-medium transition-colors',
                  selectedErrorCodes.includes(code.value)
                    ? 'bg-red-100 text-red-700 ring-1 ring-red-500 dark:bg-red-900/30 dark:text-red-400'
                    : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
                ]"
              >
                {{ code.value }} {{ code.label }}
              </button>
            </div>

            <!-- Manual input -->
            <div class="flex items-center gap-2">
              <input
                v-model.number="customErrorCodeInput"
                type="number"
                min="100"
                max="599"
                class="input flex-1"
                :placeholder="t('admin.accounts.enterErrorCode')"
                @keyup.enter="addCustomErrorCode"
              />
              <button type="button" @click="addCustomErrorCode" class="btn btn-secondary px-3">
                <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-width="2"
                    d="M12 4v16m8-8H4"
                  />
                </svg>
              </button>
            </div>

            <!-- Selected codes summary -->
            <div class="flex flex-wrap gap-1.5">
              <span
                v-for="code in selectedErrorCodes.sort((a, b) => a - b)"
                :key="code"
                class="inline-flex items-center gap-1 rounded-full bg-red-100 px-2.5 py-0.5 text-sm font-medium text-red-700 dark:bg-red-900/30 dark:text-red-400"
              >
                {{ code }}
                <button
                  type="button"
                  @click="removeErrorCode(code)"
                  class="hover:text-red-900 dark:hover:text-red-300"
                >
                  <Icon name="x" size="sm" :stroke-width="2" />
                </button>
              </span>
              <span v-if="selectedErrorCodes.length === 0" class="text-xs text-gray-400">
                {{ t('admin.accounts.noneSelectedUsesDefault') }}
              </span>
            </div>
          </div>
        </div>

      </div>

      <div
        v-if="editingAccount.platform === 'grok'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between gap-4">
          <div class="min-w-0">
            <label class="input-label mb-0">{{ t('admin.accounts.grokSkipForbiddenPause.title') }}</label>
            <p id="grok-skip-forbidden-pause-hint" class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.grokSkipForbiddenPause.hint') }}
            </p>
          </div>
          <Toggle
            v-model="grokSkipForbiddenPause"
            data-testid="grok-skip-forbidden-pause-toggle"
            :aria-label="t('admin.accounts.grokSkipForbiddenPause.title')"
            aria-describedby="grok-skip-forbidden-pause-hint"
          />
        </div>
      </div>

      <div
        v-if="editingAccount.platform === 'grok'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between gap-4">
          <div class="min-w-0">
            <label class="input-label mb-0">
              {{ t('admin.accounts.grokSkipServerErrorPause.title') }}
              <NewFeatureBadge v-if="authStore.user?.id != null" :notice-id="NEW_FEATURE_NOTICES.grokSkipServerErrorPause" :user-id="authStore.user?.id" />
            </label>
            <p id="grok-skip-server-error-pause-hint" class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.grokSkipServerErrorPause.hint') }}
            </p>
          </div>
          <Toggle
            v-model="grokSkipServerErrorPause"
            data-testid="grok-skip-server-error-pause-toggle"
            :aria-label="t('admin.accounts.grokSkipServerErrorPause.title')"
            aria-describedby="grok-skip-server-error-pause-hint"
          />
        </div>
      </div>

      <!-- Grok OAuth client-tool prompt cache opt-in -->
      <div
        v-if="editingAccount.platform === 'grok' && editingAccount.type === 'oauth'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between gap-4">
          <div class="min-w-0">
            <label class="input-label mb-0">{{ t('admin.accounts.grokClientToolCache.title') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.grokClientToolCache.hint') }}
            </p>
          </div>
          <Toggle
            v-model="grokClientToolCacheEnabled"
            data-testid="grok-client-tool-cache-toggle"
            :aria-label="t('admin.accounts.grokClientToolCache.title')"
          />
        </div>
      </div>

      <!-- Grok OAuth media generation eligibility override -->
      <div
        v-if="!supplier && isGrokOAuthAccount"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
        data-testid="grok-media-eligibility-card"
      >
        <div class="space-y-3">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.grokMediaEligibility.title') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.grokMediaEligibility.hint') }}
            </p>
          </div>
          <select
            v-model="grokMediaEligibilityMode"
            class="input"
            data-testid="grok-media-eligibility-mode"
            :disabled="grokMediaEligibilityLoading"
          >
            <option value="auto">{{ t('admin.accounts.grokMediaEligibility.auto') }}</option>
            <option value="enabled">{{ t('admin.accounts.grokMediaEligibility.enabled') }}</option>
            <option value="disabled">{{ t('admin.accounts.grokMediaEligibility.disabled') }}</option>
          </select>
          <p v-if="grokMediaEligibilityLoading" class="text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.grokMediaEligibility.loading') }}
          </p>
          <p v-else-if="grokMediaEligibilityError" class="text-xs text-red-600 dark:text-red-400">
            {{ grokMediaEligibilityError }}
          </p>
          <div v-else-if="grokMediaEligibilityState" class="rounded-lg bg-gray-50 p-3 text-xs dark:bg-dark-700">
            <span class="font-medium">{{ t('admin.accounts.grokMediaEligibility.current') }}</span>
            <span class="ml-1" data-testid="grok-media-eligibility-status">
              {{ grokMediaEligibilityState.eligible ? t('admin.accounts.grokMediaEligibility.eligible') : t('admin.accounts.grokMediaEligibility.ineligible') }}
              · {{ t(`admin.accounts.grokMediaEligibility.reasons.${grokMediaEligibilityState.reason}`) }}
            </span>
          </div>
          <div
            v-if="grokMediaEligibilityMode === 'enabled'"
            class="rounded-lg bg-amber-50 p-3 dark:bg-amber-900/20"
          >
            <p class="text-xs text-amber-700 dark:text-amber-400">
              <Icon name="exclamationTriangle" size="sm" class="mr-1 inline" :stroke-width="2" />
              {{ t('admin.accounts.grokMediaEligibility.forceEnableWarning') }}
            </p>
          </div>
          <p v-else-if="grokMediaEligibilityMode === 'auto'" class="text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.grokMediaEligibility.autoHint') }}
          </p>
        </div>
      </div>

      <!-- Grok OAuth Custom Upstream URL (仅改写转发端点，OAuth 授权/刷新不受影响) -->
      <div
        v-if="editingAccount.platform === 'grok' && editingAccount.type === 'oauth'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="mb-3 flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.grokCustomBaseUrl.title') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.grokCustomBaseUrl.hint') }}
            </p>
          </div>
          <button
            type="button"
            data-testid="grok-custom-base-url-toggle"
            @click="grokOAuthCustomBaseUrlEnabled = !grokOAuthCustomBaseUrlEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              grokOAuthCustomBaseUrlEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                grokOAuthCustomBaseUrlEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <div v-if="grokOAuthCustomBaseUrlEnabled" class="space-y-2">
          <input
            v-model="grokOAuthBaseUrl"
            type="text"
            class="input"
            data-testid="grok-custom-base-url-input"
            :placeholder="t('admin.accounts.grokCustomBaseUrl.placeholder')"
          />
          <GrokBaseUrlPresets @select="grokOAuthBaseUrl = $event" />
        </div>
      </div>

      <!-- Header Override Section (eligible API-key platforms + grok OAuth) -->
      <div v-if="headerOverrideCapable" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.headerOverride.title') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.headerOverride.hint') }}
            </p>
          </div>
          <button
            type="button"
            @click="headerOverrideEnabled = !headerOverrideEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              headerOverrideEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                headerOverrideEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>

        <div v-if="headerOverrideEnabled" class="space-y-3">
          <div class="rounded-lg bg-blue-50 p-3 dark:bg-blue-900/20">
            <p class="text-xs text-blue-700 dark:text-blue-400">
              <Icon name="exclamationCircle" size="sm" class="mr-1 inline" :stroke-width="2" />
              {{ t('admin.accounts.headerOverride.info') }}
            </p>
          </div>

          <HeaderOverrideEditor

            :user-id="authStore.user?.id"
            :rows="headerOverrideRows"
            :allow-variables="headerOverrideAllowVariables"
            @update:rows="headerOverrideRows = $event"
          />
        </div>
      </div>

      <!-- OpenAI/Grok OAuth Model Mapping (OAuth 类型没有 apikey 容器，需要独立的模型映射区域) -->
      <div
        v-if="(editingAccount.platform === 'openai' || editingAccount.platform === 'grok') && editingAccount.type === 'oauth'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
        :data-testid="editingAccount.platform === 'grok' ? 'grok-model-settings' : undefined"
      >
        <label class="input-label">{{ t('admin.accounts.modelRestriction') }}</label>

        <div
          v-if="isOpenAIModelRestrictionDisabled"
          class="mb-3 rounded-lg bg-amber-50 p-3 dark:bg-amber-900/20"
        >
          <p class="text-xs text-amber-700 dark:text-amber-400">
            {{ t('admin.accounts.openai.modelRestrictionDisabledByPassthrough') }}
          </p>
        </div>

        <template v-else>
          <!-- Mode Toggle -->
          <div
            :data-testid="editingAccount.platform === 'grok' ? 'grok-model-mode-tabs' : undefined"
            :class="editingAccount.platform === 'grok'
              ? 'mb-4 flex gap-1 rounded-xl bg-gray-100 p-1 dark:bg-dark-900'
              : 'mb-4 flex gap-2'"
          >
            <button
              type="button"
              @click="modelRestrictionMode = 'whitelist'"
              :aria-pressed="editingAccount.platform === 'grok' ? modelRestrictionMode === 'whitelist' : undefined"
              :class="editingAccount.platform === 'grok'
                ? [
                    'rounded-lg px-3 py-2 text-sm',
                    modelRestrictionMode === 'whitelist'
                      ? 'bg-white text-cyan-700 shadow-sm dark:bg-dark-800 dark:text-cyan-300'
                      : 'text-gray-600 hover:text-gray-900 dark:text-gray-300 dark:hover:text-gray-100'
                  ]
                : [
                    'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                    modelRestrictionMode === 'whitelist'
                      ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400'
                      : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
                  ]"
            >
              {{ t('admin.accounts.modelWhitelist') }}
            </button>
            <button
              type="button"
              @click="modelRestrictionMode = 'mapping'"
              :aria-pressed="editingAccount.platform === 'grok' ? modelRestrictionMode === 'mapping' : undefined"
              :class="editingAccount.platform === 'grok'
                ? [
                    'rounded-lg px-3 py-2 text-sm',
                    modelRestrictionMode === 'mapping'
                      ? 'bg-white text-purple-700 shadow-sm dark:bg-dark-800 dark:text-purple-300'
                      : 'text-gray-600 hover:text-gray-900 dark:text-gray-300 dark:hover:text-gray-100'
                  ]
                : [
                    'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                    modelRestrictionMode === 'mapping'
                      ? 'bg-purple-100 text-purple-700 dark:bg-purple-900/30 dark:text-purple-400'
                      : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
                  ]"
            >
              {{ t('admin.accounts.modelMapping') }}
            </button>
          </div>

          <GrokModelDiagnosticsPanel
            v-if="editingAccount.platform === 'grok'"
            :key="'grok-diagnostics-' + editingAccount.id"
            :diagnostics="grokDiagnostics"
            :loading="diagnosticsLoading"
            :dirty="grokDiagnosticsDirty"
            :refresh-failed="diagnosticsRefreshFailed"
            :can-sync="!supplier && !platformChanged && Boolean(editingAccount.id)"
            :syncing="isGrokCatalogSyncing"
            @sync="requestGrokCatalogSync"
          />

          <ModelWhitelistSelector
            ref="grokOAuthWhitelistRef"
            v-show="modelRestrictionMode === 'whitelist'"
            v-model="allowedModels"
            v-model:model-mappings="modelMappings"
            :platform="editingAccount?.platform || 'anthropic'"
            :account-id="platformChanged ? undefined : editingAccount?.id"
            :show-sync-button="!supplier && (editingAccount.platform !== 'grok' || !editingAccount.id)"
            @upstream-sync-finished="refreshGrokDiagnostics"
          />

          <!-- Whitelist Mode -->
          <div v-if="modelRestrictionMode === 'whitelist'">
            <p class="text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.selectedModels', { count: allowedModels.length }) }}
              <span v-if="allowedModels.length === 0 && modelMappings.length === 0">{{
                t('admin.accounts.supportsAllModels')
              }}</span>
            </p>
          </div>

          <!-- Mapping Mode -->
          <div v-else :data-testid="editingAccount.platform === 'grok' ? 'grok-model-mapping-editor' : undefined">
            <div :class="editingAccount.platform === 'grok' ? 'mb-3' : 'mb-3 rounded-lg bg-purple-50 p-3 dark:bg-purple-900/20'">
              <p :class="editingAccount.platform === 'grok' ? 'text-xs text-gray-500 dark:text-dark-400' : 'text-xs text-purple-700 dark:text-purple-400'">
                {{ t('admin.accounts.mapRequestModels') }}
              </p>
            </div>

            <div
              v-if="editingAccount.platform === 'grok'"
              class="mb-1.5 grid grid-cols-[minmax(0,1fr)_1rem_minmax(0,1.2fr)_2rem] gap-1.5 text-xs text-gray-500 dark:text-dark-400 sm:gap-2"
            >
              <span>{{ t('admin.accounts.grokModelDiagnostics.requestColumn') }}</span>
              <span></span>
              <span>{{ t('admin.accounts.grokModelDiagnostics.targetColumn') }}</span>
            </div>

            <div v-if="modelMappings.length > 0" class="mb-3 space-y-2">
              <div
                v-for="(mapping, index) in modelMappings"
                :key="'oauth-' + getModelMappingKey(mapping)"
                :data-testid="editingAccount.platform === 'grok' ? 'grok-model-mapping-row' : undefined"
                :class="editingAccount.platform === 'grok'
                  ? 'grid grid-cols-[minmax(0,1fr)_1rem_minmax(0,1.2fr)_2rem] items-center gap-1.5 sm:gap-2'
                  : 'flex items-center gap-2'"
              >
                <input
                  v-model="mapping.from"
                  type="text"
                  :aria-label="editingAccount.platform === 'grok' ? t('admin.accounts.grokModelDiagnostics.mappingFromAria', { index: index + 1 }) : undefined"
                  :class="editingAccount.platform === 'grok' ? 'input min-w-0 w-full font-mono text-xs' : 'input flex-1'"
                  :placeholder="t('admin.accounts.requestModel')"
                />
                <Icon
                  v-if="editingAccount.platform === 'grok'"
                  name="arrowRight"
                  size="sm"
                  aria-hidden="true"
                  class="w-4 shrink-0 text-gray-400"
                />
                <svg
                  v-else
                  class="h-4 w-4 flex-shrink-0 text-gray-400"
                  fill="none"
                  viewBox="0 0 24 24"
                  stroke="currentColor"
                >
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-width="2"
                    d="M14 5l7 7m0 0l-7 7m7-7H3"
                  />
                </svg>
                <input
                  v-model="mapping.to"
                  type="text"
                  :aria-label="editingAccount.platform === 'grok' ? t('admin.accounts.grokModelDiagnostics.mappingTargetAria', { index: index + 1 }) : undefined"
                  :class="editingAccount.platform === 'grok' ? 'input min-w-0 w-full font-mono text-xs' : 'input flex-1'"
                  :placeholder="t('admin.accounts.actualModel')"
                />
                <button
                  type="button"
                  @click="removeModelMapping(index)"
                  :aria-label="editingAccount.platform === 'grok' ? t('admin.accounts.grokModelDiagnostics.removeMappingAria', { index: index + 1 }) : undefined"
                  :class="editingAccount.platform === 'grok'
                    ? 'rounded-lg p-1.5 text-gray-500 hover:bg-gray-100 focus-visible:ring-2 focus-visible:ring-primary-500 dark:text-gray-400 dark:hover:bg-dark-700'
                    : 'rounded-lg p-2 text-red-500 transition-colors hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20'"
                >
                  <Icon v-if="editingAccount.platform === 'grok'" name="trash" size="sm" aria-hidden="true" />
                  <svg v-else class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      stroke-width="2"
                      d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16"
                    />
                  </svg>
                </button>
              </div>
            </div>

            <button
              type="button"
              @click="addModelMapping"
              :data-testid="editingAccount.platform === 'grok' ? 'grok-model-mapping-add' : undefined"
              :class="editingAccount.platform === 'grok'
                ? 'mb-3 inline-flex items-center gap-1 py-2 text-xs text-primary-700 dark:text-primary-300'
                : 'mb-3 w-full rounded-lg border-2 border-dashed border-gray-300 px-4 py-2 text-gray-600 transition-colors hover:border-gray-400 hover:text-gray-700 dark:border-dark-500 dark:text-gray-400 dark:hover:border-dark-400 dark:hover:text-gray-300'"
            >
              + {{ t('admin.accounts.addMapping') }}
            </button>

            <!-- Quick Add Buttons -->
            <div class="flex flex-wrap gap-2">
              <button
                v-for="preset in presetMappings"
                :key="'oauth-' + preset.label"
                type="button"
                @click="addPresetMapping(preset.from, preset.to)"
                :class="['rounded-lg px-3 py-1 text-xs transition-colors', preset.color]"
              >
                + {{ preset.label }}
              </button>
            </div>
          </div>
        </template>
      </div>

      <!-- Upstream fields (only for upstream type) -->
      <div v-if="editingAccount.type === 'upstream'" class="space-y-4">
        <div>
          <label class="input-label">{{ t('admin.accounts.upstream.baseUrl') }}</label>
          <input
            v-model="editBaseUrl"
            type="text"
            class="input"
            placeholder="https://cloudcode-pa.googleapis.com"
          />
          <p class="input-hint">{{ t('admin.accounts.upstream.baseUrlHint') }}</p>
        </div>
        <div>
          <label class="input-label">{{ t('admin.accounts.upstream.apiKey') }}</label>
          <input
            v-model="editApiKey"
            type="password"
            class="input font-mono"
            placeholder="sk-..."
          />
          <p class="input-hint">{{ t('admin.accounts.leaveEmptyToKeep') }}</p>
        </div>
      </div>

      <!-- Vertex Service Account -->
      <div v-if="(editingAccount.platform === 'gemini' || editingAccount.platform === 'anthropic') && editingAccount.type === 'service_account'" class="space-y-4">
        <div v-if="isVertexAPIKeyMode">
          <label class="input-label">API Key</label>
          <input
            v-model="editVertexApiKey"
            type="password"
            class="input font-mono"
            data-testid="edit-vertex-api-key-input"
            :placeholder="t('admin.accounts.leaveEmptyToKeep')"
          />
          <p class="input-hint">{{ t('admin.accounts.vertexApiKeyHint') }}</p>
        </div>
        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div v-if="isVertexAPIKeyMode">
            <label class="input-label">Project ID</label>
            <input
              v-model="editVertexProjectId"
              type="text"
              class="input font-mono"
              data-testid="edit-vertex-api-key-project-id-input"
              :placeholder="t('admin.accounts.vertexApiKeyProjectIdPlaceholder')"
            />
            <p class="input-hint">{{ t('admin.accounts.vertexApiKeyProjectIdHint') }}</p>
          </div>
          <div v-else>
            <label class="input-label">Project ID</label>
            <input
              v-model="editVertexProjectId"
              type="text"
              class="input font-mono"
              readonly
              :placeholder="t('admin.accounts.vertexProjectIdPlaceholder')"
            />
            <p class="input-hint">{{ t('admin.accounts.vertexSaJsonEditHint') }}</p>
          </div>
          <div v-if="!isVertexAPIKeyMode || editVertexProjectId.trim()">
            <label class="input-label">Location <NewFeatureBadge v-if="authStore.user?.id != null" :notice-id="NEW_FEATURE_NOTICES.vertexMultiRegion" :user-id="authStore.user?.id" /></label>
            <select
              v-model="editVertexLocation"
              required
              class="input font-mono"
            >
              <optgroup
                v-for="group in VERTEX_LOCATION_OPTIONS"
                :key="group.label"
                :label="group.label"
              >
                <option
                  v-for="option in group.options"
                  :key="option.value"
                  :value="option.value"
                >
                  {{ option.label }}
                </option>
              </optgroup>
            </select>
            <p class="input-hint">{{ t('admin.accounts.vertexLocationHint') }}</p>
          </div>
        </div>

        <!-- Model Restriction Section for Service Account -->
        <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
          <label class="input-label">{{ t('admin.accounts.modelRestriction') }}</label>

          <!-- Mode Toggle -->
          <div class="mb-4 flex gap-2">
            <button
              type="button"
              @click="modelRestrictionMode = 'whitelist'"
              :class="[
                'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                modelRestrictionMode === 'whitelist'
                  ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400'
                  : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
              ]"
            >
              <svg
                class="mr-1.5 inline h-4 w-4"
                fill="none"
                viewBox="0 0 24 24"
                stroke="currentColor"
              >
                <path
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  stroke-width="2"
                  d="M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z"
                />
              </svg>
              {{ t('admin.accounts.modelWhitelist') }}
            </button>
            <button
              type="button"
              @click="modelRestrictionMode = 'mapping'"
              :class="[
                'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                modelRestrictionMode === 'mapping'
                  ? 'bg-purple-100 text-purple-700 dark:bg-purple-900/30 dark:text-purple-400'
                  : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
              ]"
            >
              <svg
                class="mr-1.5 inline h-4 w-4"
                fill="none"
                viewBox="0 0 24 24"
                stroke="currentColor"
              >
                <path
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  stroke-width="2"
                  d="M8 7h12m0 0l-4-4m4 4l-4 4m0 6H4m0 0l4 4m-4-4l4-4"
                />
              </svg>
              {{ t('admin.accounts.modelMapping') }}
            </button>
          </div>

          <!-- Whitelist Mode -->
          <div v-if="modelRestrictionMode === 'whitelist'">
            <ModelWhitelistSelector :show-sync-button="!supplier" v-model="allowedModels" v-model:model-mappings="modelMappings" :platform="editingAccount?.platform || 'anthropic'" :account-id="platformChanged ? undefined : editingAccount?.id" />
            <p class="text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.selectedModels', { count: allowedModels.length }) }}
              <span v-if="allowedModels.length === 0 && modelMappings.length === 0">{{
                t('admin.accounts.supportsAllModels')
              }}</span>
            </p>
          </div>

          <!-- Mapping Mode -->
          <div v-else>
            <div class="mb-3 rounded-lg bg-purple-50 p-3 dark:bg-purple-900/20">
              <p class="text-xs text-purple-700 dark:text-purple-400">
                <svg
                  class="mr-1 inline h-4 w-4"
                  fill="none"
                  viewBox="0 0 24 24"
                  stroke="currentColor"
                >
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-width="2"
                    d="M13 16h-1v-4h-1m1-4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z"
                  />
                </svg>
                {{ t('admin.accounts.mapRequestModels') }}
              </p>
            </div>

            <!-- Model Mapping List -->
            <div v-if="modelMappings.length > 0" class="mb-3 space-y-2">
              <div
                v-for="(mapping, index) in modelMappings"
                :key="getModelMappingKey(mapping)"
                class="flex items-center gap-2"
              >
                <input
                  v-model="mapping.from"
                  type="text"
                  class="input flex-1"
                  :placeholder="t('admin.accounts.requestModel')"
                />
                <svg
                  class="h-4 w-4 flex-shrink-0 text-gray-400"
                  fill="none"
                  viewBox="0 0 24 24"
                  stroke="currentColor"
                >
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-width="2"
                    d="M14 5l7 7m0 0l-7 7m7-7H3"
                  />
                </svg>
                <input
                  v-model="mapping.to"
                  type="text"
                  class="input flex-1"
                  :placeholder="t('admin.accounts.actualModel')"
                />
                <button
                  type="button"
                  @click="removeModelMapping(index)"
                  class="rounded-lg p-2 text-red-500 transition-colors hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20"
                >
                  <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      stroke-width="2"
                      d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16"
                    />
                  </svg>
                </button>
              </div>
            </div>

            <button
              type="button"
              @click="addModelMapping"
              class="mb-3 w-full rounded-lg border-2 border-dashed border-gray-300 px-4 py-2 text-gray-600 transition-colors hover:border-gray-400 hover:text-gray-700 dark:border-dark-500 dark:text-gray-400 dark:hover:border-dark-400 dark:hover:text-gray-300"
            >
              <svg
                class="mr-1 inline h-4 w-4"
                fill="none"
                viewBox="0 0 24 24"
                stroke="currentColor"
              >
                <path
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  stroke-width="2"
                  d="M12 4v16m8-8H4"
                />
              </svg>
              {{ t('admin.accounts.addMapping') }}
            </button>

            <!-- Quick Add Buttons -->
            <div class="flex flex-wrap gap-2">
              <button
                v-for="preset in presetMappings"
                :key="preset.label"
                type="button"
                @click="addPresetMapping(preset.from, preset.to)"
                :class="['rounded-lg px-3 py-1 text-xs transition-colors', preset.color]"
              >
                + {{ preset.label }}
              </button>
            </div>
          </div>
        </div>
      </div>

      <!-- Bedrock fields (for bedrock type, both SigV4 and API Key modes) -->
      <div v-if="editingAccount.type === 'bedrock'" class="space-y-4">
        <!-- SigV4 fields -->
        <template v-if="!isBedrockAPIKeyMode">
          <div>
            <label class="input-label">{{ t('admin.accounts.bedrockAccessKeyId') }}</label>
            <input
              v-model="editBedrockAccessKeyId"
              type="text"
              class="input font-mono"
              placeholder="AKIA..."
            />
          </div>
          <div>
            <label class="input-label">{{ t('admin.accounts.bedrockSecretAccessKey') }}</label>
            <input
              v-model="editBedrockSecretAccessKey"
              type="password"
              class="input font-mono"
              :placeholder="t('admin.accounts.bedrockSecretKeyLeaveEmpty')"
            />
            <p class="input-hint">{{ t('admin.accounts.bedrockSecretKeyLeaveEmpty') }}</p>
          </div>
          <div>
            <label class="input-label">{{ t('admin.accounts.bedrockSessionToken') }}</label>
            <input
              v-model="editBedrockSessionToken"
              type="password"
              class="input font-mono"
              :placeholder="t('admin.accounts.bedrockSecretKeyLeaveEmpty')"
            />
            <p class="input-hint">{{ t('admin.accounts.bedrockSessionTokenHint') }}</p>
          </div>
        </template>

        <!-- API Key field -->
        <div v-if="isBedrockAPIKeyMode">
          <label class="input-label">{{ t('admin.accounts.bedrockApiKeyInput') }}</label>
          <input
            v-model="editBedrockApiKeyValue"
            type="password"
            class="input font-mono"
            :placeholder="t('admin.accounts.bedrockApiKeyLeaveEmpty')"
          />
          <p class="input-hint">{{ t('admin.accounts.bedrockApiKeyLeaveEmpty') }}</p>
        </div>

        <!-- Shared: Region -->
        <div>
          <label class="input-label">{{ t('admin.accounts.bedrockRegion') }}</label>
          <input
            v-model="editBedrockRegion"
            type="text"
            class="input"
            placeholder="us-east-1"
          />
          <p class="input-hint">{{ t('admin.accounts.bedrockRegionHint') }}</p>
        </div>

        <!-- Shared: Force Global -->
        <div>
          <label class="flex items-center gap-2 cursor-pointer">
            <input
              v-model="editBedrockForceGlobal"
              type="checkbox"
              class="rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500"
            />
            <span class="text-sm text-gray-700 dark:text-gray-300">{{ t('admin.accounts.bedrockForceGlobal') }}</span>
          </label>
          <p class="input-hint mt-1">{{ t('admin.accounts.bedrockForceGlobalHint') }}</p>
        </div>

        <!-- Model Restriction for Bedrock -->
        <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
          <label class="input-label">{{ t('admin.accounts.modelRestriction') }}</label>

          <!-- Mode Toggle -->
          <div class="mb-4 flex gap-2">
            <button
              type="button"
              @click="modelRestrictionMode = 'whitelist'"
              :class="[
                'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                modelRestrictionMode === 'whitelist'
                  ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400'
                  : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
              ]"
            >
              {{ t('admin.accounts.modelWhitelist') }}
            </button>
            <button
              type="button"
              @click="modelRestrictionMode = 'mapping'"
              :class="[
                'flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-all',
                modelRestrictionMode === 'mapping'
                  ? 'bg-purple-100 text-purple-700 dark:bg-purple-900/30 dark:text-purple-400'
                  : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500'
              ]"
            >
              {{ t('admin.accounts.modelMapping') }}
            </button>
          </div>

          <!-- Whitelist Mode -->
          <div v-if="modelRestrictionMode === 'whitelist'">
            <ModelWhitelistSelector v-model="allowedModels" v-model:model-mappings="modelMappings" platform="anthropic" />
            <p class="text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.selectedModels', { count: allowedModels.length }) }}
              <span v-if="allowedModels.length === 0 && modelMappings.length === 0">{{ t('admin.accounts.supportsAllModels') }}</span>
            </p>
          </div>

          <!-- Mapping Mode -->
          <div v-else class="space-y-3">
            <div v-for="(mapping, index) in modelMappings" :key="getModelMappingKey(mapping)" class="flex items-center gap-2">
              <input v-model="mapping.from" type="text" class="input flex-1" :placeholder="t('admin.accounts.fromModel')" />
              <span class="text-gray-400">→</span>
              <input v-model="mapping.to" type="text" class="input flex-1" :placeholder="t('admin.accounts.toModel')" />
              <button type="button" @click="modelMappings.splice(index, 1)" class="text-red-500 hover:text-red-700">
                <Icon name="trash" size="sm" />
              </button>
            </div>
            <button type="button" @click="modelMappings.push({ from: '', to: '' })" class="btn btn-secondary text-sm">
              + {{ t('admin.accounts.addMapping') }}
            </button>
            <!-- Bedrock Preset Mappings -->
            <div class="flex flex-wrap gap-2">
              <button
                v-for="preset in bedrockPresets"
                :key="preset.from"
                type="button"
                @click="modelMappings.push({ from: preset.from, to: preset.to })"
                :class="['rounded-lg px-3 py-1 text-xs transition-colors', preset.color]"
              >
                + {{ preset.label }}
              </button>
            </div>
          </div>
        </div>

        <!-- Pool Mode Section for Bedrock -->
        <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
          <div class="mb-3 flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.poolMode') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.poolModeHint') }}
              </p>
            </div>
            <button
              type="button"
              @click="poolModeEnabled = !poolModeEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                poolModeEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  poolModeEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <div v-if="poolModeEnabled" class="rounded-lg bg-blue-50 p-3 dark:bg-blue-900/20">
            <p class="text-xs text-blue-700 dark:text-blue-400">
              <Icon name="exclamationCircle" size="sm" class="mr-1 inline" :stroke-width="2" />
              {{ t('admin.accounts.poolModeInfo') }}
            </p>
          </div>
          <div v-if="poolModeEnabled" class="mt-3">
            <label class="input-label">{{ t('admin.accounts.poolModeRetryCount') }}</label>
            <input
              v-model.number="poolModeRetryCount"
              type="number"
              min="0"
              :max="MAX_POOL_MODE_RETRY_COUNT"
              step="1"
              class="input"
            />
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{
                t('admin.accounts.poolModeRetryCountHint', {
                  default: DEFAULT_POOL_MODE_RETRY_COUNT,
                  max: MAX_POOL_MODE_RETRY_COUNT
                })
              }}
            </p>
          </div>

          <div v-if="poolModeEnabled" class="mt-3">
            <label class="input-label">{{ t('admin.accounts.poolModeRetryStatusCodes') }}</label>
            <input
              v-model="poolModeRetryStatusCodesInput"
              type="text"
              class="input"
              :placeholder="DEFAULT_POOL_MODE_RETRY_STATUS_CODES.join(', ')"
            />
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.poolModeRetryStatusCodesHint', { default: DEFAULT_POOL_MODE_RETRY_STATUS_CODES.join(', ') }) }}
            </p>
          </div>
        </div>
      </div>

      <div
        v-if="editingAccount.platform === 'antigravity' && editingAccount.type === 'oauth'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <label class="input-label">{{ t('admin.accounts.antigravityProjectIdLabel') }}</label>
        <input
          v-model="antigravityProjectId"
          data-testid="antigravity-project-id-input"
          type="text"
          class="input font-mono"
          :placeholder="t('admin.accounts.antigravityProjectIdPlaceholder')"
        />
        <p class="input-hint">{{ t('admin.accounts.antigravityProjectIdHint') }}</p>
      </div>

      <!-- Antigravity model restriction (applies to all antigravity types) -->
      <!-- Antigravity 只支持模型映射模式，不支持白名单模式 -->
      <div v-if="editingAccount.platform === 'antigravity'" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <label class="input-label">{{ t('admin.accounts.modelRestriction') }}</label>

        <!-- Mapping Mode Only (no toggle for Antigravity) -->
        <div>
          <div class="mb-3 rounded-lg bg-purple-50 p-3 dark:bg-purple-900/20">
            <p class="text-xs text-purple-700 dark:text-purple-400">{{ t('admin.accounts.mapRequestModels') }}</p>
          </div>

          <div class="mb-3 flex flex-wrap gap-2">
            <button
              type="button"
              v-if="!supplier"
              @click="syncAntigravityUpstreamModels"
              :disabled="isSyncingAntigravityUpstream || !editingAccount?.id"
              class="rounded-lg border border-emerald-200 px-3 py-1.5 text-sm text-emerald-600 hover:bg-emerald-50 disabled:cursor-not-allowed disabled:opacity-60 dark:border-emerald-800 dark:text-emerald-400 dark:hover:bg-emerald-900/30"
            >
              {{ isSyncingAntigravityUpstream ? t('admin.accounts.syncUpstreamModelsLoading') : t('admin.accounts.syncUpstreamModels') }}
            </button>
          </div>

          <div v-if="antigravityModelMappings.length > 0" class="mb-3 space-y-2">
            <div
              v-for="(mapping, index) in antigravityModelMappings"
              :key="getAntigravityModelMappingKey(mapping)"
              class="space-y-1"
            >
              <div class="flex items-center gap-2">
                <input
                  v-model="mapping.from"
                  type="text"
                  :class="[
                    'input flex-1',
                    !isValidWildcardPattern(mapping.from) ? 'border-red-500 dark:border-red-500' : '',
                    mapping.to.includes('*') ? '' : ''
                  ]"
                  :placeholder="t('admin.accounts.requestModel')"
                />
                <svg class="h-4 w-4 flex-shrink-0 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M14 5l7 7m0 0l-7 7m7-7H3" />
                </svg>
                <input
                  v-model="mapping.to"
                  type="text"
                  :class="[
                    'input flex-1',
                    mapping.to.includes('*') ? 'border-red-500 dark:border-red-500' : ''
                  ]"
                  :placeholder="t('admin.accounts.actualModel')"
                />
                <button
                  type="button"
                  @click="removeAntigravityModelMapping(index)"
                  class="rounded-lg p-2 text-red-500 transition-colors hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20"
                >
                  <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      stroke-width="2"
                      d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16"
                    />
                  </svg>
                </button>
              </div>
              <!-- 校验错误提示 -->
              <p v-if="!isValidWildcardPattern(mapping.from)" class="text-xs text-red-500">
                {{ t('admin.accounts.wildcardOnlyAtEnd') }}
              </p>
              <p v-if="mapping.to.includes('*')" class="text-xs text-red-500">
                {{ t('admin.accounts.targetNoWildcard') }}
              </p>
            </div>
          </div>

          <button
            type="button"
            @click="addAntigravityModelMapping"
            class="mb-3 w-full rounded-lg border-2 border-dashed border-gray-300 px-4 py-2 text-gray-600 transition-colors hover:border-gray-400 hover:text-gray-700 dark:border-dark-500 dark:text-gray-400 dark:hover:border-dark-400 dark:hover:text-gray-300"
          >
            <svg class="mr-1 inline h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 4v16m8-8H4" />
            </svg>
            {{ t('admin.accounts.addMapping') }}
          </button>

          <div class="flex flex-wrap gap-2">
            <button
              v-for="preset in antigravityPresetMappings"
              :key="preset.label"
              type="button"
              @click="addAntigravityPresetMapping(preset.from, preset.to)"
              :class="['rounded-lg px-3 py-1 text-xs transition-colors', preset.color]"
            >
              + {{ preset.label }}
            </button>
          </div>
        </div>
      </div>

      <!-- Temp Unschedulable Rules -->
      <div class="border-t border-gray-200 pt-4 dark:border-dark-600 space-y-4">
        <div class="mb-3 flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.tempUnschedulable.title') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.tempUnschedulable.hint') }}
            </p>
          </div>
          <button
            type="button"
            @click="tempUnschedEnabled = !tempUnschedEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              tempUnschedEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                tempUnschedEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>

        <div v-if="tempUnschedEnabled" class="space-y-3">
          <div class="rounded-lg bg-blue-50 p-3 dark:bg-blue-900/20">
            <p class="text-xs text-blue-700 dark:text-blue-400">
              <Icon name="exclamationTriangle" size="sm" class="mr-1 inline" :stroke-width="2" />
              {{ t('admin.accounts.tempUnschedulable.notice') }}
            </p>
          </div>

          <div class="flex flex-wrap gap-2">
            <button
              v-for="preset in tempUnschedPresets"
              :key="preset.label"
              type="button"
              @click="addTempUnschedRule(preset.rule)"
              class="rounded-lg bg-gray-100 px-3 py-1.5 text-xs font-medium text-gray-600 transition-colors hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-300 dark:hover:bg-dark-500"
            >
              + {{ preset.label }}
            </button>
          </div>

          <div v-if="tempUnschedRules.length > 0" class="space-y-3">
            <div
              v-for="(rule, index) in tempUnschedRules"
              :key="getTempUnschedRuleKey(rule)"
              class="rounded-lg border border-gray-200 p-3 dark:border-dark-600"
            >
              <div class="mb-2 flex items-center justify-between">
                <span class="text-xs font-medium text-gray-500 dark:text-gray-400">
                  {{ t('admin.accounts.tempUnschedulable.ruleIndex', { index: index + 1 }) }}
                </span>
                <div class="flex items-center gap-2">
                  <button
                    type="button"
                    :disabled="index === 0"
                    @click="moveTempUnschedRule(index, -1)"
                    class="rounded p-1 text-gray-400 transition-colors hover:text-gray-600 disabled:cursor-not-allowed disabled:opacity-40 dark:hover:text-gray-200"
                  >
                    <Icon name="chevronUp" size="sm" :stroke-width="2" />
                  </button>
                  <button
                    type="button"
                    :disabled="index === tempUnschedRules.length - 1"
                    @click="moveTempUnschedRule(index, 1)"
                    class="rounded p-1 text-gray-400 transition-colors hover:text-gray-600 disabled:cursor-not-allowed disabled:opacity-40 dark:hover:text-gray-200"
                  >
                    <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
                    </svg>
                  </button>
                  <button
                    type="button"
                    @click="removeTempUnschedRule(index)"
                    class="rounded p-1 text-red-500 transition-colors hover:text-red-600"
                  >
                    <Icon name="x" size="sm" :stroke-width="2" />
                  </button>
                </div>
              </div>

              <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div>
                  <label class="input-label">{{ t('admin.accounts.tempUnschedulable.errorCode') }}</label>
                  <input
                    v-model.number="rule.error_code"
                    type="number"
                    min="100"
                    max="599"
                    class="input"
                    :placeholder="t('admin.accounts.tempUnschedulable.errorCodePlaceholder')"
                  />
                </div>
                <div>
                  <label class="input-label">{{ t('admin.accounts.tempUnschedulable.durationMinutes') }}</label>
                  <input
                    v-model.number="rule.duration_minutes"
                    type="number"
                    min="1"
                    class="input"
                    :placeholder="t('admin.accounts.tempUnschedulable.durationPlaceholder')"
                  />
                  <p class="input-hint">{{ t('admin.accounts.tempUnschedulable.durationHint') }}</p>
                </div>
                <div class="sm:col-span-2">
                  <label class="input-label">{{ t('admin.accounts.tempUnschedulable.scope') }}</label>
                  <div
                    class="grid grid-cols-1 gap-2 sm:grid-cols-2"
                    role="radiogroup"
                    :aria-label="t('admin.accounts.tempUnschedulable.scope')"
                  >
                    <button
                      v-for="option in tempUnschedScopeOptions"
                      :key="option.value"
                      type="button"
                      role="radio"
                      :aria-checked="rule.scope === option.value"
                      :data-testid="`temp-unsched-scope-${option.value}`"
                      @click="rule.scope = option.value"
                      :class="[
                        'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
                        rule.scope === option.value
                          ? 'border-primary-500 bg-primary-50 dark:bg-primary-900/20'
                          : 'border-gray-200 hover:border-gray-400 dark:border-dark-600 dark:hover:border-gray-600'
                      ]"
                    >
                      <span
                        :class="[
                          'flex h-4 w-4 shrink-0 items-center justify-center rounded-full border-2',
                          rule.scope === option.value ? 'border-primary-500' : 'border-gray-300 dark:border-dark-500'
                        ]"
                      >
                        <span v-if="rule.scope === option.value" class="h-1.5 w-1.5 rounded-full bg-primary-500" />
                      </span>
                      <span>
                        <span class="block text-sm font-medium text-gray-900 dark:text-white">{{ option.label }}</span>
                        <span class="text-xs text-gray-500 dark:text-gray-400">{{ option.description }}</span>
                      </span>
                    </button>
                  </div>
                  <p class="input-hint">{{ t('admin.accounts.tempUnschedulable.scopeHint') }}</p>
                </div>
                <div class="sm:col-span-2">
                  <div class="flex items-center gap-2">
                    <label class="input-label">{{ t('admin.accounts.tempUnschedulable.streamTiming') }}</label>
                    <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.tempUnschedStreamCountWindow" :user-id="authStore.user?.id" />
                  </div>
                  <div
                    class="grid grid-cols-1 gap-2 sm:grid-cols-2"
                    role="radiogroup"
                    :aria-label="t('admin.accounts.tempUnschedulable.streamTiming')"
                  >
                    <button
                      v-for="option in tempUnschedStreamTimingOptions"
                      :key="option.value"
                      type="button"
                      role="radio"
                      :aria-checked="rule.stream_timing === option.value"
                      :data-testid="`temp-unsched-stream-${option.value}`"
                      @click="chooseTempUnschedStreamTiming(rule, option.value)"
                      :class="[
                        'flex items-center gap-3 rounded-lg border-2 p-3 text-left transition-all',
                        rule.stream_timing === option.value
                          ? 'border-primary-500 bg-primary-50 dark:bg-primary-900/20'
                          : 'border-gray-200 hover:border-gray-400 dark:border-dark-600 dark:hover:border-gray-600'
                      ]"
                    >
                      <span
                        :class="[
                          'flex h-4 w-4 shrink-0 items-center justify-center rounded-full border-2',
                          rule.stream_timing === option.value ? 'border-primary-500' : 'border-gray-300 dark:border-dark-500'
                        ]"
                      >
                        <span v-if="rule.stream_timing === option.value" class="h-1.5 w-1.5 rounded-full bg-primary-500" />
                      </span>
                      <span>
                        <span class="block text-sm font-medium text-gray-900 dark:text-white">{{ option.label }}</span>
                        <span class="text-xs text-gray-500 dark:text-gray-400">{{ option.description }}</span>
                      </span>
                    </button>
                  </div>
                  <p class="input-hint">{{ t('admin.accounts.tempUnschedulable.streamTimingHint') }}</p>
                </div>
                <div class="sm:col-span-2">
                  <label class="input-label">{{ t('admin.accounts.tempUnschedulable.triggerCount') }}</label>
                  <input
                    v-model.number="rule.trigger_count"
                    type="number"
                    min="1"
                    max="1000"
                    class="input"
                    data-testid="temp-unsched-trigger-count"
                    :placeholder="t('admin.accounts.tempUnschedulable.triggerCountPlaceholder')"
                  />
                  <p class="input-hint">{{ t('admin.accounts.tempUnschedulable.triggerCountHint') }}</p>
                </div>
                <div class="sm:col-span-2">
                  <label class="input-label">{{ t('admin.accounts.tempUnschedulable.triggerWindowMinutes') }}</label>
                  <input
                    v-model.number="rule.trigger_window_minutes"
                    type="number"
                    min="1"
                    class="input"
                    data-testid="temp-unsched-trigger-window"
                    :placeholder="t('admin.accounts.tempUnschedulable.triggerWindowPlaceholder')"
                  />
                  <p class="input-hint">{{ t('admin.accounts.tempUnschedulable.triggerWindowHint') }}</p>
                </div>
                <div class="sm:col-span-2">
                  <label class="input-label">{{ t('admin.accounts.tempUnschedulable.keywords') }}</label>
                  <input
                    v-model="rule.keywords"
                    type="text"
                    class="input"
                    :placeholder="t('admin.accounts.tempUnschedulable.keywordsPlaceholder')"
                  />
                  <p class="input-hint">{{ t('admin.accounts.tempUnschedulable.keywordsHint') }}</p>
                </div>
                <div class="sm:col-span-2">
                  <label class="input-label">{{ t('admin.accounts.tempUnschedulable.description') }}</label>
                  <input
                    v-model="rule.description"
                    type="text"
                    class="input"
                    :placeholder="t('admin.accounts.tempUnschedulable.descriptionPlaceholder')"
                  />
                </div>
              </div>
            </div>
          </div>

          <button
            type="button"
            @click="addTempUnschedRule()"
            class="w-full rounded-lg border-2 border-dashed border-gray-300 px-4 py-2 text-sm text-gray-600 transition-colors hover:border-gray-400 hover:text-gray-700 dark:border-dark-500 dark:text-gray-400 dark:hover:border-dark-400 dark:hover:text-gray-300"
          >
            <svg
              class="mr-1 inline h-4 w-4"
              fill="none"
              viewBox="0 0 24 24"
              stroke="currentColor"
            >
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 4v16m8-8H4" />
            </svg>
            {{ t('admin.accounts.tempUnschedulable.addRule') }}
          </button>
        </div>
      </div>


      <div
        v-if="supportsAccountSchedulingThresholdOverride"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
        data-testid="account-scheduling-threshold-section"
      >
        <div class="mb-3 flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.accountSchedulingThresholdOverride') }} <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.accountSchedulingThresholds" :user-id="authStore.user?.id" /></label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.accountSchedulingThresholdOverrideHint') }}
            </p>
          </div>
          <input
            v-model="accountSchedulingThresholdOverrideEnabled"
            data-testid="account-scheduling-threshold-override-enabled"
            type="checkbox"
            class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div v-if="accountSchedulingThresholdOverrideEnabled">
          <label class="input-label">{{ t('admin.accounts.accountSchedulingThresholdOverrideValue') }}</label>
          <input
            v-model.number="accountSchedulingThresholdOverrideValue"
            data-testid="account-scheduling-threshold-override-value"
            type="number"
            min="1"
            max="100"
            class="input"
          />
          <p class="input-hint">{{ t('admin.accounts.accountSchedulingThresholdOverrideDisabledHint') }}</p>
        </div>
      </div>

      <!-- Intercept Warmup Requests (Anthropic/Antigravity) -->
      <div
        v-if="editingAccount?.platform === 'anthropic' || editingAccount?.platform === 'antigravity'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{
              t('admin.accounts.interceptWarmupRequests')
            }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.interceptWarmupRequestsDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="interceptWarmupRequests = !interceptWarmupRequests"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              interceptWarmupRequests ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                interceptWarmupRequests ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <div v-if="!isSparkShadow && !authStore.isObserver">
        <div class="mb-1 flex items-center gap-2">
          <label class="input-label mb-0">{{ t('admin.accounts.proxy') }}</label>
          <ProxyAdBanner v-if="!supplier" />
        </div>
        <select v-if="supplier" v-model="form.proxy_id" class="input" :disabled="proxiesLoading">
          <option :value="null">{{ t('admin.accounts.noProxy') }}</option>
          <option v-for="proxy in proxies" :key="proxy.id" :value="proxy.id">{{ proxy.name }} ({{ proxy.protocol }})</option>
        </select>
        <OpenAIProxySettings v-else-if="openaiProxySupported"
          v-model:mode="openaiProxyMode" v-model:single-proxy-id="form.proxy_id" v-model:proxy-ids="openaiProxyIds"
          :proxies="proxyOptions" :native-ipv6="nativeIpv6" :loading="proxiesLoading" :load-error="proxiesLoadError" :current-account-id="editingAccount.id"
          :user-id="authStore.user?.id" @retry="emit('retry-proxies')" />
        <ProxySelector v-else v-model="form.proxy_id" :proxies="proxyOptions" :native-ipv6="nativeIpv6" />
      </div>

      <UpstreamRoutesEditor
        v-if="supportsUpstreamRoutes(editingAccount.platform, editingAccount.type)"
        v-model="upstreamRoutes"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
        :user-id="authStore.user?.id"
      />

      <UpstreamRequestIdHeaderField
        v-model="upstreamRequestIdHeader"
        :platform="editingAccount.platform"
        :type="editingAccount.type"
      />


      <UpstreamCostGuardCard v-if="!supplier && show && (editingAccount.type === 'apikey' || editingAccount.type === 'gateway')" :account-id="editingAccount.id" :user-id="authStore.user?.id" />
      <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <div>
          <label class="input-label">{{ t('admin.accounts.concurrency') }}</label>
          <input
            v-model.number="form.concurrency"
            type="number"
            inputmode="numeric"
            min="0"
            step="1"
            placeholder="0"
            class="input"
            @blur="form.concurrency = resolveConcurrency(form.concurrency)"
          />
          <p class="input-hint">{{ t('admin.accounts.editConcurrencyHint') }}</p>
        </div>
        <div>
          <label class="input-label">{{ t('admin.accounts.loadFactor') }}</label>
          <input
            v-model.number="form.load_factor"
            type="number"
            inputmode="numeric"
            min="1"
            step="1"
            class="input"
            :placeholder="String(resolvePositiveIntInput(form.concurrency, 1))"
            @blur="form.load_factor = resolveOptionalPositiveIntInput(form.load_factor)"
          />
          <p class="input-hint">{{ t('admin.accounts.loadFactorHint') }}</p>
        </div>
        <div>
          <label class="input-label">{{ t('admin.accounts.priority') }}</label>
          <input
            v-model.number="form.priority"
            type="number"
            inputmode="numeric"
            min="1"
            step="1"
            placeholder="1"
            class="input"
            data-tour="account-form-priority"
            @blur="form.priority = normalizePositiveIntOnBlur(form.priority)"
          />
          <p class="input-hint">{{ t('admin.accounts.priorityHint') }}</p>
        </div>
        <div v-if="!supplier">
          <label class="input-label">{{ t('admin.accounts.billingRateMultiplier') }}</label>
          <input
            v-model.number="form.rate_multiplier"
            type="number"
            inputmode="decimal"
            min="0"
            step="0.001"
            placeholder="1"
            class="input disabled:cursor-not-allowed disabled:opacity-60"
            data-testid="account-rate-multiplier"
            :disabled="upstreamBillingRateSyncEnabled"
            @blur="form.rate_multiplier = normalizeNonNegativeNumberOnBlur(form.rate_multiplier)"
          />
          <p class="input-hint">
            {{
              t(
                upstreamBillingRateSyncEnabled
                  ? 'admin.accounts.upstreamBilling.syncRateManagedHint'
                  : 'admin.accounts.billingRateMultiplierHint'
              )
            }}
          </p>
          <p v-if="isNewAPIUpstream" class="input-hint mt-3">{{ t('admin.accounts.upstreamBilling.newAPI.groupRatioHint') }}</p>
          <div
            v-if="editingAccount?.type === 'apikey' && !isNewAPIUpstream"
            class="mt-3 flex items-center justify-between gap-3"
          >
            <div class="min-w-0">
              <p class="text-xs font-medium text-gray-700 dark:text-gray-200">
                {{ t('admin.accounts.upstreamBilling.syncRate') }}
              </p>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t(editingAccount?.extra?.upstream_billing_probe?.data?.billing_mode === 'multi_group' ? 'admin.accounts.upstreamBilling.multiGroupSyncPaused' : 'admin.accounts.upstreamBilling.syncRateHint') }}
              </p>
            </div>
            <Toggle
              :model-value="upstreamBillingRateSyncEnabled"
              data-testid="upstream-billing-rate-sync"
              :aria-label="t('admin.accounts.upstreamBilling.syncRate')"
              @update:model-value="handleUpstreamBillingRateSyncChange"
            />
          </div>
        </div>
        <div v-if="!supplier" class="col-span-full rounded-lg border border-gray-200 p-3 dark:border-dark-600" data-testid="model-auto-sync-setting">
          <div class="flex items-center justify-between gap-2">
            <span>{{ t('admin.accounts.modelWhitelistAutoSync') }} <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.modelWhitelistAutoSync" :user-id="authStore.user?.id" /></span>
            <Toggle v-model="modelWhitelistAutoSync" data-testid="model-auto-sync-toggle" :aria-label="t('admin.accounts.modelWhitelistAutoSync')" />
          </div>
          <p class="input-hint">{{ t('admin.accounts.modelWhitelistAutoSyncHint') }}</p>
        </div>
        <div v-if="!supplier">
          <div class="mb-2 flex items-center justify-between gap-1">
            <label class="input-label mb-0" for="account-cost-multiplier">{{ t('admin.accounts.costMultiplier') }}</label>
            <div v-if="editingAccount?.type === 'apikey'" class="flex shrink-0 items-center gap-1 text-xs text-gray-500 dark:text-gray-400">
              <span>{{ t('admin.accounts.costMultiplierAutoSync') }}</span>
              <Toggle
                v-model="costMultiplierAutoSync"
                data-testid="account-cost-auto-sync"
                :aria-label="t('admin.accounts.costMultiplierAutoSync')"
              />
            </div>
          </div>
          <input
            id="account-cost-multiplier"
            v-model.number="costMultiplier"
            type="number"
            min="0"
            max="1000000"
            step="0.001"
            required
            class="input"
            data-testid="account-cost-multiplier"
            :disabled="isNewAPIUpstream && costMultiplierAutoSync"
          />
          <p class="input-hint">{{ t('admin.accounts.costMultiplierHint') }}</p>
          <fieldset v-if="editingAccount?.type !== 'gateway'" class="mt-3">
            <legend class="input-label">{{ t('profitOps.imagePurchasePrices') }}</legend>
            <div class="grid grid-cols-3 gap-2">
              <label v-for="tier in purchaseTiers" :key="tier">{{ tier }}
                <input v-model="imagePurchasePrices[tier]" class="input" type="number" min="0" max="1000000" step="any" />
              </label>
            </div>
          </fieldset>
          <p v-if="isNewAPIUpstream" class="input-hint">{{ t('admin.accounts.upstreamBilling.newAPI.costManagedHint') }}</p>
        </div>
        <div v-if="!supplier">
          <label class="input-label">{{ t('admin.accounts.groupBillingRateMultiplier') }}</label>
          <input
            v-model.number="form.group_rate_multiplier"
            type="number"
            min="0"
            step="0.01"
            class="input"
            data-testid="account-group-rate-multiplier"
          />
          <p class="input-hint">{{ t('admin.accounts.groupBillingRateMultiplierHint') }}</p>
        </div>
        <div v-if="editingAccount?.platform === 'openai' && editingAccount?.type === 'oauth'" data-testid="account-rpm-setting">
          <div class="flex items-center gap-2">
            <label for="edit-account-rpm-limit" class="input-label">{{ t('admin.accounts.quotaControl.rpmLimit.label') }}</label>
            <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.accountRPMDefault" :user-id="authStore.user?.id" />
          </div>
          <input
            id="edit-account-rpm-limit"
            v-model.number="baseRpm"
            type="number"
            min="0"
            max="10000"
            step="1"
            class="input"
            data-testid="account-rpm-limit"
            placeholder="0"
          />
          <p class="input-hint">{{ t('admin.accounts.quotaControl.rpmLimit.editOpenaiHint') }}</p>
        </div>
      </div>
      <ProbePenaltySettings v-if="editingAccount?.platform === 'anthropic'" v-model:enabled="probePenaltyEnabled" v-model:minimum="probePenaltyMinimum" />

      <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <label class="input-label">{{ t('admin.accounts.expiresAt') }}</label>
        <input v-model="expiresAtInput" type="datetime-local" class="input" />
        <div class="mt-2 flex gap-2">
          <button type="button" class="btn btn-secondary btn-sm" @click="form.expires_at = getAccountExpiryTimestamp(1)">
            {{ t('payment.oneMonth') }}
          </button>
          <button type="button" class="btn btn-secondary btn-sm" @click="form.expires_at = getAccountExpiryTimestamp(12)">
            {{ t('payment.oneYear') }}
          </button>
        </div>
        <p class="input-hint">
          {{ t('admin.accounts.expiresAtHint') }}
          {{ t('admin.accounts.expiresAtTimezoneHint', { timezone: browserTimeZone }) }}
        </p>
      </div>

      <div v-if="editingAccount?.platform === 'openai' && editingAccount?.type === 'apikey'" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <label class="flex items-center gap-2">
          <input v-model="copilotSDKEnabled" type="checkbox" data-testid="copilot-sdk-toggle" />
          <span>Copilot SDK</span>
        </label>
        <p class="input-hint">{{ t('admin.accounts.openai.copilotSDKDesc') }}</p>
      </div>

      <div v-if="editingAccount?.platform === 'openai' && editingAccount?.type === 'oauth' && !isSparkShadow && globalBpsEnabled"
        class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="flex items-center justify-between gap-4">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.excelBPS') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.excelBPSDesc') }}</p>
          </div>
        </div>
        <ExcelBPSModeSwitches :enabled="excelBPSEnabled" :mode="excelBPSMode"
          :loading="bpsDefaults.loading.value" :failed="bpsDefaults.failed.value" :applied="bpsDefaults.applied.value"
          :available="!authStore.isObserver" prefix="excel-bps" @toggle="bpsDefaults.toggle" />
        <div v-if="excelBPSEnabled" class="mt-3 space-y-3">
          <label class="flex items-center gap-2 text-sm">
            <input v-model="excelBPSAllModels" type="checkbox" data-testid="excel-bps-all-models" />
            <span>{{ t('admin.accounts.openai.excelBPSAllModels') }}</span>
          </label>
          <div v-if="!excelBPSAllModels" data-testid="excel-bps-model-selection">
            <label class="input-label">{{ t('admin.accounts.openai.excelBPSModels') }}</label>
            <ModelWhitelistSelector v-model="excelBPSModels" platform="openai" />
            <button type="button" class="btn btn-secondary" data-testid="excel-bps-astra-only"
              @click="excelBPSModels = ['gpt-6-astra']">{{ t('admin.accounts.openai.excelBPSAstraOnly') }}</button>
            <p class="input-hint">{{ t('admin.accounts.openai.excelBPSModelsHint') }}</p>
          </div>
        </div>
        <p v-if="excelBPSEnabled" class="mt-2 text-xs text-amber-600 dark:text-amber-400">{{ t('admin.accounts.openai.excelBPSNotice') }}</p>
        <ExcelBPSSearchOptions v-if="excelBPSEnabled" v-model:enabled="excelBPSWebSearch" v-model:automatic="excelBPSWebSearchAuto" class="mt-3" />
        <div v-if="excelBPSEnabled" class="mt-3">
          <label class="flex items-center gap-2">
            <input v-model="excelBPSOmitUnsupportedTools" type="checkbox"
              data-testid="excel-bps-omit-unsupported-tools"
              class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500" />
            <span class="text-sm">{{ t('admin.accounts.openai.excelBPSOmitUnsupportedTools') }}</span>
          </label>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.excelBPSOmitUnsupportedToolsDesc') }}</p>
        </div>
        <div v-if="excelBPSEnabled" class="mt-3">
          <label class="flex items-center gap-2">
            <input v-model="excelBPSIgnoreEncryptedContent" type="checkbox"
              data-testid="excel-bps-ignore-encrypted-content"
              class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500" />
            <span class="text-sm">{{ t('admin.accounts.openai.excelBPSIgnoreEncryptedContent') }}</span>
          </label>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.excelBPSIgnoreEncryptedContentDesc') }}</p>
        </div>
        <div v-if="excelBPSEnabled || excelBPS403RecoveryPending" class="mt-3">
          <label class="flex items-center gap-2">
            <input v-model="excelBPSAutoDisableOn403" type="checkbox"
              data-testid="excel-bps-auto-disable-on-403"
              class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500" />
            <span class="text-sm">{{ t('admin.accounts.openai.excelBPSAutoDisableOn403') }}</span>
          </label>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.excelBPSAutoDisableOn403Desc') }}</p>
        </div>
        <div v-if="excelBPSEnabled || excelBPS403RecoveryPending" class="mt-3">
          <label class="flex items-center gap-2">
            <input v-model="excelBPSAutoRecoverOn403" type="checkbox" :disabled="!excelBPSAutoDisableOn403"
              data-testid="excel-bps-auto-recover-on-403"
              class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500 disabled:opacity-50" />
            <span class="text-sm">{{ t('admin.accounts.openai.excelBPSAutoRecoverOn403') }}</span>
          </label>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.excelBPSAutoRecoverOn403Desc') }}</p>
          <div v-if="excelBPSAutoRecoverOn403 && excelBPSAutoDisableOn403" class="mt-2">
            <label class="block space-y-1">
              <span class="text-sm">{{ t('admin.accounts.openai.excelBPS403RecoveryInterval') }}</span>
              <input v-model.number="excelBPSRecoveryIntervalMinutes" type="number" min="1" :max="MAX_BPS_RECOVERY_INTERVAL_MINUTES" step="1" required
                data-testid="excel-bps-recovery-interval" class="input w-40" />
            </label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.excelBPS403RecoveryIntervalHint') }}</p>
          </div>
        </div>
        <div v-if="excelBPSEnabled" class="mt-3">
          <label class="flex items-center gap-2">
            <input v-model="excelBPSAutoMoveOn403" type="checkbox"
              data-testid="excel-bps-auto-move-on-403"
              class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500" />
            <span class="text-sm">{{ t('admin.accounts.openai.excelBPSAutoMoveOn403') }}</span>
          </label>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.excelBPSAutoMoveOn403Desc') }}</p>
          <div v-if="excelBPSAutoMoveOn403" class="mt-2">
            <label class="input-label">{{ t('admin.accounts.openai.excelBPS403TargetGroup') }}</label>
            <Select v-model="excelBPS403TargetGroupID" :options="excelBPS403GroupOptions"
              :aria-label="t('admin.accounts.openai.excelBPS403TargetGroup')"
              data-testid="excel-bps-403-target-group" />
          </div>
        </div>
        <div v-if="excelBPSEnabled && openaiProxyMode === 'single'" class="mt-3">
          <label class="flex items-center gap-2">
            <input v-model="excelBPSMihomo" type="checkbox" data-testid="excel-bps-mihomo"
              class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500" />
            <span class="text-sm">{{ t('admin.accounts.openai.excelBPSMihomo') }}</span>
          </label>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.excelBPSMihomoDesc') }}</p>
          <div v-if="excelBPSMihomo" class="mt-2 flex flex-wrap items-center gap-4" role="radiogroup"
            :aria-label="t('admin.accounts.openai.excelBPSProxySource')">
            <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.excelBPSProxySource') }}</span>
            <label class="flex items-center gap-1.5 text-sm">
              <input v-model="excelBPSProxySource" type="radio" value="mihomo" data-testid="excel-bps-proxy-source-mihomo"
                class="h-4 w-4 border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500" />
              {{ t('admin.accounts.openai.excelBPSProxySourceMihomo') }}
            </label>
            <label class="flex items-center gap-1.5 text-sm">
              <input v-model="excelBPSProxySource" type="radio" value="ip_pool" data-testid="excel-bps-proxy-source-ip-pool"
                class="h-4 w-4 border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500" />
              {{ t('admin.accounts.openai.excelBPSProxySourceIPPool') }}
            </label>
          </div>
          <p v-if="excelBPSMihomo && excelBPSProxySource === 'ip_pool'" class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.openai.excelBPSProxySourceIPPoolDesc') }}
          </p>
        </div>
        <div v-if="excelBPSEnabled" class="mt-3">
          <label class="flex items-center gap-2">
            <input v-model="excelBPSCacheCreationAsInput" type="checkbox"
              data-testid="excel-bps-cache-creation-as-input"
              class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500" />
            <span class="text-sm">{{ t('admin.accounts.openai.excelBPSCacheCreationAsInput') }}</span>
          </label>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.excelBPSCacheCreationAsInputDesc') }}</p>
        </div>
      </div>

      <AccountAutoBPSSection v-if="autoBPSSupported && globalBpsEnabled" v-model:draft="autoBPS.draft.value" :groups="groups"
        :loading="autoBPS.loading.value" :load-error="autoBPS.loadError.value" :has-rule="!!autoBPS.rule.value"
        :conflicting-rule-id="autoBPS.conflictingRule.value?.id" />

      <!-- OpenAI 自动透传开关（OAuth/API Key） -->
      <div
        v-if="editingAccount?.platform === 'openai' && (editingAccount?.type === 'oauth' || editingAccount?.type === 'setup-token' || editingAccount?.type === 'apikey')"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.oauthPassthrough') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.oauthPassthroughDesc') }}
            </p>
          </div>
          <button
            type="button"
            data-testid="edit-openai-passthrough-toggle"
            @click="openaiPassthroughEnabled = !openaiPassthroughEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openaiPassthroughEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openaiPassthroughEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <label v-if="openaiPassthroughEnabled" class="mt-3 flex items-start gap-2">
          <input
            v-model="openaiPassthroughModelFilterEnabled"
            type="checkbox"
            data-testid="edit-openai-passthrough-model-filter"
            class="mt-1 rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
          <span class="text-sm">
            {{ t('admin.accounts.openai.passthroughModelFilter') }}
            <NewFeatureBadge v-if="authStore.user?.id != null" :notice-id="NEW_FEATURE_NOTICES.passthroughModelFilter" :user-id="authStore.user?.id" />
            <span class="mt-1 block text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.passthroughModelFilterDesc') }}
            </span>
          </span>
        </label>
      </div>

      <OpenAIRequestTimezoneField v-if="editingAccount?.platform === 'openai'" v-model="openAIRequestTimezone" />
      <ExtraImageModelsField
        v-if="editingAccount?.platform === 'openai' && editingAccount?.type === 'apikey'"
        v-model:models="extraImageModels"
        v-model:prefixes="extraImageModelPrefixes"
      />
      <ExcelBPSCredentialStatus :state="editingAccount?.excel_bps_credential_state" />

      <!-- OpenAI Codex namespace 工具摊平（兼容开关，仅 OAuth） -->
      <div
        v-if="editingAccount?.platform === 'openai' && editingAccount?.type === 'oauth'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.flattenNamespaces') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.flattenNamespacesDesc') }}
            </p>
          </div>
          <button
            type="button"
            data-testid="edit-openai-flatten-namespaces-toggle"
            @click="openaiFlattenNamespacesEnabled = !openaiFlattenNamespacesEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openaiFlattenNamespacesEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openaiFlattenNamespacesEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <!-- OpenAI Codex hosted image_generation bridge policy -->
      <div
        v-if="editingAccount?.platform === 'openai' && (editingAccount?.type === 'oauth' || editingAccount?.type === 'setup-token' || editingAccount?.type === 'apikey')"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="overflow-hidden rounded-lg border border-sky-100 bg-sky-50/60 shadow-sm dark:border-sky-900/50 dark:bg-sky-950/20">
          <div class="flex items-start gap-3 px-4 py-3">
            <div class="mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-md bg-white text-sky-600 shadow-sm ring-1 ring-sky-100 dark:bg-dark-800 dark:text-sky-300 dark:ring-sky-900/60">
              <Icon name="sparkles" size="sm" />
            </div>
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-2">
                <label class="input-label mb-0">{{ t('admin.accounts.openai.codexImageTool') }}</label>
                <span
                  class="rounded-full px-2 py-0.5 text-[11px] font-medium"
                  :class="codexImageToolBadgeClass"
                >
                  {{ codexImageToolBadgeLabel }}
                </span>
              </div>
              <p class="mt-1 text-xs leading-5 text-slate-600 dark:text-slate-300">
                {{ t('admin.accounts.openai.codexImageToolDesc') }}
              </p>
            </div>
          </div>
          <div class="border-t border-sky-100 bg-white/70 p-2 dark:border-sky-900/50 dark:bg-dark-800/70">
            <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <button
                v-for="option in codexImageToolOptions"
                :key="option.value"
                type="button"
                :data-testid="`codex-image-tool-${option.value}`"
                @click="codexImageToolMode = option.value"
                :class="[
                  'group flex min-h-[62px] items-start gap-2 rounded-md border px-3 py-2 text-left transition-all',
                  codexImageToolMode === option.value
                    ? option.selectedCardClass
                    : 'border-transparent bg-transparent text-slate-600 hover:border-gray-200 hover:bg-gray-50 dark:text-slate-300 dark:hover:border-dark-500 dark:hover:bg-dark-700'
                ]"
              >
                <span
                  :class="[
                    'mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-full border transition-colors',
                    codexImageToolMode === option.value
                      ? option.selectedDotClass
                      : 'border-gray-300 text-transparent group-hover:border-gray-400 dark:border-dark-500'
                  ]"
                >
                  <Icon name="check" size="xs" :stroke-width="2" />
                </span>
                <span class="min-w-0">
                  <span class="block text-sm font-medium">{{ option.label }}</span>
                  <span class="mt-0.5 block text-xs leading-4 text-slate-500 dark:text-slate-400">{{ option.description }}</span>
                </span>
              </button>
            </div>
          </div>
        </div>
      </div>

      <!-- OpenAI WS Mode 三态（off/ctx_pool/passthrough） -->
      <div
        v-if="editingAccount?.platform === 'openai' && (editingAccount?.type === 'oauth' || editingAccount?.type === 'setup-token' || editingAccount?.type === 'apikey')"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.wsMode') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.wsModeDesc') }}
            </p>
            <p v-if="openAIWSModeHintKey" class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t(openAIWSModeHintKey) }}
            </p>
          </div>
          <div class="w-52">
            <Select v-model="openaiResponsesWebSocketV2Mode" data-testid="edit-openai-ws-mode-select" :options="openAIWSModeOptions" />
          </div>
        </div>
      </div>

      <div
        v-if="editingAccount?.platform === 'openai' && editingAccount?.type === 'oauth'"
        class="flex items-center justify-between gap-4 border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div>
          <label class="input-label mb-0">{{ t('admin.accounts.openai.wsSseAcceleration') }}</label>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.openai.wsSseAccelerationDesc') }}
          </p>
        </div>
        <Toggle
          v-model="openaiOAuthWSSSEAcceleration"
          data-testid="openai-ws-sse-acceleration"
          :aria-label="t('admin.accounts.openai.wsSseAcceleration')"
        />
      </div>

      <!-- OpenAI APIKey Responses API support mode -->
      <div
        v-if="editingAccount?.platform === 'openai' && editingAccount?.type === 'apikey'"
        class="space-y-4 border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <div class="flex flex-wrap items-center gap-2">
              <span class="input-label mb-0">{{ t('admin.accounts.openai.responsesMode') }}</span>
              <NewFeatureBadge v-if="authStore.user?.id != null" :notice-id="NEW_FEATURE_NOTICES.openaiFollowInbound" :user-id="authStore.user?.id" />
            </div>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.responsesModeDesc') }}
            </p>
          </div>
          <div class="w-full sm:w-64 sm:shrink-0">
            <Select
              v-model="openAIResponsesMode"
              :aria-label="t('admin.accounts.openai.responsesMode')"
              :options="openAIResponsesModeOptions"
              :disabled="!openAITextGenerationCapabilityEnabled"
              data-testid="openai-responses-mode-select"
            />
          </div>
        </div>
        <div
          v-if="openAITextGenerationCapabilityEnabled"
          class="rounded-lg bg-gray-50 px-3 py-2 text-xs text-gray-600 dark:bg-dark-700 dark:text-gray-300"
        >
          <span class="font-medium">{{ t(openAIResponsesStatusKey) }}</span>
        </div>
        <div
          v-else
          class="rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:bg-amber-900/20 dark:text-amber-300"
          data-testid="openai-responses-mode-not-applicable"
        >
          {{ t('admin.accounts.openai.responsesModeTextDisabledHint') }}
        </div>
        <OpenAIAzureResponseHeaders v-model="openAIAzureHeaders" :user-id="authStore.user?.id" />
        <div>
          <label class="input-label mb-2 block">{{ t('admin.accounts.openai.endpointCapabilities') }}</label>
          <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
            <div
              v-for="option in openAIEndpointCapabilityOptions"
              :key="option.value"
              class="flex items-center gap-2 rounded-lg border border-gray-200 px-3 py-2 text-sm dark:border-dark-600"
            >
              <label class="flex flex-1 cursor-pointer items-center gap-2">
                <input
                  type="checkbox"
                  class="rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500"
                  :data-testid="`openai-endpoint-capability-${option.value}`"
                  :checked="openAIEndpointCapabilities.includes(option.value)"
                  @change="toggleOpenAIEndpointCapability(option.value, $event)"
                />
                <span class="text-gray-700 dark:text-gray-200">{{ option.label }}</span>
              </label>
              <NewFeatureBadge v-if="option.value === 'videos'" :notice-id="NEW_FEATURE_NOTICES.openaiVideos" :user-id="authStore.user?.id" />
            </div>
          </div>
          <p class="input-hint">{{ t('admin.accounts.openai.endpointCapabilitiesDesc') }}</p>
        </div>
      </div>

      <!-- OpenAI APIKey images: backfill b64_json from url -->
      <div
        v-if="editingAccount?.platform === 'openai' && editingAccount?.type === 'apikey'"
        class="flex items-center justify-between gap-4 border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div>
          <label class="input-label mb-0">{{ t('admin.accounts.openai.imagesUrlToB64Json') }}</label>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.openai.imagesUrlToB64JsonDesc') }}
          </p>
        </div>
        <button
          type="button"
          data-testid="openai-images-url-to-b64-json-toggle"
          role="switch"
          :aria-checked="openAIImagesUrlToB64JsonEnabled"
          @click="openAIImagesUrlToB64JsonEnabled = !openAIImagesUrlToB64JsonEnabled"
          :class="[
            'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
            openAIImagesUrlToB64JsonEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
          ]"
        >
          <span
            :class="[
              'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
              openAIImagesUrlToB64JsonEnabled ? 'translate-x-5' : 'translate-x-0'
            ]"
          />
        </button>
      </div>

      <div
        v-if="!supplier && editingAccount?.type === 'apikey'"
        class="flex items-center justify-between gap-4 border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div>
          <label class="input-label mb-0">{{ t('admin.accounts.upstreamBilling.autoProbe') }}</label>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.upstreamBilling.autoProbeHint') }}
          </p>
        </div>
        <Toggle
          :model-value="upstreamBillingAutoProbeEnabled"
          data-testid="upstream-billing-auto-probe"
          :aria-label="t('admin.accounts.upstreamBilling.autoProbe')"
          @update:model-value="handleUpstreamBillingAutoProbeChange"
        />
      </div>

      <OllamaCloudUsageSettings
        v-if="editingAccount?.ollama_cloud_usage?.eligible"
        :account="editingAccount"
        @updated="handleOllamaCloudUsageUpdated"
      />

      <section
        v-if="editingAccount?.opencode_go_usage?.eligible"
        class="space-y-4 border-t border-gray-200 pt-4 dark:border-dark-600"
        data-testid="opencode-go-usage-settings"
      >
        <div class="flex items-start justify-between gap-4">
          <div>
            <h3 class="text-sm font-semibold text-gray-900 dark:text-white">
              {{ t('admin.accounts.opencodeGo.title') }}
            </h3>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.opencodeGo.panelHint') }}
            </p>
          </div>
          <span
            class="whitespace-nowrap rounded px-2 py-1 text-xs font-medium"
            :class="opencodeGoStatusOk
              ? 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
              : 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'"
          >
            {{ opencodeGoStatusLabel }}
          </span>
        </div>

        <div v-if="opencodeGoLoading" class="flex h-20 items-center justify-center text-gray-400">
          <Icon name="refresh" size="sm" class="animate-spin" />
        </div>
        <template v-else>
          <div
            v-if="opencodeGoSnapshot"
            class="border-y border-gray-100 py-3 dark:border-dark-700"
            data-testid="opencode-go-usage-details"
          >
            <div class="grid grid-cols-[minmax(4rem,auto)_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-xs">
              <span class="text-gray-500 dark:text-gray-400">{{ t('admin.accounts.opencodeGo.rolling') }}</span>
              <span class="break-words text-gray-900 dark:text-white">{{ opencodeGoWindowSummary(opencodeGoSnapshot.data?.rolling) }}</span>
              <span class="text-gray-500 dark:text-gray-400">{{ t('admin.accounts.opencodeGo.weekly') }}</span>
              <span class="break-words text-gray-900 dark:text-white">{{ opencodeGoWindowSummary(opencodeGoSnapshot.data?.weekly) }}</span>
              <span class="text-gray-500 dark:text-gray-400">{{ t('admin.accounts.opencodeGo.monthly') }}</span>
              <span class="break-words text-gray-900 dark:text-white">{{ opencodeGoWindowSummary(opencodeGoSnapshot.data?.monthly) }}</span>
              <span class="text-gray-500 dark:text-gray-400">{{ t('admin.accounts.opencodeGo.status') }}</span>
              <span class="break-words font-medium text-gray-900 dark:text-white">{{ opencodeGoStatusLabel }}</span>
              <span class="text-gray-500 dark:text-gray-400">{{ t('admin.accounts.opencodeGo.updatedAt') }}</span>
              <span class="break-words text-gray-900 dark:text-white">{{ opencodeGoFormatDate(opencodeGoSnapshot.fetched_at || opencodeGoSnapshot.last_attempt_at) }}</span>
            </div>
            <p
              v-if="opencodeGoSnapshot.last_error"
              class="mt-2 break-words border-t border-gray-100 pt-2 text-xs text-amber-700 dark:border-dark-700 dark:text-amber-300"
            >
              {{ t(`admin.accounts.opencodeGo.errors.${opencodeGoSnapshot.last_error}`, opencodeGoSnapshot.last_error) }}
            </p>
          </div>

          <div class="flex flex-wrap items-center gap-2">
            <button
              type="button"
              class="btn btn-secondary btn-sm"
              :disabled="opencodeGoRefreshing"
              data-testid="opencode-go-refresh"
              @click="refreshOpenCodeGoUsage"
            >
              <Icon name="refresh" size="xs" class="mr-1.5" :class="{ 'animate-spin': opencodeGoRefreshing }" />
              {{ t('admin.accounts.opencodeGo.refreshNow') }}
            </button>
          </div>

          <div class="flex items-center justify-between gap-4 border-t border-gray-100 pt-4 dark:border-dark-700">
            <div>
              <label class="text-sm font-medium text-gray-900 dark:text-white">
                {{ t('admin.accounts.opencodeGo.autoRefresh') }}
              </label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.opencodeGo.autoRefreshHint') }}
              </p>
            </div>
            <Toggle
              :model-value="opencodeGoState?.auto_refresh_enabled ?? false"
              :disabled="opencodeGoSaving"
              data-testid="opencode-go-auto-refresh"
              @update:model-value="setOpenCodeGoAutoRefresh"
            />
          </div>
        </template>
      </section>

      <!-- Anthropic API Key 自动透传开关 -->
      <div
        v-if="editingAccount?.platform === 'anthropic' && editingAccount?.type === 'apikey'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.anthropic.apiKeyPassthrough') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.anthropic.apiKeyPassthroughDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="anthropicPassthroughEnabled = !anthropicPassthroughEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              anthropicPassthroughEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                anthropicPassthroughEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <!-- Anthropic API Key 按请求 TTL 计费开关 -->
      <div
        v-if="editingAccount?.platform === 'anthropic' && editingAccount?.type === 'apikey'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <div class="flex items-center gap-2">
              <label class="input-label mb-0">{{ t('admin.accounts.anthropic.cacheTtlBillingFromRequest') }}</label>
              <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.cacheTtlBillingFromRequest" :user-id="authStore.user?.id" />
            </div>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.anthropic.cacheTtlBillingFromRequestDesc') }}
            </p>
          </div>
          <button
            type="button"
            data-testid="cache-ttl-billing-from-request-toggle"
            @click="cacheTtlBillingFromRequestEnabled = !cacheTtlBillingFromRequestEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              cacheTtlBillingFromRequestEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                cacheTtlBillingFromRequestEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <!-- Anthropic API Key 抹除 Claude Code 身份开关 -->
      <div
        v-if="editingAccount?.platform === 'anthropic' && editingAccount?.type === 'apikey'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.anthropic.stripClaudeCodeIdentity') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.anthropic.stripClaudeCodeIdentityDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="anthropicStripClaudeCodeIdentityEnabled = !anthropicStripClaudeCodeIdentityEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              anthropicStripClaudeCodeIdentityEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                anthropicStripClaudeCodeIdentityEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <!-- Anthropic API Key 模拟 Claude Code 客户端开关（与抹除身份互斥） -->
      <div
        v-if="editingAccount?.platform === 'anthropic' && editingAccount?.type === 'apikey'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.anthropic.mimicClaudeCode') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.anthropic.mimicClaudeCodeDesc') }}
            </p>
          </div>
          <button
            type="button"
            data-testid="anthropic-mimic-claude-code-toggle"
            @click="anthropicMimicClaudeCodeEnabled = !anthropicMimicClaudeCodeEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              anthropicMimicClaudeCodeEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                anthropicMimicClaudeCodeEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <div v-if="anthropicMimicClaudeCodeEnabled" class="mt-4 flex items-center justify-between gap-4">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.anthropic.mimicClaudeCodeDeductTokens') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.anthropic.mimicClaudeCodeDeductTokensDesc') }}
            </p>
          </div>
          <Toggle
            v-model="anthropicMimicClaudeCodeDeductTokens"
            data-testid="anthropic-mimic-claude-code-deduct-tokens-toggle"
            :aria-label="t('admin.accounts.anthropic.mimicClaudeCodeDeductTokens')"
          />
        </div>
      </div>

      <div
        v-if="editingAccount?.platform === 'anthropic' && editingAccount?.type === 'apikey'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between gap-4">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.anthropic.apiKeyAuthScheme') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.anthropic.apiKeyAuthSchemeDesc') }}
            </p>
          </div>
          <select v-model="anthropicAPIKeyAuthScheme" class="input w-52 text-sm">
            <option value="x_api_key">{{ t('admin.accounts.anthropic.apiKeyAuthSchemeXApiKey') }}</option>
            <option value="authorization_bearer">{{ t('admin.accounts.anthropic.apiKeyAuthSchemeBearer') }}</option>
          </select>
        </div>
      </div>

      <!-- Anthropic / OpenAI API Key: Web Search Emulation (hidden when global disabled) -->
      <div
        v-if="(editingAccount?.platform === 'anthropic' || editingAccount?.platform === 'openai') && editingAccount?.type === 'apikey' && webSearchGlobalEnabled"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.anthropic.webSearchEmulation') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.anthropic.webSearchEmulationDesc') }}
            </p>
          </div>
          <select v-model="webSearchEmulationMode" class="input w-24 text-sm">
            <option value="default">{{ t('admin.accounts.anthropic.webSearchDefault') }}</option>
            <option value="enabled">{{ t('admin.accounts.anthropic.webSearchEnabled') }}</option>
            <option value="disabled">{{ t('admin.accounts.anthropic.webSearchDisabled') }}</option>
          </select>
        </div>
      </div>

      <!-- 配额控制 (Anthropic apikey/bedrock: 配额限制 + 亲和) -->
      <div
        v-if="editingAccount?.platform === 'anthropic' && (editingAccount?.type === 'apikey' || editingAccount?.type === 'bedrock')"
        class="border-t border-gray-200 pt-4 dark:border-dark-600 space-y-4"
      >
        <div class="mb-3">
          <h3 class="input-label mb-0 text-base font-semibold">{{ t('admin.accounts.quotaControl.title') }}</h3>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.quotaControl.hint') }}
          </p>
        </div>
        <QuotaLimitCard
          :totalLimit="editQuotaLimit"
          :dailyLimit="editQuotaDailyLimit"
          :weeklyLimit="editQuotaWeeklyLimit"
          :dailyResetMode="editDailyResetMode"
          :dailyResetHour="editDailyResetHour"
          :weeklyResetMode="editWeeklyResetMode"
          :weeklyResetDay="editWeeklyResetDay"
          :weeklyResetHour="editWeeklyResetHour"
          :resetTimezone="editResetTimezone"
          :quotaNotifyGlobalEnabled="quotaNotifyGlobalEnabled"
          :quotaNotifyDailyEnabled="quotaNotifyState.daily.enabled"
          :quotaNotifyDailyThreshold="quotaNotifyState.daily.threshold"
          :quotaNotifyDailyThresholdType="quotaNotifyState.daily.thresholdType"
          :quotaNotifyWeeklyEnabled="quotaNotifyState.weekly.enabled"
          :quotaNotifyWeeklyThreshold="quotaNotifyState.weekly.threshold"
          :quotaNotifyWeeklyThresholdType="quotaNotifyState.weekly.thresholdType"
          :quotaNotifyTotalEnabled="quotaNotifyState.total.enabled"
          :quotaNotifyTotalThreshold="quotaNotifyState.total.threshold"
          :quotaNotifyTotalThresholdType="quotaNotifyState.total.thresholdType"
          @update:totalLimit="editQuotaLimit = $event"
          @update:dailyLimit="editQuotaDailyLimit = $event"
          @update:weeklyLimit="editQuotaWeeklyLimit = $event"
          @update:dailyResetMode="editDailyResetMode = $event"
          @update:dailyResetHour="editDailyResetHour = $event"
          @update:weeklyResetMode="editWeeklyResetMode = $event"
          @update:weeklyResetDay="editWeeklyResetDay = $event"
          @update:weeklyResetHour="editWeeklyResetHour = $event"
          @update:resetTimezone="editResetTimezone = $event"
          @update:quotaNotifyDailyEnabled="quotaNotifyState.daily.enabled = $event"
          @update:quotaNotifyDailyThreshold="quotaNotifyState.daily.threshold = $event"
          @update:quotaNotifyDailyThresholdType="quotaNotifyState.daily.thresholdType = $event"
          @update:quotaNotifyWeeklyEnabled="quotaNotifyState.weekly.enabled = $event"
          @update:quotaNotifyWeeklyThreshold="quotaNotifyState.weekly.threshold = $event"
          @update:quotaNotifyWeeklyThresholdType="quotaNotifyState.weekly.thresholdType = $event"
          @update:quotaNotifyTotalEnabled="quotaNotifyState.total.enabled = $event"
          @update:quotaNotifyTotalThreshold="quotaNotifyState.total.threshold = $event"
          @update:quotaNotifyTotalThresholdType="quotaNotifyState.total.thresholdType = $event"
        />
      </div>
      <!-- 配额控制 (非 Anthropic apikey/bedrock，以及 Vertex service_account) -->
      <div
        v-else-if="supportsAccountQuota(editingAccount?.type)"
        class="border-t border-gray-200 pt-4 dark:border-dark-600 space-y-4"
      >
        <div class="mb-3">
          <h3 class="input-label mb-0 text-base font-semibold">{{ t('admin.accounts.quotaControl.title') }}</h3>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.quotaLimitHint') }}
          </p>
        </div>
        <QuotaLimitCard
          :totalLimit="editQuotaLimit"
          :dailyLimit="editQuotaDailyLimit"
          :weeklyLimit="editQuotaWeeklyLimit"
          :dailyResetMode="editDailyResetMode"
          :dailyResetHour="editDailyResetHour"
          :weeklyResetMode="editWeeklyResetMode"
          :weeklyResetDay="editWeeklyResetDay"
          :weeklyResetHour="editWeeklyResetHour"
          :resetTimezone="editResetTimezone"
          :quotaNotifyGlobalEnabled="quotaNotifyGlobalEnabled"
          :quotaNotifyDailyEnabled="quotaNotifyState.daily.enabled"
          :quotaNotifyDailyThreshold="quotaNotifyState.daily.threshold"
          :quotaNotifyDailyThresholdType="quotaNotifyState.daily.thresholdType"
          :quotaNotifyWeeklyEnabled="quotaNotifyState.weekly.enabled"
          :quotaNotifyWeeklyThreshold="quotaNotifyState.weekly.threshold"
          :quotaNotifyWeeklyThresholdType="quotaNotifyState.weekly.thresholdType"
          :quotaNotifyTotalEnabled="quotaNotifyState.total.enabled"
          :quotaNotifyTotalThreshold="quotaNotifyState.total.threshold"
          :quotaNotifyTotalThresholdType="quotaNotifyState.total.thresholdType"
          @update:totalLimit="editQuotaLimit = $event"
          @update:dailyLimit="editQuotaDailyLimit = $event"
          @update:weeklyLimit="editQuotaWeeklyLimit = $event"
          @update:dailyResetMode="editDailyResetMode = $event"
          @update:dailyResetHour="editDailyResetHour = $event"
          @update:weeklyResetMode="editWeeklyResetMode = $event"
          @update:weeklyResetDay="editWeeklyResetDay = $event"
          @update:weeklyResetHour="editWeeklyResetHour = $event"
          @update:resetTimezone="editResetTimezone = $event"
          @update:quotaNotifyDailyEnabled="quotaNotifyState.daily.enabled = $event"
          @update:quotaNotifyDailyThreshold="quotaNotifyState.daily.threshold = $event"
          @update:quotaNotifyDailyThresholdType="quotaNotifyState.daily.thresholdType = $event"
          @update:quotaNotifyWeeklyEnabled="quotaNotifyState.weekly.enabled = $event"
          @update:quotaNotifyWeeklyThreshold="quotaNotifyState.weekly.threshold = $event"
          @update:quotaNotifyWeeklyThresholdType="quotaNotifyState.weekly.thresholdType = $event"
          @update:quotaNotifyTotalEnabled="quotaNotifyState.total.enabled = $event"
          @update:quotaNotifyTotalThreshold="quotaNotifyState.total.threshold = $event"
          @update:quotaNotifyTotalThresholdType="quotaNotifyState.total.thresholdType = $event"
        />
      </div>

      <!-- OpenAI API 长上下文计费开关 -->
      <div
        v-if="editingAccount?.platform === 'openai' && !isSparkShadow && !hideAccountLongContextBilling && (editingAccount?.type === 'oauth' || editingAccount?.type === 'setup-token' || editingAccount?.type === 'apikey')"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between gap-4">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.longContextBilling') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.longContextBillingDesc') }}
            </p>
          </div>
          <button
            type="button"
            data-testid="openai-long-context-billing-toggle"
            role="switch"
            :aria-checked="openAILongContextBillingEnabled"
            @click="openAILongContextBillingEnabled = !openAILongContextBillingEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openAILongContextBillingEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openAILongContextBillingEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <!-- OpenAI API Key 忽略上游 default 档位降级开关 -->
      <div
        v-if="account?.platform === 'openai' && account?.type === 'apikey'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between gap-4">
          <div>
            <label
              id="edit-openai-ignore-default-service-tier-downgrade-label"
              class="input-label mb-0"
            >
              {{ t('admin.accounts.openai.ignoreDefaultServiceTierDowngrade') }}
              <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.openaiRelayIgnoreDefaultTier" :user-id="authStore.user?.id" />
            </label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.ignoreDefaultServiceTierDowngradeDesc') }}
            </p>
          </div>
          <button
            type="button"
            data-testid="openai-ignore-default-service-tier-downgrade-toggle"
            role="switch"
            aria-labelledby="edit-openai-ignore-default-service-tier-downgrade-label"
            :disabled="!isCustomOpenAIBaseUrl(editBaseUrl)"
            :aria-checked="ignoreDefaultTierDowngrade"
            @click="openAIIgnoreDefaultServiceTierDowngradeEnabled = !openAIIgnoreDefaultServiceTierDowngradeEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              'disabled:cursor-not-allowed disabled:opacity-50',
              ignoreDefaultTierDowngrade ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                ignoreDefaultTierDowngrade ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <p
          v-if="isCustomOpenAIBaseUrl(editBaseUrl) && !openAIIgnoreDefaultServiceTierDowngradeEnabled"
          class="mt-3 rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:bg-amber-900/20 dark:text-amber-300"
          data-testid="openai-ignore-default-service-tier-downgrade-custom-base-url-hint"
        >
          {{ t('admin.accounts.openai.ignoreDefaultServiceTierDowngradeCustomBaseUrlHint') }}
        </p>
      </div>

      <div
        v-if="editingAccount?.platform === 'openai' && editingAccount?.type === 'apikey'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between gap-4">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.ultrafastBilling') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.ultrafastBillingDesc') }}
            </p>
          </div>
          <button
            type="button"
            data-testid="edit-openai-ultrafast-billing-toggle"
            role="switch"
            :aria-checked="openAIResponseTierBillingEnabled"
            @click="openAIResponseTierBillingEnabled = !openAIResponseTierBillingEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              openAIResponseTierBillingEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                openAIResponseTierBillingEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <div
        v-if="editingAccount?.platform === 'openai' && (editingAccount?.type === 'oauth' || editingAccount?.type === 'setup-token')"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.codexCLIOnly') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.codexCLIOnlyDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="codexCLIOnlyEnabled = !codexCLIOnlyEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              codexCLIOnlyEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                codexCLIOnlyEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <div
          v-if="codexCLIOnlyEnabled"
          class="mt-4 flex items-center justify-between border-l-2 border-gray-200 pl-4 dark:border-dark-600"
        >
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.codexCLIOnlyAppServer') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.codexCLIOnlyAppServerDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="codexCLIOnlyAppServerEnabled = !codexCLIOnlyAppServerEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              codexCLIOnlyAppServerEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                codexCLIOnlyAppServerEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <!-- Codex 292 门票状态（仅 OpenAI OAuth） -->
      <div
        v-if="editingAccount?.platform === 'openai' && (editingAccount?.type === 'oauth' || editingAccount?.type === 'setup-token') && codexTurnTickets.length"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <label class="input-label mb-0">{{ t('admin.accounts.openai.codexTurnTicket') }}</label>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.openai.codexTurnTicketDesc') }}
        </p>
        <div class="mt-3 space-y-1.5">
          <div v-for="ticket in codexTurnTickets" :key="ticket.model" class="flex items-center justify-between text-sm">
            <span class="font-medium">{{ ticket.model }}</span>
            <span v-if="ticket.ready" class="text-emerald-600 dark:text-emerald-400">
              {{ t('admin.accounts.openai.codexTurnTicketReady', { time: formatCodexTicketRemaining(ticket.remaining_seconds) }) }}
            </span>
            <span v-else-if="ticket.blocked" class="text-amber-600 dark:text-amber-400">
              {{ t('admin.accounts.openai.codexTurnTicketPaused') }}
            </span>
            <span v-else class="text-gray-500">{{ t('admin.accounts.openai.codexTurnTicketMissing') }}</span>
            <div v-if="ticket.probe" class="ml-2 text-xs text-gray-500">
              {{ t('admin.accounts.openai.ticketProbe.' + ticket.probe.result) }} · HTTP {{ ticket.probe.http_status || '—' }}
              <div>{{ new Date(ticket.probe.checked_at).toLocaleString() }}</div>
              <div v-if="ticket.probe.next_probe_at">{{ t('admin.accounts.openai.ticketProbeNext') }} {{ new Date(ticket.probe.next_probe_at).toLocaleString() }}</div>
              <div v-if="ticket.standby_expires_at">{{ t('admin.accounts.openai.ticketStandbyExpires') }} {{ new Date(ticket.standby_expires_at).toLocaleString() }}</div>
            </div>
          </div>
        </div>
      </div>

      <div
        v-if="editingAccount?.platform === 'openai' && (editingAccount?.type === 'oauth' || editingAccount?.type === 'setup-token')"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.codexRequestCompression') }} <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.codexRequestCompression" :user-id="authStore.user?.id" /></label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.codexRequestCompressionDesc') }}
            </p>
          </div>
          <button
            type="button"
            role="switch"
            data-testid="edit-codex-request-compression-toggle"
            :aria-checked="codexRequestCompressionEnabled"
            @click="codexRequestCompressionEnabled = !codexRequestCompressionEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              codexRequestCompressionEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                codexRequestCompressionEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <CodexVideoReadSettings
        v-if="showVideoSettings"
        :key="editingAccount?.id"
        :account="editingAccount"
        :connection-changed="platformChanged || !!editApiKey.trim() || billingBaseUrl !== savedBillingBaseUrl || form.proxy_id !== editingAccount?.proxy_id"
        :user-id="authStore.user?.id"
        :api-key="editingAccount?.type === 'apikey'"
        v-model:mode="videoMode"
        v-model:audio="videoAudio"
        scope="edit"
      />

      <!-- Codex 指纹收敛模式（仅 OpenAI OAuth） -->
      <div
        v-if="editingAccount?.platform === 'openai' && editingAccount?.type === 'oauth'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between gap-4">
          <div class="min-w-0">
            <label class="input-label mb-0">{{ t('admin.accounts.openai.codexFingerprintMode') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.codexFingerprintModeDesc') }}
            </p>
          </div>
          <div class="w-52 flex-shrink-0">
            <Select v-model="codexFingerprintMode" data-testid="edit-codex-fingerprint-mode-select" :options="codexFingerprintModeOptions" />
          </div>
        </div>
      </div>

      <!-- OpenAI 订阅档位手动覆盖（Plus/Pro/Free），仅 OAuth 非影子账号 -->
      <div
        v-if="editingAccount?.platform === 'openai' && editingAccount?.type === 'oauth' && !isSparkShadow"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between gap-4">
          <div class="min-w-0">
            <label class="input-label mb-0">{{ t('admin.accounts.openai.planType') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.planTypeDesc') }}
            </p>
          </div>
          <div class="w-44 flex-shrink-0">
            <Select v-model="editPlanType" :options="planTypeOptions" />
          </div>
        </div>
      </div>

      <div
        v-if="editingAccount?.platform === 'openai' && (editingAccount?.type === 'oauth' || editingAccount?.type === 'setup-token' || editingAccount?.type === 'apikey')"
        class="border-t border-gray-200 pt-4 dark:border-dark-600 space-y-4"
      >
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.openai.compactMode') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.compactModeDesc') }}
            </p>
          </div>
          <div class="w-44">
            <Select v-model="openAICompactMode" :options="openAICompactModeOptions" />
          </div>
        </div>
        <div class="rounded-lg bg-gray-50 px-3 py-2 text-xs text-gray-600 dark:bg-dark-700 dark:text-gray-300">
          <span class="font-medium">{{ t(openAICompactStatusKey) }}</span>
          <span
            v-if="editingAccount?.extra?.openai_compact_checked_at"
            class="ml-2 text-gray-500 dark:text-gray-400"
          >
            {{ t('admin.accounts.openai.compactLastChecked') }}:
            {{ formatDateTime(new Date(String(editingAccount.extra.openai_compact_checked_at))) }}
          </span>
        </div>
        <div>
          <label class="input-label">{{ t('admin.accounts.openai.compactModelMapping') }}</label>
          <p class="input-hint">{{ t('admin.accounts.openai.compactModelMappingDesc') }}</p>
          <div v-if="openAICompactModelMappings.length > 0" class="mb-3 space-y-2">
            <div
              v-for="(mapping, index) in openAICompactModelMappings"
              :key="getOpenAICompactModelMappingKey(mapping)"
              class="flex items-center gap-2"
            >
              <input
                v-model="mapping.from"
                type="text"
                class="input flex-1"
                :placeholder="t('admin.accounts.fromModel')"
              />
              <span class="text-gray-400">→</span>
              <input
                v-model="mapping.to"
                type="text"
                class="input flex-1"
                :placeholder="t('admin.accounts.toModel')"
              />
              <button type="button" @click="removeOpenAICompactModelMapping(index)" class="text-red-500 hover:text-red-700">
                <Icon name="trash" size="sm" />
              </button>
            </div>
          </div>
          <button type="button" @click="addOpenAICompactModelMapping" class="btn btn-secondary text-sm">
            + {{ t('admin.accounts.addMapping') }}
          </button>
        </div>
      </div>

      <div
        v-if="supportsAccountSchedulingThresholdOverride"
        class="border-t border-gray-200 pt-4 dark:border-dark-600"
        data-testid="account-scheduling-threshold-section"
      >
        <div class="mb-3 flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{ t('admin.accounts.accountSchedulingThresholdOverride') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.accountSchedulingThresholdOverrideHint') }}
            </p>
          </div>
          <input
            v-model="accountSchedulingThresholdOverrideEnabled"
            data-testid="account-scheduling-threshold-override-enabled"
            type="checkbox"
            class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
        </div>
        <div v-if="accountSchedulingThresholdOverrideEnabled">
          <label class="input-label">{{ t('admin.accounts.accountSchedulingThresholdOverrideValue') }}</label>
          <input
            v-model.number="accountSchedulingThresholdOverrideValue"
            data-testid="account-scheduling-threshold-override-value"
            type="number"
            min="1"
            max="100"
            class="input"
          />
          <p class="input-hint">{{ t('admin.accounts.accountSchedulingThresholdOverrideDisabledHint') }}</p>
        </div>
      </div>

      <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="flex items-center justify-between">
          <div>
            <label class="input-label mb-0">{{
              t('admin.accounts.autoPauseOnExpired')
            }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.autoPauseOnExpiredDesc') }}
            </p>
          </div>
          <button
            type="button"
            @click="autoPauseOnExpired = !autoPauseOnExpired"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              autoPauseOnExpired ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                autoPauseOnExpired ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
      </div>

      <div
        v-if="editingAccount?.platform === 'openai'"
        class="border-t border-gray-200 pt-4 dark:border-dark-600 space-y-4"
      >
        <div class="space-y-2">
          <div class="flex items-center justify-between">
            <label class="input-label mb-0">{{ t('admin.accounts.autoPause5hDisabled') }}</label>
            <button
              type="button"
              @click="autoPause5hDisabled = !autoPause5hDisabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                autoPause5hDisabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
              data-testid="auto-pause-5h-disabled"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  autoPause5hDisabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <p class="input-hint">{{ t('admin.accounts.autoPauseDisabledHint') }}</p>
        </div>
        <div>
          <label class="input-label">{{ t('admin.accounts.autoPause5hThreshold') }}</label>
          <input
            v-model.number="autoPause5hThreshold"
            type="number"
            min="0"
            max="100"
            step="0.1"
            class="input"
            :disabled="autoPause5hDisabled"
            data-testid="auto-pause-5h-threshold"
          />
          <p class="input-hint">{{ t('admin.accounts.autoPauseThresholdHint') }}</p>
        </div>
        <div class="space-y-2">
          <div class="flex items-center justify-between">
            <label class="input-label mb-0">{{ t('admin.accounts.autoPause7dDisabled') }}</label>
            <button
              type="button"
              @click="autoPause7dDisabled = !autoPause7dDisabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                autoPause7dDisabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
              data-testid="auto-pause-7d-disabled"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  autoPause7dDisabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <p class="input-hint">{{ t('admin.accounts.autoPauseDisabledHint') }}</p>
        </div>
        <div>
          <label class="input-label">{{ t('admin.accounts.autoPause7dThreshold') }}</label>
          <input
            v-model.number="autoPause7dThreshold"
            type="number"
            min="0"
            max="100"
            step="0.1"
            class="input"
            :disabled="autoPause7dDisabled"
            data-testid="auto-pause-7d-threshold"
          />
          <p class="input-hint">{{ t('admin.accounts.autoPauseThresholdHint') }}</p>
        </div>
      </div>

      <div
        v-if="editingAccount?.platform === 'openai' && editingAccount?.type === 'oauth' && !isSparkShadow"
        class="space-y-4 border-t border-gray-200 pt-4 dark:border-dark-600"
        data-testid="auto-reset-credit-settings"
      >
        <div class="flex items-center justify-between gap-4">
          <div class="min-w-0">
            <label class="input-label mb-0">{{ t('admin.accounts.autoResetCredit.title') }}</label>
            <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.openaiAutoResetWindows" :user-id="authStore.user?.id" />
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.autoResetCredit.hint') }}
            </p>
          </div>
          <button
            type="button"
            data-testid="auto-reset-credit-enabled"
            @click="autoResetCreditEnabled = !autoResetCreditEnabled"
            :class="[
              'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
              autoResetCreditEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
            ]"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                autoResetCreditEnabled ? 'translate-x-5' : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <div class="grid gap-4 sm:grid-cols-2">
          <div>
            <label class="mb-2 flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
              <input
                v-model="autoResetCredit5hSelected"
                type="checkbox"
                class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500"
                :disabled="!autoResetCreditEnabled"
                data-testid="auto-reset-credit-5h-condition"
              />
              {{ t('admin.accounts.autoResetCredit.condition5h') }}
            </label>
            <label class="input-label">{{ t('admin.accounts.autoResetCredit.threshold5h') }}</label>
            <input
              v-model.number="autoResetCredit5hThreshold"
              type="number"
              min="0"
              max="100"
              step="0.1"
              class="input"
              :disabled="!autoResetCreditEnabled || !autoResetCredit5hSelected"
              data-testid="auto-reset-credit-5h-threshold"
            />
          </div>
          <div>
            <label class="mb-2 flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
              <input
                v-model="autoResetCredit7dSelected"
                type="checkbox"
                class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500"
                :disabled="!autoResetCreditEnabled"
                data-testid="auto-reset-credit-7d-condition"
              />
              {{ t('admin.accounts.autoResetCredit.condition7d') }}
            </label>
            <label class="input-label">{{ t('admin.accounts.autoResetCredit.threshold7d') }}</label>
            <input
              v-model.number="autoResetCredit7dThreshold"
              type="number"
              min="0"
              max="100"
              step="0.1"
              class="input"
              :disabled="!autoResetCreditEnabled || !autoResetCredit7dSelected"
              data-testid="auto-reset-credit-7d-threshold"
            />
          </div>
        </div>
        <p class="input-hint">{{ t('admin.accounts.autoResetCredit.thresholdHint') }}</p>
      </div>

      <!-- 配额控制 (Anthropic OAuth/SetupToken: 亲和 + 窗口费用 + 会话 + RPM 等) -->
      <div
        v-if="editingAccount?.platform === 'anthropic' && (editingAccount?.type === 'oauth' || editingAccount?.type === 'setup-token')"
        class="border-t border-gray-200 pt-4 dark:border-dark-600 space-y-4"
      >
        <div class="mb-3">
          <h3 class="input-label mb-0 text-base font-semibold">{{ t('admin.accounts.quotaControl.title') }}</h3>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.quotaControl.hint') }}
          </p>
        </div>

        <!-- Window Cost Limit -->
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <div class="mb-3 flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.quotaControl.windowCost.label') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.quotaControl.windowCost.hint') }}
              </p>
            </div>
            <button
              type="button"
              @click="windowCostEnabled = !windowCostEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                windowCostEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  windowCostEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>

          <div v-if="windowCostEnabled" class="grid grid-cols-2 gap-4">
            <div>
              <label class="input-label">{{ t('admin.accounts.quotaControl.windowCost.limit') }}</label>
              <div class="relative">
                <span class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-500 dark:text-gray-400">$</span>
                <input
                  v-model.number="windowCostLimit"
                  type="number"
                  min="0"
                  step="1"
                  class="input pl-7"
                  :placeholder="t('admin.accounts.quotaControl.windowCost.limitPlaceholder')"
                />
              </div>
              <p class="input-hint">{{ t('admin.accounts.quotaControl.windowCost.limitHint') }}</p>
            </div>
            <div>
              <label class="input-label">{{ t('admin.accounts.quotaControl.windowCost.stickyReserve') }}</label>
              <div class="relative">
                <span class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-500 dark:text-gray-400">$</span>
                <input
                  v-model.number="windowCostStickyReserve"
                  type="number"
                  min="0"
                  step="1"
                  class="input pl-7"
                  :placeholder="t('admin.accounts.quotaControl.windowCost.stickyReservePlaceholder')"
                />
              </div>
              <p class="input-hint">{{ t('admin.accounts.quotaControl.windowCost.stickyReserveHint') }}</p>
            </div>
          </div>
        </div>

        <!-- Session Limit -->
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <div class="mb-3 flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.quotaControl.sessionLimit.label') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.quotaControl.sessionLimit.hint') }}
              </p>
            </div>
            <button
              type="button"
              @click="sessionLimitEnabled = !sessionLimitEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                sessionLimitEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  sessionLimitEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>

          <div v-if="sessionLimitEnabled" class="grid grid-cols-2 gap-4">
            <div>
              <label class="input-label">{{ t('admin.accounts.quotaControl.sessionLimit.maxSessions') }}</label>
              <input
                v-model.number="maxSessions"
                type="number"
                min="1"
                step="1"
                class="input"
                :placeholder="t('admin.accounts.quotaControl.sessionLimit.maxSessionsPlaceholder')"
              />
              <p class="input-hint">{{ t('admin.accounts.quotaControl.sessionLimit.maxSessionsHint') }}</p>
            </div>
            <div>
              <label class="input-label">{{ t('admin.accounts.quotaControl.sessionLimit.idleTimeout') }}</label>
              <div class="relative">
                <input
                  v-model.number="sessionIdleTimeout"
                  type="number"
                  min="1"
                  step="1"
                  class="input pr-12"
                  :placeholder="t('admin.accounts.quotaControl.sessionLimit.idleTimeoutPlaceholder')"
                />
                <span class="absolute right-3 top-1/2 -translate-y-1/2 text-gray-500 dark:text-gray-400">{{ t('common.minutes') }}</span>
              </div>
              <p class="input-hint">{{ t('admin.accounts.quotaControl.sessionLimit.idleTimeoutHint') }}</p>
            </div>
          </div>
        </div>

        <!-- RPM Limit -->
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <AccountRpmSettings
            v-model:enabled="rpmLimitEnabled"
            v-model:base-rpm="baseRpm"
            v-model:strategy="rpmStrategy"
            v-model:sticky-buffer="rpmStickyBuffer"
          />

          <!-- 用户消息限速模式（独立于 RPM 开关，始终可见） -->
          <div class="mt-4">
            <label class="input-label">{{ t('admin.accounts.quotaControl.rpmLimit.userMsgQueue') }}</label>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400 mb-2">
              {{ t('admin.accounts.quotaControl.rpmLimit.userMsgQueueHint') }}
            </p>
            <div class="flex space-x-2">
              <button type="button" v-for="opt in umqModeOptions" :key="opt.value"
                @click="userMsgQueueMode = opt.value"
                :class="[
                  'px-3 py-1.5 text-sm rounded-md border transition-colors',
                  userMsgQueueMode === opt.value
                    ? 'bg-primary-600 text-white border-primary-600'
                    : 'bg-white dark:bg-dark-700 text-gray-700 dark:text-gray-300 border-gray-300 dark:border-dark-500 hover:bg-gray-50 dark:hover:bg-dark-600'
                ]">
                {{ opt.label }}
              </button>
            </div>
          </div>
        </div>

        <!-- TLS Fingerprint -->
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <div class="flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.quotaControl.tlsFingerprint.label') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.quotaControl.tlsFingerprint.hint') }}
              </p>
            </div>
            <button
              type="button"
              @click="tlsFingerprintEnabled = !tlsFingerprintEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                tlsFingerprintEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  tlsFingerprintEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <!-- Profile selector -->
          <div v-if="tlsFingerprintEnabled" class="mt-3">
            <select v-model="tlsFingerprintProfileId" class="input">
              <option :value="null">{{ t('admin.accounts.quotaControl.tlsFingerprint.defaultProfile') }}</option>
              <option v-if="tlsFingerprintProfiles.length > 0" :value="-1">{{ t('admin.accounts.quotaControl.tlsFingerprint.randomProfile') }}</option>
              <option v-for="p in tlsFingerprintProfiles" :key="p.id" :value="p.id">{{ p.name }}</option>
            </select>
          </div>
        </div>

        <!-- Session ID Masking -->
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <div class="flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.quotaControl.sessionIdMasking.label') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.quotaControl.sessionIdMasking.hint') }}
              </p>
            </div>
            <button
              type="button"
              @click="sessionIdMaskingEnabled = !sessionIdMaskingEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                sessionIdMaskingEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  sessionIdMaskingEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
        </div>

        <!-- Cache TTL Override -->
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <div class="flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.quotaControl.cacheTTLOverride.label') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.quotaControl.cacheTTLOverride.hint') }}
              </p>
            </div>
            <button
              type="button"
              @click="cacheTTLOverrideEnabled = !cacheTTLOverrideEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                cacheTTLOverrideEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  cacheTTLOverrideEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <div v-if="cacheTTLOverrideEnabled" class="mt-3">
            <label class="input-label text-xs">{{ t('admin.accounts.quotaControl.cacheTTLOverride.target') }}</label>
            <select
              v-model="cacheTTLOverrideTarget"
              class="mt-1 block w-full rounded-md border border-gray-300 bg-white px-3 py-2 text-sm shadow-sm focus:border-primary-500 focus:outline-none focus:ring-1 focus:ring-primary-500 dark:border-dark-500 dark:bg-dark-700 dark:text-white"
            >
              <option value="5m">5m</option>
              <option value="1h">1h</option>
            </select>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.quotaControl.cacheTTLOverride.targetHint') }}
            </p>
          </div>
        </div>

        <!-- Custom Base URL Relay -->
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <div class="flex items-center justify-between">
            <div>
              <label class="input-label mb-0">{{ t('admin.accounts.quotaControl.customBaseUrl.label') }}</label>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.accounts.quotaControl.customBaseUrl.hint') }}
              </p>
            </div>
            <button
              type="button"
              @click="customBaseUrlEnabled = !customBaseUrlEnabled"
              :class="[
                'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
                customBaseUrlEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  customBaseUrlEnabled ? 'translate-x-5' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <div v-if="customBaseUrlEnabled" class="mt-3">
            <input
              v-model="customBaseUrl"
              type="text"
              class="input"
              :placeholder="t('admin.accounts.quotaControl.customBaseUrl.urlHint')"
            />
          </div>
        </div>
      </div>

      <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div>
          <label class="input-label">{{ t('common.status') }}</label>
          <Select v-model="form.status" :options="statusOptions" />
        </div>

        <!-- Mixed Scheduling (only for antigravity accounts, read-only in edit mode) -->
        <div v-if="editingAccount?.platform === 'antigravity'" class="flex items-center gap-2">
          <label class="flex cursor-not-allowed items-center gap-2 opacity-60">
            <input
              type="checkbox"
              v-model="mixedScheduling"
              disabled
              class="h-4 w-4 cursor-not-allowed rounded border-gray-300 text-primary-500 focus:ring-primary-500 dark:border-dark-500"
            />
            <span class="text-sm font-medium text-gray-700 dark:text-gray-300">
              {{ t('admin.accounts.mixedScheduling') }}
            </span>
          </label>
          <HelpTooltip :content="t('admin.accounts.mixedSchedulingTooltip')" width-class="w-72">
            <template #trigger>
              <span
                class="inline-flex h-4 w-4 cursor-help items-center justify-center rounded-full bg-gray-200 text-xs text-gray-500 hover:bg-gray-300 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500"
              >
                ?
              </span>
            </template>
          </HelpTooltip>
        </div>
        <div v-if="editingAccount?.platform === 'antigravity'" class="mt-3 flex items-center gap-2">
          <label class="flex cursor-pointer items-center gap-2">
            <input
              type="checkbox"
              v-model="allowOverages"
              class="h-4 w-4 rounded border-gray-300 text-primary-500 focus:ring-primary-500 dark:border-dark-500"
            />
            <span class="text-sm font-medium text-gray-700 dark:text-gray-300">
              {{ t('admin.accounts.allowOverages') }}
            </span>
          </label>
          <HelpTooltip :content="t('admin.accounts.allowOveragesTooltip')" width-class="w-72">
            <template #trigger>
              <span
                class="inline-flex h-4 w-4 cursor-help items-center justify-center rounded-full bg-gray-200 text-xs text-gray-500 hover:bg-gray-300 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500"
              >
                ?
              </span>
            </template>
          </HelpTooltip>
        </div>
      </div>

      <!-- Group Selection - 仅标准模式显示 -->
      <SupplierTermsFields v-if="supplier" v-model="terms" />
        <GroupSelector v-else
        v-model="form.group_ids"
        :groups="selectableGroups"
        :platform="editingAccount?.platform"
        :mixed-scheduling="mixedScheduling"
        data-tour="account-form-groups"
      />

      <AccountGroupModelLimits v-if="!supplier"
        v-model="groupAllowedModels"
        :groups="groupsForModelLimits"
        :platform="editingAccount?.platform"
        :account-id="platformChanged ? undefined : editingAccount?.id"
      />

    </form>

    <template #footer>
      <div v-if="editingAccount" class="flex justify-end gap-3">
        <button @click="handleClose" type="button" class="btn btn-secondary">
          {{ t('common.cancel') }}
        </button>
        <button
          type="submit"
          form="edit-account-form"
          :disabled="submitting || nativeIpv6?.allocating"
          class="btn btn-primary"
          data-tour="account-form-submit"
        >
          <svg
            v-if="submitting"
            class="-ml-1 mr-2 h-4 w-4 animate-spin"
            fill="none"
            viewBox="0 0 24 24"
          >
            <circle
              class="opacity-25"
              cx="12"
              cy="12"
              r="10"
              stroke="currentColor"
              stroke-width="4"
            ></circle>
            <path
              class="opacity-75"
              fill="currentColor"
              d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"
            ></path>
          </svg>
          {{ submitting ? t('admin.accounts.updating') : t('common.update') }}
        </button>
      </div>
    </template>
  </BaseDialog>

  <!-- Mixed Channel Warning Dialog -->
  <ConfirmDialog
    :show="showMixedChannelWarning"
    :title="t('admin.accounts.mixedChannelWarningTitle')"
    :message="mixedChannelWarningMessageText"
    :confirm-text="t('common.confirm')"
    :cancel-text="t('common.cancel')"
    :danger="true"
    @confirm="handleMixedChannelConfirm"
    @cancel="handleMixedChannelCancel"
  />
</template>

<script setup lang="ts">
import GeminiUpstreamProtocolSettings from './GeminiUpstreamProtocolSettings.vue'
import { applyGeminiUpstreamProtocol, emptyGeminiProtocolURLs, readGeminiUpstreamProtocol, type GeminiUpstreamProtocol } from '@/utils/geminiUpstreamProtocol'

import UpstreamCostGuardCard from './UpstreamCostGuardCard.vue'
import { listPlatforms, platformDisplayName } from '@/constants/platformCatalog'
import { platformAccountDraft } from './accountPlatformChange'
import NativeCNPlatformsNotice from '@/components/common/NativeCNPlatformsNotice.vue'
import QwenPlatformNotice from '@/components/common/QwenPlatformNotice.vue'
import QwenCacheSettings from './QwenCacheSettings.vue'
import { applyQwenCacheSettings } from './qwenCacheSettings'
import OpenAIRequestTimezoneField from '@/components/account/OpenAIRequestTimezoneField.vue'
import ExtraImageModelsField from '@/components/account/ExtraImageModelsField.vue'
import { parseExtraImageModels, readExtraImageModels } from '@/utils/extraImageModels'
import SIWCAccountSettings from './SIWCAccountSettings.vue'
import OpenAIAuthConnections from './OpenAIAuthConnections.vue'
import ExcelBPSCredentialStatus from './ExcelBPSCredentialStatus.vue'
import { DEFAULT_ACCOUNT_COST_MULTIPLIER, isValidAccountCostMultiplier, readAccountCostMultiplier } from '@/utils/accountCost'

import { ref, shallowRef, reactive, computed, watch, nextTick, onBeforeUnmount, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import ExcelBPSModeSwitches from './ExcelBPSModeSwitches.vue'
import ExcelBPSSearchOptions from './ExcelBPSSearchOptions.vue'
import type { ExcelBPSMode } from '@/utils/excelBPSDefaults'
import { useExcelBPSDefaults } from '@/composables/useExcelBPSDefaults'
import { DEFAULT_BPS_RECOVERY_INTERVAL_MINUTES, MAX_BPS_RECOVERY_INTERVAL_MINUTES, isValidBPSRecoveryInterval, bpsRecoveryIntervalOrDefault } from '@/utils/excelBPSRecovery'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import GatewayAccountFields from './GatewayAccountFields.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import OpenAIAzureResponseHeaders from './OpenAIAzureResponseHeaders.vue'
import ProbePenaltySettings from './ProbePenaltySettings.vue'
import OpenAIProxySettings from '@/components/account/OpenAIProxySettings.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'

import { adminAPI } from '@/api/admin'
import { SCHEDULING_THRESHOLD_PLATFORMS } from '@/api/admin/settings'
import { useQuotaNotifyState } from '@/composables/useQuotaNotifyState'
import { useAccountAutoBPS } from '@/composables/useAccountAutoBPS'
import type {
  Account,
  Proxy,
  AdminGroup,
  Group,
  CheckMixedChannelResponse,
  OpenAICompactMode,
  OpenAIResponsesMode,
  OpenAIEndpointCapability,
  OllamaCloudUsageState,
  GrokMediaEligibilityMode,
  GrokMediaEligibilityState,
  GrokModelDiagnostics,
  OpenCodeGoUsageState,
  OpenCodeGoUsageWindow,
  TempUnschedulableScope,
  TempUnschedulableStreamTiming
} from '@/types'
import BaseDialog from '@/components/common/BaseDialog.vue'
import AccountUpstreamChannelBinding from './AccountUpstreamChannelBinding.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Select from '@/components/common/Select.vue'
import CodexVideoReadSettings from '@/components/account/CodexVideoReadSettings.vue'
import { type VideoAudioMode, videoAudioSetting, videoAudioMode, type VideoReadMode, accountVideoReadMode, isVideoOAuthIdentity, writeVideoReadMode } from '@/utils/codexVideoRead'
import HelpTooltip from '@/components/common/HelpTooltip.vue'
import UpstreamRequestIdHeaderField from '@/components/account/UpstreamRequestIdHeaderField.vue'
import UpstreamRoutesEditor from '@/components/account/UpstreamRoutesEditor.vue'
import { UPSTREAM_ROUTES_EXTRA_KEY, buildUpstreamRoutes, findUpstreamRouteProblem, readUpstreamRoutes, supportsUpstreamRoutes, type UpstreamRouteRow } from '@/utils/upstreamRoutes'
import UpstreamGroupSyncButton from '@/components/account/UpstreamGroupSyncButton.vue'
import Toggle from '@/components/common/Toggle.vue'
import AccountAntiDistillationSettings from '@/components/account/AccountAntiDistillationSettings.vue'
import PoolErrorGuardFields from './PoolErrorGuardFields.vue'
import { readPoolErrorGuard, validPoolErrorGuard, applyPoolErrorGuard } from '@/utils/poolErrorGuard'
import AccountRpmSettings from '@/components/account/AccountRpmSettings.vue'
import { applyAccountRPMSettings } from '@/components/account/accountRpm'
import {
  normalizeNonNegativeNumberOnBlur,
  normalizePositiveIntOnBlur,
  resolveNonNegativeNumberInput,
  resolveOptionalPositiveIntInput,
  resolvePositiveIntInput,
  type NumericInputValue
} from '@/utils/numberInput'
import Icon from '@/components/icons/Icon.vue'
import ProxySelector from '@/components/common/ProxySelector.vue'
import { useAccountProxies } from '@/composables/useAccountProxies'
import { useCustomApiOptions } from '@/composables/useCustomApiOptions'
import { normalizeCapabilities, readCapabilities } from '@/utils/openaiCapabilities'
import ProxyAdBanner from '@/components/common/ProxyAdBanner.vue'
import GroupSelector from '@/components/common/GroupSelector.vue'
import ModelWhitelistSelector from '@/components/account/ModelWhitelistSelector.vue'
import GatewayModelSettings from '@/components/account/GatewayModelSettings.vue'
import AccountGroupModelLimits from '@/components/account/AccountGroupModelLimits.vue'
import AccountAutoBPSSection from '@/components/account/AccountAutoBPSSection.vue'
import {
  buildGroupAllowedModelsPayload,
  groupAllowedModelsFromAccount,
  type GroupAllowedModels
} from '@/components/account/groupAllowedModels'
import GrokModelDiagnosticsPanel from '@/components/account/GrokModelDiagnosticsPanel.vue'
import QuotaLimitCard from '@/components/account/QuotaLimitCard.vue'
import GrokBaseUrlPresets from '@/components/account/GrokBaseUrlPresets.vue'
import CnBaseUrlPresets from '@/components/account/CnBaseUrlPresets.vue'
import {
  applyExplicitCacheUpstreamCredentials,
  isOfficialGeminiBaseUrl,
  normalizeExplicitCacheUpstreamMaxTTL
} from '@/utils/geminiExplicitCache'
import OpenCodeGoProtocolRulesEditor from '@/components/account/OpenCodeGoProtocolRulesEditor.vue'
import HeaderOverrideEditor from '@/components/account/HeaderOverrideEditor.vue'
import OllamaCloudUsageSettings from '@/components/account/OllamaCloudUsageSettings.vue'
import {
  applyAntigravityProjectID,
  applyHeaderOverride,
  applyInterceptWarmup,
  applyOpenCodeGoProtocolRules,
  applyPlanType,
  buildPlanTypeOptions,
  cloneOpenCodeGoProtocolRules,
  defaultOpenCodeProtocolRules,
  defaultProviderApiProtocol,
  defaultProviderProtocolRules,
  isMultiProtocolApiKeyPlatform,
  parseOllamaMonthlyCreditUsd,
  parseOpenCodeGoProtocolRules,
  providerAccountModes,
  providerModeLabel,
  providerNativeProtocols,
  providerRoutesByModel,
  resolveProviderAccountMode,
  readPlanType,
  resolveOpenCodeAccountMode,
  isCustomGrokBaseUrl,
  isHeaderOverrideCapable,
  splitHeaderOverridesObject,
  validateHeaderOverrideRows,
  cnSupportsNativeResponses,
  defaultCNAdaptiveBaseUrls,
  defaultCNBaseUrl,
  isCNProviderPlatform,
  HEADER_OVERRIDE_ENABLED_CREDENTIAL_KEY,
  HEADER_OVERRIDES_CREDENTIAL_KEY,
  type CnAccountMode,
  type CnApiProtocol,
  type CnNativeApiProtocol,
  type CnProviderPlatform,
  type HeaderOverrideRow,
  type OpenCodeAccountMode,
  type OpenCodeGoProtocolRule
} from '@/components/account/credentialsBuilder'
import {
  formatDateTime,
  formatDateTimeLocalInput,
  getBrowserTimeZone,
  parseDateTimeLocalInput
} from '@/utils/format'
import { extractApiErrorMessage, extractI18nErrorMessage } from '@/utils/apiError'
import { createStableObjectKeyResolver } from '@/utils/stableObjectKey'
import { supportsAccountQuota } from '@/utils/accountQuota'
import { getAccountExpiryTimestamp } from '@/components/account/accountExpiry'
import { allSelectedGroupsEnableLongContextPricing } from '@/components/account/longContextBilling'
import {
  OPENAI_IGNORE_DEFAULT_SERVICE_TIER_DOWNGRADE_EXTRA_KEY,
  isCustomOpenAIBaseUrl
} from '@/components/account/openaiServiceTierBilling'
import { DEFAULT_EXCEL_BPS_MODELS, VERTEX_LOCATION_OPTIONS } from '@/constants/account'
import {
  OPENAI_WS_MODE_CTX_POOL,
  OPENAI_WS_MODE_OFF,
  OPENAI_WS_MODE_PASSTHROUGH,
  OPENAI_WS_MODE_HTTP_BRIDGE,
  isOpenAIWSModeEnabled,
  resolveOpenAIWSModeHintKey,
  type OpenAIWSMode,
  resolveOpenAIWSModeFromExtra
} from '@/utils/openaiWsMode'
import {
  getPresetMappingsByPlatform,
  commonErrorCodes,
  buildModelMappingObject,
  splitModelMappingObject,
  reconcileUpstreamModelMapping,
  isValidWildcardPattern
} from '@/composables/useModelWhitelist'

import { supplierAccounts, supplyTerms } from '@/api/supplierAccounts'
import SupplierTermsFields from './SupplierTermsFields.vue'
const terms = ref(supplyTerms())

interface Props {
  supplier?: boolean
  show: boolean
  account: Account | null
  proxies: Proxy[]
  proxiesLoading?: boolean
  proxiesLoadError?: boolean
  groups: AdminGroup[]
}

const props = defineProps<Props>()
// Keep the persisted prop intact while all platform-specific form sections use
// the same draft. Cancel/reopen restores the source account.
const editingAccount = shallowRef<Account | null>(props.account)
const domesticRouteAutoSchedule = ref(false)
const supportsDomesticRouteProbe = computed(() => {
  const a = editingAccount.value
  return a?.type === 'apikey' && (a.platform === 'qwen' || isCNProviderPlatform(a.platform))
})
const platformChanged = computed(() => editingAccount.value?.platform !== props.account?.platform)
const platformOptions = computed(() => {
  const source = props.account
  if (!source) return []
  const authMode = source.credentials?.auth_mode
  const portableServiceAccount = authMode === undefined ||
    (typeof authMode === 'string' && authMode.trim() === 'service_account')
  const candidates = source.parent_account_id != null ? [] : listPlatforms().filter(spec =>
    source.type === 'apikey' ? spec.id !== 'antigravity' :
      source.type === 'service_account' && portableServiceAccount && ['anthropic', 'gemini'].includes(source.platform) && ['anthropic', 'gemini'].includes(spec.id)
  )
  if (!candidates.some(spec => spec.id === source.platform)) {
    return [{ value: source.platform, label: platformDisplayName(source.platform) }]
  }
  return candidates.map(spec => ({ value: spec.id, label: spec.display_name }))
})
const emit = defineEmits<{
  close: []
  'retry-proxies': []
  updated: [account: Account]
}>()

const { t } = useI18n()
const siwcEnabled = ref(false)
const appStore = useAppStore()
const authStore = useAuthStore()
const { proxyOptions, nativeIpv6 } = useAccountProxies(props)
const gatewayKind = ref<'sub2api' | 'new_api'>('sub2api')
const globalBpsEnabled = computed(() => appStore.cachedPublicSettings?.excel_bps_enabled !== false)
const globalPrismEnabled = computed(() => appStore.cachedPublicSettings?.prism_browser_enabled === true)
const browserTimeZone = getBrowserTimeZone()

const selectableGroups = computed(() => {
  const groups = new Map<number, Group>(props.groups.map(group => [group.id, group]))
  const assignedIds = new Set(editingAccount.value?.group_ids ?? [])
  for (const group of editingAccount.value?.groups ?? []) {
    if (assignedIds.has(group.id) && !groups.has(group.id)) {
      groups.set(group.id, group)
    }
  }
  return Array.from(groups.values())
})

// 各分组内的可用模型限制，按当前勾选的分组顺序展示
const groupAllowedModels = ref<GroupAllowedModels>({})
const groupsForModelLimits = computed(() => {
  const byId = new Map(selectableGroups.value.map(group => [group.id, group]))
  return form.group_ids.flatMap(id => {
    const group = byId.get(id)
    return group ? [{ id: group.id, name: group.name }] : []
  })
})

// Spark 影子账号(parent_account_id 非空):代理恒继承母账号,不可独立编辑(外审 B/P1),
// 故隐藏代理选择器。
const isSparkShadow = computed(() => editingAccount.value?.parent_account_id != null)

// 「降智后自动开启 BPS」与后端 QualityBPSEligible 一致：只有普通 ChatGPT OAuth 母账号（不含 PAT、Agent Identity）。
const autoBPS = useAccountAutoBPS()
const openaiProxySupported = computed(() => {
  const account = editingAccount.value
  if (account?.platform !== 'openai' || account.type !== 'oauth' || isSparkShadow.value) return false
  const credentials = (account.credentials ?? {}) as Record<string, unknown>
  const modes = [credentials.auth_mode, credentials.openai_auth_mode].map(mode => String(mode ?? '').trim().toLowerCase())
  return !modes.some(mode => mode === 'agentidentity' || mode === 'personalaccesstoken' || mode === 'personal_access_token')
})
const autoBPSSupported = computed(() => !props.supplier && openaiProxySupported.value)
watch(() => [props.show, editingAccount.value?.id, autoBPSSupported.value] as const, ([show, id, supported]) => {
  if (show && id && supported) void autoBPS.load(id)
  else autoBPS.reset()
}, { immediate: true })

const codexTurnTickets = computed(() => editingAccount.value?.codex_turn_tickets ?? [])

function formatCodexTicketRemaining(seconds: number) {
  const total = Math.max(0, Math.floor(seconds || 0))
  const m = Math.floor(total / 60)
  const s = total % 60
  return `${m}m${String(s).padStart(2, '0')}s`
}

const hideAccountLongContextBilling = computed(() => {
  return allSelectedGroupsEnableLongContextPricing(form.group_ids, props.groups)
})

const handleOllamaCloudUsageUpdated = (state: OllamaCloudUsageState) => {
  if (platformChanged.value) return
  if (editingAccount.value) emit('updated', { ...editingAccount.value, ollama_cloud_usage: state })
}

// OpenCode Go usage panel state
const opencodeGoState = ref<OpenCodeGoUsageState | null>(editingAccount.value?.opencode_go_usage ?? null)
const opencodeGoLoading = ref(false)
const opencodeGoSaving = ref(false)
const opencodeGoRefreshing = ref(false)
const opencodeGoSnapshot = computed(() => opencodeGoState.value?.snapshot)
const opencodeGoStatusOk = computed(() => opencodeGoSnapshot.value?.status === 'ok')
const opencodeGoStatusLabel = computed(() => {
  if (!opencodeGoSnapshot.value) return t('admin.accounts.opencodeGo.notRefreshed')
  if (opencodeGoSnapshot.value.status === 'unauthorized') return t('admin.accounts.opencodeGo.unauthorized')
  if (opencodeGoSnapshot.value.status === 'failed') return t('admin.accounts.opencodeGo.failed')
  return t('admin.accounts.opencodeGo.ok')
})
const opencodeGoFormatPercent = (value?: number) => typeof value === 'number' && Number.isFinite(value)
  ? `${value.toFixed(value % 1 ? 1 : 0)}%`
  : '-'
const opencodeGoFormatDate = (value?: string) => {
  if (!value) return '-'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString()
}
const opencodeGoWindowSummary = (window?: OpenCodeGoUsageWindow) => {
  if (!window) return '-'
  const reset = window.resets_at ? opencodeGoFormatDate(window.resets_at) : null
  return reset
    ? t('admin.accounts.opencodeGo.windowWithReset', { percent: opencodeGoFormatPercent(window.percent), reset })
    : opencodeGoFormatPercent(window.percent)
}

const applyOpenCodeGoState = (next: OpenCodeGoUsageState) => {
  if (platformChanged.value) return
  opencodeGoState.value = next
  if (editingAccount.value) emit('updated', { ...editingAccount.value, opencode_go_usage: next })
}

const loadOpenCodeGoUsage = async () => {
  opencodeGoLoading.value = true
  try {
    applyOpenCodeGoState(await adminAPI.accounts.getOpenCodeGoUsage(editingAccount.value!.id))
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t('admin.accounts.opencodeGo.loadFailed')))
  } finally {
    opencodeGoLoading.value = false
  }
}

const setOpenCodeGoAutoRefresh = async (enabled: boolean) => {
  opencodeGoSaving.value = true
  try {
    applyOpenCodeGoState(await adminAPI.accounts.setOpenCodeGoUsageAutoRefresh(editingAccount.value!.id, enabled))
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t('admin.accounts.opencodeGo.autoRefreshFailed')))
  } finally {
    opencodeGoSaving.value = false
  }
}

const refreshOpenCodeGoUsage = async () => {
  opencodeGoRefreshing.value = true
  try {
    applyOpenCodeGoState(await adminAPI.accounts.refreshOpenCodeGoUsage(editingAccount.value!.id))
    appStore.showSuccess(t('admin.accounts.opencodeGo.refreshSuccess'))
  } catch (error) {
    appStore.showError(extractI18nErrorMessage(
      error,
      t,
      'admin.accounts.opencodeGo.errors',
      t('admin.accounts.opencodeGo.refreshFailed')
    ))
  } finally {
    opencodeGoRefreshing.value = false
  }
}

watch(() => editingAccount.value?.id, () => {
  opencodeGoState.value = editingAccount.value?.opencode_go_usage ?? null
  if (opencodeGoState.value && !opencodeGoState.value.snapshot) void loadOpenCodeGoUsage()
})

onMounted(() => {
  if (opencodeGoState.value && !opencodeGoState.value.snapshot) void loadOpenCodeGoUsage()
})

// Platform-specific hint for Base URL
const baseUrlHint = computed(() => {
  if (!editingAccount.value) return t('admin.accounts.baseUrlHint')
  if (editingAccount.value.platform === 'openai') return t('admin.accounts.openai.baseUrlHint')
  if (editingAccount.value.platform === 'gemini') return t('admin.accounts.gemini.baseUrlHint')
  if (editingAccount.value.platform === 'grok') return ''
  return t('admin.accounts.baseUrlHint')
})

const antigravityPresetMappings = computed(() => getPresetMappingsByPlatform('antigravity'))
const bedrockPresets = computed(() => getPresetMappingsByPlatform('bedrock'))

// Model mapping type
interface ModelMapping {
  from: string
  to: string
}

interface TempUnschedRuleForm {
  error_code: number | null
  keywords: string
  duration_minutes: number | null
  description: string
  // 作用范围：account 暂停整个账号，model 只冷却本次请求的模型。
  scope: TempUnschedulableScope
  stream_timing: TempUnschedulableStreamTiming
  // 旧规则没有 stream_timing。表单可以按历史行为回显，但只有操作者改过这个选项，
  // 或规则本来就写了明确值，保存时才把 stream_timing 写回去。
  stream_timing_explicit: boolean
  trigger_count: number
  trigger_window_minutes: number
}

// State
const submitting = ref(false)
const geminiUpstreamProtocol = ref<GeminiUpstreamProtocol>('gemini')
const geminiUpstreamURLs = ref(emptyGeminiProtocolURLs())
const editBaseUrl = ref('https://api.anthropic.com')
const editApiKey = ref('')
const prismBrowserEnabled = ref(false)
const prismSupportedModels = ['gpt-6.1-sol', 'gpt-5.6-sol', 'gpt-5.6-terra', 'gpt-6-luna']
const prismBrowserModels = ref<string[]>([...prismSupportedModels])

// ── 国产供应商（Kimi / Zhipu / DeepSeek）account_mode / api_protocol 编辑 ──
// account_mode 决定额度/余额监控路径，api_protocol 决定转发端点与格式；
// 二者均可修正（早期创建的账号可能存错默认值），切换时重置 base_url 预置。
// 覆盖全部多协议 API Key 供应商（国产厂商、OpenCode 与走通用表单的供应商）。
const isCNApiKeyAccount = computed(
  () => editingAccount.value?.type === 'apikey' && isMultiProtocolApiKeyPlatform(editingAccount.value.platform)
)
// 前端没有专属界面、走通用表单的多协议供应商：模式 / 协议 / 默认端点来自 profile。
const isGenericMultiProtocolAccount = computed(
  () =>
    isCNApiKeyAccount.value &&
    !isCNProviderPlatform(editingAccount.value?.platform ?? '') &&
    editingAccount.value?.platform !== 'opencode_go'
)
const genericAccountModes = computed(() => providerAccountModes(editingAccount.value?.platform ?? ''))
// Ollama Cloud credits 模式的月度信用额度（USD）输入；仅 credits 模式写入凭据。
const editOllamaMonthlyCreditUsd = ref('60')
const isOllamaCreditsAccount = computed(
  () => isGenericMultiProtocolAccount.value && editingAccount.value?.platform === 'ollama_cloud' && editAccountMode.value === 'ollama_credits'
)
// CnBaseUrlPresets 的 platform prop 是平台字面量联合类型，模板里不能写
// `as` 断言（其中的 `|` 会被 eslint 误判为 Vue2 filter 语法），经此 computed 传递。
const cnPresetPlatform = computed<CnProviderPlatform>(() => {
  const platform = editingAccount.value?.platform
  if (isCNProviderPlatform(platform ?? '')) {
    return platform as CnProviderPlatform
  }
  return 'kimi'
})
const adaptivePresetPlatform = computed<string>(() => {
  if (isCNApiKeyAccount.value) return editingAccount.value!.platform
  return cnPresetPlatform.value
})
const editApiProtocol = ref<CnApiProtocol>('adaptive')
const editOpenCodeGoProtocolRules = ref<OpenCodeGoProtocolRule[]>(cloneOpenCodeGoProtocolRules())
// 多协议供应商（国产厂商与走通用表单的供应商）的接入模式；OpenCode 用 editOpenCodeAccountMode。
const editAccountMode = ref<string>('payg')
const editOpenCodeAccountMode = ref<OpenCodeAccountMode>('go')
// 国产厂商的接入模式只有 payg / coding。
const cnPresetMode = computed<CnAccountMode>(() => (editAccountMode.value === 'coding' ? 'coding' : 'payg'))
function currentOpenCodeOrCNMode(): string {
  return editingAccount.value?.platform === 'opencode_go' ? editOpenCodeAccountMode.value : editAccountMode.value
}
// 智谱团队版 Coding Plan：组织/项目 ID，写入 credentials 供额度探测切换团队端点
const editZhipuOrganization = ref('')
const editZhipuProject = ref('')
const editAdaptiveBaseUrls = ref<Record<CnNativeApiProtocol, string>>({
  chat_completions: '',
  anthropic: '',
  responses: ''
})
// 回填窗口标志：syncFormFromAccount 会同步改写 editAccountMode / editApiProtocol，
// 而 watcher（pre-flush）在同步代码执行完之后才触发——若不抑制，会把刚恢复的
// 存储版 base_url（可能是用户自定义/中转地址）覆盖为官方预设并在下次保存时持久化。
// nextTick 后解除，此后用户主动切换模式/协议仍正常联动重置。
const syncingForm = ref(false)
const cnAccountModeOptions = computed<Array<{ value: CnAccountMode; labelKey: 'payg' | 'coding' }>>(
  () => {
    // DeepSeek 无 coding 套餐（与创建弹窗一致），仅保留按量付费。
    if (editingAccount.value?.platform === 'deepseek') {
      return [{ value: 'payg', labelKey: 'payg' }]
    }
    return [
      { value: 'payg', labelKey: 'payg' },
      { value: 'coding', labelKey: 'coding' }
    ]
  }
)
const NATIVE_PROTOCOL_LABEL_KEYS: Record<CnNativeApiProtocol, string> = {
  chat_completions: 'chatCompletions',
  anthropic: 'anthropic',
  responses: 'responses'
}
// 当前供应商与接入模式提供原生端点的协议（profile 中有默认基址的协议）。
const editAdaptiveProtocolOptions = computed<Array<{ value: CnNativeApiProtocol; labelKey: string }>>(() =>
  providerNativeProtocols(editingAccount.value?.platform ?? '', currentOpenCodeOrCNMode()).map(value => ({
    value,
    labelKey: NATIVE_PROTOCOL_LABEL_KEYS[value]
  }))
)
const cnProtocolOptions = computed<Array<{ value: CnApiProtocol; labelKey: string }>>(() => [
  { value: 'adaptive', labelKey: 'adaptive' },
  ...editAdaptiveProtocolOptions.value
])
watch(editApiProtocol, (protocol, previousProtocol) => {
  if (!isCNApiKeyAccount.value || syncingForm.value) return
  if (protocol === 'adaptive') {
    const defaults = defaultCNAdaptiveBaseUrls(adaptivePresetPlatform.value, currentOpenCodeOrCNMode())
    for (const item of editAdaptiveProtocolOptions.value) {
      if (!editAdaptiveBaseUrls.value[item.value]) editAdaptiveBaseUrls.value[item.value] = defaults[item.value]
    }
    if (previousProtocol !== 'adaptive' && editBaseUrl.value.trim()) {
      editAdaptiveBaseUrls.value[previousProtocol] = editBaseUrl.value.trim()
    }
    editBaseUrl.value = editAdaptiveBaseUrls.value.chat_completions
    return
  }
  if (previousProtocol === 'adaptive') {
    editBaseUrl.value = editAdaptiveBaseUrls.value[protocol] ||
      defaultCNBaseUrl(editingAccount.value!.platform, currentOpenCodeOrCNMode(), protocol)
    return
  }
  const previousDefault = defaultCNBaseUrl(editingAccount.value!.platform, currentOpenCodeOrCNMode(), previousProtocol)
  const nextDefault = defaultCNBaseUrl(editingAccount.value!.platform, currentOpenCodeOrCNMode(), protocol)
  if (!editBaseUrl.value.trim() || editBaseUrl.value.trim() === previousDefault) {
    editBaseUrl.value = nextDefault
  }
})
watch(editAccountMode, (mode, previousMode) => {
  if (!isCNApiKeyAccount.value || syncingForm.value) return
  if (editingAccount.value?.platform === 'opencode_go') return
  // 供应商没有的接入模式（如 deepseek 无 coding 套餐）防御性回退默认模式（UI 已隐藏该选项）。
  const effectiveMode = resolveProviderAccountMode(editingAccount.value!.platform, mode)
  if (effectiveMode !== mode) {
    editAccountMode.value = effectiveMode
    return
  }
  if (providerRoutesByModel(editingAccount.value!.platform)) {
    const previousRules = JSON.stringify(defaultProviderProtocolRules(editingAccount.value!.platform, previousMode))
    if (JSON.stringify(editOpenCodeGoProtocolRules.value) === previousRules) {
      editOpenCodeGoProtocolRules.value = cloneOpenCodeGoProtocolRules(
        defaultProviderProtocolRules(editingAccount.value!.platform, mode)
      )
    }
  }
  if (editApiProtocol.value === 'adaptive') {
    const previousDefaults = defaultCNAdaptiveBaseUrls(adaptivePresetPlatform.value, previousMode)
    const nextDefaults = defaultCNAdaptiveBaseUrls(adaptivePresetPlatform.value, mode)
    for (const item of editAdaptiveProtocolOptions.value) {
      if (!editAdaptiveBaseUrls.value[item.value] || editAdaptiveBaseUrls.value[item.value] === previousDefaults[item.value]) {
        editAdaptiveBaseUrls.value[item.value] = nextDefaults[item.value]
      }
    }
    editBaseUrl.value = editAdaptiveBaseUrls.value.chat_completions
    return
  }
  const previousDefault = defaultCNBaseUrl(editingAccount.value!.platform, previousMode, editApiProtocol.value)
  const nextDefault = defaultCNBaseUrl(editingAccount.value!.platform, mode, editApiProtocol.value)
  if (!editBaseUrl.value.trim() || editBaseUrl.value.trim() === previousDefault) {
    editBaseUrl.value = nextDefault
  }
})
watch(editOpenCodeAccountMode, (mode, previousMode) => {
  if (!isCNApiKeyAccount.value || editingAccount.value?.platform !== 'opencode_go' || syncingForm.value) return
  if (editApiProtocol.value === 'adaptive') {
    const previousDefaults = defaultCNAdaptiveBaseUrls('opencode_go', previousMode)
    const nextDefaults = defaultCNAdaptiveBaseUrls('opencode_go', mode)
    for (const item of editAdaptiveProtocolOptions.value) {
      if (!editAdaptiveBaseUrls.value[item.value] || editAdaptiveBaseUrls.value[item.value] === previousDefaults[item.value]) {
        editAdaptiveBaseUrls.value[item.value] = nextDefaults[item.value]
      }
    }
    editBaseUrl.value = editAdaptiveBaseUrls.value.chat_completions
  } else {
    editBaseUrl.value = defaultCNBaseUrl('opencode_go', mode, editApiProtocol.value)
  }
  const previousRules = JSON.stringify(defaultOpenCodeProtocolRules(previousMode))
  if (JSON.stringify(editOpenCodeGoProtocolRules.value) === previousRules) {
    editOpenCodeGoProtocolRules.value = cloneOpenCodeGoProtocolRules(defaultOpenCodeProtocolRules(mode))
  }
})
const cnProtocolDescKey = computed(
  () => cnProtocolOptions.value.find(o => o.value === editApiProtocol.value)?.labelKey ?? 'chatCompletions'
)
// 点击预设端点：回填 base url 与对应模式/协议。
function onCnPresetSelect(preset: { mode: CnAccountMode; protocol: CnApiProtocol; url: string }) {
  editAccountMode.value = preset.mode
  editApiProtocol.value = preset.protocol
  editBaseUrl.value = preset.url
}
// Bedrock credentials
const editBedrockAccessKeyId = ref('')
const editBedrockSecretAccessKey = ref('')
const editBedrockSessionToken = ref('')
const editBedrockRegion = ref('')
const editBedrockForceGlobal = ref(false)
const editBedrockApiKeyValue = ref('')
const editVertexProjectId = ref('')
const editVertexClientEmail = ref('')
const editVertexLocation = ref('us-central1')
const editVertexApiKey = ref('')
const isVertexAPIKeyMode = computed(() =>
  editingAccount.value?.platform === 'gemini' &&
  editingAccount.value?.type === 'service_account' &&
  (editingAccount.value?.credentials as Record<string, unknown>)?.auth_mode === 'apikey'
)
const isBedrockAPIKeyMode = computed(() =>
  editingAccount.value?.type === 'bedrock' &&
  (editingAccount.value?.credentials as Record<string, unknown>)?.auth_mode === 'apikey'
)
const modelMappings = ref<ModelMapping[]>([])
const openaiModelAliases = ref(false)
const releaseInitialModelSelection = ref(false)
const openAICompactModelMappings = ref<ModelMapping[]>([])
const modelRestrictionMode = ref<'whitelist' | 'mapping'>('whitelist')
const allowedModels = ref<string[]>([])
const DEFAULT_POOL_MODE_RETRY_COUNT = 3
const MAX_POOL_MODE_RETRY_COUNT = 10
const DEFAULT_POOL_MODE_RETRY_STATUS_CODES = [401, 403, 429]
const GROK_SKIP_FORBIDDEN_PAUSE_EXTRA_KEY = 'grok_skip_forbidden_pause'
const GROK_SKIP_SERVER_ERROR_PAUSE_EXTRA_KEY = 'grok_skip_server_error_pause'
const GROK_CLIENT_TOOL_CACHE_EXTRA_KEY = 'grok_client_tool_cache_enabled'
const poolModeEnabled = ref(false)
const poolErrorGuard = ref(readPoolErrorGuard())
const explicitCacheUpstreamEnabled = ref(false)
const explicitCacheUpstreamMaxTTL = ref<string | number>('')
const poolModeRetryCount = ref(DEFAULT_POOL_MODE_RETRY_COUNT)
const poolModeRetryStatusCodesInput = ref('')

function parsePoolModeRetryStatusCodes(input: string): number[] {
  if (!input || !input.trim()) return []
  const seen = new Set<number>()
  const out: number[] = []
  for (const token of input.split(/[,\s]+/)) {
    const trimmed = token.trim()
    if (!trimmed) continue
    const n = Number(trimmed)
    if (!Number.isFinite(n) || !Number.isInteger(n)) continue
    if (n < 100 || n > 599) continue
    if (seen.has(n)) continue
    seen.add(n)
    out.push(n)
  }
  return out.sort((a, b) => a - b)
}

function formatPoolModeRetryStatusCodes(value: unknown): string {
  if (!Array.isArray(value)) return ''
  const out: number[] = []
  const seen = new Set<number>()
  for (const v of value) {
    const n = typeof v === 'string' ? Number(v.trim()) : Number(v)
    if (!Number.isFinite(n) || !Number.isInteger(n)) continue
    if (n < 100 || n > 599) continue
    if (seen.has(n)) continue
    seen.add(n)
    out.push(n)
  }
  return out.sort((a, b) => a - b).join(', ')
}
const customErrorCodesEnabled = ref(false)
const selectedErrorCodes = ref<number[]>([])
const customErrorCodeInput = ref<number | null>(null)
const headerOverrideEnabled = ref(false)
const qwenSessionCache = ref(false)
const qwenStrictAffinity = ref(false)
const setQwenBaseUrl = (value: string) => {
  editBaseUrl.value = value
  editAdaptiveBaseUrls.value.chat_completions = value
}
const headerOverrideRows = ref<HeaderOverrideRow[]>([])

// 身份上报变量仅 api_key 账号可用：OAuth 订阅上游不能收到网关用户身份
const headerOverrideAllowVariables = computed(() => props.account?.type === 'apikey')
const headerOverrideCapable = computed(
  () => !!editingAccount.value && isHeaderOverrideCapable(editingAccount.value.platform, editingAccount.value.type)
)

// Grok OAuth 自定义上游地址（仅转发端点；OAuth 授权/令牌刷新不受影响）
const grokOAuthCustomBaseUrlEnabled = ref(false)
const grokOAuthBaseUrl = ref('')
const grokSkipForbiddenPause = ref(false)
const grokSkipServerErrorPause = ref(false)
const grokDiagnostics = ref<GrokModelDiagnostics | null>(null)
const diagnosticsLoading = ref(false)
const diagnosticsRefreshFailed = ref(false)
const grokDiagnosticsSyncing = ref(false)
let diagnosticsGeneration = 0
let grokDiagnosticsSyncVersion = 0
const GROK_API_KEY_DEFAULT_BASE_URL = 'https://api.x.ai/v1'

function normalizedGrokMapping(value: unknown): Record<string, string> {
  if (!value || typeof value !== 'object') return {}
  const mapping: Record<string, string> = {}
  for (const [key, raw] of Object.entries(value as Record<string, unknown>)) {
    if (typeof raw !== 'string') continue
    const from = key.trim()
    const to = raw.trim()
    if (!from || !to) continue
    mapping[from] = to
  }
  return mapping
}

function sameGrokMapping(left: Record<string, string>, right: Record<string, string>): boolean {
  const leftKeys = Object.keys(left).sort()
  const rightKeys = Object.keys(right).sort()
  return leftKeys.length === rightKeys.length
    && leftKeys.every((key, index) => key === rightKeys[index] && left[key] === right[key])
}

const grokDiagnosticsDirty = computed(() => {
  if (editingAccount.value?.platform !== 'grok') return false
  const credentials = (editingAccount.value.credentials as Record<string, unknown> | undefined) || {}
  if (!sameGrokMapping(normalizedGrokMapping(credentials.model_mapping), normalizedGrokMapping(buildModelRestrictionMapping()))) {
    return true
  }

  const savedBase = typeof credentials.base_url === 'string' ? credentials.base_url.trim() : ''
  if (editingAccount.value.type === 'oauth') {
    const savedCustom = isCustomGrokBaseUrl(savedBase)
    if (grokOAuthCustomBaseUrlEnabled.value !== savedCustom) return true
    return grokOAuthCustomBaseUrlEnabled.value && grokOAuthBaseUrl.value.trim() !== savedBase
  }
  if (editingAccount.value.type === 'apikey') {
    const savedEffective = savedBase || GROK_API_KEY_DEFAULT_BASE_URL
    const current = editBaseUrl.value.trim() || GROK_API_KEY_DEFAULT_BASE_URL
    return current !== savedEffective
  }
  return false
})

const resetGrokDiagnostics = () => {
  diagnosticsGeneration += 1
  grokDiagnosticsSyncVersion += 1
  grokDiagnostics.value = null
  diagnosticsLoading.value = false
  diagnosticsRefreshFailed.value = false
  grokDiagnosticsSyncing.value = false
}

const refreshGrokDiagnostics = async () => {
  const id = editingAccount.value?.id
  if (platformChanged.value || !props.show || editingAccount.value?.platform !== 'grok' || !id) return
  const generation = ++diagnosticsGeneration
  diagnosticsLoading.value = true
  diagnosticsRefreshFailed.value = false
  try {
    const fresh = await adminAPI.accounts.getById(id)
    if (generation !== diagnosticsGeneration || !props.show || editingAccount.value?.id !== id) return
    grokDiagnostics.value = fresh.grok_model_diagnostics ?? null
  } catch {
    if (generation === diagnosticsGeneration) diagnosticsRefreshFailed.value = true
  } finally {
    if (generation === diagnosticsGeneration) diagnosticsLoading.value = false
  }
}

const syncGrokDiagnostics = async () => {
  const id = editingAccount.value?.id
  if (platformChanged.value || !props.show || editingAccount.value?.platform !== 'grok' || !id || grokDiagnosticsSyncing.value) return
  const syncVersion = grokDiagnosticsSyncVersion
  grokDiagnosticsSyncing.value = true
  try {
    const result = await adminAPI.accounts.syncUpstreamModels(id)
    if (syncVersion !== grokDiagnosticsSyncVersion || !props.show || editingAccount.value?.id !== id) return
    const warnings = result.warnings ?? []
    if (result.discovery_source === 'configured_fallback') {
      appStore.showWarning(t('admin.accounts.grokModelDiagnostics.configuredFallback'))
    }
    const hasIncompleteMetadata = warnings.some((warning) => warning.code === 'upstream_model_metadata_incomplete')
    const hasPartialMetadata = warnings.some((warning) => warning.code === 'upstream_model_metadata_partial')
    if (hasIncompleteMetadata) {
      appStore.showWarning(t('admin.accounts.syncUpstreamModelsMetadataIncomplete'))
    } else if (hasPartialMetadata) {
      appStore.showWarning(t('admin.accounts.syncUpstreamModelsMetadataPartial'))
    }
  } catch (error) {
    if (syncVersion !== grokDiagnosticsSyncVersion || !props.show || editingAccount.value?.id !== id) return
    const message = extractApiErrorMessage(error, t('admin.accounts.syncUpstreamModelsFailed'))
    appStore.showError(t('admin.accounts.syncUpstreamModelsError', { message }))
  } finally {
    if (syncVersion === grokDiagnosticsSyncVersion && props.show && editingAccount.value?.id === id) {
      grokDiagnosticsSyncing.value = false
      await refreshGrokDiagnostics()
    }
  }
}

const grokApiKeyWhitelistRef = ref<InstanceType<typeof ModelWhitelistSelector> | null>(null)
const grokOAuthWhitelistRef = ref<InstanceType<typeof ModelWhitelistSelector> | null>(null)
const activeGrokWhitelist = computed(() => editingAccount.value?.type === 'oauth'
  ? grokOAuthWhitelistRef.value : grokApiKeyWhitelistRef.value)
const isGrokCatalogSyncing = computed(() => grokDiagnosticsSyncing.value
  || Boolean(activeGrokWhitelist.value?.isSyncingUpstream))
const requestGrokCatalogSync = async () => {
  if (platformChanged.value || !props.show || editingAccount.value?.platform !== 'grok' || !editingAccount.value.id
      || diagnosticsLoading.value || isGrokCatalogSyncing.value) return
  const mode = modelRestrictionMode.value
  const selector = activeGrokWhitelist.value
  if (mode === 'whitelist') {
    if (!selector) return
    await selector.syncUpstreamModels()
    return
  }
  await syncGrokDiagnostics()
}

watch(
  [() => props.show, () => editingAccount.value?.id, () => editingAccount.value?.platform],
  ([show, id, platform], previous) => {
    const wasShow = previous?.[0]
    const previousId = previous?.[1]
    if (props.supplier || platformChanged.value || !show || platform !== 'grok' || !id) {
      resetGrokDiagnostics()
      return
    }
    if (!wasShow || id !== previousId) {
      resetGrokDiagnostics()
      void refreshGrokDiagnostics()
    }
  },
  { immediate: true }
)

onBeforeUnmount(() => {
  resetGrokDiagnostics()
})

// Grok Free OAuth accounts use client-tool prompt caching by default. Keep an
// explicit false in the account extra as the opt-out signal.
const grokClientToolCacheEnabled = ref(true)
const isGrokOAuthAccount = computed(
  () => editingAccount.value?.platform === 'grok' && editingAccount.value?.type === 'oauth'
)
const grokMediaEligibilityMode = ref<GrokMediaEligibilityMode>('auto')
const grokMediaEligibilityInitialMode = ref<GrokMediaEligibilityMode>('auto')
const grokMediaEligibilityState = ref<GrokMediaEligibilityState | null>(null)
const grokMediaEligibilityLoading = ref(false)
const grokMediaEligibilityError = ref('')
let grokMediaEligibilityRequestVersion = 0

const modeFromGrokMediaExtra = (extra: Record<string, unknown> | undefined): GrokMediaEligibilityMode => {
  if (extra?.grok_media_eligible === true) return 'enabled'
  if (extra?.grok_media_eligible === false) return 'disabled'
  return 'auto'
}

const loadGrokMediaEligibility = async (accountID: number): Promise<GrokMediaEligibilityState | null> => {
  if (!isGrokOAuthAccount.value || typeof adminAPI.accounts.getGrokMediaEligibility !== 'function') {
    return null
  }
  const requestVersion = ++grokMediaEligibilityRequestVersion
  grokMediaEligibilityLoading.value = true
  grokMediaEligibilityError.value = ''
  try {
    const state = await adminAPI.accounts.getGrokMediaEligibility(accountID)
    if (requestVersion !== grokMediaEligibilityRequestVersion) return null
    grokMediaEligibilityState.value = state
    grokMediaEligibilityMode.value = state.mode
    grokMediaEligibilityInitialMode.value = state.mode
    return state
  } catch (error: any) {
    if (requestVersion !== grokMediaEligibilityRequestVersion) return null
    grokMediaEligibilityError.value = error?.message || t('admin.accounts.grokMediaEligibility.loadFailed')
    return null
  } finally {
    if (requestVersion === grokMediaEligibilityRequestVersion) {
      grokMediaEligibilityLoading.value = false
    }
  }
}

const interceptWarmupRequests = ref(false)
const autoPauseOnExpired = ref(false)
const autoPause5hThreshold = ref<number | null>(null)
const autoPause7dThreshold = ref<number | null>(null)
const autoPause5hDisabled = ref(false)
const autoPause7dDisabled = ref(false)
const autoResetCreditEnabled = ref(false)
const autoResetCredit5hSelected = ref(true)
const autoResetCredit7dSelected = ref(true)
const autoResetCredit5hThreshold = ref(100)
const autoResetCredit7dThreshold = ref(100)
const isValidAutoResetThreshold = (value: number) => Number.isFinite(value) && (value === 0 || (value >= 0.1 && value <= 100))
const upstreamGroupSyncEnabled = ref(false)
function setUpstreamGroupSync(enabled: boolean) {
  upstreamGroupSyncEnabled.value = enabled
  if (enabled) upstreamBillingAutoProbeEnabled.value = true
}
const upstreamBillingAutoProbeEnabled = ref(false)
const upstreamBillingRateSyncEnabled = ref(false)
const isNewAPIUpstream = computed(() => editingAccount.value?.extra?.upstream_billing_provider === 'new_api')
const mixedScheduling = ref(false) // For antigravity accounts: enable mixed scheduling
// 上游ID：直接上游声明请求标识的响应头名，留空不记录。
const upstreamRoutes = ref<UpstreamRouteRow[]>([])
const upstreamRequestIdHeader = ref('')
const readUpstreamRequestIdHeader = (extra: unknown): string => {
  const value = (extra as Record<string, unknown> | undefined)?.upstream_request_id_header
  return typeof value === 'string' ? value : ''
}
const allowOverages = ref(false) // For antigravity accounts: enable AI Credits overages
const antigravityProjectId = ref('')
const antigravityModelRestrictionMode = ref<'whitelist' | 'mapping'>('whitelist')
const antigravityWhitelistModels = ref<string[]>([])
const antigravityModelMappings = ref<ModelMapping[]>([])
const isSyncingAntigravityUpstream = ref(false)
let antigravityUpstreamSyncVersion = 0
const tempUnschedEnabled = ref(false)
const accountSchedulingThresholdOverrideEnabled = ref(false)
const accountSchedulingThresholdOverrideValue = ref(100)
const ACCOUNT_SCHEDULING_THRESHOLD_CREDENTIAL_KEY = 'account_scheduling_threshold'
const supportsAccountSchedulingThresholdOverride = computed(
  () => supportsAccountSchedulingThresholdOverridePlatform(editingAccount.value?.platform) && !isOllamaCreditsAccount.value
)
const tempUnschedRules = ref<TempUnschedRuleForm[]>([])
const getModelMappingKey = createStableObjectKeyResolver<ModelMapping>('edit-model-mapping')
const getOpenAICompactModelMappingKey = createStableObjectKeyResolver<ModelMapping>('edit-openai-compact-model-mapping')
const getAntigravityModelMappingKey = createStableObjectKeyResolver<ModelMapping>('edit-antigravity-model-mapping')
const getTempUnschedRuleKey = createStableObjectKeyResolver<TempUnschedRuleForm>('edit-temp-unsched-rule')

const showMixedChannelWarning = ref(false)
const mixedChannelWarningDetails = ref<{ groupName: string; currentPlatform: string; otherPlatform: string } | null>(
  null
)
const mixedChannelWarningRawMessage = ref('')
const mixedChannelWarningAction = ref<(() => Promise<void>) | null>(null)
const antigravityMixedChannelConfirmed = ref(false)

// Quota control state (Anthropic OAuth/SetupToken only)
const windowCostEnabled = ref(false)
const windowCostLimit = ref<number | null>(null)
const windowCostStickyReserve = ref<number | null>(null)
const sessionLimitEnabled = ref(false)
const maxSessions = ref<number | null>(null)
const sessionIdleTimeout = ref<number | null>(null)
const rpmLimitEnabled = ref(false)
const baseRpm = ref<number | null>(null)
const rpmStrategy = ref<'tiered' | 'sticky_exempt'>('tiered')
const rpmStickyBuffer = ref<number | null>(null)
const userMsgQueueMode = ref('')
const umqModeOptions = computed(() => [
  { value: '', label: t('admin.accounts.quotaControl.rpmLimit.umqModeOff') },
  { value: 'throttle', label: t('admin.accounts.quotaControl.rpmLimit.umqModeThrottle') },
  { value: 'serialize', label: t('admin.accounts.quotaControl.rpmLimit.umqModeSerialize') },
])
const tlsFingerprintEnabled = ref(false)
const tlsFingerprintProfileId = ref<number | null>(null)
const tlsFingerprintProfiles = ref<{ id: number; name: string }[]>([])
const sessionIdMaskingEnabled = ref(false)
const cacheTTLOverrideEnabled = ref(false)
const cacheTTLOverrideTarget = ref<string>('5m')
const customBaseUrlEnabled = ref(false)
const customBaseUrl = ref('')

// OpenAI 自动透传开关（OAuth/API Key）
const excelBPSEnabled = ref(false)
const excelBPSMode = ref<ExcelBPSMode>('initial')
const excelBPSAllModels = ref(false)
const excelBPSModels = ref<string[]>([...DEFAULT_EXCEL_BPS_MODELS])
const excelBPSMihomo = ref(false)
const excelBPSProxySource = ref<'mihomo' | 'ip_pool'>('mihomo')
const openaiProxyMode = ref<'single' | 'request'>('single')
const openaiProxyIds = ref<number[]>([])
const excelBPSCacheCreationAsInput = ref(false)
const excelBPSAutoDisableOn403 = ref(false)
const excelBPSAutoRecoverOn403 = ref(false)
const excelBPSRecoveryIntervalMinutes = ref<number | string>(DEFAULT_BPS_RECOVERY_INTERVAL_MINUTES)
const excelBPS403RecoveryPending = computed(() => editingAccount.value?.extra?.openai_excel_bps !== true && typeof editingAccount.value?.extra?.openai_excel_bps_403_disabled_at === 'string')
const excelBPSOmitUnsupportedTools = ref(false)
const excelBPSIgnoreEncryptedContent = ref(false)
const excelBPSWebSearch = ref(false)
const excelBPSWebSearchAuto = ref(false)
const excelBPSAutoMoveOn403 = ref(false)
const excelBPS403TargetGroupID = ref<number | string>('')
const bpsDefaults = useExcelBPSDefaults({
  enabled: excelBPSEnabled,
  mode: excelBPSMode,
  available: () => !props.supplier && !authStore.isObserver,
  context: () => JSON.stringify([props.show, editingAccount.value?.id, authStore.user?.id, authStore.isObserver]),
  fields: {
    all_models: excelBPSAllModels, models: excelBPSModels,
    omit_unsupported_tools: excelBPSOmitUnsupportedTools,
    ignore_encrypted_content: excelBPSIgnoreEncryptedContent,
    web_search: excelBPSWebSearch, web_search_auto: excelBPSWebSearchAuto,
    auto_disable_on_403: excelBPSAutoDisableOn403, auto_recover_on_403: excelBPSAutoRecoverOn403,
    recovery_interval_minutes: excelBPSRecoveryIntervalMinutes,
    auto_move_on_403: excelBPSAutoMoveOn403, target_group_id: excelBPS403TargetGroupID,
    session_proxy: excelBPSMihomo, proxy_source: excelBPSProxySource,
    cache_creation_as_input: excelBPSCacheCreationAsInput
  }
})

const excelBPS403GroupOptions = computed(() => [
  { value: '', label: t('admin.accounts.openai.excelBPS403SelectTarget') },
  { value: 0, label: t('admin.accounts.openai.excelBPS403LeaveAllGroups') },
  ...props.groups
    .filter(group => group.platform === 'openai' || (!authStore.isSimpleMode && group.platform === 'composite'))
    .map(group => ({ value: group.id, label: group.name }))
])
const copilotSDKEnabled = ref(false)
const openAIRequestTimezone = ref('Asia/Singapore')
const extraImageModels = ref('')
const extraImageModelPrefixes = ref('')
const openaiPassthroughEnabled = ref(false)
const openaiPassthroughModelFilterEnabled = ref(false)
// OpenAI Codex namespace 工具摊平兼容开关（仅 OAuth），缺省关闭即原样保留
const openaiFlattenNamespacesEnabled = ref(false)
const openAILongContextBillingEnabled = ref(false)
const openAIResponseTierBillingEnabled = ref(false)
const openAIIgnoreDefaultServiceTierDowngradeEnabled = ref(false)
watch(editBaseUrl, () => {
  openAIIgnoreDefaultServiceTierDowngradeEnabled.value = false
}, { flush: 'sync' })
const ignoreDefaultTierDowngrade = computed<boolean>(() =>
  isCustomOpenAIBaseUrl(editBaseUrl.value) && openAIIgnoreDefaultServiceTierDowngradeEnabled.value
)
// OpenAI 订阅档位（Plus / Pro 20x / Pro 5x / Business Standard / Business Premium / Free）手动覆盖值,
// 存于 credentials.plan_type;'' 表示清空/自动识别
const editPlanType = ref<string>('')
const openAICompactMode = ref<OpenAICompactMode>('auto')
const openAIAzureHeaders = ref(false)
const openAIResponsesMode = ref<OpenAIResponsesMode>('auto')
// Images 非流式响应缺 b64_json 时由网关下载 url 回填（仅 OpenAI API Key）。
const openAIImagesUrlToB64JsonEnabled = ref(false)
const openAIEndpointCapabilities = ref<OpenAIEndpointCapability[]>(['chat_completions', 'embeddings'])
const openaiOAuthResponsesWebSocketV2Mode = ref<OpenAIWSMode>(OPENAI_WS_MODE_OFF)
const openaiOAuthWSSSEAcceleration = ref(false)
const openaiAPIKeyResponsesWebSocketV2Mode = ref<OpenAIWSMode>(OPENAI_WS_MODE_OFF)
const codexCLIOnlyEnabled = ref(false)
const codexCLIOnlyAppServerEnabled = ref(false)
const codexRequestCompressionEnabled = ref(false)
const videoMode = ref<VideoReadMode>('inherit')
const videoAudio = ref<VideoAudioMode>('frames')
const showVideoSettings = computed(() => !!editingAccount.value && (
  (editingAccount.value.platform === 'openai' && editingAccount.value.type === 'apikey' && editingAccount.value.parent_account_id == null) ||
  (isVideoOAuthIdentity(editingAccount.value) && !openaiPassthroughEnabled.value && !siwcEnabled.value && !prismBrowserEnabled.value && !excelBPSEnabled.value)
))

type CodexFingerprintMode = 'off' | 'device' | 'session' | 'full'
const codexFingerprintMode = ref<CodexFingerprintMode>('off')
type CodexImageToolMode = 'inherit' | 'enabled' | 'disabled' | 'block'
const codexImageToolMode = ref<CodexImageToolMode>('inherit')
type AnthropicAPIKeyAuthScheme = 'x_api_key' | 'authorization_bearer'
const anthropicPassthroughEnabled = ref(false)
const anthropicStripClaudeCodeIdentityEnabled = ref(false)
const cacheTtlBillingFromRequestEnabled = ref(false)
const anthropicMimicClaudeCodeEnabled = ref(false)
const anthropicMimicClaudeCodeDeductTokens = ref(false)
// 「模拟 Claude Code」与「抹除 Claude Code 身份」互斥：打开一个就关掉另一个
watch(anthropicMimicClaudeCodeEnabled, (enabled) => {
  if (enabled) {
    anthropicStripClaudeCodeIdentityEnabled.value = false
  } else {
    anthropicMimicClaudeCodeDeductTokens.value = false
  }
})
watch(anthropicStripClaudeCodeIdentityEnabled, (enabled) => {
  if (enabled) {
    anthropicMimicClaudeCodeEnabled.value = false
  }
})
const anthropicAPIKeyAuthScheme = ref<AnthropicAPIKeyAuthScheme>('x_api_key')
const webSearchEmulationMode = ref('default')
const webSearchGlobalEnabled = ref(false)
const {
  globalEnabled: quotaNotifyGlobalEnabled,
  state: quotaNotifyState,
  loadGlobalState: loadQuotaNotifyGlobal,
  loadFromExtra: loadQuotaNotifyFromExtra,
  writeToExtra: writeQuotaNotifyToExtra,
  reset: resetQuotaNotify,
} = useQuotaNotifyState()

// Load global feature states once
if (!props.supplier) adminAPI.accounts.getManagementCapabilities().then(cfg => {
  webSearchGlobalEnabled.value = cfg?.web_search_enabled === true
}).catch(() => { webSearchGlobalEnabled.value = false })

if (!props.supplier) loadQuotaNotifyGlobal()
const editQuotaLimit = ref<number | null>(null)
const editQuotaDailyLimit = ref<number | null>(null)
const editQuotaWeeklyLimit = ref<number | null>(null)
const editDailyResetMode = ref<'rolling' | 'fixed' | null>(null)
const editDailyResetHour = ref<number | null>(null)
const editWeeklyResetMode = ref<'rolling' | 'fixed' | null>(null)
const editWeeklyResetDay = ref<number | null>(null)
const editWeeklyResetHour = ref<number | null>(null)
const editResetTimezone = ref<string | null>(null)
const codexFingerprintModeOptions = computed(() => [
  { value: 'off' as CodexFingerprintMode, label: t('admin.accounts.openai.codexFingerprintOff') },
  { value: 'device' as CodexFingerprintMode, label: t('admin.accounts.openai.codexFingerprintDevice') },
  { value: 'session' as CodexFingerprintMode, label: t('admin.accounts.openai.codexFingerprintSession') },
  { value: 'full' as CodexFingerprintMode, label: t('admin.accounts.openai.codexFingerprintFull') },
])

const openAIWSModeOptions = computed(() => [
  { value: OPENAI_WS_MODE_OFF, label: t('admin.accounts.openai.wsModeOff') },
  { value: OPENAI_WS_MODE_CTX_POOL, label: t('admin.accounts.openai.wsModeCtxPool') },
  { value: OPENAI_WS_MODE_PASSTHROUGH, label: t('admin.accounts.openai.wsModePassthrough') },
  { value: OPENAI_WS_MODE_HTTP_BRIDGE, label: t('admin.accounts.openai.wsModeHttpBridge') }
])
const openaiResponsesWebSocketV2Mode = computed({
  get: () => {
    if (editingAccount.value?.type === 'apikey') {
      return openaiAPIKeyResponsesWebSocketV2Mode.value
    }
    return openaiOAuthResponsesWebSocketV2Mode.value
  },
  set: (mode: OpenAIWSMode) => {
    if (editingAccount.value?.type === 'apikey') {
      openaiAPIKeyResponsesWebSocketV2Mode.value = mode
      return
    }
    openaiOAuthResponsesWebSocketV2Mode.value = mode
  }
})
const openAIWSModeHintKey = computed(() =>
  resolveOpenAIWSModeHintKey(openaiResponsesWebSocketV2Mode.value)
)
const codexImageToolOptions = computed<Array<{
  value: CodexImageToolMode
  label: string
  description: string
  selectedCardClass: string
  selectedDotClass: string
}>>(() => [
  {
    value: 'inherit',
    label: t('admin.accounts.openai.codexImageToolInherit'),
    description: t('admin.accounts.openai.codexImageToolInheritDesc'),
    selectedCardClass: 'border-sky-300 bg-sky-50 text-sky-900 shadow-sm ring-1 ring-sky-200 dark:border-sky-700 dark:bg-sky-900/25 dark:text-sky-100 dark:ring-sky-800',
    selectedDotClass: 'border-sky-500 bg-sky-500 text-white'
  },
  {
    value: 'enabled',
    label: t('admin.accounts.openai.codexImageToolEnabled'),
    description: t('admin.accounts.openai.codexImageToolEnabledDesc'),
    selectedCardClass: 'border-emerald-300 bg-emerald-50 text-emerald-900 shadow-sm ring-1 ring-emerald-200 dark:border-emerald-700 dark:bg-emerald-900/25 dark:text-emerald-100 dark:ring-emerald-800',
    selectedDotClass: 'border-emerald-500 bg-emerald-500 text-white'
  },
  {
    value: 'disabled',
    label: t('admin.accounts.openai.codexImageToolDisabled'),
    description: t('admin.accounts.openai.codexImageToolDisabledDesc'),
    selectedCardClass: 'border-amber-300 bg-amber-50 text-amber-900 shadow-sm ring-1 ring-amber-200 dark:border-amber-700 dark:bg-amber-900/25 dark:text-amber-100 dark:ring-amber-800',
    selectedDotClass: 'border-amber-500 bg-amber-500 text-white'
  },
  {
    value: 'block',
    label: t('admin.accounts.openai.codexImageToolBlock'),
    description: t('admin.accounts.openai.codexImageToolBlockDesc'),
    selectedCardClass: 'border-rose-300 bg-rose-50 text-rose-900 shadow-sm ring-1 ring-rose-200 dark:border-rose-700 dark:bg-rose-900/25 dark:text-rose-100 dark:ring-rose-800',
    selectedDotClass: 'border-rose-500 bg-rose-500 text-white'
  }
])
const codexImageToolBadgeLabel = computed(() => {
  switch (codexImageToolMode.value) {
    case 'enabled':
      return t('admin.accounts.openai.codexImageToolBadgeEnabled')
    case 'disabled':
      return t('admin.accounts.openai.codexImageToolBadgeDisabled')
    case 'block':
      return t('admin.accounts.openai.codexImageToolBadgeBlock')
    default:
      return t('admin.accounts.openai.codexImageToolBadgeInherit')
  }
})
const codexImageToolBadgeClass = computed(() => {
  switch (codexImageToolMode.value) {
    case 'enabled':
      return 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300'
    case 'disabled':
      return 'bg-amber-100 text-amber-700 dark:bg-amber-900/40 dark:text-amber-300'
    case 'block':
      return 'bg-rose-100 text-rose-700 dark:bg-rose-900/40 dark:text-rose-300'
    default:
      return 'bg-slate-100 text-slate-600 dark:bg-dark-600 dark:text-slate-300'
  }
})
const openAICompactModeOptions = computed(() => [
  { value: 'auto', label: t('admin.accounts.openai.compactModeAuto') },
  { value: 'force_on', label: t('admin.accounts.openai.compactModeForceOn') },
  { value: 'force_off', label: t('admin.accounts.openai.compactModeForceOff') }
])
// OpenAI 订阅档位手动覆盖选项(清空 + Plus/Pro/Free;别名/自定义值友好显示且保留 canonical)
const planTypeOptions = computed(() =>
  buildPlanTypeOptions(editPlanType.value, t('admin.accounts.openai.planTypeClear'))
)
const openAIResponsesModeOptions = computed(() => [
  { value: 'auto', label: t('admin.accounts.openai.responsesModeAuto') },
  { value: 'follow_inbound', label: t('admin.accounts.openai.responsesModeFollowInbound') },
  { value: 'force_responses', label: t('admin.accounts.openai.responsesModeForceResponses') },
  { value: 'force_chat_completions', label: t('admin.accounts.openai.responsesModeForceChatCompletions') }
])
const openAITextEndpointCapabilityLabel = computed(() => {
  if (openAIResponsesMode.value === 'follow_inbound') {
    return t('admin.accounts.openai.responsesModeFollowInbound')
  }
  if (openAIResponsesMode.value === 'force_responses') {
    return t('admin.accounts.openai.capabilityResponses')
  }
  if (openAIResponsesMode.value === 'force_chat_completions') {
    return t('admin.accounts.openai.capabilityChatCompletions')
  }
  const extra = editingAccount.value?.extra as Record<string, unknown> | undefined
  if (extra?.openai_responses_supported === true) {
    return t('admin.accounts.openai.capabilityResponsesAuto')
  }
  if (extra?.openai_responses_supported === false) {
    return t('admin.accounts.openai.capabilityChatCompletionsAuto')
  }
  return t('admin.accounts.openai.capabilityTextAuto')
})
const customApis = useCustomApiOptions(computed(() => !props.supplier && props.show && editingAccount.value?.platform === 'openai' && editingAccount.value?.type === 'apikey'))
const openAIEndpointCapabilityOptions = computed<{ value: OpenAIEndpointCapability; label: string }[]>(() => [
  { value: 'chat_completions', label: openAITextEndpointCapabilityLabel.value },
  { value: 'embeddings', label: t('admin.accounts.openai.capabilityEmbeddings') },
  { value: 'seedance', label: 'Seedance (Ark)' },
  { value: 'videos', label: 'OpenAI Videos' },
  ...customApis.withChosen(openAIEndpointCapabilities.value)
])
const openAITextGenerationCapabilityEnabled = computed(() =>
  openAIEndpointCapabilities.value.includes('chat_completions')
)

const readOpenAIEndpointCapabilities = (credentials?: Record<string, unknown>) => readCapabilities(credentials?.openai_capabilities)

const toggleOpenAIEndpointCapability = (capability: OpenAIEndpointCapability, event?: Event) => {
  if (openAIEndpointCapabilities.value.includes(capability)) {
    if (openAIEndpointCapabilities.value.length <= 1) {
      const input = event?.target as HTMLInputElement | null
      if (input) input.checked = true
      return
    }
    openAIEndpointCapabilities.value = openAIEndpointCapabilities.value.filter(
      (value) => value !== capability
    )
    if (!openAITextGenerationCapabilityEnabled.value) {
      openAIResponsesMode.value = 'auto'
    }
    return
  }
  openAIEndpointCapabilities.value = normalizeCapabilities([
    ...openAIEndpointCapabilities.value,
    capability
  ])
}

const applyOpenAIEndpointCapabilities = (credentials: Record<string, unknown>) => {
  const capabilities = normalizeCapabilities(openAIEndpointCapabilities.value)
  if (capabilities.length === 2 && capabilities.includes('chat_completions') && capabilities.includes('embeddings')) {
    delete credentials.openai_capabilities
    return
  }
  credentials.openai_capabilities = capabilities
}
const normalizeOpenAIResponsesMode = (mode: unknown): OpenAIResponsesMode => {
  if (mode === 'force_responses' || mode === 'force_chat_completions' || mode === 'follow_inbound') {
    return mode
  }
  return 'auto'
}
const isOpenAIModelRestrictionDisabled = computed(() =>
  editingAccount.value?.platform === 'openai' && ((openaiPassthroughEnabled.value && !openaiPassthroughModelFilterEnabled.value) || copilotSDKEnabled.value)
)
const openAIResponsesStatusKey = computed(() => {
  if (openAIResponsesMode.value === 'follow_inbound') {
    return 'admin.accounts.openai.responsesFollowInboundHint'
  }
  if (openAIResponsesMode.value === 'force_responses') {
    return 'admin.accounts.openai.responsesStatusForcedResponses'
  }
  if (openAIResponsesMode.value === 'force_chat_completions') {
    return 'admin.accounts.openai.responsesStatusForcedChatCompletions'
  }
  const extra = editingAccount.value?.extra as Record<string, unknown> | undefined
  if (extra?.openai_responses_supported === true) {
    return 'admin.accounts.openai.responsesStatusAutoSupported'
  }
  if (extra?.openai_responses_supported === false) {
    return 'admin.accounts.openai.responsesStatusAutoUnsupported'
  }
  return 'admin.accounts.openai.responsesStatusAutoUnknown'
})
const openAICompactStatusKey = computed(() => {
  const extra = editingAccount.value?.extra as Record<string, unknown> | undefined
  if (!editingAccount.value || editingAccount.value.platform !== 'openai') return ''
  const mode = typeof extra?.openai_compact_mode === 'string' ? extra.openai_compact_mode : 'auto'
  if (mode === 'force_on') return 'admin.accounts.openai.compactSupported'
  if (mode === 'force_off') return 'admin.accounts.openai.compactUnsupported'
  if (typeof extra?.openai_compact_supported === 'boolean') {
    return extra.openai_compact_supported
      ? 'admin.accounts.openai.compactSupported'
      : 'admin.accounts.openai.compactUnsupported'
  }
  return 'admin.accounts.openai.compactAuto'
})

// Computed: current preset mappings based on platform
const presetMappings = computed(() => getPresetMappingsByPlatform(editingAccount.value?.platform || 'anthropic'))
const tempUnschedScopeOptions = computed<Array<{ value: TempUnschedulableScope; label: string; description: string }>>(() => [
  {
    value: 'model',
    label: t('admin.accounts.tempUnschedulable.scopeModel'),
    description: t('admin.accounts.tempUnschedulable.scopeModelDesc')
  },
  {
    value: 'account',
    label: t('admin.accounts.tempUnschedulable.scopeAccount'),
    description: t('admin.accounts.tempUnschedulable.scopeAccountDesc')
  }
])
const tempUnschedStreamTimingOptions = computed<Array<{ value: TempUnschedulableStreamTiming; label: string; description: string }>>(() => [
  {
    value: 'before_stream',
    label: t('admin.accounts.tempUnschedulable.streamTimingBefore'),
    description: t('admin.accounts.tempUnschedulable.streamTimingBeforeDesc')
  },
  {
    value: 'after_stream',
    label: t('admin.accounts.tempUnschedulable.streamTimingAfter'),
    description: t('admin.accounts.tempUnschedulable.streamTimingAfterDesc')
  }
])

const tempUnschedPresets = computed(() => [
  {
    label: t('admin.accounts.tempUnschedulable.presets.overloadLabel'),
    rule: {
      error_code: 529,
      keywords: 'overloaded, too many',
      duration_minutes: 60,
      description: t('admin.accounts.tempUnschedulable.presets.overloadDesc'),
      scope: 'model' as const,
      stream_timing: 'after_stream' as const,
      trigger_count: 1,
      trigger_window_minutes: 5
    }
  },
  {
    label: t('admin.accounts.tempUnschedulable.presets.rateLimitLabel'),
    rule: {
      error_code: 429,
      keywords: 'rate limit, too many requests',
      duration_minutes: 10,
      description: t('admin.accounts.tempUnschedulable.presets.rateLimitDesc'),
      scope: 'model' as const,
      stream_timing: 'after_stream' as const,
      trigger_count: 1,
      trigger_window_minutes: 5
    }
  },
  {
    label: t('admin.accounts.tempUnschedulable.presets.unavailableLabel'),
    rule: {
      error_code: 503,
      keywords: 'unavailable, maintenance',
      duration_minutes: 30,
      description: t('admin.accounts.tempUnschedulable.presets.unavailableDesc'),
      scope: 'model' as const,
      stream_timing: 'after_stream' as const,
      trigger_count: 1,
      trigger_window_minutes: 5
    }
  }
])

// Computed: default base URL based on platform
const defaultBaseUrl = computed(() => {
  if (editingAccount.value?.platform === 'openai') return 'https://api.openai.com'
  if (editingAccount.value?.platform === 'gemini') return 'https://generativelanguage.googleapis.com'
  if (editingAccount.value?.platform === 'grok') return 'https://api.x.ai/v1'
  if (editingAccount.value?.platform === 'typesafe') return 'https://api.typesafe.ai'
  // CN 供应商：按当前模式/协议回落到官方预设（清空输入框提交时使用），
  // 不能落到 anthropic 默认值（会被当 CC base 拼出错误端点）。
  if (editingAccount.value && isMultiProtocolApiKeyPlatform(editingAccount.value.platform)) {
    return defaultCNBaseUrl(editingAccount.value.platform, currentOpenCodeOrCNMode(), editApiProtocol.value)
  }
  return 'https://api.anthropic.com'
})

const mixedChannelWarningMessageText = computed(() => {
  if (mixedChannelWarningDetails.value) {
    return t('admin.accounts.mixedChannelWarning', mixedChannelWarningDetails.value)
  }
  return mixedChannelWarningRawMessage.value
})

const probePenaltyEnabled = ref(false)
const probePenaltyMinimum = ref(0.001)
const purchaseTiers = ['1K', '2K', '4K'] as const
function readImagePrices(extra: Record<string, unknown> | undefined | null) {
  const prices = extra?.image_purchase_prices as Record<string, number> | undefined
  return Object.fromEntries(purchaseTiers.map(tier => [tier, prices?.[tier] ?? '']))
}
const imagePurchasePrices = ref(readImagePrices(undefined))
const costMultiplier = ref(DEFAULT_ACCOUNT_COST_MULTIPLIER)
const costMultiplierAutoSync = ref(true)
const modelWhitelistAutoSync = ref(true)

function resolveConcurrency(value: NumericInputValue): number {
  return Math.trunc(resolveNonNegativeNumberInput(value, 0))
}

const form = reactive({
  name: '',
  notes: '',
  proxy_id: null as number | null,
  concurrency: 1 as NumericInputValue,
  load_factor: null as NumericInputValue,
  priority: 1 as NumericInputValue,
  rate_multiplier: 1 as NumericInputValue,
  group_rate_multiplier: 1,
  status: 'active' as 'active' | 'inactive' | 'error',
  stream_only: false,
  group_ids: [] as number[],
  expires_at: null as number | null
})

const handleUpstreamBillingRateSyncChange = (enabled: boolean) => {
  upstreamBillingRateSyncEnabled.value = enabled
  if (enabled) {
    upstreamBillingAutoProbeEnabled.value = true
  }
}

const billingBaseUrl = computed(() => (
  isCNApiKeyAccount.value && editApiProtocol.value === 'adaptive'
    ? editAdaptiveBaseUrls.value.chat_completions
    : editBaseUrl.value
).trim())
const savedBillingBaseUrl = ref('')
const upstreamGroupSource = computed(() => {
  const account = editingAccount.value
  if (!account) return null
  const apiKey = editApiKey.value.trim()
  if (apiKey && billingBaseUrl.value) {
    return { platform: account.platform, base_url: billingBaseUrl.value, api_key: apiKey, proxy_id: form.proxy_id }
  }
  if (!platformChanged.value && billingBaseUrl.value === savedBillingBaseUrl.value && form.proxy_id === account.proxy_id && !apiKey) {
    return { account_id: account.id }
  }
  return null
})

const handleUpstreamBillingAutoProbeChange = (enabled: boolean) => {
  upstreamBillingAutoProbeEnabled.value = enabled
  if (!enabled) {
    upstreamBillingRateSyncEnabled.value = false
    upstreamGroupSyncEnabled.value = false
  }
}

const statusOptions = computed(() => {
  const options = [
    { value: 'active', label: t('common.active') },
    { value: 'inactive', label: t('common.inactive') }
  ]
  if (form.status === 'error') {
    options.push({ value: 'error', label: t('admin.accounts.status.error') })
  }
  return options
})

const expiresAtInput = computed({
  get: () => formatDateTimeLocal(form.expires_at),
  set: (value: string) => {
    form.expires_at = parseDateTimeLocal(value)
  }
})

// Watchers
const normalizePoolModeRetryCount = (value: number) => {
  if (!Number.isFinite(value)) {
    return DEFAULT_POOL_MODE_RETRY_COUNT
  }
  const normalized = Math.trunc(value)
  if (normalized < 0) {
    return 0
  }
  if (normalized > MAX_POOL_MODE_RETRY_COUNT) {
    return MAX_POOL_MODE_RETRY_COUNT
  }
  return normalized
}

const loadModelRestrictionFromMapping = (rawMapping?: Record<string, unknown>) => {
  const parsed = splitModelMappingObject(rawMapping)
  allowedModels.value = parsed.allowedModels
  modelMappings.value = parsed.modelMappings
  modelRestrictionMode.value =
    parsed.modelMappings.length > 0 && parsed.allowedModels.length === 0
      ? 'mapping'
      : 'whitelist'
}

const buildModelRestrictionMapping = () =>
  buildModelMappingObject('combined', allowedModels.value, modelMappings.value)

const gatewaySyncCredentials = computed(() => editingAccount.value?.type === 'gateway' ? {
  platform: 'gateway', type: 'gateway', upstream_kind: gatewayKind.value,
  account_id: editingAccount.value.id, base_url: editBaseUrl.value.trim(), api_key: editApiKey.value.trim(),
  proxy_id: authStore.isObserver ? undefined : form.proxy_id ?? undefined
} : undefined)

const applyOpenAIModelMappingCredentials = (credentials: Record<string, unknown>) => {
  if (editingAccount.value?.type === 'oauth' && !isSparkShadow.value) {
    credentials.model_mapping_mode = openaiModelAliases.value ? 'aliases' : 'whitelist'
  }
  const shouldApplyModelMapping = !isOpenAIModelRestrictionDisabled.value

  if (shouldApplyModelMapping) {
    const modelMapping = buildModelRestrictionMapping()
    if (modelMapping) {
      credentials.model_mapping = modelMapping
    } else {
      delete credentials.model_mapping
    }
  } else if (!credentials.model_mapping) {
    delete credentials.model_mapping
  }

  const compactModelMapping = buildModelMappingObject('mapping', [], openAICompactModelMappings.value)
  if (compactModelMapping) {
    credentials.compact_model_mapping = compactModelMapping
  } else {
    delete credentials.compact_model_mapping
  }
}

const syncFormFromAccount = (newAccount: Account | null) => {
  if (!newAccount) {
    return
  }
  releaseInitialModelSelection.value = false
  openaiModelAliases.value = newAccount.credentials?.model_mapping_mode === 'aliases'
  // 进入回填窗口：抑制 CN 模式/协议 watcher 联动重置 base_url（见 syncingForm 注释）。
  syncingForm.value = true
  void nextTick(() => {
    syncingForm.value = false
  })
  antigravityMixedChannelConfirmed.value = false
  showMixedChannelWarning.value = false
  mixedChannelWarningDetails.value = null
  mixedChannelWarningRawMessage.value = ''
  mixedChannelWarningAction.value = null
  form.name = newAccount.name
  form.stream_only = newAccount.stream_only ?? false
  form.notes = newAccount.notes || ''
  form.proxy_id = newAccount.proxy_id
  form.concurrency = newAccount.concurrency
  form.load_factor = newAccount.load_factor ?? null
  form.priority = newAccount.priority
  const penalty = newAccount.extra?.probe_penalty as { enabled?: boolean; minimum_charge?: number } | undefined
  probePenaltyEnabled.value = penalty?.enabled === true
  probePenaltyMinimum.value = penalty?.minimum_charge ?? 0.001
  imagePurchasePrices.value = readImagePrices(newAccount.extra)
  costMultiplier.value = readAccountCostMultiplier(newAccount.extra)
  modelWhitelistAutoSync.value = newAccount.extra?.model_whitelist_auto_sync == null || newAccount.extra.model_whitelist_auto_sync.enabled === true
  costMultiplierAutoSync.value = newAccount.extra?.cost_multiplier_auto_sync !== false
  form.rate_multiplier = newAccount.rate_multiplier ?? 1
  form.group_rate_multiplier = newAccount.group_rate_multiplier ?? 1
  form.status = (newAccount.status === 'active' || newAccount.status === 'inactive' || newAccount.status === 'error')
    ? newAccount.status
    : 'active'
  form.group_ids = newAccount.group_ids || []
  groupAllowedModels.value = groupAllowedModelsFromAccount(newAccount)
  form.expires_at = newAccount.expires_at ?? null

  // Load intercept warmup requests setting (applies to all account types)
  const credentials = newAccount.credentials as Record<string, unknown> | undefined
  poolErrorGuard.value = readPoolErrorGuard(credentials)
  interceptWarmupRequests.value = credentials?.intercept_warmup_requests === true
  autoPauseOnExpired.value = newAccount.auto_pause_on_expired === true
  editVertexProjectId.value = ''
  editVertexClientEmail.value = ''
  editVertexLocation.value = 'us-central1'
  editVertexApiKey.value = ''
  antigravityProjectId.value =
    newAccount.platform === 'antigravity' &&
    newAccount.type === 'oauth' &&
    typeof credentials?.antigravity_project_id === 'string'
      ? credentials.antigravity_project_id.trim()
      : ''

  // Load mixed scheduling setting (only for antigravity accounts)
  mixedScheduling.value = false
  allowOverages.value = false
	const extra = newAccount.extra as Record<string, unknown> | undefined
	domesticRouteAutoSchedule.value = extra?.domestic_route_auto_schedule === true
	mixedScheduling.value = extra?.mixed_scheduling === true
	allowOverages.value = extra?.allow_overages === true
	upstreamRequestIdHeader.value = readUpstreamRequestIdHeader(extra)
	upstreamRoutes.value = readUpstreamRoutes(extra)
	openAIImagesUrlToB64JsonEnabled.value = extra?.images_url_to_b64_json === true
	autoPause5hThreshold.value = typeof extra?.auto_pause_5h_threshold === 'number' ? extra.auto_pause_5h_threshold * 100 : null
	autoPause7dThreshold.value = typeof extra?.auto_pause_7d_threshold === 'number' ? extra.auto_pause_7d_threshold * 100 : null
	autoPause5hDisabled.value = extra?.auto_pause_5h_disabled === true
	autoPause7dDisabled.value = extra?.auto_pause_7d_disabled === true
	autoResetCreditEnabled.value = extra?.auto_reset_credit_enabled === true
	autoResetCredit5hSelected.value = extra?.auto_reset_credit_5h_disabled !== true
	autoResetCredit7dSelected.value = extra?.auto_reset_credit_7d_disabled !== true
	autoResetCredit5hThreshold.value =
		typeof extra?.auto_reset_credit_5h_threshold === 'number' ? extra.auto_reset_credit_5h_threshold * 100 : 100
	autoResetCredit7dThreshold.value =
		typeof extra?.auto_reset_credit_7d_threshold === 'number' ? extra.auto_reset_credit_7d_threshold * 100 : 100
	upstreamBillingAutoProbeEnabled.value = extra?.upstream_billing_probe_enabled === true
  upstreamGroupSyncEnabled.value =
    upstreamBillingAutoProbeEnabled.value && extra?.upstream_billing_group_sync_enabled === true
  upstreamBillingRateSyncEnabled.value =
    extra?.upstream_billing_provider !== 'new_api' && upstreamBillingAutoProbeEnabled.value && extra?.upstream_billing_rate_sync_enabled === true

  // Load OpenAI passthrough toggle (OpenAI OAuth/SetupToken/API Key)
  siwcEnabled.value = false
  excelBPSEnabled.value = false
  excelBPSMode.value = 'initial'
  excelBPSAllModels.value = false
  excelBPSModels.value = [...DEFAULT_EXCEL_BPS_MODELS]
  excelBPSMihomo.value = false
  excelBPSProxySource.value = 'mihomo'
  openaiProxyMode.value = 'single'
  openaiProxyIds.value = []
  excelBPSCacheCreationAsInput.value = false
  excelBPSAutoDisableOn403.value = false
  excelBPSAutoRecoverOn403.value = false
  excelBPSRecoveryIntervalMinutes.value = DEFAULT_BPS_RECOVERY_INTERVAL_MINUTES
  excelBPSOmitUnsupportedTools.value = false
  excelBPSIgnoreEncryptedContent.value = false
  excelBPSWebSearch.value = false
  excelBPSWebSearchAuto.value = false
  excelBPSAutoMoveOn403.value = false
  excelBPS403TargetGroupID.value = ''
  prismBrowserEnabled.value = false
  prismBrowserModels.value = [...prismSupportedModels]
  copilotSDKEnabled.value = false
  openAIRequestTimezone.value = 'Asia/Singapore'
  extraImageModels.value = ''
  extraImageModelPrefixes.value = ''
  openaiPassthroughEnabled.value = false
  openaiPassthroughModelFilterEnabled.value = false
  openaiFlattenNamespacesEnabled.value = false
  openAILongContextBillingEnabled.value = false
  openAIResponseTierBillingEnabled.value = false
  openAIIgnoreDefaultServiceTierDowngradeEnabled.value = false
  editPlanType.value = ''
  openAICompactMode.value = 'auto'
  openAIResponsesMode.value = 'auto'
  openAIEndpointCapabilities.value = ['chat_completions', 'embeddings']
  openAICompactModelMappings.value = []
  openaiOAuthResponsesWebSocketV2Mode.value = OPENAI_WS_MODE_OFF
  openaiOAuthWSSSEAcceleration.value = false
  openaiAPIKeyResponsesWebSocketV2Mode.value = OPENAI_WS_MODE_OFF
  codexCLIOnlyEnabled.value = false
  codexCLIOnlyAppServerEnabled.value = false
  codexRequestCompressionEnabled.value = false
  videoMode.value = accountVideoReadMode(extra)
  if (videoMode.value === 'auto' && editingAccount.value?.type !== 'apikey') videoMode.value = 'inherit'
  if (editingAccount.value?.type === 'apikey' && videoMode.value === 'inherit') videoMode.value = 'disabled'
  videoAudio.value = videoAudioMode(extra?.codex_video_read_audio)
  codexFingerprintMode.value = 'off'
  codexImageToolMode.value = 'inherit'
  anthropicPassthroughEnabled.value = false
  anthropicStripClaudeCodeIdentityEnabled.value = false
  cacheTtlBillingFromRequestEnabled.value = false
  anthropicMimicClaudeCodeEnabled.value = false
  anthropicMimicClaudeCodeDeductTokens.value = false
  anthropicAPIKeyAuthScheme.value = 'x_api_key'
  webSearchEmulationMode.value = 'default'
  if (newAccount.platform === 'openai' && (newAccount.type === 'oauth' || newAccount.type === 'setup-token' || newAccount.type === 'apikey')) {
    prismBrowserEnabled.value = newAccount.type === 'oauth' && extra?.openai_prism_browser === true
    if (Object.prototype.hasOwnProperty.call(extra ?? {}, 'openai_prism_browser_models')) {
      prismBrowserModels.value = Array.isArray(extra?.openai_prism_browser_models)
        ? extra.openai_prism_browser_models.filter((model): model is string => typeof model === 'string' && prismSupportedModels.includes(model))
        : []
    }
    siwcEnabled.value = extra?.openai_siwc === true
    excelBPSEnabled.value = newAccount.type === 'oauth' && extra?.openai_excel_bps === true
    excelBPSMode.value = extra?.openai_excel_bps_config_mode === 'defaults' ? 'defaults' : 'initial'
    excelBPSAllModels.value = excelBPSEnabled.value && !Object.prototype.hasOwnProperty.call(extra ?? {}, 'openai_excel_bps_models')
    if (Object.prototype.hasOwnProperty.call(extra ?? {}, 'openai_excel_bps_models')) {
      excelBPSModels.value = Array.isArray(extra?.openai_excel_bps_models)
        ? extra.openai_excel_bps_models.filter((model): model is string => typeof model === 'string')
        : []
    }
    excelBPSMihomo.value = newAccount.type === 'oauth' && extra?.openai_excel_bps_mihomo === true
    excelBPSProxySource.value = extra?.openai_excel_bps_proxy_source === 'ip_pool' ? 'ip_pool' : 'mihomo'
    const hasUnifiedProxyMode = Object.prototype.hasOwnProperty.call(extra ?? {}, 'openai_proxy_mode')
    openaiProxyMode.value = (hasUnifiedProxyMode ? extra?.openai_proxy_mode : extra?.openai_excel_bps_proxy_mode) === 'request' ? 'request' : 'single'
    const configuredProxyIds = hasUnifiedProxyMode ? extra?.openai_proxy_ids : extra?.openai_excel_bps_proxy_ids
    openaiProxyIds.value = Array.isArray(configuredProxyIds)
      ? [...new Set(configuredProxyIds.filter((id): id is number => typeof id === 'number' && Number.isSafeInteger(id) && id > 0))]
      : []
    excelBPSCacheCreationAsInput.value = excelBPSEnabled.value && extra?.openai_excel_bps_cache_creation_as_input === true
    excelBPSAutoDisableOn403.value = newAccount.type === 'oauth' && extra?.openai_excel_bps_auto_disable_on_403 === true
    excelBPSAutoRecoverOn403.value = newAccount.type === 'oauth' && extra?.openai_excel_bps_auto_recover_on_403 === true
    excelBPSRecoveryIntervalMinutes.value = bpsRecoveryIntervalOrDefault(extra?.openai_excel_bps_403_recovery_interval_minutes)
    excelBPSOmitUnsupportedTools.value = excelBPSEnabled.value && extra?.openai_excel_bps_omit_unsupported_tools === true
    excelBPSIgnoreEncryptedContent.value = excelBPSEnabled.value && extra?.openai_excel_bps_ignore_encrypted_content === true
    excelBPSWebSearch.value = excelBPSEnabled.value && extra?.openai_excel_bps_web_search === true
    excelBPSWebSearchAuto.value = excelBPSWebSearch.value && extra?.openai_excel_bps_web_search_auto === true
    excelBPSAutoMoveOn403.value = newAccount.type === 'oauth' && extra?.openai_excel_bps_auto_move_on_403 === true
    const targetGroupID = extra?.openai_excel_bps_403_target_group_id
    excelBPS403TargetGroupID.value = typeof targetGroupID === 'number' && Number.isSafeInteger(targetGroupID) && targetGroupID >= 0 ? targetGroupID : ''
    copilotSDKEnabled.value = newAccount.type === 'apikey' && extra?.openai_copilot_sdk === true
    openAIRequestTimezone.value = typeof extra?.openai_request_timezone === 'string' ? extra.openai_request_timezone : 'Asia/Singapore'
    extraImageModels.value = readExtraImageModels(extra?.extra_image_models)
    extraImageModelPrefixes.value = readExtraImageModels(extra?.extra_image_model_prefixes)
    openaiPassthroughEnabled.value = extra?.openai_passthrough === true || extra?.openai_oauth_passthrough === true
    openaiPassthroughModelFilterEnabled.value = extra?.openai_passthrough_model_filter === true
    openaiFlattenNamespacesEnabled.value =
      newAccount.type === 'oauth' && extra?.openai_responses_flatten_namespaces === true
    const longContextBillingValue = extra?.openai_long_context_billing_enabled
    openAILongContextBillingEnabled.value = longContextBillingValue === true
    openAIResponseTierBillingEnabled.value =
      newAccount.type === 'apikey' && extra?.openai_response_tier_billing_enabled === true
    // plan_type 手动覆盖仅 OAuth 有实际调度语义(IsOpenAIChatGPTSubscription 要求 oauth),故只对 oauth 回填
    editPlanType.value = newAccount.type === 'oauth'
      ? readPlanType(newAccount.credentials as Record<string, unknown> | undefined)
      : ''
    openAICompactMode.value = (extra?.openai_compact_mode as OpenAICompactMode) || 'auto'
    if (newAccount.type === 'apikey') {
      openAIAzureHeaders.value = extra?.openai_azure_response_headers === true
      openAIResponsesMode.value = normalizeOpenAIResponsesMode(extra?.openai_responses_mode)
      openAIEndpointCapabilities.value = readOpenAIEndpointCapabilities(
        newAccount.credentials as Record<string, unknown> | undefined
      )
      if (!openAITextGenerationCapabilityEnabled.value) {
        openAIResponsesMode.value = 'auto'
      }
    }
    const codexImageGenerationBridgeValue = typeof extra?.codex_image_generation_bridge === 'boolean'
      ? extra.codex_image_generation_bridge
      : extra?.codex_image_generation_bridge_enabled
    if (extra?.codex_image_generation_explicit_tool_policy === 'strip') {
      codexImageToolMode.value = 'block'
    } else if (codexImageGenerationBridgeValue === true) {
      codexImageToolMode.value = 'enabled'
    } else if (codexImageGenerationBridgeValue === false) {
      codexImageToolMode.value = 'disabled'
    }
    openaiOAuthWSSSEAcceleration.value = newAccount.type === 'oauth' && extra?.openai_oauth_ws_sse_acceleration === true
    openaiOAuthResponsesWebSocketV2Mode.value = resolveOpenAIWSModeFromExtra(extra, {
      modeKey: 'openai_oauth_responses_websockets_v2_mode',
      enabledKey: 'openai_oauth_responses_websockets_v2_enabled',
      fallbackEnabledKeys: ['responses_websockets_v2_enabled', 'openai_ws_enabled'],
      defaultMode: OPENAI_WS_MODE_OFF
    })
    openaiAPIKeyResponsesWebSocketV2Mode.value = resolveOpenAIWSModeFromExtra(extra, {
      modeKey: 'openai_apikey_responses_websockets_v2_mode',
      enabledKey: 'openai_apikey_responses_websockets_v2_enabled',
      fallbackEnabledKeys: ['responses_websockets_v2_enabled', 'openai_ws_enabled'],
      defaultMode: OPENAI_WS_MODE_OFF
    })
    if (newAccount.type === 'oauth' || newAccount.type === 'setup-token') {
      codexCLIOnlyEnabled.value = extra?.codex_cli_only === true
      codexCLIOnlyAppServerEnabled.value =
        extra?.codex_cli_only_allow_app_server === true
      codexRequestCompressionEnabled.value = extra?.codex_request_compression === true
    }
    if (newAccount.type === 'oauth') {
      const fpMode = extra?.codex_fingerprint_mode as string | undefined
      // 缺省/非法值按 off 呈现，与后端 GetCodexFingerprintMode 的 opt-in 语义一致（#5610）
      codexFingerprintMode.value = (['off', 'device', 'session', 'full'].includes(fpMode || '')
        ? fpMode as CodexFingerprintMode
        : 'off')
    }
    const credentials = newAccount.credentials as Record<string, unknown> | undefined
  poolErrorGuard.value = readPoolErrorGuard(credentials)
    const compactMappings = credentials?.compact_model_mapping as Record<string, string> | undefined
    if (compactMappings && typeof compactMappings === 'object') {
      openAICompactModelMappings.value = Object.entries(compactMappings).map(([from, to]) => ({ from, to }))
    }
  }
  if (newAccount.platform === 'anthropic' && newAccount.type === 'apikey') {
    anthropicPassthroughEnabled.value = extra?.anthropic_passthrough === true
    anthropicStripClaudeCodeIdentityEnabled.value = extra?.anthropic_strip_claude_code_identity === true
    cacheTtlBillingFromRequestEnabled.value = extra?.cache_ttl_billing_from_request === true
    anthropicMimicClaudeCodeEnabled.value =
      extra?.anthropic_mimic_claude_code === true && !anthropicStripClaudeCodeIdentityEnabled.value
    anthropicMimicClaudeCodeDeductTokens.value =
      anthropicMimicClaudeCodeEnabled.value && extra?.anthropic_mimic_claude_code_deduct_tokens === true
    anthropicAPIKeyAuthScheme.value = extra?.anthropic_apikey_auth_scheme === 'authorization_bearer'
      ? 'authorization_bearer'
      : 'x_api_key'
  }
  if ((newAccount.platform === 'anthropic' || newAccount.platform === 'openai') && newAccount.type === 'apikey') {
    // 三态：string "default"/"enabled"/"disabled"，向后兼容旧 bool
    const wsVal = extra?.web_search_emulation
    if (wsVal === 'enabled' || wsVal === 'disabled') {
      webSearchEmulationMode.value = wsVal
    } else if (wsVal === true) {
      webSearchEmulationMode.value = 'enabled'
    } else {
      webSearchEmulationMode.value = 'default'
    }
  }

  // Load quota limit for apikey/bedrock/service_account accounts (bedrock quota is also loaded in its own branch above)
  if (supportsAccountQuota(newAccount.type)) {
    const quotaVal = extra?.quota_limit as number | undefined
    editQuotaLimit.value = (quotaVal && quotaVal > 0) ? quotaVal : null
    const dailyVal = extra?.quota_daily_limit as number | undefined
    editQuotaDailyLimit.value = (dailyVal && dailyVal > 0) ? dailyVal : null
    const weeklyVal = extra?.quota_weekly_limit as number | undefined
    editQuotaWeeklyLimit.value = (weeklyVal && weeklyVal > 0) ? weeklyVal : null
    // Load quota reset mode config
    editDailyResetMode.value = (extra?.quota_daily_reset_mode as 'rolling' | 'fixed') || null
    editDailyResetHour.value = (extra?.quota_daily_reset_hour as number) ?? null
    editWeeklyResetMode.value = (extra?.quota_weekly_reset_mode as 'rolling' | 'fixed') || null
    editWeeklyResetDay.value = (extra?.quota_weekly_reset_day as number) ?? null
    editWeeklyResetHour.value = (extra?.quota_weekly_reset_hour as number) ?? null
    editResetTimezone.value = (extra?.quota_reset_timezone as string) || null
    // Load quota notify config
    loadQuotaNotifyFromExtra(extra)
  } else {
    editQuotaLimit.value = null
    editQuotaDailyLimit.value = null
    editQuotaWeeklyLimit.value = null
    editDailyResetMode.value = null
    editDailyResetHour.value = null
    editWeeklyResetMode.value = null
    editWeeklyResetDay.value = null
    editWeeklyResetHour.value = null
    editResetTimezone.value = null
    resetQuotaNotify()
  }

  // Load antigravity model mapping (Antigravity 只支持映射模式)
  if (newAccount.platform === 'antigravity') {
    const credentials = newAccount.credentials as Record<string, unknown> | undefined
  poolErrorGuard.value = readPoolErrorGuard(credentials)

    // Antigravity 始终使用映射模式
    antigravityModelRestrictionMode.value = 'mapping'
    antigravityWhitelistModels.value = []

    // 从 model_mapping 读取映射配置
    const rawAgMapping = credentials?.model_mapping as Record<string, string> | undefined
    if (rawAgMapping && typeof rawAgMapping === 'object') {
      const entries = Object.entries(rawAgMapping)
      // 无论是白名单样式(key===value)还是真正的映射，都统一转换为映射列表
      antigravityModelMappings.value = entries.map(([from, to]) => ({ from, to }))
    } else {
      // 兼容旧数据：从 model_whitelist 读取，转换为映射格式
      const rawWhitelist = credentials?.model_whitelist
      if (Array.isArray(rawWhitelist) && rawWhitelist.length > 0) {
        antigravityModelMappings.value = rawWhitelist
          .map((v) => String(v).trim())
          .filter((v) => v.length > 0)
          .map((m) => ({ from: m, to: m }))
      } else {
        antigravityModelMappings.value = []
      }
    }
  } else {
    antigravityModelRestrictionMode.value = 'mapping'
    antigravityWhitelistModels.value = []
    antigravityModelMappings.value = []
  }

  // Load quota control settings (Anthropic OAuth/SetupToken only)
  loadQuotaControlSettings(newAccount)

  loadTempUnschedRules(credentials)
  loadAccountSchedulingThresholdOverride(newAccount.platform, credentials)

  // Load header override state for eligible account platforms/types
  qwenSessionCache.value = credentials?.qwen_session_cache_enabled === true
  qwenStrictAffinity.value = credentials?.qwen_strict_session_affinity === true
  headerOverrideEnabled.value = false
  headerOverrideRows.value = []
  if (newAccount.credentials && isHeaderOverrideCapable(newAccount.platform, newAccount.type)) {
    const overrideCreds = newAccount.credentials as Record<string, unknown>
    headerOverrideEnabled.value = overrideCreds[HEADER_OVERRIDE_ENABLED_CREDENTIAL_KEY] === true
    headerOverrideRows.value = splitHeaderOverridesObject(
      overrideCreds[HEADER_OVERRIDES_CREDENTIAL_KEY]
    )
  }

  // Load Grok OAuth custom upstream URL state（存储的官方地址视同未定制）
  grokOAuthCustomBaseUrlEnabled.value = false
  grokOAuthBaseUrl.value = ''
  grokSkipForbiddenPause.value =
    newAccount.platform === 'grok' && newAccount.extra?.[GROK_SKIP_FORBIDDEN_PAUSE_EXTRA_KEY] === true
  grokSkipServerErrorPause.value =
    newAccount.platform === 'grok' && newAccount.extra?.[GROK_SKIP_SERVER_ERROR_PAUSE_EXTRA_KEY] === true
  const grokClientToolCacheSetting =
    newAccount.platform === 'grok' && newAccount.type === 'oauth'
      ? newAccount.extra?.[GROK_CLIENT_TOOL_CACHE_EXTRA_KEY]
      : undefined
  grokClientToolCacheEnabled.value =
    newAccount.platform === 'grok' &&
    newAccount.type === 'oauth' &&
    (grokClientToolCacheSetting === undefined || grokClientToolCacheSetting === true)
  grokMediaEligibilityMode.value = modeFromGrokMediaExtra(extra)
  grokMediaEligibilityInitialMode.value = grokMediaEligibilityMode.value
  grokMediaEligibilityState.value = null
  grokMediaEligibilityError.value = ''
  if (newAccount.platform === 'grok' && newAccount.type === 'oauth') {
    if (!props.supplier) void loadGrokMediaEligibility(newAccount.id)
  } else {
    grokMediaEligibilityRequestVersion++
  }
  if (newAccount.platform === 'grok' && newAccount.type === 'oauth' && newAccount.credentials) {
    const grokCreds = newAccount.credentials as Record<string, unknown>
    if (isCustomGrokBaseUrl(grokCreds.base_url)) {
      grokOAuthCustomBaseUrlEnabled.value = true
      grokOAuthBaseUrl.value = (grokCreds.base_url as string).trim()
    }
  }

  // Initialize API Key fields for apikey type
  if (newAccount.type === 'apikey' && newAccount.credentials) {
    const credentials = newAccount.credentials as Record<string, unknown>
    const geminiProtocolConfig = readGeminiUpstreamProtocol(credentials)
    geminiUpstreamProtocol.value = geminiProtocolConfig.protocol
    geminiUpstreamURLs.value = geminiProtocolConfig.urls
    // 国产供应商：读取 account_mode 与 api_protocol 作为可编辑初始值
    // （编辑弹窗允许修正两者，用于修复早期存错默认值的账号）。
    if (isMultiProtocolApiKeyPlatform(newAccount.platform)) {
      if (newAccount.platform === 'opencode_go') {
        editOpenCodeAccountMode.value = resolveOpenCodeAccountMode(credentials.account_mode)
      } else if (isCNProviderPlatform(newAccount.platform)) {
        editAccountMode.value = credentials.account_mode === 'coding' ? 'coding' : 'payg'
      } else {
        editAccountMode.value = resolveProviderAccountMode(newAccount.platform, credentials.account_mode)
      }
      if (newAccount.platform === 'ollama_cloud') {
        const storedCredit = Number(credentials.monthly_credit_usd)
        editOllamaMonthlyCreditUsd.value = Number.isFinite(storedCredit) && storedCredit > 0 ? String(storedCredit) : '60'
      }
      const storedProtocol = credentials.api_protocol
      editApiProtocol.value =
        storedProtocol === 'adaptive' ||
        storedProtocol === 'chat_completions' ||
        storedProtocol === 'anthropic' ||
        storedProtocol === 'responses'
          ? storedProtocol
          : defaultProviderApiProtocol(newAccount.platform)
      if (!cnSupportsNativeResponses(newAccount.platform, currentOpenCodeOrCNMode()) && editApiProtocol.value === 'responses') {
        editApiProtocol.value = 'chat_completions'
      }
      const adaptiveDefaults = defaultCNAdaptiveBaseUrls(newAccount.platform, currentOpenCodeOrCNMode())
      const storedBaseUrls = (credentials.api_base_urls as Record<string, unknown> | undefined) || {}
      const legacyBaseUrl = typeof credentials.base_url === 'string' ? credentials.base_url.trim() : ''
      const storedChatBaseUrl = typeof storedBaseUrls.chat_completions === 'string'
        ? storedBaseUrls.chat_completions.trim()
        : ''
      const storedAnthropicBaseUrl = typeof storedBaseUrls.anthropic === 'string'
        ? storedBaseUrls.anthropic.trim()
        : ''
      const storedResponsesBaseUrl = typeof storedBaseUrls.responses === 'string'
        ? storedBaseUrls.responses.trim()
        : ''
      const nextAdaptiveBaseUrls: Record<CnNativeApiProtocol, string> = {
        chat_completions: storedChatBaseUrl || adaptiveDefaults.chat_completions,
        anthropic: storedAnthropicBaseUrl || adaptiveDefaults.anthropic,
        responses: storedResponsesBaseUrl || adaptiveDefaults.responses
      }
      const legacyProtocol: CnNativeApiProtocol = editApiProtocol.value === 'anthropic'
        ? 'anthropic'
        : editApiProtocol.value === 'responses'
          ? 'responses'
          : 'chat_completions'
      const storedLegacyBaseUrl = legacyProtocol === 'anthropic'
        ? storedAnthropicBaseUrl
        : legacyProtocol === 'responses'
          ? storedResponsesBaseUrl
          : storedChatBaseUrl
      if (legacyBaseUrl && !storedLegacyBaseUrl) {
        nextAdaptiveBaseUrls[legacyProtocol] = legacyBaseUrl
      }
      editAdaptiveBaseUrls.value = nextAdaptiveBaseUrls
      // 智谱团队版 Coding Plan：回填组织/项目 ID
      if (newAccount.platform === 'zhipu') {
        editZhipuOrganization.value = typeof credentials.zhipu_organization === 'string' ? credentials.zhipu_organization : ''
        editZhipuProject.value = typeof credentials.zhipu_project === 'string' ? credentials.zhipu_project : ''
      }
      if (providerRoutesByModel(newAccount.platform)) {
        editOpenCodeGoProtocolRules.value =
          parseOpenCodeGoProtocolRules(credentials.protocol_rules) ??
          cloneOpenCodeGoProtocolRules(defaultProviderProtocolRules(newAccount.platform, currentOpenCodeOrCNMode()))
      }
    }
    const platformDefaultUrl =
      newAccount.platform === 'openai'
        ? 'https://api.openai.com'
        : newAccount.platform === 'gemini'
          ? 'https://generativelanguage.googleapis.com'
          : newAccount.platform === 'grok'
            ? 'https://api.x.ai/v1'
            : newAccount.platform === 'typesafe'
              ? 'https://api.typesafe.ai'
            : isMultiProtocolApiKeyPlatform(newAccount.platform)
              ? defaultCNBaseUrl(newAccount.platform, currentOpenCodeOrCNMode(), editApiProtocol.value)
              : 'https://api.anthropic.com'
    editBaseUrl.value = isCNApiKeyAccount.value && editApiProtocol.value === 'adaptive'
      ? editAdaptiveBaseUrls.value.chat_completions
      : (credentials.base_url as string) || platformDefaultUrl

    // Load model mappings and detect mode
    loadModelRestrictionFromMapping(credentials.model_mapping as Record<string, unknown> | undefined)
    if (
      (newAccount.platform === 'ollama_cloud' || newAccount.platform === 'typesafe') &&
      allowedModels.value.length === 0 &&
      modelMappings.value.length === 0 &&
      Array.isArray((newAccount.extra as Record<string, unknown> | undefined)?.allowed_models)
    ) {
      const extraAllowed = ((newAccount.extra as Record<string, unknown>).allowed_models as unknown[])
        .filter((item): item is string => typeof item === 'string' && item.trim() !== '')
        .map((item) => item.trim())
      if (extraAllowed.length > 0) {
        allowedModels.value = Array.from(new Set(extraAllowed))
        modelRestrictionMode.value = 'whitelist'
      }
    }

    // Load pool mode
    poolModeEnabled.value = credentials.pool_mode === true
    poolModeRetryCount.value = normalizePoolModeRetryCount(
      Number(credentials.pool_mode_retry_count ?? DEFAULT_POOL_MODE_RETRY_COUNT)
    )
    poolModeRetryStatusCodesInput.value = formatPoolModeRetryStatusCodes(credentials.pool_mode_retry_status_codes)

    explicitCacheUpstreamEnabled.value = credentials.explicit_cache_upstream === true
    explicitCacheUpstreamMaxTTL.value =
      normalizeExplicitCacheUpstreamMaxTTL(credentials.explicit_cache_upstream_max_ttl_seconds) ?? ''

    // Load custom error codes
    customErrorCodesEnabled.value = credentials.custom_error_codes_enabled === true
    const existingErrorCodes = credentials.custom_error_codes as number[] | undefined
    if (existingErrorCodes && Array.isArray(existingErrorCodes)) {
      selectedErrorCodes.value = [...existingErrorCodes]
    } else {
      selectedErrorCodes.value = []
    }

  } else if (newAccount.type === 'bedrock' && newAccount.credentials) {
    const bedrockCreds = newAccount.credentials as Record<string, unknown>
    const authMode = (bedrockCreds.auth_mode as string) || 'sigv4'
    editBedrockRegion.value = (bedrockCreds.aws_region as string) || ''
    editBedrockForceGlobal.value = (bedrockCreds.aws_force_global as string) === 'true'

    if (authMode === 'apikey') {
      editBedrockApiKeyValue.value = ''
    } else {
      editBedrockAccessKeyId.value = (bedrockCreds.aws_access_key_id as string) || ''
      editBedrockSecretAccessKey.value = ''
      editBedrockSessionToken.value = ''
    }

    // Load pool mode for bedrock
    poolModeEnabled.value = bedrockCreds.pool_mode === true
    const retryCount = bedrockCreds.pool_mode_retry_count
    poolModeRetryCount.value = (typeof retryCount === 'number' && retryCount >= 0) ? retryCount : DEFAULT_POOL_MODE_RETRY_COUNT
    poolModeRetryStatusCodesInput.value = formatPoolModeRetryStatusCodes(bedrockCreds.pool_mode_retry_status_codes)

    // Load quota limits for bedrock
    const bedrockExtra = (newAccount.extra as Record<string, unknown>) || {}
    editQuotaLimit.value = typeof bedrockExtra.quota_limit === 'number' ? bedrockExtra.quota_limit : null
    editQuotaDailyLimit.value = typeof bedrockExtra.quota_daily_limit === 'number' ? bedrockExtra.quota_daily_limit : null
    editQuotaWeeklyLimit.value = typeof bedrockExtra.quota_weekly_limit === 'number' ? bedrockExtra.quota_weekly_limit : null
    // Load quota notify for bedrock
    loadQuotaNotifyFromExtra(bedrockExtra)

    // Load model mappings for bedrock
    loadModelRestrictionFromMapping(bedrockCreds.model_mapping as Record<string, unknown> | undefined)
  } else if (newAccount.type === 'gateway') {
    gatewayKind.value = newAccount.credentials?.upstream_kind === 'new_api' ? 'new_api' : 'sub2api'
    editBaseUrl.value = String(newAccount.credentials?.base_url || '')
    loadModelRestrictionFromMapping(newAccount.credentials?.model_mapping as Record<string, unknown> | undefined)
  } else if (newAccount.type === 'upstream' && newAccount.credentials) {
    const credentials = newAccount.credentials as Record<string, unknown>
    editBaseUrl.value = (credentials.base_url as string) || ''
  } else if ((newAccount.platform === 'gemini' || newAccount.platform === 'anthropic') && newAccount.type === 'service_account' && newAccount.credentials) {
    const credentials = newAccount.credentials as Record<string, unknown>
    editVertexProjectId.value = (credentials.project_id as string) || ''
    editVertexClientEmail.value = (credentials.client_email as string) || ''
    editVertexLocation.value = (credentials.location as string) || (credentials.vertex_location as string) || 'us-central1'
    editVertexApiKey.value = ''

    // Load model mappings for service_account
    loadModelRestrictionFromMapping(credentials.model_mapping as Record<string, unknown> | undefined)
  } else {
    const platformDefaultUrl =
      newAccount.platform === 'openai'
        ? 'https://api.openai.com'
        : newAccount.platform === 'gemini'
          ? 'https://generativelanguage.googleapis.com'
          : newAccount.platform === 'grok'
            ? 'https://api.x.ai/v1'
            : 'https://api.anthropic.com'
    editBaseUrl.value = platformDefaultUrl

    // Load model mappings for OpenAI/Grok OAuth accounts
    if ((newAccount.platform === 'openai' || newAccount.platform === 'grok') && newAccount.credentials) {
      const oauthCredentials = newAccount.credentials as Record<string, unknown>
      loadModelRestrictionFromMapping(oauthCredentials.model_mapping as Record<string, unknown> | undefined)
    } else {
      modelRestrictionMode.value = 'whitelist'
      modelMappings.value = []
      allowedModels.value = []
    }
    poolModeEnabled.value = false
    poolModeRetryCount.value = DEFAULT_POOL_MODE_RETRY_COUNT
    poolModeRetryStatusCodesInput.value = ''
    explicitCacheUpstreamEnabled.value = false
    explicitCacheUpstreamMaxTTL.value = ''
    customErrorCodesEnabled.value = false
    selectedErrorCodes.value = []
  }
  editApiKey.value = ''
  openAIIgnoreDefaultServiceTierDowngradeEnabled.value =
    newAccount.platform === 'openai' && newAccount.type === 'apikey' &&
    isCustomOpenAIBaseUrl(editBaseUrl.value) && extra?.[OPENAI_IGNORE_DEFAULT_SERVICE_TIER_DOWNGRADE_EXTRA_KEY] === true
  savedBillingBaseUrl.value = billingBaseUrl.value
}

const changePlatform = (platform: unknown) => {
  const source = props.account
  if (!source || typeof platform !== 'string' || platform === editingAccount.value?.platform ||
      !platformOptions.value.some(option => option.value === platform)) return
  const common = { ...form }
  const pauseOnExpiry = autoPauseOnExpired.value
  const currentCost = costMultiplier.value
  const currentApiKey = editApiKey.value
  const currentBaseUrl = editBaseUrl.value
  const next = platform === source.platform ? source : platformAccountDraft(source, platform, selectableGroups.value)
  editingAccount.value = next
  syncFormFromAccount(next)
  if (source.type === 'apikey') {
    // These are portable edits owned by this dialog, including on switch-back.
    // Keep them outside the persisted prop; reopening still resets the draft.
    editApiKey.value = currentApiKey
    editBaseUrl.value = currentBaseUrl
  }
  const compatibleGroups = form.group_ids
  Object.assign(form, common, { group_ids: compatibleGroups })
  autoPauseOnExpired.value = pauseOnExpiry
  costMultiplier.value = currentCost
  resetGrokDiagnostics()
}

async function loadTLSProfiles() {
  try {
    const profiles = await adminAPI.tlsFingerprintProfiles.list()
    tlsFingerprintProfiles.value = profiles.map(p => ({ id: p.id, name: p.name }))
  } catch {
    tlsFingerprintProfiles.value = []
  }
}

watch(
  [() => props.show, () => props.account],
  ([show, newAccount], [wasShow, previousAccount]) => {
    antigravityUpstreamSyncVersion += 1
    isSyncingAntigravityUpstream.value = false
    if (!show || !newAccount) {
      return
    }
    if (!wasShow || newAccount !== previousAccount) {
      editingAccount.value = newAccount
      syncFormFromAccount(newAccount)
      terms.value = supplyTerms(newAccount)
      if (!props.supplier) loadTLSProfiles()
    }
  },
  { immediate: true, flush: 'sync' }
)

// Model mapping helpers
const addModelMapping = () => {
  modelMappings.value.push({ from: '', to: '' })
}

const removeModelMapping = (index: number) => {
  modelMappings.value.splice(index, 1)
}

const addPresetMapping = (from: string, to: string) => {
  const exists = modelMappings.value.some((m) => m.from === from)
  if (exists) {
    appStore.showInfo(t('admin.accounts.mappingExists', { model: from }))
    return
  }
  modelMappings.value.push({ from, to })
}

const addAntigravityModelMapping = () => {
  antigravityModelMappings.value.push({ from: '', to: '' })
}

const addOpenAICompactModelMapping = () => {
  openAICompactModelMappings.value.push({ from: '', to: '' })
}

const removeOpenAICompactModelMapping = (index: number) => {
  openAICompactModelMappings.value.splice(index, 1)
}

const removeAntigravityModelMapping = (index: number) => {
  antigravityModelMappings.value.splice(index, 1)
}

const addAntigravityPresetMapping = (from: string, to: string) => {
  const exists = antigravityModelMappings.value.some((m) => m.from === from)
  if (exists) {
    appStore.showInfo(t('admin.accounts.mappingExists', { model: from }))
    return
  }
  antigravityModelMappings.value.push({ from, to })
}

const syncAntigravityUpstreamModels = async () => {
  const account = editingAccount.value
  if (!account?.id || isSyncingAntigravityUpstream.value) return
  const syncVersion = antigravityUpstreamSyncVersion
  const draftSnapshot = JSON.stringify([account.platform, account.type, account.credentials, antigravityModelMappings.value])
  const isCurrentSync = () => syncVersion === antigravityUpstreamSyncVersion && props.show && editingAccount.value === account

  isSyncingAntigravityUpstream.value = true
  try {
    const result = await adminAPI.accounts.syncUpstreamModels(account.id)
    if (!isCurrentSync() || draftSnapshot !== JSON.stringify([account.platform, account.type, account.credentials, antigravityModelMappings.value])) return
    if (result.discovery_source !== 'upstream') {
      appStore.showWarning(t('admin.accounts.syncUpstreamModelsUnverified'))
      return
    }
    const upstreamModels = [...new Set(result.models.map(model => model.trim()).filter(model => model && !model.includes('*')))]
    if (upstreamModels.length === 0) {
      appStore.showInfo(t('admin.accounts.syncUpstreamModelsEmpty'))
      return
    }

    const next = reconcileUpstreamModelMapping(upstreamModels, antigravityModelMappings.value)
    const updated = [
      ...next.allowedModels.map(model => ({ from: model, to: model })),
      ...next.modelMappings
    ]
    const previous = new Map(antigravityModelMappings.value.map(({ from, to }) => [from, to]))
    const addedCount = updated.filter(({ from }) => !previous.has(from)).length
    const updatedKeys = new Set(updated.map(({ from }) => from))
    const removedCount = [...previous.keys()].filter(from => !updatedKeys.has(from)).length
    const changed = previous.size !== updated.length || updated.some(({ from, to }) => previous.get(from) !== to)
    antigravityModelMappings.value = updated

    const warnings = result.warnings ?? []
    const hasPartialMetadata = warnings.some(
      (warning) => warning.code === 'upstream_model_metadata_partial'
    )
    const hasIncompleteMetadata = warnings.some(
      (warning) => warning.code === 'upstream_model_metadata_incomplete'
    )
    if (hasIncompleteMetadata) {
      appStore.showWarning(t('admin.accounts.syncUpstreamModelsMetadataIncomplete'))
      return
    }
    if (changed) {
      appStore.showSuccess(t('admin.accounts.syncUpstreamModelsSuccess', { count: addedCount, removed: removedCount, total: upstreamModels.length }))
    } else {
      appStore.showInfo(t('admin.accounts.syncUpstreamModelsNoChanges', { count: upstreamModels.length }))
    }
    if (hasPartialMetadata) {
      appStore.showWarning(t('admin.accounts.syncUpstreamModelsMetadataPartial'))
    }
  } catch (error) {
    if (!isCurrentSync()) return
    const message = extractApiErrorMessage(error, t('admin.accounts.syncUpstreamModelsFailed'))
    appStore.showError(t('admin.accounts.syncUpstreamModelsError', { message }))
  } finally {
    if (isCurrentSync()) isSyncingAntigravityUpstream.value = false
  }
}

// Error code toggle helper
const toggleErrorCode = (code: number) => {
  const index = selectedErrorCodes.value.indexOf(code)
  if (index === -1) {
    // Adding code - check for 429/529 warning
    if (code === 429) {
      if (!confirm(t('admin.accounts.customErrorCodes429Warning'))) {
        return
      }
    } else if (code === 529) {
      if (!confirm(t('admin.accounts.customErrorCodes529Warning'))) {
        return
      }
    }
    selectedErrorCodes.value.push(code)
  } else {
    selectedErrorCodes.value.splice(index, 1)
  }
}

// Add custom error code from input
const addCustomErrorCode = () => {
  const code = customErrorCodeInput.value
  if (code === null || code < 100 || code > 599) {
    appStore.showError(t('admin.accounts.invalidErrorCode'))
    return
  }
  if (selectedErrorCodes.value.includes(code)) {
    appStore.showInfo(t('admin.accounts.errorCodeExists'))
    return
  }
  // Check for 429/529 warning
  if (code === 429) {
    if (!confirm(t('admin.accounts.customErrorCodes429Warning'))) {
      return
    }
  } else if (code === 529) {
    if (!confirm(t('admin.accounts.customErrorCodes529Warning'))) {
      return
    }
  }
  selectedErrorCodes.value.push(code)
  customErrorCodeInput.value = null
}

// Remove error code
const removeErrorCode = (code: number) => {
  const index = selectedErrorCodes.value.indexOf(code)
  if (index !== -1) {
    selectedErrorCodes.value.splice(index, 1)
  }
}

const addTempUnschedRule = (preset?: Omit<TempUnschedRuleForm, 'stream_timing_explicit'>) => {
  if (preset) {
    tempUnschedRules.value.push({ ...preset, stream_timing_explicit: true })
    return
  }
  tempUnschedRules.value.push({
    error_code: null,
    keywords: '',
    duration_minutes: 30,
    description: '',
    scope: 'model',
    stream_timing: 'before_stream',
    stream_timing_explicit: true,
    trigger_count: 1,
    trigger_window_minutes: 5
  })
}

function chooseTempUnschedStreamTiming(rule: TempUnschedRuleForm, timing: TempUnschedulableStreamTiming) {
  rule.stream_timing = timing
  rule.stream_timing_explicit = true
}

const removeTempUnschedRule = (index: number) => {
  tempUnschedRules.value.splice(index, 1)
}

const moveTempUnschedRule = (index: number, direction: number) => {
  const target = index + direction
  if (target < 0 || target >= tempUnschedRules.value.length) return
  const rules = tempUnschedRules.value
  const current = rules[index]
  rules[index] = rules[target]
  rules[target] = current
}

const buildTempUnschedRules = (rules: TempUnschedRuleForm[]) => {
  const out: Array<{
    error_code: number
    keywords: string[]
    duration_minutes: number
    description: string
    scope: TempUnschedulableScope
    stream_timing?: TempUnschedulableStreamTiming
    trigger_count: number
    trigger_window_minutes: number
  }> = []

  for (const rule of rules) {
    const errorCode = Number(rule.error_code)
    const duration = Number(rule.duration_minutes)
    const keywords = splitTempUnschedKeywords(rule.keywords)
    if (!Number.isFinite(errorCode) || errorCode < 100 || errorCode > 599) {
      continue
    }
    if (!Number.isFinite(duration) || duration <= 0) {
      continue
    }
    if (keywords.length === 0) {
      continue
    }
    const next: (typeof out)[number] = {
      error_code: Math.trunc(errorCode),
      keywords,
      duration_minutes: Math.trunc(duration),
      description: rule.description.trim(),
      scope: rule.scope,
      trigger_count: resolveTempUnschedTriggerCount(rule.trigger_count),
      trigger_window_minutes: resolveTempUnschedTriggerWindow(rule.trigger_window_minutes)
    }
    if (rule.stream_timing_explicit) {
      next.stream_timing = rule.stream_timing === 'after_stream' ? 'after_stream' : 'before_stream'
    }
    out.push(next)
  }

  return out
}

const applyTempUnschedConfig = (credentials: Record<string, unknown>) => {
  if (!tempUnschedEnabled.value) {
    delete credentials.temp_unschedulable_enabled
    delete credentials.temp_unschedulable_rules
    return true
  }

  const rules = buildTempUnschedRules(tempUnschedRules.value)
  if (rules.length === 0) {
    appStore.showError(t('admin.accounts.tempUnschedulable.rulesInvalid'))
    return false
  }

  credentials.temp_unschedulable_enabled = true
  credentials.temp_unschedulable_rules = rules
  return true
}


function supportsAccountSchedulingThresholdOverridePlatform(platform: Account['platform'] | undefined) {
  // 与后端 AllowedSchedulingThresholdPlatforms 共用同一清单（系统设置页也用这份），
  // 避免前端入口与后端白名单再次漂移。
  if (!platform) return false
  return (SCHEDULING_THRESHOLD_PLATFORMS as readonly string[]).includes(platform)
}

function normalizeAccountSchedulingThresholdOverride(value: unknown): number | null {
  if (value === null || value === undefined || value === '') {
    return null
  }
  const numeric = Number(value)
  if (!Number.isFinite(numeric)) {
    return null
  }
  const integer = Math.trunc(numeric)
  if (integer < 1 || integer > 100) {
    return null
  }
  return integer
}

function clampAccountSchedulingThresholdOverride(value: unknown): number {
  return Math.min(100, Math.max(1, Math.trunc(Number(value) || 100)))
}

function loadAccountSchedulingThresholdOverride(
  platform: Account['platform'] | undefined,
  credentials: Record<string, unknown> | undefined
) {
  if (!supportsAccountSchedulingThresholdOverridePlatform(platform)) {
    accountSchedulingThresholdOverrideEnabled.value = false
    accountSchedulingThresholdOverrideValue.value = 100
    return
  }
  const value = normalizeAccountSchedulingThresholdOverride(
    credentials?.[ACCOUNT_SCHEDULING_THRESHOLD_CREDENTIAL_KEY]
  )
  accountSchedulingThresholdOverrideEnabled.value = value !== null
  accountSchedulingThresholdOverrideValue.value = value ?? 100
}

const applyAccountSchedulingThresholdOverridePatch = (
  credentials: Record<string, unknown>,
  currentCredentials: Record<string, unknown>,
  platform: Account['platform'] | undefined = editingAccount.value?.platform
) => {
  if (!supportsAccountSchedulingThresholdOverridePlatform(platform)) {
    return
  }
  const current = normalizeAccountSchedulingThresholdOverride(
    currentCredentials[ACCOUNT_SCHEDULING_THRESHOLD_CREDENTIAL_KEY]
  )
  if (isOllamaCreditsAccount.value) {
    if (current !== null) {
      credentials[ACCOUNT_SCHEDULING_THRESHOLD_CREDENTIAL_KEY] = null
    } else {
      delete credentials[ACCOUNT_SCHEDULING_THRESHOLD_CREDENTIAL_KEY]
    }
    return
  }
  if (!accountSchedulingThresholdOverrideEnabled.value) {
    if (current !== null) {
      credentials[ACCOUNT_SCHEDULING_THRESHOLD_CREDENTIAL_KEY] = null
    }
    return
  }
  const next = clampAccountSchedulingThresholdOverride(accountSchedulingThresholdOverrideValue.value)
  if (current !== next) {
    credentials[ACCOUNT_SCHEDULING_THRESHOLD_CREDENTIAL_KEY] = next
  }
}

function loadTempUnschedRules(credentials?: Record<string, unknown>) {
  tempUnschedEnabled.value = credentials?.temp_unschedulable_enabled === true
  const rawRules = credentials?.temp_unschedulable_rules
  if (!Array.isArray(rawRules)) {
    tempUnschedRules.value = []
    return
  }

  tempUnschedRules.value = rawRules.map((rule) => {
    const entry = rule as Record<string, unknown>
    const errorCode = toPositiveNumber(entry.error_code)
    return {
      error_code: errorCode,
      keywords: formatTempUnschedKeywords(entry.keywords),
      duration_minutes: toPositiveNumber(entry.duration_minutes),
      description: typeof entry.description === 'string' ? entry.description : '',
      scope: resolveTempUnschedScope(entry.scope, errorCode),
      stream_timing: explicitTempUnschedStreamTiming(entry.stream_timing) ?? resolveTempUnschedStreamTiming(entry.stream_timing, errorCode),
      stream_timing_explicit: explicitTempUnschedStreamTiming(entry.stream_timing) !== null,
      trigger_count: resolveTempUnschedTriggerCount(entry.trigger_count),
      trigger_window_minutes: resolveTempUnschedTriggerWindow(entry.trigger_window_minutes)
    }
  })
}

// Load quota control settings from account (Anthropic OAuth/SetupToken only)
function loadQuotaControlSettings(account: Account) {
  // Reset all quota control state first
  windowCostEnabled.value = false
  windowCostLimit.value = null
  windowCostStickyReserve.value = null
  sessionLimitEnabled.value = false
  maxSessions.value = null
  sessionIdleTimeout.value = null
  rpmLimitEnabled.value = false
  baseRpm.value = null
  rpmStrategy.value = 'tiered'
  rpmStickyBuffer.value = null
  userMsgQueueMode.value = ''
  tlsFingerprintEnabled.value = false
  tlsFingerprintProfileId.value = null
  sessionIdMaskingEnabled.value = false
  cacheTTLOverrideEnabled.value = false
  cacheTTLOverrideTarget.value = '5m'
  customBaseUrlEnabled.value = false
  customBaseUrl.value = ''

  // OpenAI OAuth only uses the shared RPM fields; Anthropic uses the full quota controls below.
  if (account.platform === 'openai' && account.type === 'oauth') {
    // Preserve explicit zero (disabled), including when the DTO omits base_rpm.
    const savedRPM = account.extra?.base_rpm ?? account.base_rpm
    baseRpm.value = savedRPM == null ? 0 : Number(savedRPM)
    return
  }

  // Remaining quota control settings only apply to Anthropic accounts
  if (account.platform !== 'anthropic') {
    return
  }

  // Window cost / session limit only apply to Anthropic OAuth/SetupToken accounts
  if (account.type !== 'oauth' && account.type !== 'setup-token') {
    return
  }

  // Load from extra field (via backend DTO fields)
  if (account.window_cost_limit != null && account.window_cost_limit > 0) {
    windowCostEnabled.value = true
    windowCostLimit.value = account.window_cost_limit
    windowCostStickyReserve.value = account.window_cost_sticky_reserve ?? 10
  }

  if (account.max_sessions != null && account.max_sessions > 0) {
    sessionLimitEnabled.value = true
    maxSessions.value = account.max_sessions
    sessionIdleTimeout.value = account.session_idle_timeout_minutes ?? 5
  }

  // RPM limit
  if (account.base_rpm != null && account.base_rpm > 0) {
    rpmLimitEnabled.value = true
    baseRpm.value = account.base_rpm
    rpmStrategy.value = (account.rpm_strategy as 'tiered' | 'sticky_exempt') || 'tiered'
    rpmStickyBuffer.value = account.rpm_sticky_buffer ?? null
  }

  // UMQ mode（独立于 RPM 加载，防止编辑无 RPM 账号时丢失已有配置）
  userMsgQueueMode.value = account.user_msg_queue_mode ?? ''

  // Load TLS fingerprint setting
  if (account.enable_tls_fingerprint === true) {
    tlsFingerprintEnabled.value = true
  }
  tlsFingerprintProfileId.value = account.tls_fingerprint_profile_id ?? null

  // Load session ID masking setting
  if (account.session_id_masking_enabled === true) {
    sessionIdMaskingEnabled.value = true
  }

  // Load cache TTL override setting
  if (account.cache_ttl_override_enabled === true) {
    cacheTTLOverrideEnabled.value = true
    cacheTTLOverrideTarget.value = account.cache_ttl_override_target || '5m'
  }

  // Load custom base URL setting
  if (account.custom_base_url_enabled === true) {
    customBaseUrlEnabled.value = true
    customBaseUrl.value = account.custom_base_url || ''
  }
}

function formatTempUnschedKeywords(value: unknown) {
  if (Array.isArray(value)) {
    return value
      .filter((item): item is string => typeof item === 'string')
      .map((item) => item.trim())
      .filter((item) => item.length > 0)
      .join(', ')
  }
  if (typeof value === 'string') {
    return value
  }
  return ''
}

// 未设置 scope 的规则由后端按「401 账号级、其余模型级」处理，这里按同一规则回显，
// 保证打开再保存不改变规则行为。
function resolveTempUnschedScope(value: unknown, errorCode: number | null): TempUnschedulableScope {
  const scope = typeof value === 'string' ? value.trim().toLowerCase() : ''
  if (scope === 'account' || scope === 'model') {
    return scope
  }
  return errorCode === 401 ? 'account' : 'model'
}

function explicitTempUnschedStreamTiming(value: unknown): TempUnschedulableStreamTiming | null {
  const timing = typeof value === 'string' ? value.trim().toLowerCase() : ''
  if (timing === 'before_stream' || timing === 'after_stream') {
    return timing
  }
  return null
}

// 旧规则没有 stream_timing。表单仍按当前后端行为回显一个选项：
// 401/403/429/503/529 今天可以在部分流中途触发，其余错误码（含 502）不可以。
// 回显不等于迁移。未改这个选项时保存必须继续省略 stream_timing，
// 否则一次只改账号名的保存会把 Anthropic 529 旧规则写成 after_stream，
// 让原本不处理的流输出后 overloaded_error 开始冷却。
function resolveTempUnschedStreamTiming(value: unknown, errorCode: number | null): TempUnschedulableStreamTiming {
  const explicit = explicitTempUnschedStreamTiming(value)
  if (explicit) {
    return explicit
  }
  if (errorCode != null && [401, 403, 429, 503, 529].includes(errorCode)) {
    return 'after_stream'
  }
  return 'before_stream'
}

function resolveTempUnschedTriggerCount(value: unknown): number {
  const num = Number(value)
  if (!Number.isFinite(num) || num < 1) {
    return 1
  }
  return Math.min(1000, Math.trunc(num))
}

function resolveTempUnschedTriggerWindow(value: unknown): number {
  const num = Number(value)
  if (!Number.isFinite(num) || num < 1) {
    return 1
  }
  return Math.trunc(num)
}

const splitTempUnschedKeywords = (value: string) => {
  return value
    .split(/[,;]/)
    .map((item) => item.trim())
    .filter((item) => item.length > 0)
}

function toPositiveNumber(value: unknown) {
  const num = Number(value)
  if (!Number.isFinite(num) || num <= 0) {
    return null
  }
  return Math.trunc(num)
}

const needsMixedChannelCheck = () => editingAccount.value?.platform === 'antigravity' || editingAccount.value?.platform === 'anthropic'

const buildMixedChannelDetails = (resp?: CheckMixedChannelResponse) => {
  const details = resp?.details
  if (!details) {
    return null
  }
  return {
    groupName: details.group_name || 'Unknown',
    currentPlatform: details.current_platform || 'Unknown',
    otherPlatform: details.other_platform || 'Unknown'
  }
}

const clearMixedChannelDialog = () => {
  showMixedChannelWarning.value = false
  mixedChannelWarningDetails.value = null
  mixedChannelWarningRawMessage.value = ''
  mixedChannelWarningAction.value = null
}

const openMixedChannelDialog = (opts: {
  response?: CheckMixedChannelResponse
  message?: string
  onConfirm: () => Promise<void>
}) => {
  mixedChannelWarningDetails.value = buildMixedChannelDetails(opts.response)
  mixedChannelWarningRawMessage.value =
    opts.message || opts.response?.message || t('admin.accounts.failedToUpdate')
  mixedChannelWarningAction.value = opts.onConfirm
  showMixedChannelWarning.value = true
}

const withAntigravityConfirmFlag = (payload: Record<string, unknown>) => {
  if (needsMixedChannelCheck() && antigravityMixedChannelConfirmed.value) {
    return {
      ...payload,
      confirm_mixed_channel_risk: true
    }
  }
  const cloned = { ...payload }
  delete cloned.confirm_mixed_channel_risk
  return cloned
}

const ensureAntigravityMixedChannelConfirmed = async (onConfirm: () => Promise<void>): Promise<boolean> => {
  if (props.supplier || !needsMixedChannelCheck()) {
    return true
  }
  if (antigravityMixedChannelConfirmed.value) {
    return true
  }
  if (!editingAccount.value) {
    return false
  }

  try {
    const result = await adminAPI.accounts.checkMixedChannelRisk({
      platform: editingAccount.value.platform,
      group_ids: form.group_ids,
      account_id: editingAccount.value.id
    })
    if (!result.has_risk) {
      return true
    }
    openMixedChannelDialog({
      response: result,
      onConfirm: async () => {
        antigravityMixedChannelConfirmed.value = true
        await onConfirm()
      }
    })
    return false
  } catch (error: any) {
    appStore.showError(error.message || t('admin.accounts.failedToUpdate'))
    return false
  }
}

const formatDateTimeLocal = formatDateTimeLocalInput
const parseDateTimeLocal = parseDateTimeLocalInput

// Methods
const handleClose = () => {
  antigravityMixedChannelConfirmed.value = false
  clearMixedChannelDialog()
  emit('close')
}

const persistGrokMediaEligibility = async (accountID: number, updatedAccount: Account): Promise<Account> => {
  if (
    !isGrokOAuthAccount.value ||
    grokMediaEligibilityMode.value === grokMediaEligibilityInitialMode.value ||
    typeof adminAPI.accounts.updateGrokMediaEligibility !== 'function'
  ) {
    return updatedAccount
  }

  try {
    const state = await adminAPI.accounts.updateGrokMediaEligibility(accountID, grokMediaEligibilityMode.value)
    grokMediaEligibilityState.value = state
    grokMediaEligibilityInitialMode.value = state.mode
    const nextExtra = { ...((updatedAccount.extra as Record<string, unknown> | undefined) || {}) }
    if (state.mode === 'auto') {
      delete nextExtra.grok_media_eligible
    } else {
      nextExtra.grok_media_eligible = state.mode === 'enabled'
    }
    updatedAccount.extra = nextExtra
  } catch (error: any) {
    appStore.showError(t('admin.accounts.grokMediaEligibility.partialSave'))
    try {
      const state = await loadGrokMediaEligibility(accountID)
      if (state) {
        const nextExtra = { ...((updatedAccount.extra as Record<string, unknown> | undefined) || {}) }
        if (state.mode === 'auto') delete nextExtra.grok_media_eligible
        else nextExtra.grok_media_eligible = state.mode === 'enabled'
        updatedAccount.extra = nextExtra
      }
    } catch {
      // The original save result remains useful even when the refresh fails.
    }
  }
  return updatedAccount
}

// 账号已保存后再同步自动开启 BPS 规则；规则失败只提示，不影响账号本身的保存结果。
const saveAutoBPSRule = async (accountID: number) => {
  try {
    await autoBPS.saveFor(accountID)
  } catch (error) {
    appStore.showWarning(t('admin.accounts.openai.autoBPSSaveFailed', { error: extractApiErrorMessage(error, t('common.error')) }), 8000)
  }
}

const submitUpdateAccount = async (accountID: number, updatePayload: Record<string, unknown>) => {
  if (releaseInitialModelSelection.value) {
    updatePayload.credentials = { ...(updatePayload.credentials as Record<string, unknown> ?? editingAccount.value?.credentials), oauth_initial_selected_models: null }
  }
  submitting.value = true
  try {
    let updatedAccount = props.supplier
      ? await supplierAccounts.update(editingAccount.value!, updatePayload, terms.value)
      : await adminAPI.accounts.update(accountID, withAntigravityConfirmFlag(updatePayload))
    if (!props.supplier) updatedAccount = await persistGrokMediaEligibility(accountID, updatedAccount)
    appStore.showSuccess(t('admin.accounts.accountUpdated'))
    if (autoBPSSupported.value) await saveAutoBPSRule(accountID)
    emit('updated', updatedAccount)
    handleClose()
  } catch (error: any) {
    if (error.status === 409 && error.error === 'mixed_channel_warning' && needsMixedChannelCheck()) {
      openMixedChannelDialog({
        message: error.message,
        onConfirm: async () => {
          antigravityMixedChannelConfirmed.value = true
          await submitUpdateAccount(accountID, updatePayload)
        }
      })
      return
    }
    appStore.showError(error.message || t('admin.accounts.failedToUpdate'))
  } finally {
    submitting.value = false
  }
}

const handleSubmit = async () => {
  if (nativeIpv6.value?.allocating) return
  if (poolModeEnabled.value && !validPoolErrorGuard(poolErrorGuard.value)) {
    appStore.showError(t('admin.accounts.poolErrorGuard.invalid'))
    return
  }
  if (bpsDefaults.loading.value) return
  if (!editingAccount.value) return
  if (openaiProxySupported.value &&
    openaiProxyMode.value === 'request' && openaiProxyIds.value.length === 0) {
    appStore.showError(t('admin.accounts.openai.proxyRequired'))
    return
  }
  const accountID = editingAccount.value.id
  if (editingAccount.value.platform === 'openai' && editingAccount.value.type === 'oauth') {
    const rpm = baseRpm.value == null || String(baseRpm.value).trim() === '' ? 0 : Number(baseRpm.value)
    if (!Number.isInteger(rpm) || rpm < 0 || rpm > 10000) {
      appStore.showError(t('admin.accounts.quotaControl.rpmLimit.invalidLimit'))
      return
    }
    baseRpm.value = rpm
  }
  if (editingAccount.value.platform === 'openai' && editingAccount.value.type === 'oauth' && !isSparkShadow.value && (excelBPSEnabled.value || excelBPS403RecoveryPending.value) && excelBPSAutoDisableOn403.value && excelBPSAutoRecoverOn403.value && !isValidBPSRecoveryInterval(excelBPSRecoveryIntervalMinutes.value)) {
    appStore.showError(t('admin.accounts.openai.excelBPS403RecoveryIntervalInvalid'))
    return
  }
  if (editingAccount.value.platform === 'openai' && editingAccount.value.type === 'oauth' && !isSparkShadow.value && excelBPSEnabled.value && excelBPSAutoMoveOn403.value) {
    const target = Number(excelBPS403TargetGroupID.value)
    if (excelBPS403TargetGroupID.value === '' || !Number.isSafeInteger(target) || target < 0 ||
      !excelBPS403GroupOptions.value.some(option => option.value === target)) {
      appStore.showError(t('admin.accounts.openai.excelBPS403SelectTarget'))
      return
    }
  }
  const autoBPSError = autoBPSSupported.value ? autoBPS.validate() : ''
  if (autoBPSError) {
    appStore.showError(t(autoBPSError))
    return
  }

  if (form.status !== 'active' && form.status !== 'inactive' && form.status !== 'error') {
    appStore.showError(t('admin.accounts.pleaseSelectStatus'))
    return
  }
  if (
    editingAccount.value.platform === 'openai' &&
    editingAccount.value.type === 'oauth' &&
    !isSparkShadow.value &&
    autoResetCreditEnabled.value
  ) {
    if (!autoResetCredit5hSelected.value && !autoResetCredit7dSelected.value) {
      appStore.showError(t('admin.accounts.autoResetCredit.conditionRequired'))
      return
    }
    if (
      (autoResetCredit5hSelected.value && !isValidAutoResetThreshold(autoResetCredit5hThreshold.value)) ||
      (autoResetCredit7dSelected.value && !isValidAutoResetThreshold(autoResetCredit7dThreshold.value))
    ) {
      appStore.showError(t('admin.accounts.autoResetCredit.thresholdInvalid'))
      return
    }
  }

  const ollamaMonthlyCreditUsd = isOllamaCreditsAccount.value
    ? parseOllamaMonthlyCreditUsd(editOllamaMonthlyCreditUsd.value)
    : null
  if (isOllamaCreditsAccount.value && ollamaMonthlyCreditUsd === null) {
    appStore.showError(t('admin.accounts.ollamaCloud.accountMode.monthlyCreditUsdInvalid'))
    return
  }

  const updatePayload: Record<string, unknown> = { ...form }
  if (platformChanged.value) updatePayload.platform = editingAccount.value.platform
  // An unchanged OAuth status is a settings save, not an instruction to undo
  // an authentication failure or recovery that happened while the form was open.
  if (editingAccount.value.platform === 'openai' && editingAccount.value.type === 'oauth' && form.status === editingAccount.value.status) {
    delete updatePayload.status
  }
  try {
    if (authStore.isObserver) {
      delete updatePayload.proxy_id
    }
    // 后端期望 proxy_id: 0 表示清除代理，而不是 null
    if (updatePayload.proxy_id === null) {
      updatePayload.proxy_id = 0
    }
    if (form.expires_at === null) {
      updatePayload.expires_at = 0
    }
    // 数值字段允许清空编辑（清空后展示淡色默认占位 1），提交时统一归一化
    updatePayload.concurrency = resolveConcurrency(form.concurrency)
    updatePayload.priority = resolvePositiveIntInput(form.priority, 1)
    updatePayload.rate_multiplier = resolveNonNegativeNumberInput(form.rate_multiplier, 1)
    // load_factor: 空值/NaN/0/负数 时发送 0（后端约定 <= 0 = 清除）
    updatePayload.load_factor = resolveOptionalPositiveIntInput(form.load_factor) ?? 0
    updatePayload.auto_pause_on_expired = autoPauseOnExpired.value
    // 整体覆盖：只带仍勾选的分组，没有列出的分组由后端恢复为不限制
    updatePayload.group_allowed_models = buildGroupAllowedModelsPayload(form.group_ids, groupAllowedModels.value)
    if (editingAccount.value.type === 'apikey') {
      if (!props.supplier && form.name === editingAccount.value.name) delete updatePayload.name
      if (!props.supplier && form.notes === (editingAccount.value.notes || '')) delete updatePayload.notes
      updatePayload.upstream_billing_group_sync_enabled = upstreamGroupSyncEnabled.value
      updatePayload.upstream_billing_probe_enabled = upstreamBillingAutoProbeEnabled.value
      updatePayload.upstream_billing_rate_sync_enabled = upstreamBillingRateSyncEnabled.value
      if (upstreamBillingRateSyncEnabled.value) {
        delete updatePayload.rate_multiplier
      }
    }

    // For apikey type, handle credentials update
    if (editingAccount.value.type === 'apikey') {
      const currentCredentials = (editingAccount.value.credentials as Record<string, unknown>) || {}
      const newBaseUrl = editBaseUrl.value.trim() || defaultBaseUrl.value
      const shouldApplyModelMapping = !isOpenAIModelRestrictionDisabled.value

      // Always update credentials for apikey type to handle model mapping changes
      const newCredentials: Record<string, unknown> = {
        ...currentCredentials,
        base_url: newBaseUrl
      }

      // 国产供应商：模式与协议写入凭据（决定额度/余额探测与转发端点/格式）。
      if (isCNApiKeyAccount.value) {
        newCredentials.account_mode = currentOpenCodeOrCNMode()
        if (editingAccount.value.platform === 'ollama_cloud') {
          if (ollamaMonthlyCreditUsd !== null) newCredentials.monthly_credit_usd = ollamaMonthlyCreditUsd
          else delete newCredentials.monthly_credit_usd
        }
        newCredentials.api_protocol = editApiProtocol.value
        if (editApiProtocol.value === 'adaptive') {
          const defaults = defaultCNAdaptiveBaseUrls(adaptivePresetPlatform.value, currentOpenCodeOrCNMode())
          const protocolBaseUrls: Record<string, string> = {}
          for (const item of editAdaptiveProtocolOptions.value) {
            protocolBaseUrls[item.value] = (editAdaptiveBaseUrls.value[item.value] || defaults[item.value]).trim()
          }
          newCredentials.api_base_urls = protocolBaseUrls
          newCredentials.base_url = protocolBaseUrls.chat_completions
        } else {
          delete newCredentials.api_base_urls
        }
        if (providerRoutesByModel(editingAccount.value.platform)) {
          applyOpenCodeGoProtocolRules(newCredentials, editOpenCodeGoProtocolRules.value, 'edit')
        }
        // 智谱团队版 Coding Plan：组织/项目 ID 写入凭据（非空才写，清空即移除回落个人版路径）
        if (editingAccount.value.platform === 'zhipu') {
          const org = editZhipuOrganization.value.trim()
          const project = editZhipuProject.value.trim()
          if (org) {
            newCredentials.zhipu_organization = org
            if (project) newCredentials.zhipu_project = project
            else delete newCredentials.zhipu_project
          } else {
            delete newCredentials.zhipu_organization
            delete newCredentials.zhipu_project
          }
        }
      }

      if (editingAccount.value.platform === 'qwen') {
        applyQwenCacheSettings(newCredentials, qwenSessionCache.value, qwenStrictAffinity.value)
      }

      // Handle API key
      // 后端响应已脱敏：currentCredentials 不会再包含 api_key 原文。
      // 用户填入新值则覆盖；留空时优先看 credentials_status.has_api_key；
      // 若后端尚未升级（无 credentials_status），回退读旧结构 currentCredentials.api_key。
      // 两者都无才报错。
      const hasExistingApiKey =
        editingAccount.value.credentials_status?.has_api_key ?? Boolean(currentCredentials.api_key)
      if (editApiKey.value.trim()) {
        newCredentials.api_key = editApiKey.value.trim()
      } else if (!hasExistingApiKey) {
        appStore.showError(t('admin.accounts.apiKeyIsRequired'))
        return
      }

      // Add model mapping if configured（OpenAI 开启自动透传时保留现有映射，不再编辑）
      if (shouldApplyModelMapping) {
        const modelMapping = buildModelRestrictionMapping()
        if (modelMapping) {
          newCredentials.model_mapping = modelMapping
        } else {
          delete newCredentials.model_mapping
        }
      } else if (currentCredentials.model_mapping) {
        newCredentials.model_mapping = currentCredentials.model_mapping
      }
      if (editingAccount.value.platform === 'openai') {
        applyOpenAIEndpointCapabilities(newCredentials)
        const compactModelMapping = buildModelMappingObject('mapping', [], openAICompactModelMappings.value)
        if (compactModelMapping) {
          newCredentials.compact_model_mapping = compactModelMapping
        } else {
          delete newCredentials.compact_model_mapping
        }
      }

      // Add pool mode if enabled
      if (poolModeEnabled.value) {
        applyPoolErrorGuard(newCredentials, true, poolErrorGuard.value)
        newCredentials.pool_mode = true
        newCredentials.pool_mode_retry_count = normalizePoolModeRetryCount(poolModeRetryCount.value)
        const parsedRetryStatusCodes = parsePoolModeRetryStatusCodes(poolModeRetryStatusCodesInput.value)
        if (parsedRetryStatusCodes.length > 0) {
          newCredentials.pool_mode_retry_status_codes = parsedRetryStatusCodes
        } else {
          delete newCredentials.pool_mode_retry_status_codes
        }
      } else {
        applyPoolErrorGuard(newCredentials, false, poolErrorGuard.value)
        delete newCredentials.pool_mode
        delete newCredentials.pool_mode_retry_count
        delete newCredentials.pool_mode_retry_status_codes
      }

      applyExplicitCacheUpstreamCredentials(
        newCredentials,
        editingAccount.value.platform === 'gemini' && !isOfficialGeminiBaseUrl(editBaseUrl.value) && explicitCacheUpstreamEnabled.value,
        explicitCacheUpstreamMaxTTL.value
      )
      if (editingAccount.value.platform === 'gemini') applyGeminiUpstreamProtocol(newCredentials, geminiUpstreamProtocol.value, geminiUpstreamURLs.value, editBaseUrl.value)

      // Add custom error codes if enabled
      if (customErrorCodesEnabled.value) {
        newCredentials.custom_error_codes_enabled = true
        newCredentials.custom_error_codes = [...selectedErrorCodes.value]
      } else {
        delete newCredentials.custom_error_codes_enabled
        delete newCredentials.custom_error_codes
      }

      // Add header override if enabled for this API-key platform
      if (isHeaderOverrideCapable(editingAccount.value.platform, 'apikey')) {
        if (headerOverrideEnabled.value) {
          const headerError = validateHeaderOverrideRows(headerOverrideRows.value, {
            allowVariables: headerOverrideAllowVariables.value
          })
          if (headerError) {
            appStore.showError(t(`admin.accounts.headerOverride.${headerError}`))
            return
          }
        }
        applyHeaderOverride(newCredentials, headerOverrideEnabled.value, headerOverrideRows.value, 'edit')
      }

      // Add intercept warmup requests setting
      applyInterceptWarmup(newCredentials, interceptWarmupRequests.value, 'edit')
      applyAccountSchedulingThresholdOverridePatch(newCredentials, currentCredentials)
      if (!applyTempUnschedConfig(newCredentials)) {
        return
      }

      updatePayload.credentials = newCredentials
    } else if (editingAccount.value.type === 'gateway') {
      updatePayload.credentials = {
        upstream_kind: gatewayKind.value,
        base_url: editBaseUrl.value.trim(),
        model_mapping: buildModelRestrictionMapping() ?? {},
        ...(editApiKey.value.trim() ? { api_key: editApiKey.value.trim() } : {})
      }
      if (gatewayKind.value === 'sub2api') updatePayload.upstream_billing_probe_enabled = upstreamBillingAutoProbeEnabled.value
    } else if (editingAccount.value.type === 'upstream') {
      const currentCredentials = (editingAccount.value.credentials as Record<string, unknown>) || {}
      const newCredentials: Record<string, unknown> = { ...currentCredentials }

      newCredentials.base_url = editBaseUrl.value.trim()

      if (editApiKey.value.trim()) {
        newCredentials.api_key = editApiKey.value.trim()
      }

      // Add intercept warmup requests setting
      applyInterceptWarmup(newCredentials, interceptWarmupRequests.value, 'edit')

      applyAccountSchedulingThresholdOverridePatch(newCredentials, currentCredentials)
      if (!applyTempUnschedConfig(newCredentials)) {
        return
      }

      updatePayload.credentials = newCredentials
    } else if ((editingAccount.value.platform === 'gemini' || editingAccount.value.platform === 'anthropic') && editingAccount.value.type === 'service_account') {
      const currentCredentials = (editingAccount.value.credentials as Record<string, unknown>) || {}
      const newCredentials: Record<string, unknown> = { ...currentCredentials }
      const credentialsStatus = editingAccount.value.credentials_status

      if (isVertexAPIKeyMode.value) {
        // API Key 已脱敏不再随 credentials 返回，存在性读 credentials_status；留空表示保留原 Key。
        const newApiKey = editVertexApiKey.value.trim()
        const hasExistingApiKey = credentialsStatus
          ? Boolean(credentialsStatus.has_api_key)
          : Boolean(currentCredentials.api_key)
        if (!newApiKey && !hasExistingApiKey) {
          appStore.showError(t('admin.accounts.vertexApiKeyRequired'))
          return
        }
        const projectId = editVertexProjectId.value.trim()
        if (projectId && !editVertexLocation.value.trim()) {
          appStore.showError(t('admin.accounts.vertexLocationRequired'))
          return
        }
        if (newApiKey) {
          newCredentials.api_key = newApiKey
        }
        if (projectId) {
          newCredentials.project_id = projectId
        } else {
          delete newCredentials.project_id
        }
        newCredentials.location = editVertexLocation.value.trim() || 'global'
      } else {
        if (!editVertexProjectId.value.trim()) {
          appStore.showError(t('admin.accounts.vertexSaJsonMissingProjectId'))
          return
        }
        if (!editVertexClientEmail.value.trim()) {
          appStore.showError(t('admin.accounts.vertexSaJsonMissingClientEmail'))
          return
        }
        if (!editVertexLocation.value.trim()) {
          appStore.showError(t('admin.accounts.vertexLocationRequired'))
          return
        }

        // SA JSON 已脱敏不再随 credentials 返回，存在性优先读 credentials_status。
        // 若后端尚未升级（无 credentials_status），回退读旧结构 service_account_json / service_account。
        const hasExistingServiceAccountJson = credentialsStatus
          ? Boolean(
              credentialsStatus.has_service_account_json || credentialsStatus.has_service_account
            )
          : Boolean(currentCredentials.service_account_json || currentCredentials.service_account)
        if (!hasExistingServiceAccountJson) {
          appStore.showError(t('admin.accounts.vertexSaJsonRequired'))
          return
        }
        newCredentials.project_id = editVertexProjectId.value.trim()
        newCredentials.client_email = editVertexClientEmail.value.trim()
        newCredentials.location = editVertexLocation.value.trim()
      }
      newCredentials.tier_id = 'vertex'

      // Add model mapping if configured
      const modelMapping = buildModelRestrictionMapping()
      if (modelMapping) {
        newCredentials.model_mapping = modelMapping
      } else {
        delete newCredentials.model_mapping
      }

      applyInterceptWarmup(newCredentials, interceptWarmupRequests.value, 'edit')
      applyAccountSchedulingThresholdOverridePatch(newCredentials, currentCredentials)
      if (!applyTempUnschedConfig(newCredentials)) {
        return
      }

      updatePayload.credentials = newCredentials
    } else if (editingAccount.value.type === 'bedrock') {
      const currentCredentials = (editingAccount.value.credentials as Record<string, unknown>) || {}
      const newCredentials: Record<string, unknown> = { ...currentCredentials }

      newCredentials.aws_region = editBedrockRegion.value.trim()
      if (editBedrockForceGlobal.value) {
        newCredentials.aws_force_global = 'true'
      } else {
        delete newCredentials.aws_force_global
      }

      if (isBedrockAPIKeyMode.value) {
        // API Key mode: only update api_key if user provided new value
        if (editBedrockApiKeyValue.value.trim()) {
          newCredentials.api_key = editBedrockApiKeyValue.value.trim()
        }
      } else {
        // SigV4 mode
        newCredentials.aws_access_key_id = editBedrockAccessKeyId.value.trim()
        if (editBedrockSecretAccessKey.value.trim()) {
          newCredentials.aws_secret_access_key = editBedrockSecretAccessKey.value.trim()
        }
        if (editBedrockSessionToken.value.trim()) {
          newCredentials.aws_session_token = editBedrockSessionToken.value.trim()
        }
      }

      // Pool mode
      if (poolModeEnabled.value) {
        applyPoolErrorGuard(newCredentials, true, poolErrorGuard.value)
        newCredentials.pool_mode = true
        newCredentials.pool_mode_retry_count = normalizePoolModeRetryCount(poolModeRetryCount.value)
        const parsedRetryStatusCodes = parsePoolModeRetryStatusCodes(poolModeRetryStatusCodesInput.value)
        if (parsedRetryStatusCodes.length > 0) {
          newCredentials.pool_mode_retry_status_codes = parsedRetryStatusCodes
        } else {
          delete newCredentials.pool_mode_retry_status_codes
        }
      } else {
        applyPoolErrorGuard(newCredentials, false, poolErrorGuard.value)
        delete newCredentials.pool_mode
        delete newCredentials.pool_mode_retry_count
        delete newCredentials.pool_mode_retry_status_codes
      }

      // Model mapping
      const modelMapping = buildModelRestrictionMapping()
      if (modelMapping) {
        newCredentials.model_mapping = modelMapping
      } else {
        delete newCredentials.model_mapping
      }

      applyInterceptWarmup(newCredentials, interceptWarmupRequests.value, 'edit')
      applyAccountSchedulingThresholdOverridePatch(newCredentials, currentCredentials)
      if (!applyTempUnschedConfig(newCredentials)) {
        return
      }

      updatePayload.credentials = newCredentials
    } else {
      // For oauth/setup-token types, only update intercept_warmup_requests if changed
      const currentCredentials = (editingAccount.value.credentials as Record<string, unknown>) || {}
      const newCredentials: Record<string, unknown> = { ...currentCredentials }

      applyInterceptWarmup(newCredentials, interceptWarmupRequests.value, 'edit')
      applyAccountSchedulingThresholdOverridePatch(newCredentials, currentCredentials)
      if (!applyTempUnschedConfig(newCredentials)) {
        return
      }

      updatePayload.credentials = newCredentials
    }

    // OpenAI/Grok OAuth: persist model mapping to credentials
    if ((editingAccount.value.platform === 'openai' || editingAccount.value.platform === 'grok') && editingAccount.value.type === 'oauth') {
      const currentCredentials = isSparkShadow.value
        ? {}
        : (updatePayload.credentials as Record<string, unknown>) ||
          ((editingAccount.value.credentials as Record<string, unknown>) || {})
      const newCredentials: Record<string, unknown> = { ...currentCredentials }
      if (editingAccount.value.platform === 'openai') {
        applyOpenAIModelMappingCredentials(newCredentials)
      } else {
        const modelMapping = buildModelRestrictionMapping()
        if (modelMapping) {
          newCredentials.model_mapping = modelMapping
        } else {
          delete newCredentials.model_mapping
        }
      }

      updatePayload.credentials = newCredentials
    }

    // Grok OAuth: 自定义上游地址 + 请求头覆写。base_url 仅改写转发端点，
    // OAuth 授权与令牌刷新链路不读取该值；关闭开关即恢复默认官方网关。
    if (editingAccount.value.platform === 'grok' && editingAccount.value.type === 'oauth') {
      const currentCredentials =
        (updatePayload.credentials as Record<string, unknown>) ||
        ((editingAccount.value.credentials as Record<string, unknown>) || {})
      const newCredentials: Record<string, unknown> = { ...currentCredentials }

      if (grokOAuthCustomBaseUrlEnabled.value) {
        const trimmedBaseUrl = grokOAuthBaseUrl.value.trim()
        if (!trimmedBaseUrl) {
          appStore.showError(t('admin.accounts.grokCustomBaseUrl.required'))
          return
        }
        if (!/^https?:\/\//i.test(trimmedBaseUrl)) {
          appStore.showError(t('admin.accounts.grokCustomBaseUrl.invalid'))
          return
        }
        newCredentials.base_url = trimmedBaseUrl
      } else {
        delete newCredentials.base_url
      }

      if (headerOverrideEnabled.value) {
        const headerError = validateHeaderOverrideRows(headerOverrideRows.value, {
            allowVariables: headerOverrideAllowVariables.value
          })
        if (headerError) {
          appStore.showError(t(`admin.accounts.headerOverride.${headerError}`))
          return
        }
      }
      applyHeaderOverride(newCredentials, headerOverrideEnabled.value, headerOverrideRows.value, 'edit')

      updatePayload.credentials = newCredentials

      const newExtra: Record<string, unknown> = {
        ...((editingAccount.value.extra as Record<string, unknown>) || {})
      }
      // Persist both states so a disabled account remains opted out when the
      // backend applies the default-enabled policy to missing values.
      newExtra[GROK_CLIENT_TOOL_CACHE_EXTRA_KEY] = grokClientToolCacheEnabled.value
      updatePayload.extra = newExtra
    }

    if (editingAccount.value.platform === 'grok') {
      updatePayload.extra = {
        ...((editingAccount.value.extra as Record<string, unknown>) || {}),
        ...((updatePayload.extra as Record<string, unknown>) || {}),
        [GROK_SKIP_FORBIDDEN_PAUSE_EXTRA_KEY]: grokSkipForbiddenPause.value,
        [GROK_SKIP_SERVER_ERROR_PAUSE_EXTRA_KEY]: grokSkipServerErrorPause.value
      }
    }

    // OpenAI: 手动覆盖订阅档位 plan_type（Plus / Pro 20x / Pro 5x / Business Standard / Business Premium / Free）。
    // 仅 OAuth 非影子账号：
    // 影子账号凭据由母账号管理(且后端会 sanitize),setup-token 无订阅调度语义。
    if (editingAccount.value.platform === 'openai' && editingAccount.value.type === 'oauth' && !isSparkShadow.value) {
      const currentCredentials = (updatePayload.credentials as Record<string, unknown>) ||
        ((editingAccount.value.credentials as Record<string, unknown>) || {})
      updatePayload.credentials = applyPlanType({ ...currentCredentials }, editPlanType.value)
    }

    // Antigravity: persist model mapping to credentials (applies to all antigravity types)
    // Antigravity 只支持映射模式
    if (editingAccount.value.platform === 'antigravity') {
      const currentCredentials = (updatePayload.credentials as Record<string, unknown>) ||
        ((editingAccount.value.credentials as Record<string, unknown>) || {})
      const newCredentials: Record<string, unknown> = { ...currentCredentials }
      if (editingAccount.value.type === 'oauth') {
        applyAntigravityProjectID(newCredentials, antigravityProjectId.value, 'edit')
      }

      // 移除旧字段
      delete newCredentials.model_whitelist
      delete newCredentials.model_mapping

      // 只使用映射模式
      const antigravityModelMapping = buildModelMappingObject(
        'mapping',
        [],
        antigravityModelMappings.value
      )
      if (antigravityModelMapping) {
        newCredentials.model_mapping = antigravityModelMapping
      }

      updatePayload.credentials = newCredentials
    }

    // For antigravity accounts, handle mixed_scheduling and allow_overages in extra
    if (editingAccount.value.platform === 'antigravity') {
      const currentExtra = (editingAccount.value.extra as Record<string, unknown>) || {}
      const newExtra: Record<string, unknown> = { ...currentExtra }
      if (mixedScheduling.value) {
        newExtra.mixed_scheduling = true
      } else {
        delete newExtra.mixed_scheduling
      }
      if (allowOverages.value) {
        newExtra.allow_overages = true
      } else {
        delete newExtra.allow_overages
      }
      updatePayload.extra = newExtra
    }

    // For Anthropic OAuth/SetupToken accounts, handle quota control settings in extra
    if (editingAccount.value.platform === 'anthropic' && (editingAccount.value.type === 'oauth' || editingAccount.value.type === 'setup-token')) {
      const currentExtra = (updatePayload.extra as Record<string, unknown>) || (editingAccount.value.extra as Record<string, unknown>) || {}
      const newExtra: Record<string, unknown> = { ...currentExtra }

      // Window cost limit settings
      if (windowCostEnabled.value && windowCostLimit.value != null && windowCostLimit.value > 0) {
        newExtra.window_cost_limit = windowCostLimit.value
        newExtra.window_cost_sticky_reserve = windowCostStickyReserve.value ?? 10
      } else {
        delete newExtra.window_cost_limit
        delete newExtra.window_cost_sticky_reserve
      }

      // Session limit settings
      if (sessionLimitEnabled.value && maxSessions.value != null && maxSessions.value > 0) {
        newExtra.max_sessions = maxSessions.value
        newExtra.session_idle_timeout_minutes = sessionIdleTimeout.value ?? 5
      } else {
        delete newExtra.max_sessions
        delete newExtra.session_idle_timeout_minutes
      }

      applyAccountRPMSettings(newExtra, {
        enabled: rpmLimitEnabled.value,
        baseRpm: baseRpm.value,
        strategy: rpmStrategy.value,
        stickyBuffer: rpmStickyBuffer.value
      })

      // UMQ mode（独立于 RPM 保存）
      if (userMsgQueueMode.value) {
        newExtra.user_msg_queue_mode = userMsgQueueMode.value
      } else {
        delete newExtra.user_msg_queue_mode
      }
      delete newExtra.user_msg_queue_enabled  // 清理旧字段

      // TLS fingerprint setting
      if (tlsFingerprintEnabled.value) {
        newExtra.enable_tls_fingerprint = true
        if (tlsFingerprintProfileId.value) {
          newExtra.tls_fingerprint_profile_id = tlsFingerprintProfileId.value
        } else {
          delete newExtra.tls_fingerprint_profile_id
        }
      } else {
        delete newExtra.enable_tls_fingerprint
        delete newExtra.tls_fingerprint_profile_id
      }

      // Session ID masking setting
      if (sessionIdMaskingEnabled.value) {
        newExtra.session_id_masking_enabled = true
      } else {
        delete newExtra.session_id_masking_enabled
      }

      // Cache TTL override setting
      if (cacheTTLOverrideEnabled.value) {
        newExtra.cache_ttl_override_enabled = true
        newExtra.cache_ttl_override_target = cacheTTLOverrideTarget.value
      } else {
        delete newExtra.cache_ttl_override_enabled
        delete newExtra.cache_ttl_override_target
      }

      // Custom base URL relay setting
      if (customBaseUrlEnabled.value && customBaseUrl.value.trim()) {
        newExtra.custom_base_url_enabled = true
        newExtra.custom_base_url = customBaseUrl.value.trim()
      } else {
        delete newExtra.custom_base_url_enabled
        delete newExtra.custom_base_url
      }

      updatePayload.extra = newExtra
    }

    // For Anthropic API Key accounts, handle passthrough mode + web search emulation in extra
    if (editingAccount.value.platform === 'anthropic' && editingAccount.value.type === 'apikey') {
      const currentExtra = (updatePayload.extra as Record<string, unknown>) || (editingAccount.value.extra as Record<string, unknown>) || {}
      const newExtra: Record<string, unknown> = { ...currentExtra }
      if (anthropicPassthroughEnabled.value) {
        newExtra.anthropic_passthrough = true
      } else {
        delete newExtra.anthropic_passthrough
      }
      if (anthropicStripClaudeCodeIdentityEnabled.value) {
        newExtra.anthropic_strip_claude_code_identity = true
      } else {
        delete newExtra.anthropic_strip_claude_code_identity
      }
      if (cacheTtlBillingFromRequestEnabled.value) {
        newExtra.cache_ttl_billing_from_request = true
      } else {
        delete newExtra.cache_ttl_billing_from_request
      }
      if (anthropicMimicClaudeCodeEnabled.value) {
        newExtra.anthropic_mimic_claude_code = true
      } else {
        delete newExtra.anthropic_mimic_claude_code
      }
      if (anthropicMimicClaudeCodeEnabled.value && anthropicMimicClaudeCodeDeductTokens.value) {
        newExtra.anthropic_mimic_claude_code_deduct_tokens = true
      } else {
        delete newExtra.anthropic_mimic_claude_code_deduct_tokens
      }
      if (anthropicAPIKeyAuthScheme.value === 'authorization_bearer') {
        newExtra.anthropic_apikey_auth_scheme = 'authorization_bearer'
      } else {
        delete newExtra.anthropic_apikey_auth_scheme
      }
      if (webSearchEmulationMode.value === 'default') {
        delete newExtra.web_search_emulation
      } else {
        newExtra.web_search_emulation = webSearchEmulationMode.value
      }
      updatePayload.extra = newExtra
    }

    // For OpenAI OAuth/SetupToken/API Key accounts, handle passthrough mode in extra
    if (editingAccount.value.platform === 'openai' && (editingAccount.value.type === 'oauth' || editingAccount.value.type === 'setup-token' || editingAccount.value.type === 'apikey')) {
      const currentExtra = (editingAccount.value.extra as Record<string, unknown>) || {}
      const newExtra: Record<string, unknown> = { ...currentExtra }
      if (editingAccount.value.type === 'oauth' && !isSparkShadow.value) newExtra.openai_siwc = siwcEnabled.value
      newExtra.openai_request_timezone = openAIRequestTimezone.value
      if (editingAccount.value.type === 'apikey') {
        newExtra.extra_image_models = parseExtraImageModels(extraImageModels.value)
        newExtra.extra_image_model_prefixes = parseExtraImageModels(extraImageModelPrefixes.value)
      }
      if (editingAccount.value.type === 'oauth') {
        applyAccountRPMSettings(newExtra, {
          enabled: baseRpm.value !== 0,
          baseRpm: baseRpm.value,
          strict: true
        })
      }
      const hadCodexCLIOnlyEnabled = currentExtra.codex_cli_only === true
      const hadCodexRequestCompression = currentExtra.codex_request_compression === true
      if (editingAccount.value.type === 'oauth' && !isSparkShadow.value && excelBPSEnabled.value) {
        newExtra.openai_excel_bps = true
        newExtra.openai_excel_bps_config_mode = excelBPSMode.value
        if (excelBPSAllModels.value) {
          delete newExtra.openai_excel_bps_models
        } else {
          newExtra.openai_excel_bps_models = [...new Set(excelBPSModels.value.map(model => model.trim()).filter(Boolean))]
        }
      } else {
        delete newExtra.openai_excel_bps
        delete newExtra.openai_excel_bps_config_mode
        delete newExtra.openai_excel_bps_models
      }
      if (newExtra.openai_excel_bps === true && excelBPSMihomo.value && excelBPSProxySource.value === 'ip_pool') {
        newExtra.openai_excel_bps_proxy_source = 'ip_pool'
      } else {
        delete newExtra.openai_excel_bps_proxy_source
      }
      if (newExtra.openai_excel_bps === true && excelBPSMihomo.value) {
        newExtra.openai_excel_bps_mihomo = true
      } else {
        delete newExtra.openai_excel_bps_mihomo
      }
      if (openaiProxySupported.value) {
        newExtra.openai_proxy_mode = openaiProxyMode.value
        newExtra.openai_proxy_ids = [...openaiProxyIds.value]
      } else {
        delete newExtra.openai_proxy_mode
        delete newExtra.openai_proxy_ids
      }
      if (newExtra.openai_excel_bps === true && excelBPSCacheCreationAsInput.value) {
        newExtra.openai_excel_bps_cache_creation_as_input = true
      } else {
        delete newExtra.openai_excel_bps_cache_creation_as_input
      }
      if (newExtra.openai_excel_bps === true && excelBPSOmitUnsupportedTools.value) {
        newExtra.openai_excel_bps_omit_unsupported_tools = true
      } else {
        delete newExtra.openai_excel_bps_omit_unsupported_tools
      }
      if (newExtra.openai_excel_bps === true && excelBPSWebSearch.value) {
        newExtra.openai_excel_bps_web_search = true
        newExtra.openai_excel_bps_web_search_auto = excelBPSWebSearchAuto.value
      } else {
        delete newExtra.openai_excel_bps_web_search
        delete newExtra.openai_excel_bps_web_search_auto
      }
      if (newExtra.openai_excel_bps === true && excelBPSIgnoreEncryptedContent.value) {
        newExtra.openai_excel_bps_ignore_encrypted_content = true
      } else {
        delete newExtra.openai_excel_bps_ignore_encrypted_content
      }
      // Preserve hidden routing options when editing a 403-disabled account.
      const preserveDisabledBPS = editingAccount.value.type === 'oauth' && !isSparkShadow.value &&
        !excelBPSEnabled.value && excelBPS403RecoveryPending.value
      if (preserveDisabledBPS) {
        for (const key of ['openai_excel_bps_config_mode', 'openai_excel_bps_models', 'openai_excel_bps_mihomo', 'openai_excel_bps_proxy_source',
          'openai_excel_bps_cache_creation_as_input', 'openai_excel_bps_omit_unsupported_tools',
          'openai_excel_bps_ignore_encrypted_content', 'openai_excel_bps_web_search', 'openai_excel_bps_web_search_auto']) {
          if (Object.prototype.hasOwnProperty.call(currentExtra, key)) newExtra[key] = currentExtra[key]
          else delete newExtra[key]
        }
      }
      if ((newExtra.openai_excel_bps === true || preserveDisabledBPS) && excelBPSAutoDisableOn403.value) {
        newExtra.openai_excel_bps_auto_disable_on_403 = true
      } else {
        delete newExtra.openai_excel_bps_auto_disable_on_403
      }
      if (newExtra.openai_excel_bps === true || preserveDisabledBPS) {
        newExtra.openai_excel_bps_403_recovery_interval_minutes = bpsRecoveryIntervalOrDefault(excelBPSRecoveryIntervalMinutes.value)
      }
      if ((newExtra.openai_excel_bps === true || preserveDisabledBPS) && excelBPSAutoDisableOn403.value && excelBPSAutoRecoverOn403.value) {
        newExtra.openai_excel_bps_auto_recover_on_403 = true
      } else {
        delete newExtra.openai_excel_bps_auto_recover_on_403
      }
      if ((newExtra.openai_excel_bps === true || preserveDisabledBPS) && excelBPSAutoMoveOn403.value) {
        newExtra.openai_excel_bps_auto_move_on_403 = true
        newExtra.openai_excel_bps_403_target_group_id = Number(excelBPS403TargetGroupID.value)
      } else {
        delete newExtra.openai_excel_bps_auto_move_on_403
        delete newExtra.openai_excel_bps_403_target_group_id
      }
      if (editingAccount.value.type === 'oauth' || editingAccount.value.type === 'setup-token') {
        newExtra.openai_oauth_responses_websockets_v2_mode = openaiOAuthResponsesWebSocketV2Mode.value
        newExtra.openai_oauth_responses_websockets_v2_enabled = isOpenAIWSModeEnabled(openaiOAuthResponsesWebSocketV2Mode.value)
      } else if (editingAccount.value.type === 'apikey') {
        newExtra.openai_apikey_responses_websockets_v2_mode = openaiAPIKeyResponsesWebSocketV2Mode.value
        newExtra.openai_apikey_responses_websockets_v2_enabled = isOpenAIWSModeEnabled(openaiAPIKeyResponsesWebSocketV2Mode.value)
      }
      if (editingAccount.value.type === 'oauth' && openaiOAuthWSSSEAcceleration.value) {
        newExtra.openai_oauth_ws_sse_acceleration = true
      } else {
        delete newExtra.openai_oauth_ws_sse_acceleration
      }
      delete newExtra.responses_websockets_v2_enabled
      delete newExtra.openai_ws_enabled
      if (editingAccount.value.type === 'apikey' && copilotSDKEnabled.value) {
        newExtra.openai_copilot_sdk = true
      } else {
        delete newExtra.openai_copilot_sdk
      }
      if (openaiPassthroughEnabled.value) {
        newExtra.openai_passthrough = true
      } else {
        delete newExtra.openai_passthrough
        delete newExtra.openai_oauth_passthrough
      }
      if (openaiPassthroughEnabled.value && openaiPassthroughModelFilterEnabled.value) {
        newExtra.openai_passthrough_model_filter = true
      } else {
        delete newExtra.openai_passthrough_model_filter
      }
      // 缺省即保留 namespace，不写空值，避免 extra 里堆积默认项
      if (editingAccount.value.type === 'oauth' && openaiFlattenNamespacesEnabled.value) {
        newExtra.openai_responses_flatten_namespaces = true
      } else {
        delete newExtra.openai_responses_flatten_namespaces
      }
      if (isSparkShadow.value) {
        delete newExtra.openai_long_context_billing_enabled
      } else {
        newExtra.openai_long_context_billing_enabled = openAILongContextBillingEnabled.value
      }
      if (editingAccount.value.type === 'apikey' && openAIResponseTierBillingEnabled.value) {
        newExtra.openai_response_tier_billing_enabled = true
      } else {
        delete newExtra.openai_response_tier_billing_enabled
      }
      if (editingAccount.value.type === 'apikey' && ignoreDefaultTierDowngrade.value) {
        newExtra[OPENAI_IGNORE_DEFAULT_SERVICE_TIER_DOWNGRADE_EXTRA_KEY] = true
      } else {
        delete newExtra[OPENAI_IGNORE_DEFAULT_SERVICE_TIER_DOWNGRADE_EXTRA_KEY]
      }
      if (openAICompactMode.value === 'auto') {
        delete newExtra.openai_compact_mode
      } else {
        newExtra.openai_compact_mode = openAICompactMode.value
      }
      if (editingAccount.value.type === 'oauth') {
        if (prismBrowserEnabled.value) {
          newExtra.openai_prism_browser = true
          newExtra.openai_prism_browser_models = prismSupportedModels.filter(model => prismBrowserModels.value.includes(model))
        } else {
          delete newExtra.openai_prism_browser
          delete newExtra.openai_prism_browser_models
        }
      }
		if (editingAccount.value.type === 'apikey') {
        if (!openAITextGenerationCapabilityEnabled.value || openAIResponsesMode.value === 'auto') {
          delete newExtra.openai_responses_mode
        } else {
          newExtra.openai_responses_mode = openAIResponsesMode.value
        }
        if (openAIAzureHeaders.value) {
          newExtra.openai_azure_response_headers = true
        } else {
          delete newExtra.openai_azure_response_headers
        }
        if (openAIImagesUrlToB64JsonEnabled.value) {
          newExtra.images_url_to_b64_json = true
        } else {
          delete newExtra.images_url_to_b64_json
        }
        if (webSearchEmulationMode.value === 'default') {
          delete newExtra.web_search_emulation
        } else {
          newExtra.web_search_emulation = webSearchEmulationMode.value
        }
		}
		if (autoPause5hThreshold.value != null && autoPause5hThreshold.value > 0) {
			newExtra.auto_pause_5h_threshold = autoPause5hThreshold.value / 100
		} else {
			delete newExtra.auto_pause_5h_threshold
		}
		if (autoPause7dThreshold.value != null && autoPause7dThreshold.value > 0) {
			newExtra.auto_pause_7d_threshold = autoPause7dThreshold.value / 100
		} else {
			delete newExtra.auto_pause_7d_threshold
		}
		if (autoPause5hDisabled.value) {
			newExtra.auto_pause_5h_disabled = true
		} else {
			delete newExtra.auto_pause_5h_disabled
		}
		if (autoPause7dDisabled.value) {
			newExtra.auto_pause_7d_disabled = true
		} else {
			delete newExtra.auto_pause_7d_disabled
		}
		if (editingAccount.value.type === 'oauth' && !isSparkShadow.value) {
			newExtra.auto_reset_credit_enabled = autoResetCreditEnabled.value
			newExtra.auto_reset_credit_5h_disabled = !autoResetCredit5hSelected.value
			newExtra.auto_reset_credit_7d_disabled = !autoResetCredit7dSelected.value
			const assignAutoResetThreshold = (
				key: 'auto_reset_credit_5h_threshold' | 'auto_reset_credit_7d_threshold',
				draft: number
			) => {
				const saved = editingAccount.value?.extra?.[key]
				if (isValidAutoResetThreshold(draft)) {
					newExtra[key] = draft / 100
				} else if (typeof saved === 'number' && isValidAutoResetThreshold(saved * 100)) {
					newExtra[key] = saved
				} else {
					delete newExtra[key]
				}
			}
			assignAutoResetThreshold('auto_reset_credit_5h_threshold', autoResetCredit5hThreshold.value)
			assignAutoResetThreshold('auto_reset_credit_7d_threshold', autoResetCredit7dThreshold.value)
		}
		// 运行态只允许后端服务更新，账号编辑不得回写旧状态。
		delete newExtra.codex_auto_reset_credit_state

		delete newExtra.codex_image_generation_bridge_enabled
      switch (codexImageToolMode.value) {
        case 'enabled':
        case 'disabled':
          newExtra.codex_image_generation_bridge = codexImageToolMode.value === 'enabled'
          delete newExtra.codex_image_generation_explicit_tool_policy
          break
        case 'block':
          newExtra.codex_image_generation_explicit_tool_policy = 'strip'
          delete newExtra.codex_image_generation_bridge
          break
        default:
          delete newExtra.codex_image_generation_bridge
          delete newExtra.codex_image_generation_explicit_tool_policy
      }

      if (editingAccount.value.type === 'oauth' || editingAccount.value.type === 'setup-token') {
        if (codexCLIOnlyEnabled.value) {
          newExtra.codex_cli_only = true
        } else if (hadCodexCLIOnlyEnabled) {
          // 关闭时显式写 false，避免 extra 为空被后端忽略导致旧值无法清除
          newExtra.codex_cli_only = false
        } else {
          delete newExtra.codex_cli_only
        }
        // Claude Code 插件放行已迁移到全局 codex_cli_only_whitelist，编辑时清理废弃账号级快捷字段。
        delete newExtra.codex_cli_only_allowed_clients
        if (codexCLIOnlyEnabled.value && codexCLIOnlyAppServerEnabled.value) {
          newExtra.codex_cli_only_allow_app_server = true
        } else {
          delete newExtra.codex_cli_only_allow_app_server
        }
        if (codexRequestCompressionEnabled.value) {
          newExtra.codex_request_compression = true
        } else if (hadCodexRequestCompression) {
          // Write false explicitly so the stored value is cleared.
          newExtra.codex_request_compression = false
        } else {
          delete newExtra.codex_request_compression
        }
      }

      if (showVideoSettings.value) {
        if (editingAccount.value?.type === 'apikey' && videoMode.value === 'disabled') writeVideoReadMode(newExtra, 'inherit')
        else writeVideoReadMode(newExtra, videoMode.value)
        if (videoAudio.value !== 'frames' || 'codex_video_read_audio' in newExtra) {
          newExtra.codex_video_read_audio = videoAudioSetting(videoAudio.value)
        }
      }
      // 指纹收敛模式：默认 off（不写入）；device/session/full 是显式 opt-in，
      // 必须落键，否则管理员的选择会被后端当作"未设置"而回落到 off（#5610）。
      if (editingAccount.value.type === 'oauth') {
        if (codexFingerprintMode.value !== 'off') {
          newExtra.codex_fingerprint_mode = codexFingerprintMode.value
        } else {
          delete newExtra.codex_fingerprint_mode
        }
      }

      updatePayload.extra = newExtra
    }

    // For apikey/bedrock/service_account accounts, handle quota_limit in extra
    if (supportsAccountQuota(editingAccount.value.type)) {
      const currentExtra = (updatePayload.extra as Record<string, unknown>) ||
        (editingAccount.value.extra as Record<string, unknown>) || {}
      const newExtra: Record<string, unknown> = { ...currentExtra }
      // 上游倍率自动探测对全部 API-key 平台开放（sub2api 上游即可应答），
      // Bedrock 凭证无静态 Key 不参与。
      if (editingAccount.value.type === 'apikey') {
        delete newExtra.upstream_billing_probe_enabled
        delete newExtra.upstream_billing_rate_sync_enabled
        delete newExtra.upstream_billing_group_sync_enabled
        if (
          (editingAccount.value.platform === 'ollama_cloud' || editingAccount.value.platform === 'typesafe') &&
          !isOpenAIModelRestrictionDisabled.value
        ) {
          // 编辑弹窗统一通过 credentials.model_mapping 维护模型限制；清理历史 extra.allowed_models，
          // 防止清空模型保存后被旧 extra.allowed_models 静默复活或绕过空清单拒绝。
          delete newExtra.allowed_models
        }
      }
      // Total quota
      if (editQuotaLimit.value != null && editQuotaLimit.value > 0) {
        newExtra.quota_limit = editQuotaLimit.value
      } else {
        delete newExtra.quota_limit
      }
      // Daily quota
      if (editQuotaDailyLimit.value != null && editQuotaDailyLimit.value > 0) {
        newExtra.quota_daily_limit = editQuotaDailyLimit.value
      } else {
        delete newExtra.quota_daily_limit
        delete newExtra.quota_daily_used
        delete newExtra.quota_daily_start
      }
      // Weekly quota
      if (editQuotaWeeklyLimit.value != null && editQuotaWeeklyLimit.value > 0) {
        newExtra.quota_weekly_limit = editQuotaWeeklyLimit.value
      } else {
        delete newExtra.quota_weekly_limit
        delete newExtra.quota_weekly_used
        delete newExtra.quota_weekly_start
      }
      // Quota reset mode config
      if (editDailyResetMode.value === 'fixed') {
        newExtra.quota_daily_reset_mode = 'fixed'
        newExtra.quota_daily_reset_hour = editDailyResetHour.value ?? 0
      } else {
        delete newExtra.quota_daily_reset_mode
        delete newExtra.quota_daily_reset_hour
      }
      if (editWeeklyResetMode.value === 'fixed') {
        newExtra.quota_weekly_reset_mode = 'fixed'
        newExtra.quota_weekly_reset_day = editWeeklyResetDay.value ?? 1
        newExtra.quota_weekly_reset_hour = editWeeklyResetHour.value ?? 0
      } else {
        delete newExtra.quota_weekly_reset_mode
        delete newExtra.quota_weekly_reset_day
        delete newExtra.quota_weekly_reset_hour
      }
      if (editDailyResetMode.value === 'fixed' || editWeeklyResetMode.value === 'fixed') {
        newExtra.quota_reset_timezone = editResetTimezone.value || 'UTC'
      } else {
        delete newExtra.quota_reset_timezone
      }
      // Quota notify config
      writeQuotaNotifyToExtra(newExtra, 'update')
      updatePayload.extra = newExtra
    }

    // 上游ID头名只在改动时写回 extra，避免用弹窗打开时的快照覆盖运行态键。
    const nextUpstreamRequestIdHeader = upstreamRequestIdHeader.value.trim()
    if (nextUpstreamRequestIdHeader !== readUpstreamRequestIdHeader(editingAccount.value.extra)) {
      const currentExtra = (updatePayload.extra as Record<string, unknown>) || (editingAccount.value.extra as Record<string, unknown>) || {}
      const newExtra: Record<string, unknown> = { ...currentExtra }
      if (nextUpstreamRequestIdHeader) {
        newExtra.upstream_request_id_header = nextUpstreamRequestIdHeader
      } else {
        delete newExtra.upstream_request_id_header
      }
      updatePayload.extra = newExtra
    }

    if (supportsUpstreamRoutes(editingAccount.value.platform, editingAccount.value.type)) {
      const nextRoutes = buildUpstreamRoutes(upstreamRoutes.value)
      if (JSON.stringify(nextRoutes) !== JSON.stringify(buildUpstreamRoutes(readUpstreamRoutes(editingAccount.value.extra)))) {
        if (findUpstreamRouteProblem(upstreamRoutes.value)) {
          appStore.showError(t('admin.accounts.upstreamRoutes.fixProblems'))
          return
        }
        const newExtra = { ...((updatePayload.extra as Record<string, unknown>) || (editingAccount.value.extra as Record<string, unknown>) || {}) }
        if (nextRoutes.length) newExtra[UPSTREAM_ROUTES_EXTRA_KEY] = nextRoutes
        else delete newExtra[UPSTREAM_ROUTES_EXTRA_KEY]
        updatePayload.extra = newExtra
      }
    }

    if (!isValidAccountCostMultiplier(costMultiplier.value)) {
      appStore.showError(t('admin.accounts.costMultiplierInvalid'))
      return
    }
    const costExtra: Record<string, unknown> = {
      ...((updatePayload.extra as Record<string, unknown>) || editingAccount.value.extra || {})
    }
    // This API-only setting has no editor control. Omit the loaded value so
    // the repository keeps the latest basis, including a concurrent clear.
    delete costExtra.token_procurement_basis
    const originalPrices = readImagePrices(editingAccount.value.extra)
    if (purchaseTiers.some(tier => String(imagePurchasePrices.value[tier]) !== String(originalPrices[tier]))) {
      const prices: Record<string, number> = {}
      for (const tier of purchaseTiers) {
        const value = imagePurchasePrices.value[tier]
        if (value === '') continue
        const price = Number(value)
        if (!isValidAccountCostMultiplier(price)) {
          appStore.showError(t('admin.accounts.costMultiplierInvalid'))
          return
        }
        prices[tier] = price
      }
      costExtra.image_purchase_prices = prices
    } else {
      delete costExtra.image_purchase_prices
    }
    // An unrelated edit must not restore a cost loaded before a probe updated it.
    if (costMultiplier.value !== readAccountCostMultiplier(editingAccount.value.extra)) {
      costExtra.cost_multiplier = costMultiplier.value
    } else {
      delete costExtra.cost_multiplier
    }
    if (editingAccount.value.type === 'apikey' && costMultiplierAutoSync.value !== (editingAccount.value.extra?.cost_multiplier_auto_sync !== false)) {
      costExtra.cost_multiplier_auto_sync = costMultiplierAutoSync.value
    } else {
      delete costExtra.cost_multiplier_auto_sync
    }
    if (editingAccount.value.platform === 'anthropic') {
      const minimum = probePenaltyMinimum.value
      if (!Number.isFinite(minimum) || minimum < 0 || minimum > 1000 || (probePenaltyEnabled.value && minimum <= 0) || Math.abs(minimum * 1e8 - Math.round(minimum * 1e8)) > 0.00001) {
        appStore.showError(t('admin.accounts.probePenalty.invalid'))
        return
      }
      const original = editingAccount.value.extra?.probe_penalty as { enabled?: boolean; minimum_charge?: number } | undefined
      if (probePenaltyEnabled.value !== (original?.enabled === true) || minimum !== (original?.minimum_charge ?? 0.001)) {
        costExtra.probe_penalty = { enabled: probePenaltyEnabled.value, minimum_charge: minimum }
      } else {
        delete costExtra.probe_penalty
      }
    }
    delete costExtra.new_api_apply_usd_rate
    if (supportsDomesticRouteProbe.value && domesticRouteAutoSchedule.value) {
      costExtra.domestic_route_auto_schedule = true
    } else {
      delete costExtra.domestic_route_auto_schedule
    }
    const originalModelSync = editingAccount.value.extra?.model_whitelist_auto_sync == null || editingAccount.value.extra.model_whitelist_auto_sync.enabled === true
    if (modelWhitelistAutoSync.value !== originalModelSync || (platformChanged.value && !modelWhitelistAutoSync.value)) {
      costExtra.model_whitelist_auto_sync = { enabled: modelWhitelistAutoSync.value }
    } else {
      delete costExtra.model_whitelist_auto_sync
    }
    updatePayload.extra = costExtra
    if (
      updatePayload.extra &&
      typeof updatePayload.extra === 'object' &&
      !(editingAccount.value.platform === 'openai' && editingAccount.value.type === 'oauth' && !isSparkShadow.value)
    ) {
      const sanitizedExtra = updatePayload.extra as Record<string, unknown>
      delete sanitizedExtra.auto_reset_credit_enabled
      delete sanitizedExtra.auto_reset_credit_5h_disabled
      delete sanitizedExtra.auto_reset_credit_7d_disabled
      delete sanitizedExtra.auto_reset_credit_5h_threshold
      delete sanitizedExtra.auto_reset_credit_7d_threshold
      delete sanitizedExtra.codex_auto_reset_credit_state
    }

    const canContinue = await ensureAntigravityMixedChannelConfirmed(async () => {
      await submitUpdateAccount(accountID, updatePayload)
    })
    if (!canContinue) {
      return
    }

    await submitUpdateAccount(accountID, updatePayload)
  } catch (error: any) {
    appStore.showError(error.message || t('admin.accounts.failedToUpdate'))
  }
}

// Handle mixed channel warning confirmation
const handleMixedChannelConfirm = async () => {
  const action = mixedChannelWarningAction.value
  if (!action) {
    clearMixedChannelDialog()
    return
  }
  clearMixedChannelDialog()
  submitting.value = true
  try {
    await action()
  } finally {
    submitting.value = false
  }
}

const handleMixedChannelCancel = () => {
  clearMixedChannelDialog()
}
</script>

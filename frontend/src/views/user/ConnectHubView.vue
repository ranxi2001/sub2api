<template>
  <AppLayout>
    <div class="mx-auto w-full min-w-0 max-w-4xl space-y-6 pb-8" data-testid="connect-hub">
      <header class="space-y-2">
        <div class="flex flex-wrap items-center gap-3">
          <h1 class="text-2xl font-semibold text-gray-900 dark:text-white">{{ t('connectHub.title') }}</h1>
          <NewFeatureBadge v-if="auth.isAdmin" :notice-id="NEW_FEATURE_NOTICES.connectHub" :user-id="auth.user?.id" />
        </div>
        <p class="text-sm leading-6 text-gray-600 dark:text-gray-400">{{ t('connectHub.description') }}</p>
      </header>

      <!-- Step 1: Choose & install client -->
      <section class="card space-y-4 p-4 sm:p-6" aria-labelledby="connect-client-heading">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <h2 id="connect-client-heading" class="text-base font-semibold text-gray-900 dark:text-white">
            {{ t('connectHub.step1Title') }}
          </h2>
          <a
            :href="guide.officialDocsUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="text-sm text-primary-600 underline hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300"
          >
            {{ t('connectHub.officialDocs') }}
          </a>
        </div>

        <ConnectAgentGrid v-model="selectedClient" :items="clientCards" />

        <div class="space-y-4 border-t border-gray-200/80 pt-4 dark:border-dark-600/80" aria-live="polite">
          <!-- Codex Install -->
          <template v-if="selectedClient === 'codex'">
            <div v-if="installOs === 'mac'" class="connect-panel space-y-2.5">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="connect-badge-primary">{{ t('connectHub.codexStore.macBadge') }}</span>
                  <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('connectHub.codexStore.macTitle') }}</h3>
                </div>
                <button type="button" class="text-sm text-primary-600 underline dark:text-primary-400" @click="toggleOsPreview('win')">
                  {{ t('connectHub.switchToWin') }}
                </button>
              </div>
              <p class="text-sm leading-6 text-gray-600 dark:text-gray-300">
                {{ detectedOs === 'mac' && !previewOs ? t('connectHub.codexStore.macDescDetected') : t('connectHub.codexStore.macDescGeneric') }}
              </p>
              <div class="flex flex-wrap items-center gap-3">
                <a :href="codexMacPrimary.url" target="_blank" rel="noopener noreferrer" class="btn btn-primary connect-install-cta min-h-11">
                  {{ codexMacPrimary.label }}
                </a>
                <a :href="codexMacAlt.url" target="_blank" rel="noopener noreferrer" class="text-sm text-primary-600 underline dark:text-primary-400">
                  {{ codexMacAlt.label }}
                </a>
                <a href="https://openai.com/codex/" target="_blank" rel="noopener noreferrer" class="text-sm text-primary-600 underline dark:text-primary-400">
                  {{ t('connectHub.codexStore.macFallback') }}
                </a>
              </div>
              <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('connectHub.codexStore.macNote') }}</p>
            </div>

            <div v-else class="connect-panel space-y-2.5">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="connect-badge-primary">{{ t('connectHub.codexStore.winBadge') }}</span>
                  <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('connectHub.codexStore.winTitle') }}</h3>
                </div>
                <button type="button" class="text-sm text-primary-600 underline dark:text-primary-400" @click="toggleOsPreview('mac')">
                  {{ t('connectHub.switchToMac') }}
                </button>
              </div>
              <p class="text-sm leading-6 text-gray-600 dark:text-gray-300">
                {{ detectedOs === 'win' ? t('connectHub.codexStore.winDescDetected') : t('connectHub.codexStore.winDescGeneric') }}
              </p>
              <div class="flex flex-wrap items-center gap-3">
                <a
                  :href="`ms-windows-store://pdp/?productid=${CODEX_STORE_PRODUCT_ID}`"
                  class="btn btn-primary connect-install-cta min-h-11 gap-2"
                  @click="storeHintVisible = true"
                >
                  <svg class="h-4 w-4 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M4 7h16l1 14H3zM8 7V5a4 4 0 0 1 8 0v2M8 11h8v6H8zM12 11v6m-4-3h8" />
                  </svg>
                  <span>{{ t('connectHub.codexStore.openStore') }}</span>
                </a>
                <a
                  :href="`https://apps.microsoft.com/detail/${CODEX_STORE_PRODUCT_ID}`"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="text-sm text-primary-600 underline dark:text-primary-400"
                >
                  {{ t('connectHub.codexStore.storeWebFallback') }}
                </a>
              </div>
              <p v-if="storeHintVisible" role="status" class="text-xs leading-5 text-gray-500 dark:text-gray-400">
                {{ t('connectHub.codexStore.storeHint') }}
              </p>
            </div>

            <div class="connect-panel space-y-3">
              <div class="flex flex-wrap items-center gap-2">
                <span class="connect-badge-muted">{{ t('connectHub.codexStore.mirrorBadge') }}</span>
                <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('connectHub.codexStore.mirrorTitle') }}</h3>
              </div>
              <ConnectDownloadBlock
                target="codex"
                :release="releases.codex"
                :selected-variant-id="selectedVariants.codex"
                :active-os="activeOs"
                :active-arch="activeArch"
                :is-preview-os="!!previewOs"
                @select-variant="selectVariant('codex', $event)"
                @retry="loadGithubRelease('codex')"
              />
            </div>

            <details class="connect-details">
              <summary>{{ t('connectHub.codexStore.cliSummary') }}</summary>
              <div class="space-y-3 px-4 pb-4">
                <div v-for="tab in guide.installTabs" :key="tab.id" class="space-y-1">
                  <div class="flex items-center justify-between gap-2 text-xs text-gray-500 dark:text-gray-400">
                    <span>{{ tab.label }}</span>
                    <button type="button" class="text-primary-600 hover:underline dark:text-primary-400" @click="copySnippet(tab.id, tab.command)">
                      {{ copiedKey === tab.id ? t('connectHub.copied') : t('connectHub.copy') }}
                    </button>
                  </div>
                  <pre class="overflow-x-auto rounded-lg bg-slate-900 p-3 text-xs text-slate-100"><code>{{ tab.command }}</code></pre>
                </div>
                <div class="space-y-1">
                  <div class="flex items-center justify-between gap-2 text-xs text-gray-500 dark:text-gray-400">
                    <span>{{ t('connectHub.launch') }}</span>
                    <button type="button" class="text-primary-600 hover:underline dark:text-primary-400" @click="copySnippet('launch-codex', guide.launchCommand)">
                      {{ copiedKey === 'launch-codex' ? t('connectHub.copied') : t('connectHub.copy') }}
                    </button>
                  </div>
                  <pre class="overflow-x-auto rounded-lg bg-slate-900 p-3 text-xs text-slate-100"><code>{{ guide.launchCommand }}</code></pre>
                </div>
                <a :href="guide.officialDocsUrl" target="_blank" rel="noopener noreferrer" class="inline-block text-sm text-primary-600 underline dark:text-primary-400">
                  {{ t('connectHub.viewDocs') }}
                </a>
              </div>
            </details>
          </template>

          <!-- Claude Code Desktop Install -->
          <template v-else-if="selectedClient === 'claude'">
            <div v-if="installOs === 'mac'" class="connect-panel space-y-2.5">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="connect-badge-primary">{{ t('connectHub.claudeDesktop.macBadge') }}</span>
                  <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('connectHub.claudeDesktop.macTitle') }}</h3>
                </div>
                <button type="button" class="text-sm text-primary-600 underline dark:text-primary-400" @click="toggleOsPreview('win')">
                  {{ t('connectHub.switchToWin') }}
                </button>
              </div>
              <p class="text-sm leading-6 text-gray-600 dark:text-gray-300">
                {{ detectedOs === 'mac' && !previewOs ? t('connectHub.claudeDesktop.macDescDetected') : t('connectHub.claudeDesktop.macDescGeneric') }}
              </p>
              <div class="flex flex-wrap items-center gap-3">
                <a
                  href="https://claude.ai/api/desktop/darwin/universal/dmg/latest/redirect"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="btn btn-primary connect-install-cta min-h-11"
                >
                  {{ t('connectHub.claudeDesktop.macBtn') }}
                </a>
                <a href="https://claude.com/download" target="_blank" rel="noopener noreferrer" class="text-sm text-primary-600 underline dark:text-primary-400">
                  {{ t('connectHub.claudeDesktop.macFallback') }}
                </a>
              </div>
              <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('connectHub.claudeDesktop.macNote') }}</p>
            </div>

            <div v-else class="connect-panel space-y-2.5">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="connect-badge-primary">{{ t('connectHub.claudeDesktop.winBadge') }}</span>
                  <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('connectHub.claudeDesktop.winTitle') }}</h3>
                </div>
                <button type="button" class="text-sm text-primary-600 underline dark:text-primary-400" @click="toggleOsPreview('mac')">
                  {{ t('connectHub.switchToMac') }}
                </button>
              </div>
              <p class="text-sm leading-6 text-gray-600 dark:text-gray-300">
                {{ detectedOs === 'win' ? t('connectHub.claudeDesktop.winDescDetected') : t('connectHub.claudeDesktop.winDescGeneric') }}
              </p>
              <div class="flex flex-wrap items-center gap-3">
                <a
                  :href="`ms-windows-store://pdp/?productid=${CLAUDE_STORE_PRODUCT_ID}`"
                  class="btn btn-primary connect-install-cta min-h-11 gap-2"
                  @click="storeHintVisible = true"
                >
                  <svg class="h-4 w-4 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M4 7h16l1 14H3zM8 7V5a4 4 0 0 1 8 0v2M8 11h8v6H8zM12 11v6m-4-3h8" />
                  </svg>
                  <span>{{ t('connectHub.codexStore.openStore') }}</span>
                </a>
                <a
                  :href="`https://apps.microsoft.com/detail/${CLAUDE_STORE_PRODUCT_ID}`"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="text-sm text-primary-600 underline dark:text-primary-400"
                >
                  {{ t('connectHub.codexStore.storeWebFallback') }}
                </a>
              </div>
              <p v-if="storeHintVisible" role="status" class="text-xs leading-5 text-gray-500 dark:text-gray-400">
                {{ t('connectHub.claudeDesktop.storeHint') }}
              </p>
            </div>

            <div class="connect-panel space-y-3">
              <div class="flex flex-wrap items-center gap-2">
                <span class="connect-badge-muted">{{ t('connectHub.claudeDesktop.directBadge') }}</span>
                <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('connectHub.claudeDesktop.directTitle') }}</h3>
              </div>
              <ConnectDownloadBlock
                target="claude"
                :release="releases.claude"
                :selected-variant-id="selectedVariants.claude"
                :active-os="activeOs"
                :active-arch="activeArch"
                :is-preview-os="!!previewOs"
                @select-variant="selectVariant('claude', $event)"
              />
            </div>

            <details class="connect-details">
              <summary>{{ t('connectHub.claudeDesktop.cliSummary') }}</summary>
              <div class="space-y-3 px-4 pb-4">
                <div v-for="tab in guide.installTabs" :key="tab.id" class="space-y-1">
                  <div class="flex items-center justify-between gap-2 text-xs text-gray-500 dark:text-gray-400">
                    <span>{{ tab.label }}</span>
                    <button type="button" class="text-primary-600 hover:underline dark:text-primary-400" @click="copySnippet(tab.id, tab.command)">
                      {{ copiedKey === tab.id ? t('connectHub.copied') : t('connectHub.copy') }}
                    </button>
                  </div>
                  <pre class="overflow-x-auto rounded-lg bg-slate-900 p-3 text-xs text-slate-100"><code>{{ tab.command }}</code></pre>
                </div>
                <div class="space-y-1">
                  <div class="flex items-center justify-between gap-2 text-xs text-gray-500 dark:text-gray-400">
                    <span>{{ t('connectHub.launch') }}</span>
                    <button type="button" class="text-primary-600 hover:underline dark:text-primary-400" @click="copySnippet('launch-claude', guide.launchCommand)">
                      {{ copiedKey === 'launch-claude' ? t('connectHub.copied') : t('connectHub.copy') }}
                    </button>
                  </div>
                  <pre class="overflow-x-auto rounded-lg bg-slate-900 p-3 text-xs text-slate-100"><code>{{ guide.launchCommand }}</code></pre>
                </div>
                <div class="flex flex-wrap gap-3">
                  <a :href="guide.officialDocsUrl" target="_blank" rel="noopener noreferrer" class="text-sm text-primary-600 underline dark:text-primary-400">
                    {{ t('connectHub.viewDocs') }}
                  </a>
                  <a v-if="guide.cliDocsUrl" :href="guide.cliDocsUrl" target="_blank" rel="noopener noreferrer" class="text-sm text-primary-600 underline dark:text-primary-400">
                    {{ t('connectHub.claudeDesktop.cliDocs') }}
                  </a>
                </div>
              </div>
            </details>
          </template>

          <!-- Antigravity Desktop Install -->
          <template v-else>
            <div v-if="installOs === 'mac'" class="connect-panel space-y-2.5">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="connect-badge-primary">{{ t('connectHub.antigravityDesktop.macBadge') }}</span>
                  <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('connectHub.antigravityDesktop.macTitle') }}</h3>
                </div>
                <button type="button" class="text-sm text-primary-600 underline dark:text-primary-400" @click="toggleOsPreview('win')">
                  {{ t('connectHub.switchToWin') }}
                </button>
              </div>
              <p class="text-sm leading-6 text-gray-600 dark:text-gray-300">
                {{ detectedOs === 'mac' && !previewOs ? t('connectHub.antigravityDesktop.macDescDetected') : t('connectHub.antigravityDesktop.macDescGeneric') }}
              </p>
              <div class="flex flex-wrap items-center gap-3">
                <a :href="agMacPrimary.url" target="_blank" rel="noopener noreferrer" class="btn btn-primary connect-install-cta min-h-11 gap-2">
                  <svg class="h-4 w-4 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M12 3v12m0 0-4-4m4 4 4-4M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2" />
                  </svg>
                  <span>{{ agMacPrimary.label }}</span>
                </a>
                <a :href="agMacAlt.url" target="_blank" rel="noopener noreferrer" class="text-sm text-primary-600 underline dark:text-primary-400">
                  {{ agMacAlt.label }}
                </a>
                <a href="https://antigravity.google/download/" target="_blank" rel="noopener noreferrer" class="text-sm text-primary-600 underline dark:text-primary-400">
                  {{ t('connectHub.antigravityDesktop.fallback') }}
                </a>
              </div>
            </div>

            <div v-else class="connect-panel space-y-2.5">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="connect-badge-primary">{{ t('connectHub.antigravityDesktop.winBadge') }}</span>
                  <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('connectHub.antigravityDesktop.winTitle') }}</h3>
                </div>
                <button type="button" class="text-sm text-primary-600 underline dark:text-primary-400" @click="toggleOsPreview('mac')">
                  {{ t('connectHub.switchToMac') }}
                </button>
              </div>
              <p class="text-sm leading-6 text-gray-600 dark:text-gray-300">
                {{ detectedOs === 'win' ? t('connectHub.antigravityDesktop.winDescDetected') : t('connectHub.antigravityDesktop.winDescGeneric') }}
              </p>
              <div class="flex flex-wrap items-center gap-3">
                <a :href="agWinPrimary.url" target="_blank" rel="noopener noreferrer" class="btn btn-primary connect-install-cta min-h-11 gap-2">
                  <svg class="h-4 w-4 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M12 3v12m0 0-4-4m4 4 4-4M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2" />
                  </svg>
                  <span>{{ agWinPrimary.label }}</span>
                </a>
                <a href="https://antigravity.google/download/" target="_blank" rel="noopener noreferrer" class="text-sm text-primary-600 underline dark:text-primary-400">
                  {{ t('connectHub.antigravityDesktop.fallback') }}
                </a>
              </div>
            </div>

            <div class="connect-panel space-y-3">
              <div class="flex flex-wrap items-center gap-2">
                <span class="connect-badge-muted">{{ t('connectHub.antigravityDesktop.otherBadge') }}</span>
                <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('connectHub.antigravityDesktop.otherTitle') }}</h3>
              </div>
              <ConnectDownloadBlock
                target="antigravity"
                :release="releases.antigravity"
                :selected-variant-id="selectedVariants.antigravity"
                :active-os="activeOs"
                :active-arch="activeArch"
                :is-preview-os="!!previewOs"
                @select-variant="selectVariant('antigravity', $event)"
              />
            </div>

            <details class="connect-details">
              <summary>{{ t('connectHub.antigravityDesktop.cliSummary') }}</summary>
              <div class="space-y-3 px-4 pb-4">
                <div v-for="tab in guide.installTabs" :key="tab.id" class="space-y-1">
                  <div class="flex items-center justify-between gap-2 text-xs text-gray-500 dark:text-gray-400">
                    <span>{{ tab.label }}</span>
                    <button type="button" class="text-primary-600 hover:underline dark:text-primary-400" @click="copySnippet(tab.id, tab.command)">
                      {{ copiedKey === tab.id ? t('connectHub.copied') : t('connectHub.copy') }}
                    </button>
                  </div>
                  <pre class="overflow-x-auto rounded-lg bg-slate-900 p-3 text-xs text-slate-100"><code>{{ tab.command }}</code></pre>
                </div>
                <div class="space-y-1">
                  <div class="flex items-center justify-between gap-2 text-xs text-gray-500 dark:text-gray-400">
                    <span>{{ t('connectHub.launch') }}</span>
                    <button type="button" class="text-primary-600 hover:underline dark:text-primary-400" @click="copySnippet('launch-agy', guide.launchCommand)">
                      {{ copiedKey === 'launch-agy' ? t('connectHub.copied') : t('connectHub.copy') }}
                    </button>
                  </div>
                  <pre class="overflow-x-auto rounded-lg bg-slate-900 p-3 text-xs text-slate-100"><code>{{ guide.launchCommand }}</code></pre>
                </div>
                <div v-if="guide.secondaryLaunchCommand" class="space-y-1">
                  <div class="flex items-center justify-between gap-2 text-xs text-gray-500 dark:text-gray-400">
                    <span>{{ t('connectHub.antigravityDesktop.launchSecondary') }}</span>
                    <button type="button" class="text-primary-600 hover:underline dark:text-primary-400" @click="copySnippet('launch-gemini', guide.secondaryLaunchCommand)">
                      {{ copiedKey === 'launch-gemini' ? t('connectHub.copied') : t('connectHub.copy') }}
                    </button>
                  </div>
                  <pre class="overflow-x-auto rounded-lg bg-slate-900 p-3 text-xs text-slate-100"><code>{{ guide.secondaryLaunchCommand }}</code></pre>
                </div>
                <div class="flex flex-wrap gap-3">
                  <a :href="guide.officialDocsUrl" target="_blank" rel="noopener noreferrer" class="text-sm text-primary-600 underline dark:text-primary-400">
                    {{ t('connectHub.viewDocs') }}
                  </a>
                  <a v-if="guide.secondaryDocsUrl" :href="guide.secondaryDocsUrl" target="_blank" rel="noopener noreferrer" class="text-sm text-primary-600 underline dark:text-primary-400">
                    {{ t('connectHub.antigravityDesktop.geminiRepo') }}
                  </a>
                </div>
              </div>
            </details>
          </template>
        </div>
      </section>

      <!-- Step 2: Choose API Key & import -->
      <section class="card space-y-4 p-4 sm:p-6" aria-labelledby="connect-key-heading" :aria-busy="loading">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <h2 id="connect-key-heading" class="text-base font-semibold text-gray-900 dark:text-white">
            {{ t('connectHub.step2Title') }}
          </h2>
          <button type="button" class="btn btn-primary min-h-11" data-testid="connect-create" @click="showCreateModal = true">
            {{ t('connectHub.createKey') }}
          </button>
        </div>

        <form class="flex gap-2" @submit.prevent="page = 1; loadKeys()">
          <label for="connect-search" class="sr-only">{{ t('connectHub.search') }}</label>
          <input id="connect-search" v-model="search" type="search" class="input min-w-0 flex-1" :placeholder="t('connectHub.search')" />
          <button type="submit" class="btn btn-secondary min-h-11" :disabled="loading">{{ t('connectHub.searchButton') }}</button>
        </form>

        <p v-if="loading" role="status" class="text-sm text-gray-500">{{ t('connectHub.loading') }}</p>
        <div
          v-else-if="error"
          role="alert"
          class="space-y-2 rounded-lg border border-red-200 bg-red-50 p-3 text-sm text-red-800 dark:border-red-800 dark:bg-red-950/30 dark:text-red-200"
        >
          <p>{{ t('connectHub.loadError') }}</p>
          <button type="button" class="btn btn-secondary" @click="loadKeys()">{{ t('connectHub.retry') }}</button>
        </div>
        <template v-else>
          <p v-if="keys.length === 0" class="text-sm text-gray-600 dark:text-gray-400" data-testid="connect-empty">
            {{ t('connectHub.empty') }}
          </p>
          <div v-else>
            <label for="connect-key" class="mb-2 block text-sm text-gray-700 dark:text-gray-200">{{ t('connectHub.keyLabel') }}</label>
            <select id="connect-key" v-model="selectedKeyId" class="input w-full min-w-0" data-testid="connect-key-select">
              <option :value="null">{{ t('connectHub.selectKey') }}</option>
              <option v-for="key in keys" :key="key.id" :value="key.id" :disabled="!isConnectKeyUsable(key)">
                {{ key.name }} · {{ key.group?.name || t('connectHub.noGroup')
                }}{{ !isConnectKeyUsable(key) ? ` — ${key.status !== 'active' ? t('connectHub.disabledKey') : t('connectHub.unavailable')}` : '' }}
              </option>
            </select>
          </div>
          <div v-if="total > pageSize" class="flex flex-wrap items-center justify-between gap-2 text-sm">
            <button type="button" class="btn btn-secondary" :disabled="page <= 1" @click="page--; loadKeys()">{{ t('connectHub.previous') }}</button>
            <span>{{ t('connectHub.page', { page, pages: Math.ceil(total / pageSize) }) }}</span>
            <button type="button" class="btn btn-secondary" :disabled="page * pageSize >= total" @click="page++; loadKeys()">{{ t('connectHub.next') }}</button>
          </div>
        </template>

        <div class="flex flex-wrap items-center justify-between gap-2">
          <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('connectHub.compatibility') }}</p>
          <RouterLink to="/keys" class="text-sm text-primary-600 underline dark:text-primary-400">{{ t('connectHub.manageKeys') }}</RouterLink>
        </div>

        <!-- Import methods & manual fallback (always visible even before a Key is chosen) -->
        <div class="space-y-4 border-t border-gray-200/80 pt-4 dark:border-dark-600/80">
          <dl v-if="selectedKey && canConfigure" class="grid min-w-0 gap-3 text-sm sm:grid-cols-2">
            <div class="min-w-0">
              <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('connectHub.selectedKeyLabel') }}</dt>
              <dd class="break-words font-medium text-gray-900 dark:text-white">{{ selectedKey.name }}</dd>
            </div>
            <div class="min-w-0">
              <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('connectHub.group') }}</dt>
              <dd class="break-words font-medium text-gray-900 dark:text-white">{{ selectedKey.group?.name }} · {{ selectedKey.group?.platform }}</dd>
            </div>
          </dl>

          <p
            v-if="selectedKey && canConfigure && (selectedKey.group_ids?.length || 0) > 1"
            class="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs leading-5 text-amber-900 dark:border-amber-800/70 dark:bg-amber-950/30 dark:text-amber-200"
          >
            {{ t('connectHub.multiGroup') }}
          </p>

          <p v-if="selectedClient === 'antigravity'" class="text-xs leading-5 text-gray-500 dark:text-gray-400">
            {{ t('connectHub.antigravityDesktop.loginNote') }}
          </p>

          <div class="space-y-2.5">
            <p class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('connectHub.chooseImportMethod') }}</p>
            <div
              class="grid gap-2.5"
              :class="showCcSwitch ? 'grid-cols-1 sm:grid-cols-2' : 'grid-cols-1'"
              data-testid="import-method-grid"
            >
              <button
                type="button"
                class="connect-method-card"
                :aria-pressed="importMethod === 'magpie'"
                data-testid="connect-method-magpie"
                @click="importMethod = 'magpie'"
              >
                <span class="flex items-center gap-2 text-sm font-semibold">
                  <span class="connect-method-num">1</span>
                  <span>{{ t('connectHub.importMethods.magpieTitle') }}</span>
                  <span class="rounded-full bg-primary-500/15 px-1.5 py-0.5 text-[10px] font-medium leading-none text-primary-700 dark:bg-primary-400/20 dark:text-primary-200">
                    {{ t('connectHub.primaryBadge') }}
                  </span>
                </span>
                <span class="mt-1.5 text-xs leading-5 opacity-80">{{ t('connectHub.importMethods.magpieHint') }}</span>
              </button>

              <button
                v-if="showCcSwitch"
                type="button"
                class="connect-method-card"
                :aria-pressed="importMethod === 'ccswitch'"
                data-testid="connect-method-ccswitch"
                @click="importMethod = 'ccswitch'"
              >
                <span class="flex items-center gap-2 text-sm font-semibold">
                  <span class="connect-method-num">2</span>
                  <span>{{ t('connectHub.importMethods.ccsTitle') }}</span>
                  <span class="rounded-full bg-primary-500/15 px-1.5 py-0.5 text-[10px] font-medium leading-none text-primary-700 dark:bg-primary-400/20 dark:text-primary-200">
                    {{ t('connectHub.secondaryBadge') }}
                  </span>
                </span>
                <span class="mt-1.5 text-xs leading-5 opacity-80">{{ t('connectHub.importMethods.ccsHint') }}</span>
              </button>
            </div>
          </div>

          <!-- Active import method panel: Magpie -->
          <div v-if="importMethod === 'magpie'" class="connect-panel space-y-4">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex flex-wrap items-center gap-2">
                <span class="connect-badge-primary">{{ t('connectHub.magpie.badge') }}</span>
                <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('connectHub.magpie.title') }}</h3>
              </div>
              <a href="https://usemagpie.ai/zh/" target="_blank" rel="noopener noreferrer" class="text-sm text-primary-600 underline dark:text-primary-400">
                {{ t('connectHub.magpie.website') }}
              </a>
            </div>

            <ol class="connect-steps space-y-2 text-sm text-gray-600 dark:text-gray-300">
              <li>{{ t('connectHub.magpie.step1') }}</li>
              <li>{{ t('connectHub.magpie.step2') }}</li>
              <li>{{ t('connectHub.magpie.step3') }}</li>
            </ol>

            <ConnectDownloadBlock
              target="magpie"
              :release="releases.magpie"
              :selected-variant-id="selectedVariants.magpie"
              :active-os="activeOs"
              :active-arch="activeArch"
              :is-preview-os="!!previewOs"
              @select-variant="selectVariant('magpie', $event)"
              @retry="loadGithubRelease('magpie')"
            />

            <div class="space-y-2 pt-1">
              <template v-if="selectedKey && canConfigure">
                <div
                  v-if="magpieImportError === 'unsupportedGroup' || magpieImportError === 'incompatibleGroups'"
                  class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-800/70 dark:bg-amber-950/30 dark:text-amber-200"
                >
                  <span>{{ t(`connectHub.magpie.${magpieImportError}`) }}</span>
                  <button
                    v-if="showCcSwitch"
                    type="button"
                    class="font-medium text-primary-700 underline dark:text-primary-300"
                    @click="importMethod = 'ccswitch'"
                  >
                    {{ t('connectHub.magpie.switchToCcs') }}
                  </button>
                </div>
                <p
                  v-else-if="magpieImportError"
                  class="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-800/70 dark:bg-amber-950/30 dark:text-amber-200"
                >
                  {{ t('connectHub.magpie.invalidConfig') }}
                </p>
                <template v-else>
                  <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('connectHub.ccswitch.importConsent') }}</p>
                  <button type="button" class="btn btn-primary min-h-11" data-testid="connect-import-magpie" @click="importWithMagpie">
                    {{ t('connectHub.magpie.importBtn') }}
                  </button>
                  <p v-if="magpieImportAttempted" role="status" class="text-xs leading-5 text-gray-600 dark:text-gray-400" data-testid="connect-import-magpie-help">
                    {{ t('connectHub.magpie.importHelp') }}
                  </p>
                </template>
              </template>
              <template v-else>
                <div class="flex flex-wrap items-center gap-3">
                  <button type="button" class="btn btn-primary min-h-11" disabled data-testid="connect-import-magpie">
                    {{ t('connectHub.magpie.importBtnNoKey') }}
                  </button>
                  <button
                    v-if="firstUsableKey"
                    type="button"
                    class="text-sm text-primary-600 underline dark:text-primary-400"
                    @click="selectedKeyId = firstUsableKey.id"
                  >
                    {{ t('connectHub.quickSelectKey', { name: firstUsableKey.name }) }}
                  </button>
                </div>
                <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('connectHub.noKeyImportHint') }}</p>
              </template>
            </div>
          </div>

          <!-- Active import method panel: CC Switch -->
          <div v-else-if="showCcSwitch" class="connect-panel space-y-4">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex flex-wrap items-center gap-2">
                <span class="connect-badge-muted">{{ t('connectHub.ccswitch.badge') }}</span>
                <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('connectHub.ccswitch.title') }}</h3>
              </div>
              <a
                href="https://github.com/farion1231/cc-switch/releases/latest"
                target="_blank"
                rel="noopener noreferrer"
                class="text-sm text-primary-600 underline dark:text-primary-400"
              >
                {{ t('connectHub.ccswitch.releasesLink') }}
              </a>
            </div>

            <ol class="connect-steps space-y-2 text-sm text-gray-600 dark:text-gray-300">
              <li>{{ t('connectHub.ccswitch.step1') }}</li>
              <li>{{ t('connectHub.ccswitch.step2') }}</li>
              <li>{{ t('connectHub.ccswitch.step3') }}</li>
            </ol>

            <ConnectDownloadBlock
              target="ccswitch"
              :release="releases.ccswitch"
              :selected-variant-id="selectedVariants.ccswitch"
              :active-os="activeOs"
              :active-arch="activeArch"
              :is-preview-os="!!previewOs"
              @select-variant="selectVariant('ccswitch', $event)"
              @retry="loadGithubRelease('ccswitch')"
            />

            <div class="space-y-3 pt-1">
              <template v-if="selectedKey && canConfigure">
                <div v-if="ccTransportOptions" class="space-y-1.5">
                  <p class="text-xs font-semibold text-gray-900 dark:text-gray-100">
                    {{ selectedKey.group?.platform === 'openai' ? t('connectHub.ccswitch.transportLabel') : t('connectHub.ccswitch.clientLabel') }}
                  </p>
                  <div class="flex flex-wrap gap-2">
                    <button
                      v-for="opt in ccTransportOptions"
                      :key="opt.value"
                      type="button"
                      :aria-pressed="ccClient === opt.value"
                      class="inline-flex min-h-[34px] items-center rounded-full border px-3 py-1.5 text-xs transition-colors"
                      :class="
                        ccClient === opt.value
                          ? 'border-primary-500 bg-primary-50 text-primary-800 dark:bg-primary-900/25 dark:text-primary-200'
                          : 'border-gray-200 bg-white text-gray-700 hover:border-primary-400 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-200'
                      "
                      @click="ccClient = opt.value"
                    >
                      {{ opt.label }}
                    </button>
                  </div>
                </div>
                <p v-else class="text-xs text-gray-500 dark:text-gray-400">
                  {{ t('connectHub.ccswitch.detectedClient', { app: ccResolvedAppLabel }) }}
                </p>

                <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('connectHub.ccswitch.importConsent') }}</p>
                <button type="button" class="btn btn-primary min-h-11" data-testid="connect-import" @click="importWithCcSwitch">
                  {{ t('connectHub.ccswitch.importBtn') }}
                </button>
                <p v-if="ccImportAttempted" role="status" class="text-xs leading-5 text-gray-600 dark:text-gray-400" data-testid="connect-import-help">
                  {{ t('connectHub.ccswitch.importHelp') }}
                </p>
              </template>
              <template v-else>
                <div class="flex flex-wrap items-center gap-3">
                  <button type="button" class="btn btn-primary min-h-11" disabled data-testid="connect-import">
                    {{ t('connectHub.ccswitch.importBtnNoKey') }}
                  </button>
                  <button
                    v-if="firstUsableKey"
                    type="button"
                    class="text-sm text-primary-600 underline dark:text-primary-400"
                    @click="selectedKeyId = firstUsableKey.id"
                  >
                    {{ t('connectHub.quickSelectKey', { name: firstUsableKey.name }) }}
                  </button>
                </div>
                <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('connectHub.noKeyImportHint') }}</p>
              </template>
            </div>
          </div>

          <!-- Manual configuration & CLI scripts (always below import methods) -->
          <details class="connect-details" data-testid="connect-advanced-details">
            <summary>{{ t('connectHub.advancedSummary') }}</summary>
            <div class="space-y-3 px-4 pb-4">
              <template v-if="selectedKey && canConfigure">
                <button type="button" class="btn btn-secondary min-h-11" data-testid="connect-manual" @click="openManual">
                  {{ t('connectHub.manual') }}
                </button>
              </template>
              <p v-else class="text-xs leading-5 text-gray-500 dark:text-gray-400">
                {{ t('connectHub.manualNoKeyHint') }}
              </p>
            </div>
          </details>

          <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('connectHub.secretHint') }}</p>
        </div>
      </section>

      <ConnectCreateKeyModal
        :key="auth.user?.id"
        :show="showCreateModal"
        :multi-group-enabled="multiGroupEnabled"
        :initial-provider="preferredCreateProvider"
        @close="showCreateModal = false"
        @created="handleKeyCreated"
      />

      <UseKeyModal
        v-if="showManual && selectedKey && canConfigure"
        :show="showManual"
        :api-key="selectedKey.key"
        :base-url="settings?.api_base_url || origin"
        :site-name="settings?.site_name"
        :platform="selectedKey.group?.platform || null"
        :allow-messages-dispatch="selectedKey.group?.allow_messages_dispatch || false"
        :initial-client="manualInitialClient"
        @close="showManual = false"
      />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute } from 'vue-router'
import ConnectAgentGrid from '@/components/connect/ConnectAgentGrid.vue'
import ConnectDownloadBlock from '@/components/connect/ConnectDownloadBlock.vue'
import ConnectCreateKeyModal from '@/components/connect/ConnectCreateKeyModal.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import UseKeyModal from '@/components/keys/UseKeyModal.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import { useClipboard } from '@/composables/useClipboard'
import { keysAPI } from '@/api/keys'
import { authAPI } from '@/api/auth'
import { userGroupsAPI } from '@/api/groups'
import type { ApiKey, Group } from '@/types'
import {
  CONNECT_CLIENTS,
  isConnectKeyUsable,
  resolveManualInitialClient,
  type ConnectClient,
  type ConnectImportMethod
} from '@/data/connectHub'
import { CONNECT_GUIDES } from '@/data/connectHubGuides'
import {
  ANTIGRAVITY_BASE_URL,
  CLAUDE_STORE_PRODUCT_ID,
  CODEX_STORE_PRODUCT_ID,
  createInitialReleases,
  detectClientArchAsync,
  detectClientOs,
  detectInitialArch,
  fetchLatestGithubRelease,
  type DetectedArch,
  type DetectedOs,
  type DownloadTarget,
  type ReleaseState
} from '@/data/connectHubDownloads'
import {
  buildCcSwitchImportDeeplink,
  CC_SWITCH_USAGE_SCRIPT,
  resolveCcSwitchImportConfig,
  type CcSwitchClientType
} from '@/utils/ccswitchImport'
import { buildMagpieImportLink } from '@/utils/magpieImport'
import { resolveSiteProviderName } from '@/utils/codexQuickConfig'
import type { KeyGroupProvider } from '@/utils/keyGroupProviders'

const { t } = useI18n()
const auth = useAuthStore()
const route = useRoute()
const { copyToClipboard } = useClipboard()
const origin = window.location.origin

const keys = ref<ApiKey[]>([])
const availableGroups = ref<Group[]>([])
const settings = ref<Awaited<ReturnType<typeof authAPI.getPublicSettings>> | null>(null)
const selectedClient = ref<ConnectClient>('codex')
const importMethod = ref<ConnectImportMethod>('magpie')
const selectedKeyId = ref<number | null>(null)
const showCreateModal = ref(false)
const showManual = ref(false)
const ccClient = ref<CcSwitchClientType>('codex-http')
const magpieImportAttempted = ref(false)
const ccImportAttempted = ref(false)
const storeHintVisible = ref(false)
const search = ref('')
const page = ref(1)
const pageSize = 20
const total = ref(0)
const loading = ref(false)
const error = ref(false)
const copiedKey = ref<string | null>(null)
let copiedTimer: ReturnType<typeof setTimeout> | null = null

const detectedOs = ref<DetectedOs>(detectClientOs())
const previewOs = ref<'win' | 'mac' | null>(null)
const detectedArch = ref<DetectedArch>(detectInitialArch())
const activeOs = computed<DetectedOs>(() => previewOs.value || detectedOs.value)
const installOs = computed<'win' | 'mac'>(() => (activeOs.value === 'mac' ? 'mac' : 'win'))
const activeArch = computed<DetectedArch>(() =>
  previewOs.value ? (previewOs.value === 'mac' ? 'arm' : 'x64') : detectedArch.value
)

const releases = reactive<Record<DownloadTarget, ReleaseState>>(createInitialReleases())
const selectedVariants = reactive<Partial<Record<DownloadTarget, string>>>({})
const releaseAbort = new AbortController()

const clientCards = computed(() =>
  CONNECT_CLIENTS.map((id) => ({
    id,
    name: t(`connectHub.clients.${id}`),
    summary: t(`connectHub.clientHints.${id}`),
    badge: id === 'codex' ? t('connectHub.recommended') : undefined
  }))
)

const guide = computed(() => CONNECT_GUIDES[selectedClient.value])
const showCcSwitch = computed(() => !!settings.value && !settings.value.hide_ccs_import_button)
const multiGroupEnabled = computed(() => settings.value?.api_key_multi_group_enabled !== false)
const preferredCreateProvider = computed<KeyGroupProvider>(() => {
  if (selectedClient.value === 'claude') return 'anthropic'
  if (selectedClient.value === 'antigravity') return 'other'
  return 'openai'
})
const selectedKey = computed(() => keys.value.find((key) => key.id === selectedKeyId.value))
const firstUsableKey = computed(() => keys.value.find((key) => isConnectKeyUsable(key)))
const canConfigure = computed(
  () => !loading.value && !error.value && !!settings.value && !!selectedKey.value && isConnectKeyUsable(selectedKey.value)
)

const manualInitialClient = computed(() =>
  selectedKey.value ? resolveManualInitialClient(selectedKey.value, selectedClient.value) : 'codex'
)

const isMacIntel = computed(() => installOs.value === 'mac' && !previewOs.value && detectedOs.value === 'mac' && detectedArch.value === 'x64')
const isWinArm = computed(() => installOs.value === 'win' && !previewOs.value && detectedOs.value === 'win' && detectedArch.value === 'arm')

const codexMacPrimary = computed(() =>
  isMacIntel.value
    ? { url: 'https://persistent.oaistatic.com/codex-app-prod/Codex-latest-x64.dmg', label: t('connectHub.codexStore.macIntelBtn') }
    : { url: 'https://persistent.oaistatic.com/codex-app-prod/Codex.dmg', label: t('connectHub.codexStore.macArmBtn') }
)
const codexMacAlt = computed(() =>
  isMacIntel.value
    ? { url: 'https://persistent.oaistatic.com/codex-app-prod/Codex.dmg', label: t('connectHub.codexStore.macArmAlt') }
    : { url: 'https://persistent.oaistatic.com/codex-app-prod/Codex-latest-x64.dmg', label: t('connectHub.codexStore.macIntelAlt') }
)

const agMacPrimary = computed(() =>
  isMacIntel.value
    ? { url: `${ANTIGRAVITY_BASE_URL}/darwin-x64/Antigravity.dmg`, label: t('connectHub.antigravityDesktop.macIntelBtn') }
    : { url: `${ANTIGRAVITY_BASE_URL}/darwin-arm/Antigravity.dmg`, label: t('connectHub.antigravityDesktop.macArmBtn') }
)
const agMacAlt = computed(() =>
  isMacIntel.value
    ? { url: `${ANTIGRAVITY_BASE_URL}/darwin-arm/Antigravity.dmg`, label: t('connectHub.codexStore.macArmAlt') }
    : { url: `${ANTIGRAVITY_BASE_URL}/darwin-x64/Antigravity.dmg`, label: t('connectHub.codexStore.macIntelAlt') }
)
const agWinPrimary = computed(() =>
  isWinArm.value
    ? { url: `${ANTIGRAVITY_BASE_URL}/windows-arm/Antigravity-arm64.exe`, label: t('connectHub.antigravityDesktop.winArmBtn') }
    : { url: `${ANTIGRAVITY_BASE_URL}/windows-x64/Antigravity-x64.exe`, label: t('connectHub.antigravityDesktop.winBtn') }
)

const magpieImportResult = computed(() => {
  const key = selectedKey.value
  if (!key || !canConfigure.value) return null
  // Forward metadata when the shared adapter supports multiple groups.
  const input = {
    dashboardOrigin: origin,
    baseUrl: settings.value?.api_base_url || origin,
    siteName: settings.value?.site_name,
    groups: availableGroups.value,
    row: key
  }
  return buildMagpieImportLink(input)
})

const magpieImportError = computed<string | null>(() =>
  magpieImportResult.value && 'error' in magpieImportResult.value ? magpieImportResult.value.error : null
)

const ccTransportOptions = computed<{ value: CcSwitchClientType; label: string }[] | null>(() => {
  const platform = selectedKey.value?.group?.platform
  if (platform === 'openai') {
    return [
      { value: 'codex-http', label: 'Codex HTTP' },
      { value: 'codex-websocket', label: 'Codex WebSocket' }
    ]
  }
  if (platform === 'antigravity') {
    return [
      { value: 'claude', label: 'Claude Code' },
      { value: 'gemini', label: 'Gemini CLI' }
    ]
  }
  return null
})

const ccResolvedAppLabel = computed(() => {
  const key = selectedKey.value
  if (!key) return ''
  const resolved = resolveCcSwitchImportConfig(
    key.group?.platform,
    ccClient.value,
    settings.value?.api_base_url || origin
  )
  if (resolved.app === 'codex') return 'Codex'
  if (resolved.app === 'gemini') return 'Gemini CLI'
  if (resolved.app === 'grokbuild') return 'Grok'
  return 'Claude Code'
})

let controller: AbortController | undefined
let sequence = 0
let creationSequence = 0
let preferredKeyId = Number(route.query.key) || null

function toggleOsPreview(targetOs: 'win' | 'mac') {
  previewOs.value = targetOs === detectedOs.value ? null : targetOs
  delete selectedVariants.codex
  delete selectedVariants.claude
  delete selectedVariants.antigravity
  delete selectedVariants.magpie
  delete selectedVariants.ccswitch
  storeHintVisible.value = false
}

function selectVariant(target: DownloadTarget, variantId: string) {
  selectedVariants[target] = variantId
}

async function copySnippet(key: string, text: string) {
  await copyToClipboard(text)
  copiedKey.value = key
  if (copiedTimer) clearTimeout(copiedTimer)
  copiedTimer = setTimeout(() => {
    copiedKey.value = null
  }, 1700)
}

async function loadGithubRelease(target: 'codex' | 'magpie' | 'ccswitch') {
  if (releases[target]?.busy) return
  releases[target] = { busy: true }
  const result = await fetchLatestGithubRelease(target, releaseAbort.signal)
  if (!releaseAbort.signal.aborted) {
    releases[target] = result
  }
}

async function loadKeys() {
  if (!auth.user?.id) return
  const returnKeyId = preferredKeyId
  const request = ++sequence
  controller?.abort()
  controller = new AbortController()
  loading.value = true
  error.value = false
  showManual.value = false
  magpieImportAttempted.value = false
  ccImportAttempted.value = false
  try {
    const [result, publicSettings, groups] = await Promise.all([
      keysAPI.list(page.value, pageSize, { search: search.value.trim() }, { signal: controller.signal }),
      authAPI.getPublicSettings(),
      userGroupsAPI.getAvailable().catch(() => [])
    ])
    if (request !== sequence) return
    const preferred = returnKeyId ? await keysAPI.getById(returnKeyId) : null
    if (request !== sequence) return
    availableGroups.value = groups
    settings.value = publicSettings
    if (publicSettings.hide_ccs_import_button && importMethod.value === 'ccswitch') {
      importMethod.value = 'magpie'
    }
    keys.value = preferred && !result.items.some((key) => key.id === preferred.id) ? [preferred, ...result.items] : result.items
    total.value = result.total
    if (preferred) {
      selectedKeyId.value = preferred.id
      const p = preferred.group?.platform
      if (p === 'gemini' || p === 'antigravity') selectedClient.value = 'antigravity'
      else if (p === 'anthropic') selectedClient.value = 'claude'
      else if (p === 'openai') selectedClient.value = 'codex'
    }
    preferredKeyId = null
    if (!keys.value.some((key) => key.id === selectedKeyId.value && isConnectKeyUsable(key))) {
      selectedKeyId.value = null
    }
  } catch {
    if (request !== sequence) return
    keys.value = []
    availableGroups.value = []
    selectedKeyId.value = null
    settings.value = null
    error.value = true
    preferredKeyId = null
  } finally {
    if (request === sequence) loading.value = false
  }
}

watch(importMethod, (method) => {
  if (method === 'ccswitch' && showCcSwitch.value && !releases.ccswitch.data) {
    void loadGithubRelease('ccswitch')
  }
})

watch(selectedClient, () => {
  storeHintVisible.value = false
  showManual.value = false
})

watch(selectedKeyId, () => {
  showManual.value = false
  magpieImportAttempted.value = false
  ccImportAttempted.value = false
  const platform = selectedKey.value?.group?.platform
  if (platform === 'openai') {
    ccClient.value = 'codex-http'
  } else if (platform === 'gemini') {
    ccClient.value = 'gemini'
  } else if (platform === 'antigravity') {
    ccClient.value = selectedClient.value === 'antigravity' ? 'gemini' : 'claude'
  } else {
    ccClient.value = 'claude'
  }
})

watch(
  () => auth.user?.id,
  (_userId, previousUserId) => {
    if (previousUserId !== undefined) preferredKeyId = null
    sequence++
    controller?.abort()
    keys.value = []
    availableGroups.value = []
    settings.value = null
    importMethod.value = 'magpie'
    selectedKeyId.value = null
    showCreateModal.value = false
    showManual.value = false
    magpieImportAttempted.value = false
    ccImportAttempted.value = false
    page.value = 1
    search.value = ''
    loading.value = false
    error.value = false
    total.value = 0
    if (auth.user?.id) void loadKeys()
  },
  { immediate: true }
)

onMounted(() => {
  void detectClientArchAsync().then((arch) => {
    if (arch) detectedArch.value = arch
  })
  void loadGithubRelease('codex')
  void loadGithubRelease('magpie')

})

onUnmounted(() => {
  sequence++
  controller?.abort()
  releaseAbort.abort()
  if (copiedTimer) clearTimeout(copiedTimer)
  keys.value = []
  availableGroups.value = []
  settings.value = null
})

async function handleKeyCreated(createdKey: ApiKey) {
  if (!auth.user?.id) return
  if (loading.value || error.value) {
    preferredKeyId = createdKey.id
    await loadKeys()
    return
  }
  const request = sequence
  const creation = ++creationSequence
  const isStale = () => request !== sequence || creation !== creationSequence
  let hydrated = createdKey
  if (!hydrated.group) {
    try {
      hydrated = await keysAPI.getById(createdKey.id)
    } catch {
      hydrated = createdKey
    }
  }
  if (isStale()) return
  const ids = hydrated.group_ids?.length ? hydrated.group_ids : [hydrated.group_id]
  if (ids.some(id => id != null && !availableGroups.value.some(group => group.id === id))) {
    const groups = await userGroupsAPI.getAvailable().catch(() => null)
    if (isStale()) return
    if (groups) availableGroups.value = groups
  }
  const existingIndex = keys.value.findIndex((item) => item.id === hydrated.id)
  if (existingIndex >= 0) {
    keys.value.splice(existingIndex, 1, hydrated)
  } else {
    keys.value = [hydrated, ...keys.value]
    total.value += 1
  }
  if (isConnectKeyUsable(hydrated)) {
    selectedKeyId.value = hydrated.id
  }
}

function openManual() {
  if (canConfigure.value && selectedKey.value && isConnectKeyUsable(selectedKey.value)) {
    showManual.value = true
  }
}

function importWithMagpie() {
  const result = magpieImportResult.value
  if (!selectedKey.value || !isConnectKeyUsable(selectedKey.value) || !result || !('url' in result)) return
  magpieImportAttempted.value = true
  try {
    window.open(result.url, '_self')
  } catch {
    // Persistent help notice covers unsupported protocol handlers.
  }
}

function importWithCcSwitch() {
  const key = selectedKey.value
  if (!canConfigure.value || !key || !isConnectKeyUsable(key) || !showCcSwitch.value) return
  const deeplink = buildCcSwitchImportDeeplink({
    baseUrl: settings.value?.api_base_url || origin,
    platform: key.group?.platform,
    clientType: key.group?.platform === 'gemini' ? 'gemini' : ccClient.value,
    providerName: resolveSiteProviderName(settings.value?.site_name),
    apiKey: key.key,
    usageScript: CC_SWITCH_USAGE_SCRIPT
  })
  ccImportAttempted.value = true
  try {
    window.open(deeplink, '_self')
  } catch {
    // Persistent help notice covers unsupported protocol handlers.
  }
}
</script>

<style scoped>
.connect-panel {
  background: var(--ed-surface-subtle, #faf9f6);
  border: 1px solid var(--ed-border, rgba(17, 24, 39, 0.08));
  border-radius: 12px;
  padding: 18px;
}

.connect-badge-primary {
  display: inline-flex;
  align-items: center;
  border-radius: 9999px;
  padding: 3px 10px;
  font-size: 12px;
  font-weight: 600;
  color: #0f766e;
  background: #f0fdfa;
}

:global(html.dark) .connect-badge-primary {
  color: #99f6e4;
  background: #143737;
}

.connect-badge-muted {
  display: inline-flex;
  align-items: center;
  border-radius: 9999px;
  padding: 3px 10px;
  font-size: 12px;
  font-weight: 500;
  color: var(--ed-text-secondary, #4b5563);
  background: var(--ed-surface-muted, #f2f1ed);
}

.connect-install-cta {
  min-width: 236px;
}

.connect-details {
  border: 1px solid var(--ed-border-strong, rgba(17, 24, 39, 0.14));
  border-radius: 10px;
  background: var(--ed-surface, #ffffff);
}

.connect-details > summary {
  cursor: pointer;
  padding: 12px 14px;
  font-size: 13px;
  font-weight: 500;
  color: var(--ed-text-secondary, #4b5563);
}

.connect-details > summary:hover,
.connect-details[open] > summary {
  color: #0f766e;
}

:global(html.dark) .connect-details > summary:hover,
:global(html.dark) .connect-details[open] > summary {
  color: #99f6e4;
}

.connect-method-card {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  padding: 12px 14px;
  text-align: left;
  border-radius: 12px;
  border: 1px solid var(--ed-border-strong, rgba(17, 24, 39, 0.14));
  background: var(--ed-surface, #ffffff);
  color: var(--ed-text, #111827);
  transition:
    transform 160ms var(--ease-out, cubic-bezier(0.23, 1, 0.32, 1)),
    border-color 150ms ease,
    background-color 150ms ease;
}

.connect-method-card[aria-pressed='true'] {
  border-color: #14b8a6;
  background: #f0fdfa;
  color: #0f766e;
}

:global(html.dark) .connect-method-card[aria-pressed='true'] {
  background: #143737;
  color: #99f6e4;
}

.connect-method-num {
  display: inline-grid;
  place-items: center;
  width: 20px;
  height: 20px;
  border-radius: 9999px;
  font-size: 11px;
  font-weight: 600;
  background: var(--ed-surface-muted, #f2f1ed);
  color: var(--ed-text-secondary, #4b5563);
  flex-shrink: 0;
}

.connect-method-card[aria-pressed='true'] .connect-method-num {
  background: #0f766e;
  color: #ffffff;
}

:global(html.dark) .connect-method-card[aria-pressed='true'] .connect-method-num {
  background: #99f6e4;
  color: #0b1f1e;
}

.connect-steps {
  list-style: none;
  padding: 0;
  counter-reset: connect-step;
}

.connect-steps > li {
  counter-increment: connect-step;
  position: relative;
  padding-left: 28px;
  line-height: 22px;
}

.connect-steps > li::before {
  content: counter(connect-step);
  position: absolute;
  left: 0;
  top: 1px;
  display: grid;
  place-items: center;
  width: 20px;
  height: 20px;
  border-radius: 9999px;
  font-size: 12px;
  font-weight: 600;
  color: #0f766e;
  background: #f0fdfa;
  border: 1px solid rgba(20, 184, 166, 0.25);
}

:global(html.dark) .connect-steps > li::before {
  color: #99f6e4;
  background: #143737;
}

@media (max-width: 510px) {
  .connect-panel {
    padding: 13px;
  }
  .connect-install-cta {
    min-width: 0;
    width: 100%;
  }
}
</style>

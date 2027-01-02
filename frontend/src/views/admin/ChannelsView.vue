<template>
  <AppLayout>
    <TablePageLayout>
      <template #filters>
        <div class="flex flex-col justify-between gap-4 lg:flex-row lg:items-start">
          <!-- Left: Search + Filters -->
          <div class="flex flex-1 flex-wrap items-center gap-3">
            <div class="relative w-full sm:w-64">
              <Icon
                name="search"
                size="md"
                class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-400 dark:text-gray-500"
              />
              <input
                v-model="searchQuery"
                type="text"
                :placeholder="t('admin.channels.searchChannels', 'Search channels...')"
                class="input pl-10"
                @input="handleSearch"
              />
            </div>

            <Select
              v-model="filters.status"
              :options="statusFilterOptions"
              :placeholder="t('admin.channels.allStatus', 'All Status')"
              class="w-40"
              @change="handleStatusChange"
            />
          </div>

          <!-- Right: Actions -->
          <div class="flex w-full flex-shrink-0 flex-wrap items-center justify-end gap-3 lg:w-auto">
            <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.channelPricingListActions" :user-id="authStore.user?.id" />
            <label class="btn btn-secondary cursor-pointer">
              <Icon name="upload" size="md" class="mr-2" />
              {{ t('admin.channels.pricingTransfer.import') }}
              <input data-testid="list-pricing-import" type="file" accept=".json,application/json" class="sr-only" :aria-label="t('admin.channels.pricingTransfer.import')" :disabled="readingPricing || listActionBusy" @change="importListPricing($event)" />
            </label>
            <button data-testid="export-channel-selection" class="btn btn-secondary" :disabled="listActionBusy || (!selectedChannelIds.length && !channels.length)" @click="exportSelectedPricing">
              <Icon name="download" size="md" class="mr-2" />
              {{ t(selectedChannelIds.length ? 'admin.channels.pricingTransfer.exportSelected' : 'admin.channels.pricingTransfer.exportPage') }}
            </button>
            <button
              @click="loadChannels"
              :disabled="loading"
              class="btn btn-secondary"
              :title="t('common.refresh', 'Refresh')"
            >
              <Icon name="refresh" size="md" :class="loading ? 'animate-spin' : ''" />
            </button>
            <button @click="openCreateDialog" class="btn btn-primary">
              <Icon name="plus" size="md" class="mr-2" />
              {{ t('admin.channels.createChannel', 'Create Channel') }}
            </button>
          </div>
        </div>
      </template>

      <template #table>
        <div v-if="selectedChannelIds.length" data-testid="channel-bulk-actions" class="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-lg bg-primary-50 p-3 dark:bg-primary-900/20">
          <div class="flex flex-wrap items-center gap-3 text-sm">
            <span>{{ t('admin.channels.pricingTransfer.selectedCount', { count: selectedChannelIds.length }) }}</span>
            <button class="text-primary-600 hover:underline" @click="selectCurrentPage">{{ t('admin.channels.pricingTransfer.selectPage') }}</button>
            <button class="text-gray-500 hover:underline" @click="selectedChannelKeys = []">{{ t('admin.channels.pricingTransfer.clearSelection') }}</button>
          </div>
          <div class="flex flex-wrap items-center gap-2">
            <button data-testid="bulk-edit-channel-pricing" class="btn btn-secondary btn-sm" :disabled="listActionBusy" @click="openBulkEdit">{{ t('admin.channels.pricingTransfer.bulkEdit') }}</button>
            <label class="btn btn-secondary btn-sm cursor-pointer">
              {{ t('admin.channels.pricingTransfer.importSelected') }}
              <input data-testid="selected-pricing-import" type="file" accept=".json,application/json" class="sr-only" :aria-label="t('admin.channels.pricingTransfer.importSelected')" :disabled="readingPricing || listActionBusy" @change="importListPricing($event, true)" />
            </label>
          </div>
        </div>
        <div v-if="loadError" role="alert" class="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-lg border border-red-200 bg-red-50 p-3 text-sm text-red-700 dark:border-red-900/60 dark:bg-red-950/30 dark:text-red-300">
          <span>{{ loadError }}</span>
          <button type="button" class="btn btn-secondary btn-sm" :disabled="loading" @click="loadChannels">
            {{ loading ? t('common.loading', 'Loading...') : t('common.retry', 'Retry') }}
          </button>
        </div>
        <DataTable
          v-model:selected-keys="selectedChannelKeys"
          selectable
          row-key="id"
          :columns="columns"
          :data="channels"
          :loading="loading"
          :server-side-sort="true"
          default-sort-key="created_at"
          default-sort-order="desc"
          @sort="handleSort"
        >
          <template #cell-name="{ value }">
            <span class="font-medium text-gray-900 dark:text-white">{{ value }}</span>
          </template>

          <template #cell-description="{ value }">
            <span class="text-sm text-gray-600 dark:text-gray-400">{{ value || '-' }}</span>
          </template>

          <template #cell-status="{ row }">
            <Toggle
              :modelValue="row.status === 'active'"
              @update:modelValue="toggleChannelStatus(row)"
            />
          </template>

          <template #cell-group_count="{ row }">
            <span
              class="inline-flex items-center rounded bg-gray-100 px-2 py-0.5 text-xs font-medium text-gray-800 dark:bg-dark-600 dark:text-gray-300"
            >
              {{ (row.group_ids || []).length }}
              {{ t('admin.channels.groupsUnit', 'groups') }}
            </span>
          </template>

          <template #cell-pricing_count="{ row }">
            <span
              class="inline-flex items-center rounded bg-gray-100 px-2 py-0.5 text-xs font-medium text-gray-800 dark:bg-dark-600 dark:text-gray-300"
            >
              {{ (row.model_pricing || []).length }}
              {{ t('admin.channels.pricingUnit', 'pricing rules') }}
            </span>
          </template>

          <template #cell-created_at="{ value }">
            <span class="text-sm text-gray-600 dark:text-gray-400">
              {{ formatDate(value) }}
            </span>
          </template>

          <template #cell-actions="{ row }">
            <div class="flex flex-wrap items-center gap-1">
              <button
                @click="openEditDialog(row)"
                class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-gray-100 hover:text-primary-600 dark:hover:bg-dark-700 dark:hover:text-primary-400"
              >
                <Icon name="edit" size="sm" />
                <span class="text-xs">{{ t('common.edit', 'Edit') }}</span>
              </button>
              <button
                data-testid="copy-channel-pricing"
                @click="copyChannelPricing(row)"
                :disabled="listActionBusy"
                class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-gray-100 hover:text-primary-600 dark:hover:bg-dark-700 dark:hover:text-primary-400"
              >
                <Icon name="copy" size="sm" />
                <span class="text-xs">{{ t('admin.channels.pricingTransfer.copy') }}</span>
              </button>
              <button
                data-testid="export-channel-pricing"
                @click="exportChannelPricing(row)"
                :disabled="listActionBusy"
                class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-gray-100 hover:text-primary-600 dark:hover:bg-dark-700 dark:hover:text-primary-400"
              >
                <Icon name="download" size="sm" />
                <span class="text-xs">{{ t('admin.channels.pricingTransfer.export') }}</span>
              </button>
              <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.channelPricingListActions" :user-id="authStore.user?.id" />
              <button
                @click="handleDelete(row)"
                class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20 dark:hover:text-red-400"
              >
                <Icon name="trash" size="sm" />
                <span class="text-xs">{{ t('common.delete', 'Delete') }}</span>
              </button>
            </div>
          </template>

          <template #empty>
            <EmptyState
              :title="t('admin.channels.noChannelsYet', 'No Channels Yet')"
              :description="t('admin.channels.createFirstChannel', 'Create your first channel to manage model pricing')"
              :action-text="t('admin.channels.createChannel', 'Create Channel')"
              @action="openCreateDialog"
            />
          </template>
        </DataTable>
      </template>

      <template #pagination>
        <Pagination
          v-if="pagination.total > 0"
          :page="pagination.page"
          :total="pagination.total"
          :page-size="pagination.page_size"
          @update:page="handlePageChange"
          @update:pageSize="handlePageSizeChange"
        />
      </template>
    </TablePageLayout>

    <!-- Create/Edit Dialog -->
    <BaseDialog
      :show="showDialog"
      :title="editingChannel ? t('admin.channels.editChannel', 'Edit Channel') : t('admin.channels.createChannel', 'Create Channel')"
      width="extra-wide"
      :close-on-escape="!submitting"
      :show-close-button="!submitting"
      @close="requestClose"
    >
      <div class="channel-dialog-body">
        <p v-if="submitError" role="alert" class="mb-4 rounded-lg border border-red-200 bg-red-50 p-3 text-sm text-red-700 dark:border-red-900/60 dark:bg-red-950/30 dark:text-red-300">
          {{ submitError }}
        </p>
        <p v-if="pricingDraft" class="mb-4 rounded-lg bg-primary-50 p-3 text-sm text-primary-800 dark:bg-primary-900/20 dark:text-primary-200">
          {{ t('admin.channels.pricingTransfer.draftHint') }}
          <span v-if="pricingImportQueue.length">{{ t('admin.channels.pricingTransfer.remainingImports', { count: pricingImportQueue.length }) }}</span>
        </p>
        <!-- Tab Bar -->
        <div v-if="groupsError" role="alert" class="mb-3 flex flex-wrap items-center justify-between gap-3 rounded-lg border border-amber-200 bg-amber-50 p-3 text-sm text-amber-800 dark:border-amber-900/60 dark:bg-amber-950/30 dark:text-amber-200">
          <span>{{ groupsError }}</span>
          <button type="button" class="btn btn-secondary btn-sm" :disabled="groupsLoading" @click="loadGroups">
            {{ groupsLoading ? t('common.loading', 'Loading...') : t('common.retry', 'Retry') }}
          </button>
        </div>
        <div class="flex items-center border-b border-gray-200 dark:border-dark-700 flex-shrink-0 -mx-4 sm:-mx-6 px-4 sm:px-6 -mt-3 sm:-mt-4">
          <!-- Basic Settings Tab -->
          <button
            type="button"
            @click="activeTab = 'basic'"
            class="channel-tab"
            :class="activeTab === 'basic' ? 'channel-tab-active' : 'channel-tab-inactive'"
          >
            {{ t('admin.channels.form.basicSettings') }}
          </button>
          <!-- Platform Tabs (only enabled) -->
          <button
            v-for="section in form.platforms.filter(s => s.enabled)"
            :key="section.platform"
            type="button"
            @click="activeTab = section.platform"
            class="channel-tab group"
            :class="activeTab === section.platform ? 'channel-tab-active' : 'channel-tab-inactive'"
          >
            <PlatformIcon :platform="section.platform" size="xs" :class="platformTextClass(section.platform)" />
            <span :class="platformTextClass(section.platform)">{{ t('admin.groups.platforms.' + section.platform, catalogPlatformLabel(section.platform)) }}</span>
          </button>
        </div>

        <!-- Tab Content -->
        <form id="channel-form" @submit.prevent="handleSubmit" class="flex-1 overflow-y-auto pt-4">
          <!-- Basic Settings Tab -->
          <div v-show="activeTab === 'basic'" class="space-y-5">
            <section data-testid="channel-config-summary" class="rounded-xl border border-primary-100 bg-primary-50/70 p-4 dark:border-primary-900/50 dark:bg-primary-950/20">
              <div class="flex flex-wrap items-start justify-between gap-3">
                <div>
                  <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.channels.form.configSummaryTitle', 'Configuration summary') }}</h2>
                  <p class="mt-1 text-xs text-gray-600 dark:text-dark-300">{{ t('admin.channels.form.configSummaryHint', 'Review the routing and billing impact before saving.') }}</p>
                </div>
                <span
                  class="rounded-full px-2.5 py-1 text-xs font-medium"
                  :class="channelConfigSummary.warnings.length ? 'bg-amber-100 text-amber-800 dark:bg-amber-900/40 dark:text-amber-200' : 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/40 dark:text-emerald-200'"
                >
                  {{ channelConfigSummary.warnings.length ? t('admin.channels.form.configSummaryReview', { count: channelConfigSummary.warnings.length }) : t('admin.channels.form.configSummaryReady', 'Ready to review') }}
                </span>
              </div>
              <dl class="mt-4 grid grid-cols-2 gap-3 text-xs sm:grid-cols-4">
                <div class="rounded-lg bg-white/80 p-3 dark:bg-dark-800/70"><dt class="text-gray-500 dark:text-dark-400">{{ t('admin.channels.form.configSummaryPlatforms', 'Platforms') }}</dt><dd class="mt-1 text-base font-semibold tabular-nums text-gray-900 dark:text-white">{{ channelConfigSummary.platforms }}</dd></div>
                <div class="rounded-lg bg-white/80 p-3 dark:bg-dark-800/70"><dt class="text-gray-500 dark:text-dark-400">{{ t('admin.channels.form.configSummaryGroups', 'Groups') }}</dt><dd class="mt-1 text-base font-semibold tabular-nums text-gray-900 dark:text-white">{{ channelConfigSummary.groups }}</dd></div>
                <div class="rounded-lg bg-white/80 p-3 dark:bg-dark-800/70"><dt class="text-gray-500 dark:text-dark-400">{{ t('admin.channels.form.configSummaryPricing', 'Pricing rules') }}</dt><dd class="mt-1 text-base font-semibold tabular-nums text-gray-900 dark:text-white">{{ channelConfigSummary.pricing }}</dd></div>
                <div class="rounded-lg bg-white/80 p-3 dark:bg-dark-800/70"><dt class="text-gray-500 dark:text-dark-400">{{ t('admin.channels.form.configSummaryMappings', 'Mappings') }}</dt><dd class="mt-1 text-base font-semibold tabular-nums text-gray-900 dark:text-white">{{ channelConfigSummary.mappings }}</dd></div>
              </dl>
              <ul v-if="channelConfigSummary.warnings.length" class="mt-3 space-y-1 text-xs text-amber-800 dark:text-amber-200">
                <li v-for="warning in channelConfigSummary.warnings" :key="warning" class="flex items-start gap-2"><span aria-hidden="true">•</span><span>{{ warning }}</span></li>
              </ul>
            </section>

            <!-- Name -->
            <div>
              <label class="input-label">{{ t('admin.channels.form.name', 'Name') }} <span class="text-red-500">*</span></label>
              <input
                v-model="form.name"
                type="text"
                required
                class="input"
                :placeholder="t('admin.channels.form.namePlaceholder', 'Enter channel name')"
              />
            </div>

            <!-- Description -->
            <div>
              <label class="input-label">{{ t('admin.channels.form.description', 'Description') }}</label>
              <textarea
                v-model="form.description"
                rows="2"
                class="input"
                :placeholder="t('admin.channels.form.descriptionPlaceholder', 'Optional description')"
              ></textarea>
            </div>

            <!-- Status (edit only) -->
            <div v-if="editingChannel">
              <label class="input-label">{{ t('admin.channels.form.status', 'Status') }}</label>
              <Select v-model="form.status" :options="statusEditOptions" />
            </div>

            <!-- Model Restriction -->
            <div>
              <label class="flex items-center gap-2 cursor-pointer">
                <input
                  type="checkbox"
                  v-model="form.restrict_models"
                  class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500"
                />
                <span class="input-label mb-0">{{ t('admin.channels.form.restrictModels', 'Restrict Models') }}</span>
              </label>
              <p class="mt-1 ml-6 text-xs text-gray-400">
                {{ t('admin.channels.form.restrictModelsHint', 'When enabled, only models in the pricing list are allowed. Others will be rejected.') }}
              </p>
            </div>

            <!-- Expose actual response model to users -->
            <div>
              <label class="flex items-center gap-2 cursor-pointer">
                <input
                  type="checkbox"
                  v-model="form.expose_response_model"
                  data-testid="channel-expose-response-model"
                  class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500"
                />
                <span class="input-label mb-0">{{ t('admin.channels.form.exposeResponseModel', 'Show Actual Model to Users') }}</span>
<NewFeatureBadge v-if="authStore.isAdmin" :notice-id="NEW_FEATURE_NOTICES.channelResponseModel" :user-id="authStore.user?.id" />
              </label>
              <p class="mt-1 ml-6 text-xs text-gray-400">
                {{ t('admin.channels.form.exposeResponseModelHint') }}
              </p>
            </div>

            <!-- Billing Basis -->
            <div>
              <label class="input-label">{{ t('admin.channels.form.billingModelSource', 'Billing Basis') }}</label>
              <Select v-model="form.billing_model_source" :options="billingModelSourceOptions" />
              <p class="mt-1 text-xs text-gray-400">
                {{ t('admin.channels.form.billingModelSourceHint', 'Controls which model name is used for pricing lookup') }}
              </p>
            </div>

            <!-- Platform Management -->
            <div class="space-y-3">
              <label class="input-label mb-0">{{ t('admin.channels.form.platformConfig') }}</label>
              <div class="flex flex-wrap gap-2">
                <label
                  v-for="p in platformOrder"
                  :key="p"
                  class="inline-flex cursor-pointer items-center gap-1.5 rounded-md border px-3 py-1.5 text-sm transition-colors"
                  :class="activePlatforms.includes(p)
                    ? 'bg-primary-50 border-primary-300 dark:bg-primary-900/20 dark:border-primary-700'
                    : 'border-gray-200 hover:bg-gray-50 dark:border-dark-600 dark:hover:bg-dark-700'"
                >
                  <input
                    type="checkbox"
                    :checked="activePlatforms.includes(p)"
                    class="h-3.5 w-3.5 rounded border-gray-300 text-primary-600 focus:ring-primary-500"
                    @change="togglePlatform(p)"
                  />
                  <PlatformIcon :platform="p" size="xs" :class="platformTextClass(p)" />
                  <span :class="platformTextClass(p)">{{ t('admin.groups.platforms.' + p, catalogPlatformLabel(p)) }}</span>
                </label>
              </div>
            </div>

            <!-- Apply Pricing to Account Stats (toggle only in basic settings) -->
            <div class="border-t border-gray-200 pt-4 dark:border-dark-700">
              <div class="flex items-center justify-between">
                <div>
                  <label class="text-sm font-medium text-gray-700 dark:text-gray-300">
                    {{ t('admin.channels.form.applyPricingToAccountStats') }}
                  </label>
                  <p class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">
                    {{ t('admin.channels.form.applyPricingToAccountStatsDesc') }}
                  </p>
                </div>
                <Toggle
                  :modelValue="form.apply_pricing_to_account_stats"
                  @update:modelValue="form.apply_pricing_to_account_stats = $event"
                />
              </div>
            </div>
          </div>

          <!-- Platform Tab Content -->
          <div
            v-for="(section, sIdx) in form.platforms"
            :key="'tab-' + section.platform"
            v-show="section.enabled && activeTab === section.platform"
            class="space-y-4"
          >
            <!-- Groups -->
            <div>
              <label class="input-label text-xs">
                {{ t('admin.channels.form.groups', 'Associated Groups') }} <span class="text-red-500">*</span>
                <span v-if="section.group_ids.length > 0" class="ml-1 font-normal text-gray-400">
                  ({{ t('admin.channels.form.selectedCount', { count: section.group_ids.length }) }})
                </span>
              </label>
              <div class="max-h-40 overflow-auto rounded-lg border border-gray-200 bg-gray-50 p-2 dark:border-dark-600 dark:bg-dark-900">
                <div v-if="groupsLoading" class="py-2 text-center text-xs text-gray-500">
                  {{ t('common.loading', 'Loading...') }}
                </div>
                <div v-else-if="getGroupsForPlatform(section.platform).length === 0" class="py-2 text-center text-xs text-gray-500">
                  {{ t('admin.channels.form.noGroupsAvailable', 'No groups available') }}
                </div>
                <div v-else class="flex flex-wrap gap-1">
                  <label
                    v-for="group in getGroupsForPlatform(section.platform)"
                    :key="group.id"
                    class="inline-flex cursor-pointer items-center gap-1.5 rounded-md border border-gray-200 px-2 py-1 text-xs transition-colors hover:bg-gray-50 dark:border-dark-600 dark:hover:bg-dark-700"
                    :class="[
                      section.group_ids.includes(group.id) ? 'bg-primary-50 border-primary-300 dark:bg-primary-900/20 dark:border-primary-700' : '',
                      isGroupInOtherChannel(group.id, section.platform) ? 'opacity-40' : ''
                    ]"
                  >
                    <input
                      type="checkbox"
                      :checked="section.group_ids.includes(group.id)"
                      :disabled="isGroupInOtherChannel(group.id, section.platform)"
                      class="h-3 w-3 rounded border-gray-300 text-primary-600 focus:ring-primary-500"
                      @change="toggleGroupInSection(sIdx, group.id)"
                    />
                    <span :class="['font-medium', platformTextClass(group.platform)]">{{ group.name }}</span>
                    <span
                      :class="['rounded-full px-1 py-0 text-[10px]', platformBadgeLightClass(group.platform)]"
                    >{{ group.rate_multiplier }}x</span>
                    <span class="text-[10px] text-gray-400">{{ group.account_count || 0 }}</span>
                    <span
                      v-if="isGroupInOtherChannel(group.id, section.platform)"
                      class="text-[10px] text-gray-400"
                    >{{ getGroupInOtherChannelLabel(group.id) }}</span>
                  </label>
                </div>
              </div>
            </div>

            <!-- Web Search Emulation (platform whitelist, hidden when global disabled) -->
            <div v-if="WEB_SEARCH_EMULATION_PLATFORMS.has(section.platform) && webSearchGlobalEnabled" class="border-t border-gray-200 pt-3 dark:border-dark-600">
              <div class="flex items-center justify-between">
                <div>
                  <label class="text-xs font-medium text-gray-700 dark:text-gray-300">
                    {{ t('admin.channels.form.webSearchEmulation') }}
                  </label>
                  <p class="mt-0.5 text-[11px] text-red-500 dark:text-red-400">
                    {{ t('admin.channels.form.webSearchEmulationHint') }}
                  </p>
                </div>
                <Toggle v-model="section.web_search_emulation" />
              </div>
            </div>

            <!-- Codex Image Generation Bridge (OpenAI only) -->
            <div v-if="section.platform === 'openai'" class="border-t border-gray-200 pt-3 dark:border-dark-600">
              <div class="flex items-center justify-between gap-4">
                <div>
                  <label class="text-xs font-medium text-gray-700 dark:text-gray-300">
                    {{ t('admin.channels.form.codexImageGenerationBridge') }}
                  </label>
                  <p class="mt-0.5 text-[11px] text-amber-600 dark:text-amber-400">
                    {{ t('admin.channels.form.codexImageGenerationBridgeHint') }}
                  </p>
                </div>
                <Toggle v-model="section.codex_image_generation_bridge" />
              </div>
            </div>

            <CodexVideoReadSettings
              v-if="section.platform === 'openai'"
              :user-id="authStore.user?.id"
              v-model:mode="section.codex_video_read_bridge"
              scope="channel"
            />

            <!-- Bedrock CC Compatibility (Anthropic only) -->
            <div v-if="section.platform === 'anthropic'" class="border-t border-gray-200 pt-3 dark:border-dark-600">
              <div class="flex items-center justify-between gap-4">
                <div>
                  <label class="text-xs font-medium text-gray-700 dark:text-gray-300">
                    {{ t('admin.channels.form.bedrockCCCompat') }}
                  </label>
                  <p class="mt-0.5 text-[11px] text-amber-600 dark:text-amber-400">
                    {{ t('admin.channels.form.bedrockCCCompatHint') }}
                  </p>
                </div>
                <Toggle v-model="section.bedrock_cc_compat" />
              </div>
            </div>

            <!-- Model Mapping -->
            <ChannelModelMappingEditor
              :model-value="section.model_mapping"
              :notice-user-id="authStore.user?.id"
              @update:model-value="section.model_mapping = $event"
            />

            <!-- Model Pricing -->
            <div>
              <div class="mb-1 flex flex-wrap items-center justify-between gap-2">
                <label class="input-label text-xs mb-0">{{ t('admin.channels.form.modelPricing', 'Model Pricing') }}</label>
                <div class="flex flex-wrap items-center gap-2">
                  <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.channelPricingTransfer" :user-id="authStore.user?.id" />
                  <button type="button" class="text-xs text-primary-600 hover:text-primary-700" @click="exportPricing(sIdx)">
                    {{ t('admin.channels.pricingTransfer.export') }}
                  </button>
                  <label class="cursor-pointer text-xs text-primary-600 hover:text-primary-700">
                    {{ t('admin.channels.pricingTransfer.import') }}
                    <input type="file" accept=".json,application/json" class="sr-only" :aria-label="t('admin.channels.pricingTransfer.import')" :disabled="readingPricing" @change="importPricing(sIdx, $event)" />
                  </label>
                  <button
                    v-if="supportsPricingModelSync(section.platform)"
                    type="button"
                    @click="syncLatestModels(sIdx)"
                    :disabled="!!syncingPlatform"
                    class="text-xs text-gray-500 hover:text-primary-600 disabled:opacity-50"
                  >
                    {{ syncingPlatform === section.platform ? t('admin.channels.form.syncingModels') : t('admin.channels.form.syncLatestModels') }}
                  </button>
                  <button type="button" @click="addPricingEntry(sIdx)" class="text-xs text-primary-600 hover:text-primary-700">
                    + {{ t('common.add', 'Add') }}
                  </button>
                </div>
              </div>
              <p class="mb-2 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.channels.pricingTransfer.hint') }}</p>
              <div
                v-if="section.model_pricing.length === 0"
                class="rounded border border-dashed border-gray-300 p-2 text-center text-xs text-gray-400 dark:border-dark-500"
              >
                {{ t('admin.channels.form.noPricingRules', 'No pricing rules yet. Click "Add" to create one.') }}
              </div>
              <div v-else class="space-y-2">
                <PricingEntryCard :notice-user-id="authStore.user?.id"
                  v-for="(entry, idx) in section.model_pricing"
                  :key="idx"
                  :entry="entry"
                  :platform="section.platform"
                  enable-time-pricing
                  enable-tier-multipliers
                  @update="updatePricingEntry(sIdx, idx, $event)"
                  @remove="removePricingEntry(sIdx, idx)"
                />
              </div>
            </div>

            <!-- Account Stats Pricing Rules (per-platform, always visible) -->
            <div class="mt-4 border-t border-gray-200 pt-4 dark:border-dark-700 space-y-3">
              <div class="flex items-center justify-between">
                <h4 class="text-sm font-medium text-gray-700 dark:text-gray-300">
                  {{ t('admin.channels.form.accountStatsPricingRules') }}
                </h4>
                <button
                  type="button"
                  @click="addAccountStatsRule(sIdx)"
                  class="rounded-lg border border-primary-300 px-3 py-1 text-xs font-medium text-primary-600 hover:bg-primary-50 dark:border-primary-600 dark:text-primary-400 dark:hover:bg-primary-900/20"
                >
                  + {{ t('admin.channels.form.addRule') }}
                </button>
              </div>

              <!-- Filter rules for this platform's groups -->
              <p
                v-if="section.account_stats_pricing_rules.length === 0"
                class="text-xs italic text-gray-400 dark:text-gray-500"
              >
                {{ t('admin.channels.form.noRulesConfigured') }}
              </p>

              <div
                v-for="(rule, ruleIndex) in section.account_stats_pricing_rules"
                :key="ruleIndex"
                class="space-y-3 rounded-lg border border-gray-200 p-4 dark:border-dark-600"
              >
                <div class="flex items-center justify-between">
                  <input
                    v-model="rule.name"
                    :placeholder="t('admin.channels.form.ruleName')"
                    class="bg-transparent text-sm font-medium text-gray-700 placeholder-gray-400 outline-none dark:text-gray-300"
                  />
                  <button type="button" @click="removeAccountStatsRule(sIdx, ruleIndex)" class="text-xs text-red-500 hover:text-red-700">
                    {{ t('common.delete') }}
                  </button>
                </div>

                <div>
                  <label class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.channels.form.ruleGroups') }}</label>
                  <div class="mt-1 flex flex-wrap gap-1">
                    <label
                      v-for="gid in section.group_ids"
                      :key="gid"
                      class="inline-flex cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-xs transition-colors"
                      :class="rule.group_ids.includes(gid)
                        ? 'border-primary-300 bg-primary-50 dark:border-primary-700 dark:bg-primary-900/20'
                        : 'border-gray-200 hover:bg-gray-50 dark:border-dark-600 dark:hover:bg-dark-700'"
                    >
                      <input type="checkbox" :checked="rule.group_ids.includes(gid)" class="h-3 w-3 rounded border-gray-300 text-primary-600 focus:ring-primary-500" @change="rule.group_ids.includes(gid) ? rule.group_ids.splice(rule.group_ids.indexOf(gid), 1) : rule.group_ids.push(gid)" />
                      <span :class="['font-medium', platformTextClass(section.platform)]">{{ getGroupNameById(gid) }}</span>
                    </label>
                  </div>
                  <p v-if="section.group_ids.length === 0" class="mt-1 text-xs text-gray-400">
                    {{ t('admin.channels.form.noGroupsInChannel') }}
                  </p>
                </div>

                <div>
                  <label class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.channels.form.ruleAccounts') }}</label>
                  <!-- Selected account chips -->
                  <div class="mt-1 flex flex-wrap gap-1">
                    <span
                      v-for="accountId in rule.account_ids"
                      :key="accountId"
                      class="inline-flex items-center gap-1 rounded-md border border-primary-300 bg-primary-50 px-2 py-0.5 text-xs dark:border-primary-700 dark:bg-primary-900/20"
                    >
                      <span :class="['font-medium', platformTextClass(section.platform)]">{{ getRuleAccountLabel(accountId) }}</span>
                      <button type="button" @click="removeRuleAccount(rule, accountId)" class="text-gray-400 hover:text-red-500">
                        <Icon name="x" size="xs" />
                      </button>
                    </span>
                  </div>
                  <!-- Account search input -->
                  <div class="relative mt-1 rule-account-search-container">
                    <input
                      v-model="ruleAccountSearchKeyword[`${section.platform}-${ruleIndex}`]"
                      type="text"
                      class="input text-sm"
                      :placeholder="t('admin.channels.form.searchAccountPlaceholder')"
                      @input="onRuleAccountSearchInput(section.platform, ruleIndex)"
                      @focus="onRuleAccountSearchFocus(section.platform, ruleIndex)"
                    />
                    <!-- Search results dropdown -->
                    <div
                      v-if="showRuleAccountDropdown[`${section.platform}-${ruleIndex}`] && (ruleAccountSearchResults[`${section.platform}-${ruleIndex}`]?.length ?? 0) > 0"
                      class="absolute z-50 mt-1 max-h-48 w-full overflow-auto rounded-lg border bg-white shadow-lg dark:border-dark-600 dark:bg-dark-800"
                    >
                      <button
                        v-for="account in ruleAccountSearchResults[`${section.platform}-${ruleIndex}`]"
                        :key="account.id"
                        type="button"
                        @click="selectRuleAccount(rule, account, section.platform, ruleIndex)"
                        class="w-full px-3 py-2 text-left text-sm hover:bg-gray-100 dark:hover:bg-dark-700"
                        :class="{ 'opacity-50': rule.account_ids.includes(account.id) }"
                        :disabled="rule.account_ids.includes(account.id)"
                      >
                        <span :class="platformTextClass(account.platform)">{{ account.name }}</span>
                        <span class="ml-2 text-xs text-gray-400">#{{ account.id }}</span>
                      </button>
                    </div>
                  </div>
                  <p class="mt-1 text-xs text-gray-400">
                    {{ t('admin.channels.form.ruleAccountsHint') }}
                  </p>
                </div>

                <div>
                  <div class="mb-1 flex items-center justify-between">
                    <label class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.channels.form.ruleModelPricing') }}</label>
                    <button type="button" @click="addRulePricingEntry(sIdx, ruleIndex)" class="text-xs text-primary-600 hover:text-primary-700">
                      + {{ t('common.add') }}
                    </button>
                  </div>
                  <div v-if="rule.pricing.length === 0" class="rounded border border-dashed border-gray-300 p-2 text-center text-xs text-gray-400 dark:border-dark-500">
                    {{ t('admin.channels.form.noPricingRules') }}
                  </div>
                  <div v-else class="space-y-2">
                    <PricingEntryCard :notice-user-id="authStore.user?.id"
                      v-for="(entry, pIdx) in rule.pricing"
                      :key="pIdx"
                      :entry="entry"
                      :platform="section.platform"
                      @update="rule.pricing.splice(pIdx, 1, $event)"
                      @remove="removeRulePricingEntry(sIdx, ruleIndex, pIdx)"
                    />
                  </div>
                </div>
              </div>
            </div>
          </div>
        </form>
      </div>

      <template #footer>
        <div class="flex justify-end gap-3">
          <button @click="requestClose" type="button" :disabled="submitting" class="btn btn-secondary">
            {{ t('common.cancel', 'Cancel') }}
          </button>
          <button
            type="submit"
            form="channel-form"
            :disabled="submitting"
            class="btn btn-primary"
          >
            {{ submitting
              ? t('common.submitting', 'Submitting...')
              : editingChannel
                ? t('common.update', 'Update')
                : t('common.create', 'Create')
            }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <ConfirmDialog
      :show="showDiscardDialog"
      :title="t('admin.channels.discardChanges', 'Discard unsaved changes?')"
      :message="t('admin.channels.discardChangesMessage', 'Your changes will be lost.')"
      :confirm-text="t('common.discard', 'Discard')"
      :cancel-text="t('common.keepEditing', 'Keep editing')"
      :danger="true"
      @confirm="confirmDiscard"
      @cancel="showDiscardDialog = false"
    />

    <BulkEditChannelDialog :notice-user-id="authStore.user?.id"
      :show="showBulkEdit"
      :channels="bulkEditChannels"
      :initial-pricing="bulkInitialPricing"
      :initial-pricing-by-id="bulkInitialPricingById"
      @close="showBulkEdit = false"
      @updated="handleBulkUpdated"
    />

    <ConfirmDialog
      :show="!!pendingPricingImport"
      :title="t('admin.channels.pricingTransfer.import')"
      :message="t('admin.channels.pricingTransfer.confirm', { count: pendingPricingImport?.entries.length ?? 0, platform: pendingPricingImport?.section.platform ?? '' })"
      :confirm-text="t('common.confirm')"
      :cancel-text="t('common.cancel')"
      @confirm="confirmPricingImport"
      @cancel="pendingPricingImport = null"
    />

    <!-- Delete Confirmation -->
    <ConfirmDialog
      :show="showDeleteDialog"
      :title="t('admin.channels.deleteChannel', 'Delete Channel')"
      :message="deleteConfirmMessage"
      :confirm-text="t('common.delete', 'Delete')"
      :cancel-text="t('common.cancel', 'Cancel')"
      :danger="true"
      @confirm="confirmDelete"
      @cancel="showDeleteDialog = false"
    />
  </AppLayout>
</template>

<script setup lang="ts">

import { ref, reactive, computed, inject, onBeforeUnmount, onMounted, onUnmounted, watch } from 'vue'
import { useAuthStore } from '@/stores/auth'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { MAX_PRICING_FILE_BYTES, parseChannelPricing, serializeChannelPricing } from './channelPricingTransfer'
import { channelPricingToPlatforms, parsePricingCollection, parsePricingImport, serializePricingBundle, serializePricingCollection, type PricingBundle } from './channelPricingBundle'
import { matchedRouteKey, onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'
import { adminAPI } from '@/api/admin'
import type { Channel, ChannelModelPricing, CreateChannelRequest, UpdateChannelRequest, AccountStatsPricingRule } from '@/api/admin/channels'
import type { PricingFormEntry } from '@/components/admin/channel/types'
import { apiIntervalsToForm, apiTimePricingToForm, createDefaultTimePricingForm, findModelConflict, formIntervalsToAPI, formReasoningEffortMultipliersToAPI, formTimePricingToAPI, isValidPositiveMultiplier, mTokToPerToken, perTokenToMTok, validateIntervals, validateReasoningEffortMultipliers, validateTimePricing } from '@/components/admin/channel/types'
import type { AdminGroup, GroupPlatform } from '@/types'
import type { Column } from '@/components/common/types'
import { platformTextClass, platformBadgeLightClass, platformLabel as catalogPlatformLabel } from '@/utils/platformColors'
import { listPlatformIds, supportsPricingModelSync } from '@/constants/platformCatalog'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import Select from '@/components/common/Select.vue'
import CodexVideoReadSettings from '@/components/account/CodexVideoReadSettings.vue'
import { type VideoReadMode, videoReadMode } from '@/utils/codexVideoRead'
import Icon from '@/components/icons/Icon.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import Toggle from '@/components/common/Toggle.vue'
import PricingEntryCard from '@/components/admin/channel/PricingEntryCard.vue'
import ChannelModelMappingEditor from '@/components/admin/channel/ChannelModelMappingEditor.vue'
import BulkEditChannelDialog from '@/components/admin/channel/BulkEditChannelDialog.vue'
import { getPersistedPageSize } from '@/composables/usePersistedPageSize'
import { useKeyedDebouncedSearch } from '@/composables/useKeyedDebouncedSearch'

const operationsRoute = useRoute()
const operationsRouter = useRouter()
const { t } = useI18n()
const appStore = useAppStore()

// Web Search global enabled state (loaded once on mount)
// Channel dimensions supported by the Anthropic-compatible gateway paths.
// Keep render/submit in sync; backend merge preserves dimensions unknown to this
// editor. Account-level overrides retain their separate platform/type guards.
const WEB_SEARCH_EMULATION_PLATFORMS: ReadonlySet<string> = new Set([
  'anthropic',
  'openai',
  'command_code',
  'opencode_go',
  'minimax',
  'zhipu',
])

const webSearchGlobalEnabled = ref(false)
async function loadWebSearchGlobalState() {
  try {
    const cfg = await adminAPI.settings.getWebSearchEmulationConfig()
    webSearchGlobalEnabled.value = cfg?.enabled === true && (cfg?.providers?.length ?? 0) > 0
  } catch (err: unknown) {
    console.warn('Failed to load web search global state:', err)
    webSearchGlobalEnabled.value = false
  }
}

// ── Form-level pricing rule type (per-platform) ──
interface FormPricingRule {
  name: string
  group_ids: number[]
  account_ids: number[]
  pricing: PricingFormEntry[]
}

// ── Platform Section type ──
interface PlatformSection {
  platform: GroupPlatform
  enabled: boolean
  collapsed: boolean
  group_ids: number[]
  model_mapping: Record<string, string>
  model_pricing: PricingFormEntry[]
  web_search_emulation: boolean
  codex_image_generation_bridge: boolean
  codex_video_read_bridge: VideoReadMode
  bedrock_cc_compat: boolean
  account_stats_pricing_rules: FormPricingRule[]
}

// ── Table columns ──
const columns = computed<Column[]>(() => [
  { key: 'name', label: t('admin.channels.columns.name', 'Name'), sortable: true },
  { key: 'description', label: t('admin.channels.columns.description', 'Description'), sortable: false },
  { key: 'status', label: t('admin.channels.columns.status', 'Status'), sortable: true },
  { key: 'group_count', label: t('admin.channels.columns.groups', 'Groups'), sortable: false },
  { key: 'pricing_count', label: t('admin.channels.columns.pricing', 'Pricing'), sortable: false },
  { key: 'created_at', label: t('admin.channels.columns.createdAt', 'Created'), sortable: true },
  { key: 'actions', label: t('admin.channels.columns.actions', 'Actions'), sortable: false }
])

const statusFilterOptions = computed(() => [
  { value: '', label: t('admin.channels.allStatus', 'All Status') },
  { value: 'active', label: t('admin.channels.statusActive', 'Active') },
  { value: 'disabled', label: t('admin.channels.statusDisabled', 'Disabled') }
])

const statusEditOptions = computed(() => [
  { value: 'active', label: t('admin.channels.statusActive', 'Active') },
  { value: 'disabled', label: t('admin.channels.statusDisabled', 'Disabled') }
])

const billingModelSourceOptions = computed(() => [
  { value: 'channel_mapped', label: t('admin.channels.form.billingModelSourceChannelMapped', 'Bill by channel-mapped model') },
  { value: 'requested', label: t('admin.channels.form.billingModelSourceRequested', 'Bill by requested model') },
  { value: 'upstream', label: t('admin.channels.form.billingModelSourceUpstream', 'Bill by final upstream model') },
  { value: 'response_model', label: t('admin.channels.form.billingModelSourceResponse', 'Bill by upstream response model') }
])

// ── State ──
const channels = ref<Channel[]>([])
const selectedChannelKeys = ref<(string | number)[]>([])
const selectedChannelIds = computed(() => selectedChannelKeys.value.map(Number).filter(Number.isSafeInteger))
const listActionBusy = ref(false)
const showBulkEdit = ref(false)
const bulkEditChannels = ref<Channel[]>([])
const bulkInitialPricing = ref<PricingBundle>()
const bulkInitialPricingById = ref<Record<number, PricingBundle>>()
const pricingDraft = ref(false)
const pricingImportQueue = ref<PricingBundle[]>([])
const loading = ref(false)
const loadError = ref('')
const searchQuery = ref('')
const filters = reactive({ status: '' })
const pagination = reactive({
  page: 1,
  page_size: getPersistedPageSize(),
  total: 0
})
const sortState = reactive({
  sort_by: 'created_at',
  sort_order: 'desc' as 'asc' | 'desc'
})

function queryString(value: unknown): string {
  if (Array.isArray(value)) return String(value[0] ?? '')
  return typeof value === 'string' ? value : ''
}

function positiveQueryNumber(value: unknown, fallback: number, max = Number.MAX_SAFE_INTEGER): number {
  const parsed = Number.parseInt(queryString(value), 10)
  return Number.isSafeInteger(parsed) && parsed > 0 ? Math.min(parsed, max) : fallback
}

function applyListStateFromRoute(): boolean {
  const routeQuery = operationsRoute?.query ?? {}
  const nextSearch = queryString(routeQuery.search)
  const nextStatus = ['active', 'disabled'].includes(queryString(routeQuery.status))
    ? queryString(routeQuery.status)
    : ''
  const nextPage = positiveQueryNumber(routeQuery.page, 1)
  const nextPageSize = positiveQueryNumber(routeQuery.page_size, pagination.page_size, 1000)
  const requestedSortBy = queryString(routeQuery.sort_by)
  const nextSortBy = ['name', 'status', 'created_at'].includes(requestedSortBy) ? requestedSortBy : 'created_at'
  const nextSortOrder = queryString(routeQuery.sort_order) === 'asc' ? 'asc' : 'desc'
  const changed = searchQuery.value !== nextSearch
    || filters.status !== nextStatus
    || pagination.page !== nextPage
    || pagination.page_size !== nextPageSize
    || sortState.sort_by !== nextSortBy
    || sortState.sort_order !== nextSortOrder

  searchQuery.value = nextSearch
  filters.status = nextStatus
  pagination.page = nextPage
  pagination.page_size = nextPageSize
  sortState.sort_by = nextSortBy
  sortState.sort_order = nextSortOrder
  return changed
}

function replaceListQuery() {
  if (!operationsRouter || !operationsRoute) return
  void operationsRouter.replace({
    query: {
      ...operationsRoute.query,
      search: searchQuery.value.trim() || undefined,
      status: filters.status || undefined,
      page: pagination.page > 1 ? String(pagination.page) : undefined,
      page_size: String(pagination.page_size),
      sort_by: sortState.sort_by !== 'created_at' ? sortState.sort_by : undefined,
      sort_order: sortState.sort_order !== 'desc' ? sortState.sort_order : undefined,
    },
  })
}

watch(() => [searchQuery.value, filters.status], () => { selectedChannelKeys.value = [] })
let listQueryInitialized = false
watch(
  () => [operationsRoute?.query?.search, operationsRoute?.query?.status, operationsRoute?.query?.page, operationsRoute?.query?.page_size, operationsRoute?.query?.sort_by, operationsRoute?.query?.sort_order],
  () => {
    if (!listQueryInitialized) return
    if (applyListStateFromRoute()) {
      selectedChannelKeys.value = []
      loadChannels()
    }
  },
)

// Dialog state
const showDialog = ref(false)
const editingChannel = ref<Channel | null>(null)
const submitting = ref(false)
const showDiscardDialog = ref(false)
const submitError = ref('')
const showDeleteDialog = ref(false)
const deletingChannel = ref<Channel | null>(null)
const activeTab = ref<string>('basic')

// Groups
const allGroups = ref<AdminGroup[]>([])
const groupsLoading = ref(false)
const groupsError = ref('')

// All channels for group-conflict detection (independent of current page)
const allChannelsForConflict = ref<Channel[]>([])

// Form data
const form = reactive({
  name: '',
  description: '',
  status: 'active',
  restrict_models: false,
  expose_response_model: false,
  billing_model_source: 'channel_mapped' as string,
  platforms: [] as PlatformSection[],
  apply_pricing_to_account_stats: false,
})

const initialFormSnapshot = ref('')
const isFormDirty = computed(() => showDialog.value && initialFormSnapshot.value !== JSON.stringify(form))

function captureFormSnapshot() {
  initialFormSnapshot.value = JSON.stringify(form)
}

function beforeUnload(event: BeforeUnloadEvent) {
  if (!isFormDirty.value) return
  event.preventDefault()
  event.returnValue = ''
}

watch(isFormDirty, dirty => {
  if (dirty) window.addEventListener('beforeunload', beforeUnload)
  else window.removeEventListener('beforeunload', beforeUnload)
}, { immediate: true })

if (inject(matchedRouteKey, null)) {
  onBeforeRouteLeave((to, from) => {
    if (to.path === from.path) return true
    if (!isFormDirty.value) return true
    return window.confirm(t('admin.channels.discardChangesMessage', 'Your changes will be lost.'))
  })
}

onBeforeUnmount(() => window.removeEventListener('beforeunload', beforeUnload))

let abortController: AbortController | null = null

// ── Platform config ──
// 平台清单中的全部具体平台（展示顺序）。
const platformOrder = computed<GroupPlatform[]>(() => listPlatformIds())
// Composite pricing/mapping may target every concrete schedulable provider.
const compositePlatforms = platformOrder

// ── Helpers ──
function formatDate(value: string): string {
  if (!value) return '-'
  return new Date(value).toLocaleDateString()
}

// ── Platform section helpers ──
const activePlatforms = computed(() => form.platforms.filter(s => s.enabled).map(s => s.platform))

const channelConfigSummary = computed(() => {
  const enabled = form.platforms.filter(section => section.enabled)
  const groupIds = new Set(enabled.flatMap(section => section.group_ids))
  const pricing = enabled.reduce((total, section) => total + section.model_pricing.length, 0)
  const mappings = enabled.reduce((total, section) => total + Object.keys(section.model_mapping).length, 0)
  const warnings: string[] = []

  if (!enabled.length) warnings.push(t('admin.channels.form.configSummaryNoPlatform', 'Enable at least one platform.'))
  for (const section of enabled) {
    const label = t('admin.groups.platforms.' + section.platform, catalogPlatformLabel(section.platform))
    if (!section.group_ids.length) {
      warnings.push(t('admin.channels.form.configSummaryNoGroup', { platform: label }, `${label} has no group selected.`))
    }
    const incomplete = Object.entries(section.model_mapping).filter(([source, target]) => !source.trim() || !target.trim()).length
    if (incomplete) {
      warnings.push(t('admin.channels.form.configSummaryIncompleteMapping', { platform: label, count: incomplete }, `${label} has {count} incomplete mapping(s).`))
    }
  }
  if (form.restrict_models && pricing === 0) {
    warnings.push(t('admin.channels.form.configSummaryRestrictedWithoutPricing', 'Model restriction is enabled but no pricing rules are configured.'))
  }

  return { platforms: enabled.length, groups: groupIds.size, pricing, mappings, warnings }
})

function addPlatformSection(platform: GroupPlatform) {
  form.platforms.push({
    platform,
    enabled: true,
    collapsed: false,
    group_ids: [],
    model_mapping: {},
    model_pricing: [],
    web_search_emulation: false,
    codex_image_generation_bridge: false,
    codex_video_read_bridge: 'inherit',
    bedrock_cc_compat: false,
    account_stats_pricing_rules: [],
  })
}

function togglePlatform(platform: GroupPlatform) {
  const section = form.platforms.find(s => s.platform === platform)
  if (section) {
    section.enabled = !section.enabled
    if (!section.enabled && activeTab.value === platform) {
      activeTab.value = 'basic'
    }
  } else {
    addPlatformSection(platform)
  }
}

function getGroupsForPlatform(platform: GroupPlatform): AdminGroup[] {
  return allGroups.value.filter(
    g => g.platform === platform || (g.platform === 'composite' && compositePlatforms.value.includes(platform))
  )
}

// ── Group helpers ──
const groupToChannelMap = computed(() => {
  const map = new Map<number, Channel>()
  for (const ch of allChannelsForConflict.value) {
    if (editingChannel.value && ch.id === editingChannel.value.id) continue
    for (const gid of ch.group_ids || []) {
      map.set(gid, ch)
    }
  }
  return map
})

function isGroupInOtherChannel(groupId: number, _platform: string): boolean {
  return groupToChannelMap.value.has(groupId)
}

function getGroupChannelName(groupId: number): string {
  return groupToChannelMap.value.get(groupId)?.name || ''
}

function getGroupInOtherChannelLabel(groupId: number): string {
  const name = getGroupChannelName(groupId)
  return t('admin.channels.form.inOtherChannel', { name }, `In "${name}"`)
}

const deleteConfirmMessage = computed(() => {
  const name = deletingChannel.value?.name || ''
  return t(
    'admin.channels.deleteConfirm',
    { name },
    `Are you sure you want to delete channel "${name}"? This action cannot be undone.`
  )
})

function toggleGroupInSection(sectionIdx: number, groupId: number) {
  const section = form.platforms[sectionIdx]
  const idx = section.group_ids.indexOf(groupId)
  if (idx >= 0) {
    section.group_ids.splice(idx, 1)
  } else {
    section.group_ids.push(groupId)
  }
}

const authStore = useAuthStore()
const readingPricing = ref(false)
const pendingPricingImport = ref<{ section: typeof form.platforms[number], entries: PricingFormEntry[] } | null>(null)
let pricingImportGeneration = 0
watch(showDialog, () => {
  pricingImportGeneration++
  pendingPricingImport.value = null
}, { flush: 'sync' })
watch(showBulkEdit, () => { pricingImportGeneration++ }, { flush: 'sync' })
onUnmounted(() => { pricingImportGeneration++ })

function pricingTransferError(error: unknown) {
  const message = error instanceof Error ? error.message : 'admin.channels.pricingTransfer.invalidFile'
  appStore.showError(message.startsWith('admin.channels.') ? t(message) : message)
}

function exportPricing(sectionIdx: number) {
  const section = form.platforms[sectionIdx]
  try {
    const text = serializeChannelPricing(section.platform, section.model_pricing, t)
    downloadPricing(text, `channel-pricing-${section.platform}.json`)
  } catch (error) {
    pricingTransferError(error)
  }
}

function downloadPricing(text: string, filename: string) {
  const url = URL.createObjectURL(new Blob([text], { type: 'application/json' }))
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

function channelPricingDraft(channel: Channel): PricingBundle {
  return { name: channel.name, platforms: channelPricingToPlatforms(channel.model_pricing || []) }
}

async function copyChannelPricing(channel: Channel) {
  pricingImportQueue.value = []
  // Validate and clone before changing the editor; no source bindings are copied.
  try {
    const draft = channelPricingDraft(channel)
    const [copy] = parsePricingCollection(serializePricingBundle(draft.name, draft.platforms, t), t)
    copy.name = t('admin.channels.pricingTransfer.copyName', { name: channel.name })
    await prepareCreateDialog(copy)
  } catch (error) { pricingTransferError(error) }
}

function exportChannelPricing(channel: Channel) {
  try {
    const draft = channelPricingDraft(channel)
    downloadPricing(serializePricingBundle(draft.name, draft.platforms, t), `channel-pricing-${channel.id}.json`)
  } catch (error) { pricingTransferError(error) }
}

function selectCurrentPage() {
  selectedChannelKeys.value = [...new Set([...selectedChannelIds.value, ...channels.value.map(channel => channel.id)])]
}

async function fetchSelectedChannels(ids: number[]): Promise<Channel[]> {
  const result: Channel[] = []
  for (let offset = 0; offset < ids.length; offset += 5) {
    result.push(...await Promise.all(ids.slice(offset, offset + 5).map(id => adminAPI.channels.getById(id))))
  }
  return result
}

async function exportSelectedPricing() {
  if (listActionBusy.value) return
  const ids = [...selectedChannelIds.value]
  const page = [...channels.value]
  listActionBusy.value = true
  try {
    const rows = ids.length ? await fetchSelectedChannels(ids) : page
    if (!rows.length) return
    downloadPricing(serializePricingCollection(rows.map(channelPricingDraft), t), 'channel-pricing-collection.json')
  } catch (error) { pricingTransferError(error) }
  finally { listActionBusy.value = false }
}

async function openBulkEdit() {
  if (listActionBusy.value || !selectedChannelIds.value.length) return
  const generation = ++pricingImportGeneration
  const ids = [...selectedChannelIds.value]
  listActionBusy.value = true
  try {
    const targets = await fetchSelectedChannels(ids)
    if (generation !== pricingImportGeneration) return
    bulkEditChannels.value = targets
    bulkInitialPricing.value = undefined
    bulkInitialPricingById.value = undefined
    showBulkEdit.value = true
  } catch (error) { pricingTransferError(error) }
  finally { listActionBusy.value = false }
}

function handleBulkUpdated(ids: number[]) {
  const updated = new Set(ids)
  selectedChannelKeys.value = selectedChannelKeys.value.filter(id => !updated.has(Number(id)))
  loadChannels()
}

async function importListPricing(event: Event, intoSelection = false) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || readingPricing.value || listActionBusy.value) return
  const generation = pricingImportGeneration
  const ids = intoSelection ? [...selectedChannelIds.value] : []
  if (intoSelection && !ids.length) return
  readingPricing.value = true
  try {
    if (file.size > MAX_PRICING_FILE_BYTES) throw new Error('admin.channels.pricingTransfer.invalidFile')
    const { bundles: drafts, isCollection } = parsePricingImport(await file.text(), t)
    if (generation !== pricingImportGeneration) return
    if (intoSelection) {
      const targets = await fetchSelectedChannels(ids)
      if (generation !== pricingImportGeneration) return
      let byId: Record<number, PricingBundle> | undefined
      if (isCollection) {
        // Never infer targets by array position: collections must match names exactly.
        const names = new Set(drafts.map(draft => draft.name))
        const targetNames = new Set(targets.map(channel => channel.name))
        if (names.size !== drafts.length || targetNames.size !== targets.length || drafts.length !== targets.length || targets.some(channel => !names.has(channel.name))) {
          throw new Error('admin.channels.pricingTransfer.selectionMismatch')
        }
        byId = Object.fromEntries(targets.map(channel => [channel.id, drafts.find(draft => draft.name === channel.name)!]))
      }
      bulkEditChannels.value = targets
      bulkInitialPricing.value = isCollection ? undefined : drafts[0]
      bulkInitialPricingById.value = byId
      showBulkEdit.value = true
    } else {
      pricingImportQueue.value = drafts.slice(1)
      await prepareCreateDialog(drafts[0])
    }
  } catch (error) {
    if (generation === pricingImportGeneration) pricingTransferError(error)
  } finally { readingPricing.value = false }
}

async function importPricing(sectionIdx: number, event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || readingPricing.value) return
  const section = form.platforms[sectionIdx]
  const generation = pricingImportGeneration
  readingPricing.value = true
  pendingPricingImport.value = null
  try {
    if (file.size > MAX_PRICING_FILE_BYTES) throw new Error('admin.channels.pricingTransfer.invalidFile')
    const entries = parseChannelPricing(await file.text(), section.platform, t)
    if (generation === pricingImportGeneration && form.platforms.includes(section)) {
      pendingPricingImport.value = { section, entries }
    }
  } catch (error) {
    if (generation === pricingImportGeneration) pricingTransferError(error)
  } finally {
    readingPricing.value = false
  }
}

function confirmPricingImport() {
  const pending = pendingPricingImport.value
  if (pending && form.platforms.includes(pending.section)) {
    pending.section.model_pricing = pending.entries
    appStore.showSuccess(t('admin.channels.pricingTransfer.imported'))
  }
  pendingPricingImport.value = null
}

// ── Pricing helpers ──
function addPricingEntry(sectionIdx: number) {
  form.platforms[sectionIdx].model_pricing.push({
    models: [],
    billing_mode: 'token',
    input_price: null,
    output_price: null,
    cache_write_price: null,
    cache_write_1h_price: null,
    cache_write_12h_price: null,
    cache_read_price: null,
    fast_multiplier: null,
    flex_multiplier: null,
    ultrafast_multiplier: null,
    reasoning_effort_multipliers: null,
    image_input_price: null,
    image_output_price: null,
    per_request_price: null,
    intervals: [],
    time_pricing: createDefaultTimePricingForm()
  })
}

const syncingPlatform = ref<string | null>(null)

async function syncLatestModels(sectionIdx: number) {
  const section = form.platforms[sectionIdx]
  if (!section || syncingPlatform.value || !supportsPricingModelSync(section.platform)) return
  const platform = section.platform
  syncingPlatform.value = platform
  try {
    const result = await adminAPI.channels.syncPricingModels(platform)
    // Collect all model names already present in this platform's pricing entries
    const existingModels = new Set<string>()
    for (const entry of section.model_pricing) {
      for (const m of entry.models) existingModels.add(m)
    }
    const newModels = result.models.filter(m => !existingModels.has(m))
    if (newModels.length === 0) {
      appStore.showSuccess(t('admin.channels.form.syncModelsAlreadyUpToDate'))
      return
    }
    // Add new models as a single new pricing entry (user fills in prices)
    section.model_pricing.push({
      models: newModels,
      billing_mode: 'token',
      input_price: null,
      output_price: null,
      cache_write_price: null,
      cache_write_1h_price: null,
      cache_write_12h_price: null,
      cache_read_price: null,
      fast_multiplier: null,
      flex_multiplier: null,
      ultrafast_multiplier: null,
      reasoning_effort_multipliers: null,
      image_input_price: null,
      image_output_price: null,
      per_request_price: null,
      intervals: [],
      time_pricing: createDefaultTimePricingForm()
    })
    appStore.showSuccess(t('admin.channels.form.syncModelsSuccess', { count: newModels.length }))
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t('admin.channels.form.syncModelsError')))
  } finally {
    syncingPlatform.value = null
  }
}

function updatePricingEntry(sectionIdx: number, idx: number, updated: PricingFormEntry) {
  form.platforms[sectionIdx].model_pricing.splice(idx, 1, updated)
}

function removePricingEntry(sectionIdx: number, idx: number) {
  form.platforms[sectionIdx].model_pricing.splice(idx, 1)
}

// ── Account Stats Pricing helpers ──
function addAccountStatsRule(sectionIdx: number) {
  form.platforms[sectionIdx].account_stats_pricing_rules.push({
    name: '',
    group_ids: [],
    account_ids: [],
    pricing: []
  })
}

function addRulePricingEntry(sectionIdx: number, ruleIndex: number) {
  form.platforms[sectionIdx].account_stats_pricing_rules[ruleIndex].pricing.push({
    models: [],
    billing_mode: 'token',
    input_price: null,
    output_price: null,
    cache_write_price: null,
    cache_write_1h_price: null,
    cache_write_12h_price: null,
    cache_read_price: null,
    image_input_price: null,
    image_output_price: null,
    per_request_price: null,
    intervals: [],
    time_pricing: createDefaultTimePricingForm()
  })
}

function removeAccountStatsRule(sectionIdx: number, ruleIndex: number) {
  form.platforms[sectionIdx].account_stats_pricing_rules.splice(ruleIndex, 1)
  // Clear all search state since indices shift after removal
  ruleAccountSearchRunner.clearAll()
  clearAllRuleAccountSearchState()
}

function removeRulePricingEntry(sectionIdx: number, ruleIndex: number, pricingIndex: number) {
  form.platforms[sectionIdx].account_stats_pricing_rules[ruleIndex].pricing.splice(pricingIndex, 1)
}

function getGroupNameById(groupId: number): string {
  const group = allGroups.value.find(g => g.id === groupId)
  return group ? group.name : `#${groupId}`
}

// ── Account search for pricing rules ──
interface SimpleAccount { id: number; name: string; platform: string }

const ruleAccountSearchKeyword = ref<Record<string, string>>({})
const ruleAccountSearchResults = ref<Record<string, SimpleAccount[]>>({})
const showRuleAccountDropdown = ref<Record<string, boolean>>({})
// Cache: account ID → name, populated when search results are selected
const ruleAccountNameCache = ref<Record<number, string>>({})

const ruleAccountSearchRunner = useKeyedDebouncedSearch<SimpleAccount[]>({
  delay: 300,
  search: async (keyword, { key, signal }) => {
    const platform = key.split('-')[0]
    const res = await adminAPI.accounts.list(1, 20, { platform, search: keyword }, { signal })
    return res.items.map(a => ({ id: a.id, name: a.name, platform: a.platform }))
  },
  onSuccess: (key, result) => { ruleAccountSearchResults.value[key] = result },
  onError: (key) => { ruleAccountSearchResults.value[key] = [] },
})

function onRuleAccountSearchInput(platform: string, ruleIndex: number) {
  const key = `${platform}-${ruleIndex}`
  showRuleAccountDropdown.value[key] = true
  ruleAccountSearchRunner.trigger(key, ruleAccountSearchKeyword.value[key] || '')
}

function onRuleAccountSearchFocus(platform: string, ruleIndex: number) {
  const key = `${platform}-${ruleIndex}`
  showRuleAccountDropdown.value[key] = true
  if (!ruleAccountSearchResults.value[key]?.length) {
    ruleAccountSearchRunner.trigger(key, ruleAccountSearchKeyword.value[key] || '')
  }
}

function selectRuleAccount(
  rule: { account_ids: number[] },
  account: SimpleAccount,
  platform: string,
  ruleIndex: number,
) {
  if (!rule.account_ids.includes(account.id)) {
    rule.account_ids.push(account.id)
    ruleAccountNameCache.value[account.id] = account.name
  }
  const key = `${platform}-${ruleIndex}`
  ruleAccountSearchKeyword.value[key] = ''
  showRuleAccountDropdown.value[key] = false
}

function removeRuleAccount(rule: { account_ids: number[] }, accountId: number) {
  const idx = rule.account_ids.indexOf(accountId)
  if (idx !== -1) rule.account_ids.splice(idx, 1)
}

function getRuleAccountLabel(accountId: number): string {
  const name = ruleAccountNameCache.value[accountId]
  return name ? `${name} #${accountId}` : `#${accountId}`
}

function handleRuleAccountClickOutside(event: MouseEvent) {
  const target = event.target as HTMLElement
  if (!target.closest('.rule-account-search-container')) {
    Object.keys(showRuleAccountDropdown.value).forEach(key => {
      showRuleAccountDropdown.value[key] = false
    })
  }
}

function clearAllRuleAccountSearchState() {
  ruleAccountSearchKeyword.value = {}
  ruleAccountSearchResults.value = {}
  showRuleAccountDropdown.value = {}
}

function accountStatsRulesToAPI(): AccountStatsPricingRule[] {
  const rules: AccountStatsPricingRule[] = []
  for (const section of form.platforms) {
    if (!section.enabled) continue
    for (const rule of section.account_stats_pricing_rules) {
      rules.push({
        name: rule.name,
        group_ids: rule.group_ids,
        account_ids: rule.account_ids,
        pricing: rule.pricing
          .filter(p => p.models.length > 0)
          .map(p => ({
            platform: section.platform,
            models: p.models,
            billing_mode: p.billing_mode,
            input_price: mTokToPerToken(p.input_price),
            output_price: mTokToPerToken(p.output_price),
            cache_write_price: mTokToPerToken(p.cache_write_price),
            cache_write_1h_price: mTokToPerToken(p.cache_write_1h_price),
            cache_write_12h_price: mTokToPerToken(p.cache_write_12h_price),
            cache_read_price: mTokToPerToken(p.cache_read_price),
            reasoning_effort_multipliers: formReasoningEffortMultipliersToAPI(p.reasoning_effort_multipliers),
            image_input_price: mTokToPerToken(p.image_input_price),
            image_output_price: mTokToPerToken(p.image_output_price),
            per_request_price: p.per_request_price != null && p.per_request_price !== '' ? Number(p.per_request_price) : null,
            intervals: formIntervalsToAPI(p.intervals || []),
            time_pricing: null
          }))
      })
    }
  }
  return rules
}

// ── Form ↔ API conversion ──
function formToAPI(): { group_ids: number[], model_pricing: ChannelModelPricing[], model_mapping: Record<string, Record<string, string>>, features_config: Record<string, unknown> } {
  const group_ids: number[] = []
  const model_pricing: ChannelModelPricing[] = []
  const model_mapping: Record<string, Record<string, string>> = {}
  // Preserve existing features_config fields not managed by the form
  const featuresConfig: Record<string, unknown> = editingChannel.value?.features_config
    ? { ...editingChannel.value.features_config }
    : {}

  for (const section of form.platforms) {
    if (!section.enabled) continue
    group_ids.push(...section.group_ids)

    // Model mapping per platform
    const cleanMapping = Object.fromEntries(
      Object.entries(section.model_mapping)
        .map(([source, target]) => [source.trim(), target.trim()] as const)
        .filter(([source, target]) => source.length > 0 && target.length > 0),
    )
    if (Object.keys(cleanMapping).length > 0) {
      model_mapping[section.platform] = cleanMapping
    }

    // Model pricing with platform tag
    for (const entry of section.model_pricing) {
      if (entry.models.length === 0) continue
      model_pricing.push({
        platform: section.platform,
        models: entry.models,
        billing_mode: entry.billing_mode,
        input_price: mTokToPerToken(entry.input_price),
        output_price: mTokToPerToken(entry.output_price),
        cache_write_price: mTokToPerToken(entry.cache_write_price),
        cache_write_1h_price: mTokToPerToken(entry.cache_write_1h_price),
        cache_write_12h_price: mTokToPerToken(entry.cache_write_12h_price),
        cache_read_price: mTokToPerToken(entry.cache_read_price),
        fast_multiplier: entry.fast_multiplier != null && entry.fast_multiplier !== '' ? Number(entry.fast_multiplier) : null,
        flex_multiplier: entry.flex_multiplier != null && entry.flex_multiplier !== '' ? Number(entry.flex_multiplier) : null,
        ultrafast_multiplier: entry.ultrafast_multiplier != null && entry.ultrafast_multiplier !== '' ? Number(entry.ultrafast_multiplier) : null,
        reasoning_effort_multipliers: formReasoningEffortMultipliersToAPI(entry.reasoning_effort_multipliers),
        image_input_price: mTokToPerToken(entry.image_input_price),
        image_output_price: mTokToPerToken(entry.image_output_price),
        per_request_price: entry.per_request_price != null && entry.per_request_price !== '' ? Number(entry.per_request_price) : null,
        intervals: formIntervalsToAPI(entry.intervals || []),
        time_pricing: formTimePricingToAPI(entry.time_pricing)
      })
    }
  }
  const uniqueGroupIds = Array.from(new Set(group_ids))

  // Collect web_search_emulation（whitelist platforms only: the UI is the single
  // source of truth, so every whitelisted section is written explicitly — false
  // included — to avoid leaving a stale `true` behind for disabled sections）.
  const wsEmulation: Record<string, boolean> = {}
  for (const section of form.platforms) {
    if (!WEB_SEARCH_EMULATION_PLATFORMS.has(section.platform)) continue
    wsEmulation[section.platform] = section.enabled ? !!section.web_search_emulation : false
  }
  if (Object.keys(wsEmulation).length > 0) {
    featuresConfig.web_search_emulation = wsEmulation
  } else {
    delete featuresConfig.web_search_emulation
  }

  const codexImageGenerationBridge: Record<string, boolean> = {}
  for (const section of form.platforms) {
    if (!section.enabled) continue
    if (section.platform === 'openai') {
      codexImageGenerationBridge[section.platform] = !!section.codex_image_generation_bridge
    }
  }
  if (Object.keys(codexImageGenerationBridge).length > 0) {
    featuresConfig.codex_image_generation_bridge = codexImageGenerationBridge
  } else {
    delete featuresConfig.codex_image_generation_bridge
  }

  const videoMode = form.platforms.find(section => section.enabled && section.platform === 'openai')?.codex_video_read_bridge
  if (videoMode && videoMode !== 'inherit') {
    featuresConfig.codex_video_read_bridge = { openai: videoMode === 'enabled' }
  } else {
    delete featuresConfig.codex_video_read_bridge
  }

  // The backend reads a channel-level boolean; send false explicitly to clear it on update.
  featuresConfig.bedrock_cc_compat = form.platforms.some(
    section => section.enabled && section.platform === 'anthropic' && section.bedrock_cc_compat
  )
  // Channel-level boolean: lets users see the actual response model in usage records.
  featuresConfig.expose_response_model = !!form.expose_response_model

  return { group_ids: uniqueGroupIds, model_pricing, model_mapping, features_config: featuresConfig }
}

function apiToForm(channel: Channel): PlatformSection[] {
  // Build a map: groupID → platform
  const groupPlatformMap = new Map<number, GroupPlatform>()
  for (const g of allGroups.value) {
    groupPlatformMap.set(g.id, g.platform)
  }

  // Determine which platforms are active (from groups + pricing + mapping)
  const activePlatforms = new Set<GroupPlatform>()
  for (const gid of channel.group_ids || []) {
    const p = groupPlatformMap.get(gid)
    if (p === 'composite') {
      compositePlatforms.value.forEach(platform => activePlatforms.add(platform))
    } else if (p) {
      activePlatforms.add(p)
    }
  }
  for (const p of channel.model_pricing || []) {
    if (p.platform) activePlatforms.add(p.platform as GroupPlatform)
  }
  for (const p of Object.keys(channel.model_mapping || {})) {
    if (platformOrder.value.includes(p as GroupPlatform)) activePlatforms.add(p as GroupPlatform)
  }

  // Build sections in platform order
  const sections: PlatformSection[] = []
  for (const platform of platformOrder.value) {
    if (!activePlatforms.has(platform)) continue

    const groupIds = (channel.group_ids || []).filter(gid => {
      const groupPlatform = groupPlatformMap.get(gid)
      return groupPlatform === platform ||
        (groupPlatform === 'composite' && compositePlatforms.value.includes(platform))
    })
    const mapping = (channel.model_mapping || {})[platform] || {}
    const pricing = (channel.model_pricing || [])
      .filter(p => (p.platform || 'anthropic') === platform)
      .map(p => ({
        models: p.models || [],
        billing_mode: p.billing_mode,
        input_price: perTokenToMTok(p.input_price),
        output_price: perTokenToMTok(p.output_price),
        cache_write_price: perTokenToMTok(p.cache_write_price),
        cache_write_1h_price: perTokenToMTok(p.cache_write_1h_price),
        cache_write_12h_price: perTokenToMTok(p.cache_write_12h_price),
        cache_read_price: perTokenToMTok(p.cache_read_price),
        fast_multiplier: p.fast_multiplier,
        flex_multiplier: p.flex_multiplier,
        ultrafast_multiplier: p.ultrafast_multiplier,
        reasoning_effort_multipliers: p.reasoning_effort_multipliers ? { ...p.reasoning_effort_multipliers } : null,
        image_input_price: perTokenToMTok(p.image_input_price),
        image_output_price: perTokenToMTok(p.image_output_price),
        per_request_price: p.per_request_price,
        intervals: apiIntervalsToForm(p.intervals || []),
        time_pricing: apiTimePricingToForm(p.time_pricing)
      } as PricingFormEntry))

    // Read web_search_emulation from features_config
    const fc = channel.features_config
    const wsEmulation = fc?.web_search_emulation as Record<string, boolean> | undefined
    const webSearchEnabled = wsEmulation?.[platform] === true
    const codexImageGenerationBridge = fc?.codex_image_generation_bridge as Record<string, boolean> | undefined
    const codexImageGenerationBridgeEnabled = codexImageGenerationBridge?.[platform] === true
    const video = fc?.codex_video_read_bridge
    const bridgeOverride = video && typeof video === 'object' ? (video as Record<string, unknown>)[platform] : video
    const bedrockCCCompatEnabled = fc?.bedrock_cc_compat === true

    sections.push({
      platform,
      enabled: true,
      collapsed: false,
      group_ids: groupIds,
      model_mapping: { ...mapping },
      model_pricing: pricing,
      web_search_emulation: webSearchEnabled,
      codex_image_generation_bridge: codexImageGenerationBridgeEnabled,
      codex_video_read_bridge: videoReadMode(bridgeOverride),
      bedrock_cc_compat: bedrockCCCompatEnabled,
      account_stats_pricing_rules: [],
    })
  }

  return sections
}

// ── Load data ──
async function loadChannels() {
  loadError.value = ''
  if (abortController) abortController.abort()
  const ctrl = new AbortController()
  abortController = ctrl
  loading.value = true

  try {
    const response = await adminAPI.channels.list(pagination.page, pagination.page_size, {
      status: filters.status || undefined,
      search: searchQuery.value || undefined,
      sort_by: sortState.sort_by,
      sort_order: sortState.sort_order
    }, { signal: ctrl.signal })

    if (ctrl.signal.aborted || abortController !== ctrl) return
    channels.value = response.items || []
    pagination.total = response.total
    const responseWithPagination = response as typeof response & { page?: number; page_size?: number }
    pagination.page = responseWithPagination.page || pagination.page
    pagination.page_size = responseWithPagination.page_size || pagination.page_size
  } catch (error: unknown) {
    const e = error as { name?: string; code?: string }
    if (e?.name === 'AbortError' || e?.code === 'ERR_CANCELED') return
    loadError.value = extractApiErrorMessage(error, t('admin.channels.loadError', 'Failed to load channels'))
    appStore.showError(loadError.value)
  } finally {
    if (abortController === ctrl) {
      loading.value = false
      abortController = null
    }
  }
}

async function loadGroups() {
  groupsError.value = ''
  groupsLoading.value = true
  try {
    allGroups.value = await adminAPI.groups.getAll()
  } catch (error) {
    groupsError.value = extractApiErrorMessage(error, t('admin.channels.groupsLoadError', 'Failed to load groups'))
  } finally {
    groupsLoading.value = false
  }
}

async function loadAllChannelsForConflict() {
  try {
    const response = await adminAPI.channels.list(1, 1000)
    allChannelsForConflict.value = response.items || []
  } catch (error) {
    // Fallback to current page data
    allChannelsForConflict.value = channels.value
  }
}

let searchTimeout: ReturnType<typeof setTimeout>
function handleSearch() {
  clearTimeout(searchTimeout)
  searchTimeout = setTimeout(() => {
    pagination.page = 1
    replaceListQuery()
    loadChannels()
  }, 300)
}

function handleStatusChange() {
  pagination.page = 1
  replaceListQuery()
  loadChannels()
}

function handlePageChange(page: number) {
  pagination.page = page
  replaceListQuery()
  loadChannels()
}

function handlePageSizeChange(pageSize: number) {
  pagination.page_size = pageSize
  pagination.page = 1
  replaceListQuery()
  loadChannels()
}

function handleSort(key: string, order: 'asc' | 'desc') {
  sortState.sort_by = key
  sortState.sort_order = order
  pagination.page = 1
  replaceListQuery()
  loadChannels()
}

// ── Dialog ──
function resetForm() {
  pricingDraft.value = false
  form.name = ''
  form.description = ''
  form.status = 'active'
  form.restrict_models = false
  form.expose_response_model = false
  form.billing_model_source = 'channel_mapped'
  form.platforms = []
  form.apply_pricing_to_account_stats = false
  activeTab.value = 'basic'
  ruleAccountSearchRunner.clearAll()
  clearAllRuleAccountSearchState()
  ruleAccountNameCache.value = {}
}

async function openCreateDialog() {
  pricingImportQueue.value = []
  await prepareCreateDialog()
}

async function prepareCreateDialog(draft?: PricingBundle) {
  submitError.value = ''
  const generation = ++pricingImportGeneration
  editingChannel.value = null
  resetForm()
  if (draft) {
    form.name = draft.name || t('admin.channels.pricingTransfer.importedName')
    for (const platform of draft.platforms) {
      addPlatformSection(platform.platform)
      form.platforms[form.platforms.length - 1].model_pricing = platform.entries
    }
    pricingDraft.value = true
  }
  await Promise.all([loadGroups(), loadAllChannelsForConflict()])
  if (generation === pricingImportGeneration) {
    showDialog.value = true
    captureFormSnapshot()
  }
}

async function openEditDialog(channel: Channel) {
  submitError.value = ''
  const generation = ++pricingImportGeneration
  pricingImportQueue.value = []
  pricingDraft.value = false
  editingChannel.value = channel
  form.name = channel.name
  form.description = channel.description || ''
  form.status = channel.status
  form.restrict_models = channel.restrict_models || false
  form.expose_response_model = channel.features_config?.expose_response_model === true
  form.billing_model_source = channel.billing_model_source || 'channel_mapped'
  form.apply_pricing_to_account_stats = channel.apply_pricing_to_account_stats || false
  // Must load groups first so apiToForm can map groupID → platform
  await Promise.all([loadGroups(), loadAllChannelsForConflict()])
  if (generation !== pricingImportGeneration) return
  form.platforms = apiToForm(channel)

  // Distribute channel-level rules into per-platform sections
  distributeRulesToPlatforms(channel.account_stats_pricing_rules || [])

  // Populate ruleAccountNameCache for existing rule accounts
  await populateRuleAccountNameCache()

  if (generation === pricingImportGeneration) {
    showDialog.value = true
    captureFormSnapshot()
  }
}

/** Distribute flat channel-level rules into the matching platform section based on group_ids */
function distributeRulesToPlatforms(apiRules: AccountStatsPricingRule[]) {
  // Build groupID → platform lookup
  const groupPlatformMap = new Map<number, GroupPlatform>()
  for (const g of allGroups.value) {
    groupPlatformMap.set(g.id, g.platform)
  }

  for (const apiRule of apiRules) {
    // Infer platform from group_ids
    const platforms = new Set<GroupPlatform>()
    for (const gid of apiRule.group_ids || []) {
      const p = groupPlatformMap.get(gid)
      if (p && p !== 'composite') platforms.add(p)
    }
    // If pricing has a platform field, use that as fallback
    if (platforms.size === 0 && apiRule.pricing?.length > 0) {
      const p = apiRule.pricing[0].platform as GroupPlatform | undefined
      if (p) platforms.add(p)
    }
    const targetPlatform = platforms.size >= 1 ? [...platforms][0] : null
    if (!targetPlatform) continue

    const section = form.platforms.find(s => s.platform === targetPlatform)
    if (!section) continue

    const formRule: FormPricingRule = {
      name: apiRule.name || '',
      group_ids: [...(apiRule.group_ids || [])],
      account_ids: [...(apiRule.account_ids || [])],
      pricing: (apiRule.pricing || []).map(p => ({
        models: [...(p.models || [])],
        billing_mode: p.billing_mode,
        input_price: perTokenToMTok(p.input_price),
        output_price: perTokenToMTok(p.output_price),
        cache_write_price: perTokenToMTok(p.cache_write_price),
        cache_write_1h_price: perTokenToMTok(p.cache_write_1h_price),
        cache_write_12h_price: perTokenToMTok(p.cache_write_12h_price),
        cache_read_price: perTokenToMTok(p.cache_read_price),
        reasoning_effort_multipliers: p.reasoning_effort_multipliers ? { ...p.reasoning_effort_multipliers } : null,
        image_input_price: perTokenToMTok(p.image_input_price),
        image_output_price: perTokenToMTok(p.image_output_price),
        per_request_price: p.per_request_price,
        intervals: apiIntervalsToForm(p.intervals || []),
        time_pricing: createDefaultTimePricingForm()
      } as PricingFormEntry))
    }
    section.account_stats_pricing_rules.push(formRule)
  }
}

/** Populate ruleAccountNameCache by fetching account details for all account_ids in rules */
async function populateRuleAccountNameCache() {
  const allAccountIds = new Set<number>()
  for (const section of form.platforms) {
    for (const rule of section.account_stats_pricing_rules) {
      for (const id of rule.account_ids) {
        allAccountIds.add(id)
      }
    }
  }
  if (allAccountIds.size === 0) return

  // Fetch account details in parallel (batch of individual getById calls)
  const ids = [...allAccountIds]
  const results = await Promise.allSettled(
    ids.map(id => adminAPI.accounts.getById(id))
  )
  for (let i = 0; i < ids.length; i++) {
    const result = results[i]
    if (result.status === 'fulfilled') {
      ruleAccountNameCache.value[ids[i]] = result.value.name
    }
    // If rejected, the cache won't have the name, so it'll show "#ID" which is acceptable
  }
}

function finalizeClose() {
  if (submitting.value) return
  pricingImportGeneration++
  pricingImportQueue.value = []
  showDialog.value = false
  showDiscardDialog.value = false
  editingChannel.value = null
  submitError.value = ''
  initialFormSnapshot.value = ''
  resetForm()
}

function requestClose() {
  if (submitting.value) return
  if (isFormDirty.value) {
    showDiscardDialog.value = true
    return
  }
  finalizeClose()
}

function confirmDiscard() {
  finalizeClose()
}

async function handleSubmit() {
  if (submitting.value) return
  submitError.value = ''
  if (!form.name.trim()) {
    appStore.showError(t('admin.channels.nameRequired', 'Please enter a channel name'))
    return
  }

  // Check for pricing entries with empty models (would be silently skipped)
  for (const section of form.platforms.filter(s => s.enabled)) {
    if (section.group_ids.length === 0) {
      const platformLabel = t('admin.groups.platforms.' + section.platform, catalogPlatformLabel(section.platform))
      appStore.showError(t('admin.channels.noGroupsSelected', { platform: platformLabel }))
      activeTab.value = section.platform
      return
    }
    for (const entry of section.model_pricing) {
      if (entry.models.length === 0) {
        const platformLabel = t('admin.groups.platforms.' + section.platform, catalogPlatformLabel(section.platform))
        appStore.showError(t('admin.channels.emptyModelsInPricing', { platform: platformLabel }))
        activeTab.value = section.platform
        return
      }
    }
  }

  // Check model pattern conflicts per platform (duplicate / wildcard overlap)
  for (const section of form.platforms.filter(s => s.enabled)) {
    // Collect all pricing models for this platform
    const allModels: string[] = []
    for (const entry of section.model_pricing) {
      allModels.push(...entry.models)
    }
    const pricingConflict = findModelConflict(allModels)
    if (pricingConflict) {
      appStore.showError(
        t('admin.channels.modelConflict',
          { model1: pricingConflict[0], model2: pricingConflict[1] })
      )
      activeTab.value = section.platform
      return
    }
    // Check model mapping source pattern conflicts
    const mappingKeys = Object.keys(section.model_mapping)
    if (mappingKeys.length > 0) {
      const mappingConflict = findModelConflict(mappingKeys)
      if (mappingConflict) {
        appStore.showError(
          t('admin.channels.mappingConflict',
            { model1: mappingConflict[0], model2: mappingConflict[1] })
        )
        activeTab.value = section.platform
        return
      }
    }
  }

  // 校验 per_request/image 模式必须有价格 (只校验启用的平台)
  for (const section of form.platforms.filter(s => s.enabled)) {
    for (const entry of section.model_pricing) {
      if (entry.models.length === 0) continue
      if ((entry.billing_mode === 'per_request' || entry.billing_mode === 'image') &&
          (entry.per_request_price == null || entry.per_request_price === '') &&
          (!entry.intervals || entry.intervals.length === 0)) {
        appStore.showError(t('admin.channels.form.perRequestPriceRequired'))
        return
      }
    }
  }

  // 思考等级倍率同时适用于渠道计价和独立的账号统计计价规则。
  for (const section of form.platforms.filter(s => s.enabled)) {
    const entries = [
      ...section.model_pricing,
      ...section.account_stats_pricing_rules.flatMap(rule => rule.pricing),
    ]
    for (const entry of entries) {
      const error = validateReasoningEffortMultipliers(entry.reasoning_effort_multipliers, t)
      if (!error) continue
      const platformLabel = t('admin.groups.platforms.' + section.platform, catalogPlatformLabel(section.platform))
      const modelLabel = entry.models.join(', ') || t('admin.channels.form.unnamed')
      appStore.showError(`${platformLabel} - ${modelLabel}: ${error}`)
      activeTab.value = section.platform
      return
    }
  }

  // 校验区间合法性（范围、重叠等）
  for (const section of form.platforms.filter(s => s.enabled)) {
    for (const entry of section.model_pricing) {
      if (!isValidPositiveMultiplier(entry.fast_multiplier) ||
          !isValidPositiveMultiplier(entry.flex_multiplier) ||
          !isValidPositiveMultiplier(entry.ultrafast_multiplier)) {
        const platformLabel = t('admin.groups.platforms.' + section.platform, catalogPlatformLabel(section.platform))
        const modelLabel = entry.models.join(', ') || t('admin.channels.form.unnamed')
        appStore.showError(`${platformLabel} - ${modelLabel}: ${t('admin.channels.form.multiplierPositive')}`)
        activeTab.value = section.platform
        return
      }
      if (!entry.intervals || entry.intervals.length === 0) continue
      const intervalErr = validateIntervals(entry.intervals, entry.billing_mode, t)
      if (intervalErr) {
        const platformLabel = t('admin.groups.platforms.' + section.platform, catalogPlatformLabel(section.platform))
        const modelLabel = entry.models.join(', ') || t('admin.channels.form.unnamed')
        appStore.showError(`${platformLabel} - ${modelLabel}: ${intervalErr}`)
        activeTab.value = section.platform
        return
      }
    }
  }

  // 校验时间段定价，并切换到对应平台便于修正
  for (const section of form.platforms.filter(s => s.enabled)) {
    for (const entry of section.model_pricing) {
      const timePricingError = validateTimePricing(entry.time_pricing, t)
      if (timePricingError) {
        const platformLabel = t('admin.groups.platforms.' + section.platform, catalogPlatformLabel(section.platform))
        const modelLabel = entry.models.join(', ') || t('admin.channels.form.unnamed')
        appStore.showError(`${platformLabel} - ${modelLabel}: ${timePricingError}`)
        activeTab.value = section.platform
        return
      }
    }
  }

  const { group_ids, model_pricing, model_mapping, features_config } = formToAPI()
  const submissionGeneration = pricingImportGeneration
  const submittedChannel = editingChannel.value
  const remainingImports = [...pricingImportQueue.value]

  submitting.value = true
  try {
    if (submittedChannel) {
      const req: UpdateChannelRequest = {
        name: form.name.trim(),
        description: form.description.trim(),
        status: form.status,
        group_ids,
        model_pricing,
        model_mapping: Object.keys(model_mapping).length > 0 ? model_mapping : {},
        billing_model_source: form.billing_model_source,
        restrict_models: form.restrict_models,
        features_config,
        apply_pricing_to_account_stats: form.apply_pricing_to_account_stats,
        account_stats_pricing_rules: accountStatsRulesToAPI()
      }
      await adminAPI.channels.update(submittedChannel.id, req)
      appStore.showSuccess(t('admin.channels.updateSuccess', 'Channel updated'))
    } else {
      const req: CreateChannelRequest = {
        name: form.name.trim(),
        description: form.description.trim() || undefined,
        group_ids,
        model_pricing,
        model_mapping: Object.keys(model_mapping).length > 0 ? model_mapping : {},
        billing_model_source: form.billing_model_source,
        restrict_models: form.restrict_models,
        features_config,
        apply_pricing_to_account_stats: form.apply_pricing_to_account_stats,
        account_stats_pricing_rules: accountStatsRulesToAPI()
      }
      await adminAPI.channels.create(req)
      appStore.showSuccess(t('admin.channels.createSuccess', 'Channel created'))
    }
    if (submissionGeneration !== pricingImportGeneration) return
    submitting.value = false
    finalizeClose()
    loadChannels()
    if (remainingImports.length) {
      pricingImportQueue.value = remainingImports.slice(1)
      await prepareCreateDialog(remainingImports[0])
    }
  } catch (error: unknown) {
    submitError.value = extractApiErrorMessage(error, submittedChannel
      ? t('admin.channels.updateError', 'Failed to update channel')
      : t('admin.channels.createError', 'Failed to create channel'))
    appStore.showError(submitError.value)
  } finally {
    submitting.value = false
  }
}

// ── Toggle status ──
async function toggleChannelStatus(channel: Channel) {
  const newStatus = channel.status === 'active' ? 'disabled' : 'active'
  try {
    await adminAPI.channels.update(channel.id, { status: newStatus })
    if (filters.status && filters.status !== newStatus) {
      // Item no longer matches the active filter — reload list
      await loadChannels()
    } else {
      channel.status = newStatus
    }
  } catch (error) {
    appStore.showError(t('admin.channels.updateError', 'Failed to update channel'))
    console.error('Error toggling channel status:', error)
  }
}

// ── Delete ──
function handleDelete(channel: Channel) {
  deletingChannel.value = channel
  showDeleteDialog.value = true
}

async function confirmDelete() {
  if (!deletingChannel.value) return

  try {
    await adminAPI.channels.remove(deletingChannel.value.id)
    selectedChannelKeys.value = selectedChannelKeys.value.filter(id => Number(id) !== deletingChannel.value?.id)
    appStore.showSuccess(t('admin.channels.deleteSuccess', 'Channel deleted'))
    showDeleteDialog.value = false
    deletingChannel.value = null
    loadChannels()
  } catch (error: unknown) {
    appStore.showError(extractApiErrorMessage(error, t('admin.channels.deleteError', 'Failed to delete channel')))
  }
}

// ── Lifecycle ──
onMounted(() => {
  applyListStateFromRoute()
  listQueryInitialized = true
  const editId = Number(operationsRoute?.query.edit_channel)
  if (Number.isSafeInteger(editId) && editId > 0) {
    void adminAPI.channels.getById(editId).then(openEditDialog).catch(() => appStore.showError(t('channelOps.failed')))
  }
  loadChannels()
  loadGroups()
  loadWebSearchGlobalState()
  document.addEventListener('click', handleRuleAccountClickOutside)
})

onUnmounted(() => {
  clearTimeout(searchTimeout)
  abortController?.abort()
  document.removeEventListener('click', handleRuleAccountClickOutside)
  ruleAccountSearchRunner.clearAll()
  clearAllRuleAccountSearchState()
})
</script>

<style scoped>
.channel-dialog-body {
  display: flex;
  flex-direction: column;
  height: 70vh;
  min-height: 400px;
}

.channel-tab {
  @apply flex items-center gap-1.5 px-3 py-2.5 text-sm font-medium border-b-2 transition-colors whitespace-nowrap;
}

.channel-tab-active {
  @apply border-primary-600 text-primary-600 dark:border-primary-400 dark:text-primary-400;
}

.channel-tab-inactive {
  @apply border-transparent text-gray-500 hover:text-gray-700 hover:border-gray-300 dark:text-gray-400 dark:hover:text-gray-300;
}
</style>

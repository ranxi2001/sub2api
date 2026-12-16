<template>
  <AppLayout>
    <div class="team-workspace flex min-w-0 flex-col gap-5 pb-6">
      <UserPageHeader
        flush
        :title="team?.name || t('teams.workspace.title')"
        :description="team?.description || t('teams.workspace.description')"
      >
        <template v-if="team" #badge>
          <UBadge :color="teamRoleColor(team.my_role)" variant="subtle" size="sm" data-testid="workspace-role-badge">
            {{ t(`teams.roles.${team.my_role}`) }}
          </UBadge>
          <UBadge :color="teamStatusColor(team.status)" variant="outline" size="sm" data-testid="workspace-status-badge">
            {{ t(`teams.status.${team.status}`) }}
          </UBadge>
          <NewFeatureBadge v-if="authStore.isAdmin" :notice-id="NEW_FEATURE_NOTICES.teamWorkspace" :user-id="authStore.user?.id" />
        </template>
        <template #actions>
          <UButton
            color="neutral"
            variant="ghost"
            icon="i-lucide-arrow-left"
            class="min-h-11 sm:min-h-0"
            to="/teams"
            :label="t('teams.workspace.backToList')"
            data-testid="workspace-back-btn"
          />
          <div v-if="teamSwitcherOptions.length > 1" class="min-w-0 flex-1 sm:w-52 sm:flex-none">
            <Select
              :model-value="teamId"
              size="sm"
              :disabled="claimPending || depositSubmitting"
              :options="teamSwitcherOptions"
              :searchable="teamSwitcherOptions.length > 5"
              :aria-label="t('teams.workspace.switchTeam')"
              data-testid="workspace-team-switcher"
              @update:model-value="handleTeamSwitch"
            />
          </div>
          <UButton
            color="neutral"
            variant="outline"
            icon="i-lucide-refresh-cw"
            square
            class="min-h-11 min-w-11 sm:min-h-0 sm:min-w-0"
            :disabled="loading || refreshing"
            :ui="{ leadingIcon: loading || refreshing ? 'animate-spin motion-reduce:animate-none' : '' }"
            :title="t('common.refresh')"
            :aria-label="t('common.refresh')"
            data-testid="workspace-refresh-btn"
            @click="refreshAll"
          />
        </template>
      </UserPageHeader>

      <!-- Structural Skeleton -->
      <div
        v-if="showSkeleton"
        class="space-y-4"
        role="status"
        aria-busy="true"
        :aria-label="t('common.loading')"
        data-testid="team-workspace-skeleton"
      >
        <div class="h-11 w-full max-w-xl animate-pulse rounded-xl bg-elevated/60 motion-reduce:animate-none"></div>
        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
          <div
            v-for="n in 4"
            :key="n"
            class="h-28 animate-pulse rounded-xl bg-elevated/60 ring ring-default motion-reduce:animate-none"
          ></div>
        </div>
        <div class="h-64 animate-pulse rounded-xl bg-elevated/60 ring ring-default motion-reduce:animate-none"></div>
      </div>

      <div v-else-if="loading && !team" class="min-h-64" aria-busy="true" />

      <!-- Load Error Retry State -->
      <UAlert
        v-else-if="loadError && !team"
        color="error"
        variant="subtle"
        icon="i-lucide-circle-alert"
        :title="t('teams.workspace.loadFailed')"
        :description="loadError"
        data-testid="team-workspace-error"
      >
        <template #actions>
          <UButton
            color="error"
            variant="soft"
            size="sm"
            :label="t('common.tryAgain')"
            data-testid="workspace-retry-btn"
            @click="() => loadTeamData()"
          />
        </template>
      </UAlert>

      <template v-else-if="team">
        <UAlert
          v-if="team.status === 'disabled'"
          color="warning"
          variant="subtle"
          icon="i-lucide-triangle-alert"
          :title="t(team.paused_by_owner ? 'teams.overview.pauseTitle' : 'teams.workspace.disabledNotice')"
          data-testid="workspace-disabled-alert"
        />

        <!-- Sticky Tabs Bar -->
        <div
          class="sticky top-0 z-20 -mx-1 overflow-x-auto border-b border-default bg-(--app-page-bg)/90 px-1 py-2 backdrop-blur-md [scrollbar-width:none] [&::-webkit-scrollbar]:hidden [@media(prefers-reduced-transparency:reduce)]:bg-(--app-page-bg) [@media(prefers-reduced-transparency:reduce)]:backdrop-blur-none"
          data-testid="workspace-tabs-bar"
        >
          <ConsoleTabs
            id="team-workspace"
            :label="t('teams.workspace.tabsLabel')"
            :model-value="activeTab"
            :items="tabItems"
            @update:model-value="setActiveTab"
          >
            <template #after-tab="{ item }">
              <NewFeatureBadge
                v-if="authStore.isAdmin && tabNotices[item.key]"
                :notice-id="tabNotices[item.key]"
                :user-id="authStore.user?.id"
                class="self-center"
              />
            </template>
          </ConsoleTabs>
        </div>

        <TeamOverviewPanel
          v-show="activeTab === 'overview'"
          id="team-workspace-panel-overview"
          role="tabpanel"
          aria-labelledby="team-workspace-tab-overview"
          :team="team"
          :groups="myGroups"
          :summary="usageSummary"
          :metrics="metrics"
          :attention="attention"
          :key-count="overviewKeyCount"
          :loading="usageSummaryLoading"
          :error="overviewError"
          @navigate="setActiveTab"
          @usage="showUsage"
          @create="setActiveTab('keys'); openCreateKeyModal()"
          @deposit="openDepositDialog"
          @invite="setActiveTab('members'); openCreateInviteDialog()"
          @request="openRequest"
        />

        <!-- ==================== TAB 2: MEMBERS & INVITES ==================== -->
        <section
          v-show="activeTab === 'members'"
          id="team-workspace-panel-members"
          role="tabpanel"
          aria-labelledby="team-workspace-tab-members"
          class="space-y-5"
          data-testid="team-panel-members"
        >
          <div class="surface-card overflow-hidden">
            <div class="flex flex-wrap items-center justify-between gap-3 border-b border-default p-4 sm:px-5">
              <div>
                <h2 class="text-sm font-semibold text-highlighted">{{ t('teams.members.title') }}</h2>
                <p class="mt-0.5 text-xs text-muted">
                  {{ t('teams.members.subtitle', { count: members.length, max: team.max_members }) }}
                </p>
              </div>
              <UButton
                v-if="isAdminOrOwner && team.status === 'active' && mayShowTeamAction(team, 'invite')"
                color="primary"
                icon="i-lucide-user-plus"
                size="sm"
                class="min-h-11 sm:min-h-0"
                :label="t('teams.invitations.createAction')"
                data-testid="create-invite-btn"
                @click="openCreateInviteDialog"
              />
            </div>

            <div class="flex flex-wrap gap-2 border-b border-default p-4 sm:px-5">
              <input v-model.trim="memberSearch" class="input min-w-0 flex-1 basis-48" type="search" data-testid="member-search"
                :aria-label="t('teams.members.search')" :placeholder="t('teams.members.search')" />
              <select v-model="memberRole" class="input w-auto grow sm:grow-0" data-testid="member-role" :aria-label="t('teams.members.columns.role')">
                <option value="">{{ t('teams.members.allRoles') }}</option>
                <option v-for="r in ['owner', 'admin', 'member']" :key="r" :value="r">{{ t(`teams.roles.${r}`) }}</option>
              </select>
              <select v-if="isAdminOrOwner" v-model="memberStatus" class="input w-auto grow sm:grow-0" data-testid="member-status" :aria-label="t('common.status')">
                <option value="">{{ t('teams.members.allStatuses') }}</option>
                <option v-for="s in ['active', 'suspended']" :key="s" :value="s">{{ t(`teams.memberStatus.${s}`) }}</option>
              </select>
              <button v-if="memberSearch || memberRole || memberStatus" type="button" class="btn btn-secondary" @click="resetMemberFilters">
                {{ t('teams.usage.clear') }}
              </button>
            </div>

            <TeamLoadError v-if="membersError" :message="membersError" @retry="loadMembers" />
            <DataTable
              v-else
              :columns="memberColumns"
              :data="visibleMembers"
              :loading="membersLoading"
              :sticky-actions-column="false"
              row-key="user_id"
            >
              <template #cell-member="{ row }">
                <div class="flex min-w-0 items-center gap-2.5">
                  <UAvatar :alt="row.username || String(row.user_id)" size="sm" />
                  <div class="min-w-0">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <span class="truncate font-medium text-highlighted">
                        {{ row.username || `#${row.user_id}` }}
                      </span>
                      <UBadge v-if="row.user_id === currentUserId" color="primary" variant="soft" size="xs">
                        {{ t('teams.members.youBadge') }}
                      </UBadge>
                    </div>
                    <p v-if="row.email && (isAdminOrOwner || row.user_id === currentUserId)" class="truncate text-xs text-muted">{{ row.email }}</p>
                  </div>
                </div>
              </template>

              <template #cell-role="{ row }">
                <UBadge :color="teamRoleColor(row.role)" variant="subtle" size="sm">
                  {{ t(`teams.roles.${row.role}`) }}
                </UBadge>
              </template>

              <template #cell-quota="{ row }">
                <div v-if="(isAdminOrOwner || row.user_id === currentUserId) && (row.quota_limit != null || row.quota_used != null)" class="min-w-32 space-y-1">
                  <div class="flex items-center justify-between gap-2 text-xs tabular-nums">
                    <span class="font-medium text-highlighted">{{ formatTeamUsd(row.quota_used ?? 0, 2) }}</span>
                    <span class="text-muted">
                      {{ (row.quota_limit ?? 0) > 0 ? formatTeamUsd(row.quota_limit, 2) : t('teams.common.unlimited') }}
                    </span>
                  </div>
                  <span class="block text-xs text-gray-500 dark:text-gray-400">
                    {{ t(`teams.members.${row.quota_period || 'lifetime'}`) }}
                    <template v-if="row.allowed_group_ids?.length"> · {{ t('teams.invitations.groupCount', { count: row.allowed_group_ids.length }) }}</template>
                  </span>
                  <div v-if="(row.quota_limit ?? 0) > 0" class="h-1.5 w-full overflow-hidden rounded-full bg-elevated">
                    <div
                      class="h-full rounded-full transition-[width,background-color]"
                      :class="quotaPercent(row.quota_used ?? 0, row.quota_limit ?? 0) >= 90 ? 'bg-warning' : 'bg-primary'"
                      :style="{ width: `${Math.min(100, quotaPercent(row.quota_used ?? 0, row.quota_limit ?? 0))}%` }"
                    ></div>
                  </div>
                </div>
                <span v-else class="text-xs text-dimmed">—</span>
              </template>

              <template #cell-status="{ row }">
                <UBadge :color="teamMemberStatusColor(row.status)" variant="subtle" size="sm">
                  {{ t(`teams.memberStatus.${row.status}`) }}
                </UBadge>
              </template>

              <template #cell-joined_at="{ row }">
                <span class="text-xs tabular-nums text-muted">{{ formatTeamDateTime(row.joined_at) }}</span>
              </template>

              <template #cell-actions="{ row }">
                <div v-if="canManageMember(row)" class="flex flex-wrap items-center justify-end gap-1">
                  <UButton
                    color="neutral"
                    variant="ghost"
                    size="xs"
                    icon="i-lucide-pencil"
                    :title="t('common.edit')"
                    :aria-label="t('common.edit')"
                    :data-testid="`edit-member-${row.user_id}`"
                    @click="openEditMemberDialog(row)"
                  />
                  <UButton
                    color="neutral"
                    variant="ghost"
                    size="xs"
                    icon="i-lucide-rotate-ccw"
                    :title="t('teams.members.resetQuota')"
                    :aria-label="t('teams.members.resetQuota')"
                    v-if="mayShowTeamAction(row, 'reset_quota')"
                    :data-testid="`reset-member-quota-${row.user_id}`"
                    @click="confirmResetMember = row"
                  />
                  <UButton
                    color="error"
                    variant="ghost"
                    size="xs"
                    icon="i-lucide-user-minus"
                    :title="t('teams.members.remove')"
                    :aria-label="t('teams.members.remove')"
                    v-if="mayShowTeamAction(row, 'remove')"
                    :data-testid="`remove-member-${row.user_id}`"
                    @click="confirmRemoveMember = row"
                  />
                </div>
                <span v-else class="text-xs text-dimmed">—</span>
              </template>

              <template #empty>
                <EmptyState :title="t(members.length ? 'teams.members.noResults' : 'teams.members.empty')">
                  <template #icon><UIcon name="i-lucide-users" class="h-9 w-9" /></template>
                </EmptyState>
              </template>
            </DataTable>
            <Pagination v-if="!membersError && filteredMembers.length > 0"
              :page="membersPage" :page-size="membersPageSize" :total="filteredMembers.length"
              @update:page="membersPage = $event"
              @update:page-size="s => { membersPageSize = s; membersPage = 1 }" />
          </div>

          <!-- Team Invitations Panel (Owner / Admin) -->
          <div v-if="isAdminOrOwner" class="surface-card overflow-hidden" data-testid="team-invitations-panel">
            <div class="flex flex-wrap items-center justify-between gap-3 border-b border-default p-4 sm:px-5">
              <div>
                <h2 class="text-sm font-semibold text-highlighted">{{ t('teams.invitations.title') }}</h2>
                <p class="mt-0.5 text-xs text-muted">{{ t('teams.invitations.subtitle') }}</p>
              </div>
            </div>

            <TeamLoadError v-if="invitationsError" :message="invitationsError" @retry="loadTeamInvitations" />
            <DataTable
              v-else
              :columns="invitationColumns"
              :data="invitations"
              :loading="invitationsLoading"
              :sticky-actions-column="false"
              row-key="id"
            >
              <template #cell-invite_type="{ row }">
                <UBadge color="neutral" variant="soft" size="xs">
                  {{ t(`teams.inviteTypes.${row.invite_type}`) }}
                </UBadge>
              </template>

              <template #cell-target="{ row }">
                <span class="font-mono text-xs text-highlighted wrap-anywhere">
                  {{ row.invitee_email || `${row.token_prefix}...` }}
                </span>
                <div class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                  {{ (row.quota_limit ?? 0) > 0 ? formatTeamUsd(row.quota_limit) : t('teams.common.unlimited') }} · {{ t(`teams.members.${row.quota_period || 'lifetime'}`) }}
                  <template v-if="row.allowed_group_ids?.length"> · {{ t('teams.invitations.groupCount', { count: row.allowed_group_ids.length }) }}</template>
                </div>
                <p v-if="row.invite_type === 'direct'" class="max-w-60 whitespace-normal text-xs text-gray-500 dark:text-gray-400">
                  {{ t(`teams.invitations.${row.delivery_status || 'not_requested'}`) }}
                </p>
              </template>

              <template #cell-role="{ row }">
                <UBadge :color="teamRoleColor(row.role)" variant="subtle" size="xs">
                  {{ t(`teams.roles.${row.role}`) }}
                </UBadge>
              </template>

              <template #cell-uses="{ row }">
                <span class="text-xs tabular-nums text-default">{{ row.used_count }} / {{ row.max_uses }}</span>
              </template>

              <template #cell-status="{ row }">
                <UBadge :color="teamInviteStatusColor(row.status)" variant="subtle" size="xs">
                  {{ t(`teams.inviteStatus.${row.status}`) }}
                </UBadge>
              </template>

              <template #cell-expires_at="{ row }">
                <span class="text-xs tabular-nums text-muted">{{ formatTeamDateTime(row.expires_at) }}</span>
              </template>

              <template #cell-actions="{ row }">
                <div class="flex items-center justify-end gap-1">
                  <UButton
                    v-if="team.status === 'active' && row.status === 'pending' && (isOwner || row.role === 'member')"
                    color="error"
                    variant="ghost"
                    size="xs"
                    icon="i-lucide-ban"
                    :label="t('teams.invitations.revoke')"
                    :data-testid="`revoke-invite-${row.id}`"
                    @click="confirmRevokeInvite = row"
                  />
                  <span v-else class="text-xs text-dimmed">—</span>
                </div>
              </template>

              <template #empty>
                <EmptyState :title="t('teams.invitations.empty')">
                  <template #icon><UIcon name="i-lucide-mail" class="h-9 w-9" /></template>
                </EmptyState>
              </template>
            </DataTable>

            <Pagination
              v-if="!invitationsError && invitationsTotal > 0"
              :page="invitationsPage"
              :total="invitationsTotal"
              :page-size="invitationsPageSize"
              @update:page="(p) => { invitationsPage = p; loadTeamInvitations() }"
              @update:pageSize="(ps) => { invitationsPageSize = ps; invitationsPage = 1; loadTeamInvitations() }"
            />
          </div>
        </section>

        <!-- ==================== TAB 3: TEAM API KEYS ==================== -->
        <section
          v-if="team.status === 'active'"
          v-show="activeTab === 'keys'"
          id="team-workspace-panel-keys"
          role="tabpanel"
          aria-labelledby="team-workspace-tab-keys"
          class="space-y-4"
          data-testid="team-panel-keys"
        >
          <div class="surface-card overflow-hidden">
            <div class="flex flex-col gap-3 border-b border-default p-4 sm:flex-row sm:flex-wrap sm:items-center">
              <SearchInput
                v-model="keysFilterSearch"
                class="min-w-0 flex-1"
                :placeholder="t('teams.keys.searchPlaceholder')"
                @search="handleKeysSearch"
              />
              <div class="w-full sm:w-40">
                <Select
                  v-model="keysFilterStatus"
                  size="sm"
                  :options="keyStatusOptions"
                  :searchable="false"
                  @update:model-value="handleKeysSearch"
                />
              </div>
              <div class="w-full sm:w-44">
                <Select
                  v-model="keysFilterGroupId"
                  size="sm"
                  :options="keyGroupFilterOptions"
                  searchable
                  @update:model-value="handleKeysSearch"
                />
              </div>
              <UButton
                v-if="canCreateTeamKey"
                color="primary"
                icon="i-lucide-plus"
                class="min-h-11 shrink-0 justify-center sm:min-h-0"
                :label="t('teams.keys.createAction')"
                data-testid="create-team-key-btn"
                @click="openCreateKeyModal"
              />
              <UButton v-else-if="metrics?.ready_to_claim" color="primary" data-testid="go-claim-key"
                :label="t('teams.access.claim')" @click="setActiveTab('requests')" />
              <UButton v-else-if="team.status === 'active' && mayShowTeamAction(team, 'request_key')" color="primary" icon="i-lucide-plus"
                :label="t('teams.access.key')" @click="openRequest('key')" />
            </div>

            <TeamLoadError v-if="keysError" :message="keysError" @retry="loadTeamKeys" />
            <DataTable
              v-else
              :columns="keyColumns"
              :data="teamKeys"
              :loading="keysLoading"
              :sticky-actions-column="false"
              row-key="id"
            >
              <template #cell-name="{ row }">
                <div class="space-y-1">
                  <div class="flex items-center gap-1.5">
                    <button type="button" class="font-medium text-primary-700 hover:underline dark:text-primary-300" @click="showUsage(null, row.id)">{{ row.name }}</button>
                    <UIcon
                      v-if="row.ip_whitelist?.length > 0 || row.ip_blacklist?.length > 0"
                      name="i-lucide-shield"
                      class="size-3.5 shrink-0 text-primary"
                    />
                  </div>
                  <UBadge v-if="row.risk_disabled" color="error" variant="subtle" size="xs">
                    {{ t('teams.keys.riskDisabled') }}
                  </UBadge>
                </div>
              </template>

              <template #cell-key="{ row }">
                <div class="flex max-w-[13rem] items-center gap-1.5">
                  <code class="min-w-0 truncate rounded-md bg-elevated px-1.5 py-0.5 font-mono text-xs text-default ring ring-inset ring-default">
                    #{{ row.id }}
                  </code>
                </div>
              </template>

              <template #cell-group="{ row }">
                <GroupBadge
                  v-if="row.group"
                  :name="row.group.name"
                  :platform="row.group.platform"
                  :subscription-type="row.group.subscription_type"
                  :rate-multiplier="row.group.rate_multiplier"
                />
                <span v-else class="text-xs text-dimmed">—</span>
              </template>

              <template #cell-creator="{ row }">
                <span class="text-xs text-default wrap-anywhere">
                  {{ row.user?.username || row.user?.email || `#${row.user_id}` }}
                </span>
              </template>

              <template #cell-quota="{ row }">
                <div class="text-xs tabular-nums">
                  <span class="font-medium text-highlighted">{{ formatTeamUsd(row.quota_used, 2) }}</span>
                  <span class="text-muted">
                    / {{ row.quota > 0 ? formatTeamUsd(row.quota, 2) : t('teams.common.unlimited') }}
                  </span>
                </div>
              </template>

              <template #cell-status="{ row }">
                <UBadge :color="teamKeyStatusColor(row.status)" variant="subtle" size="sm">
                  {{ keyStatusLabel(row.status) }}
                </UBadge>
              </template>

              <template #cell-actions="{ row }">
                <div class="flex flex-wrap items-center justify-end gap-1">
                  <UButton
                    color="neutral"
                    variant="ghost"
                    size="xs"
                    icon="i-lucide-square-terminal"
                    :title="t('teams.keys.configTemplate')"
                    :aria-label="t('teams.keys.configTemplate')"
                    :data-testid="`use-team-key-${row.id}`"
                    @click="openUseTeamKey(row)"
                  />
                  <UButton
                    color="neutral"
                    variant="ghost"
                    size="xs"
                    icon="i-lucide-pencil"
                    :title="t('common.edit')"
                    :aria-label="t('common.edit')"
                    v-if="canCreateTeamKey && mayShowTeamAction(row, 'edit')"
                    :data-testid="`edit-team-key-${row.id}`"
                    @click="openEditKeyModal(row)"
                  />
                  <UButton
                    color="warning"
                    variant="ghost"
                    size="xs"
                    icon="i-lucide-refresh-cw"
                    :title="t('teams.keys.regenerateAction')"
                    :aria-label="t('teams.keys.regenerateAction')"
                    v-if="canCreateTeamKey && mayShowTeamAction(row, 'rotate')"
                    :data-testid="`regenerate-team-key-${row.id}`"
                    @click="openRegenerateKeyDialog(row)"
                  />
                  <UButton
                    color="error"
                    variant="ghost"
                    size="xs"
                    icon="i-lucide-trash-2"
                    :title="t('common.delete')"
                    :aria-label="t('common.delete')"
                    v-if="canCreateTeamKey && mayShowTeamAction(row, 'delete')"
                    :data-testid="`delete-team-key-${row.id}`"
                    @click="confirmDeleteKey = row"
                  />
                </div>
              </template>

              <template #empty>
                <EmptyState
                  :title="t(hasKeyFilters ? 'teams.keys.noResults' : 'teams.keys.emptyTitle')"
                  :description="hasKeyFilters ? undefined : t(canCreateTeamKey ? 'teams.keys.emptyDescription' : 'teams.keys.requestHint')"
                  :action-text="hasKeyFilters ? t('teams.usage.clear') : canCreateTeamKey ? t('teams.keys.createAction') : undefined"
                  @action="hasKeyFilters ? clearKeyFilters() : openCreateKeyModal()"
                >
                  <template #icon><UIcon name="i-lucide-key-round" class="h-9 w-9" /></template>
                </EmptyState>
              </template>
            </DataTable>

            <Pagination
              v-if="!keysError && keysTotal > 0"
              :page="keysPage"
              :total="keysTotal"
              :page-size="keysPageSize"
              @update:page="(p) => { keysPage = p; loadTeamKeys() }"
              @update:pageSize="(ps) => { keysPageSize = ps; keysPage = 1; loadTeamKeys() }"
            />
          </div>
        </section>

        <TeamRequestsPanel
          v-if="team.status === 'active'"
          v-show="activeTab === 'requests'"
          id="team-workspace-panel-requests"
          ref="requestsPanel"
          :key="team.id"
          role="tabpanel"
          aria-labelledby="team-workspace-tab-requests"
          :active="activeTab === 'requests'"
          :team="team"
          :groups="myGroups"
          :factors="verificationFactors"
          :claim="claimApprovedKey"
          @metrics="metrics = $event"
          @changed="onRequestChanged"
        />

        <TeamActivityPanel
          v-if="isAdminOrOwner && activeTab === 'activity'"
          id="team-workspace-panel-activity"
          :key="team.id"
          ref="activityPanel"
          role="tabpanel"
          aria-labelledby="team-workspace-tab-activity"
          :team-id="team.id"
        />

        <TeamUsagePanel
          v-if="activeTab === 'usage'"
          id="team-workspace-panel-usage"
          :key="team.id"
          ref="usagePanel"
          role="tabpanel"
          aria-labelledby="team-workspace-tab-usage"
          :team-id="team.id"
          :can-view-team="isAdminOrOwner"
          :members="members"
          :initial-member="drillMember"
          :initial-key="drillKey"
          data-testid="team-panel-usage"
        />

        <!-- ==================== TAB 5: BILLING & LEDGER ==================== -->
        <section
          v-if="isAdminOrOwner"
          v-show="activeTab === 'billing'"
          id="team-workspace-panel-billing"
          role="tabpanel"
          aria-labelledby="team-workspace-tab-billing"
          class="space-y-5"
          data-testid="team-panel-billing"
        >
          <div class="signal-balance-strip overflow-hidden rounded-xl border border-default">
            <div>
              <p class="signal-account-label">{{ t('teams.billing.availableBalance') }}</p>
              <p class="signal-account-balance" data-testid="billing-team-balance">
                {{ formatTeamUsd(team.balance ?? 0, 4) }}
              </p>
              <div class="mt-4 flex flex-wrap gap-2">
                <UButton
                  color="primary"
                  icon="i-lucide-arrow-down-to-line"
                  class="min-h-11 sm:min-h-0"
                  :label="t('teams.billing.depositAction')"
                  :disabled="!mayShowTeamAction(team, 'deposit') || (team.status !== 'active' && !(isOwner && (team.balance ?? 0) < 0))"
                  data-testid="open-deposit-btn"
                  @click="openDepositDialog"
                />
                <UButton
                  v-if="isOwner"
                  color="neutral"
                  variant="outline"
                  icon="i-lucide-arrow-up-from-line"
                  class="min-h-11 sm:min-h-0"
                  :label="t('teams.billing.withdrawAction')"
                  data-testid="open-withdraw-btn"
                  :disabled="!mayShowTeamAction(team, 'withdraw')"
                  @click="openWithdrawDialog"
                />
              </div>
            </div>
            <div>
              <p class="signal-account-label">{{ t('teams.billing.frozenBalance') }}</p>
              <p class="signal-account-number">
                {{ formatTeamUsd(team.frozen_balance ?? 0, 4) }}
              </p>
              <p class="mt-2 text-xs tabular-nums text-muted">
                {{ t('teams.billing.dailyLimitStatus', {
                  used: formatTeamUsd(team.daily_usage_usd ?? 0, 4),
                  limit: (team.daily_limit_usd ?? 0) > 0 ? formatTeamUsd(team.daily_limit_usd, 2) : t('teams.common.unlimited'),
                }) }}
              </p>
              <p class="mt-1 text-xs tabular-nums text-muted">
                {{ t('teams.billing.monthlyLimitStatus', {
                  used: formatTeamUsd(team.monthly_usage_usd ?? 0, 4),
                  limit: (team.monthly_limit_usd ?? 0) > 0 ? formatTeamUsd(team.monthly_limit_usd, 2) : t('teams.common.unlimited'),
                }) }}
              </p>
            </div>
          </div>

          <div class="surface-card overflow-hidden">
            <div class="flex flex-wrap items-center justify-between gap-2 border-b border-default p-4 sm:px-5">
              <h2 class="text-sm font-semibold text-highlighted">{{ t('teams.billing.ledgerTitle') }}</h2>
              <div class="flex flex-wrap gap-2">
                <NewFeatureBadge v-if="authStore.isAdmin" :notice-id="NEW_FEATURE_NOTICES.teamReports" :user-id="authStore.user?.id" />
                <button v-if="ledgerTotal > ledgerPageSize" class="btn btn-secondary text-sm" type="button"
                  :disabled="ledgerLoading || !ledgerItems.length" @click="exportLedgerPage">
                  {{ t('teams.billing.exportPage') }}
                </button>
                <button class="btn btn-secondary text-sm" type="button" data-testid="ledger-export"
                  :disabled="ledgerLoading || ledgerExporting || !ledgerTotal" @click="exportLedger">
                  {{ t(ledgerExporting ? 'teams.usage.exporting' : 'teams.billing.exportAll') }}
                </button>
              </div>
            </div>

            <TeamLoadError v-if="ledgerError" :message="ledgerError" @retry="loadWalletLedger" />
            <DataTable
              v-else
              :columns="ledgerColumns"
              :data="ledgerItems"
              :loading="ledgerLoading"
              :sticky-actions-column="false"
              row-key="id"
            >
              <template #cell-created_at="{ row }">
                <span class="text-xs tabular-nums text-muted">{{ formatTeamDateTime(row.created_at) }}</span>
              </template>
              <template #cell-action="{ row }">
                <UBadge :color="teamLedgerActionColor(row.action)" variant="subtle" size="xs">
                  {{ t(`teams.ledgerActions.${row.action}`) }}
                </UBadge>
              </template>
              <template #cell-actor="{ row }">
                <span class="text-xs text-default wrap-anywhere">
                  {{ row.actor_username || row.actor_email || `#${row.actor_user_id}` }}
                </span>
              </template>
              <template #cell-amount="{ row }">
                <span
                  :class="[
                    'text-xs font-semibold tabular-nums',
                    row.amount >= 0 ? 'text-success' : 'text-error',
                  ]"
                >
                  {{ row.amount >= 0 ? '+' : '' }}{{ formatTeamUsd(row.amount, 4) }}
                </span>
              </template>
              <template #cell-team_balance_after="{ row }">
                <span class="text-xs tabular-nums text-highlighted">{{ formatTeamUsd(row.team_balance_after, 4) }}</span>
              </template>
              <template #cell-note="{ row }">
                <span class="text-xs text-muted wrap-anywhere">{{ row.note || row.ref_id || '—' }}</span>
              </template>
              <template #empty>
                <EmptyState :title="t('teams.billing.emptyLedger')">
                  <template #icon><UIcon name="i-lucide-receipt-text" class="h-9 w-9" /></template>
                </EmptyState>
              </template>
            </DataTable>

            <Pagination
              v-if="!ledgerError && ledgerTotal > 0"
              :page="ledgerPage"
              :total="ledgerTotal"
              :page-size="ledgerPageSize"
              @update:page="(p) => { ledgerPage = p; loadWalletLedger() }"
              @update:pageSize="(ps) => { ledgerPageSize = ps; ledgerPage = 1; loadWalletLedger() }"
            />
          </div>
        </section>

        <!-- ==================== TAB 6: SETTINGS ==================== -->
        <section
          v-show="activeTab === 'settings'"
          id="team-workspace-panel-settings"
          role="tabpanel"
          aria-labelledby="team-workspace-tab-settings"
          class="space-y-5"
          data-testid="team-panel-settings"
        >
          <form
            v-if="isAdminOrOwner"
            class="surface-card space-y-4 p-5"
            data-testid="team-settings-form"
            @submit.prevent="submitSettings"
          >
            <h2 class="text-base font-semibold text-highlighted">{{ t('teams.settings.profileTitle') }}</h2>

            <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <UFormField :label="t('teams.fields.name')" required>
                <UInput v-model.trim="settingsForm.name" class="w-full" maxlength="100" required />
              </UFormField>
              <UFormField :label="t('teams.fields.status')" :description="team.status === 'disabled' && !team.paused_by_owner ? t('teams.settings.platformLock') : t('teams.settings.pauseHint')">
                <Select
                  v-model="settingsForm.status"
                  :options="teamStatusOptions"
                  :searchable="false"
                  :disabled="!isOwner || (team.status === 'disabled' && !team.paused_by_owner)"
                />
              </UFormField>
            </div>

            <UFormField :label="t('teams.fields.description')">
              <UTextarea v-model.trim="settingsForm.description" class="w-full" :rows="3" maxlength="1000" />
            </UFormField>

            <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <UFormField :label="t('teams.fields.maxMembers')">
                <UInput v-model.number="settingsForm.max_members" type="number" min="1" max="10000" step="1" class="w-full" :disabled="!isOwner" />
              </UFormField>
              <UFormField :label="t('teams.fields.maxApiKeys')">
                <UInput v-model.number="settingsForm.max_api_keys" type="number" min="1" max="10000" step="1" class="w-full" :disabled="!isOwner" />
              </UFormField>
            </div>

            <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <UFormField :label="t('teams.fields.dailyLimitUsd')">
                <UInput
                  v-model.number="settingsForm.daily_limit_usd"
                  type="number"
                  min="0"
                  step="any"
                  class="w-full"
                  :disabled="!isOwner"
                  :placeholder="t('teams.common.unlimited')"
                >
                  <template #leading>
                    <span class="text-xs text-muted">$</span>
                  </template>
                </UInput>
              </UFormField>
              <UFormField :label="t('teams.fields.monthlyLimitUsd')">
                <UInput
                  v-model.number="settingsForm.monthly_limit_usd"
                  type="number"
                  min="0"
                  step="any"
                  class="w-full"
                  :disabled="!isOwner"
                  :placeholder="t('teams.common.unlimited')"
                >
                  <template #leading>
                    <span class="text-xs text-muted">$</span>
                  </template>
                </UInput>
              </UFormField>
            </div>

            <div class="flex items-center justify-between gap-3 rounded-xl border border-default bg-muted/30 px-4 py-3">
              <div class="min-w-0">
                <p class="text-sm font-medium text-highlighted">{{ t('teams.fields.allowMemberKeyCreation') }}</p>
                <p class="text-xs text-muted">{{ t('teams.createDialog.allowMemberKeyHint') }}</p>
              </div>
              <USwitch v-model="settingsForm.allow_member_key_creation" />
            </div>

            <div class="flex justify-end">
              <UButton
                type="submit"
                color="primary"
                class="min-h-11 sm:min-h-0"
                :loading="savingSettings"
                :disabled="!hasSettingsChanges"
                :label="t('common.save')"
                data-testid="save-team-settings-btn"
              />
            </div>
          </form>

          <!-- Danger Zone -->
          <div class="surface-card space-y-4 border border-error/30 p-5" data-testid="team-danger-zone">
            <h2 class="text-base font-semibold text-error">{{ t('teams.settings.dangerTitle') }}</h2>

            <div v-if="!isOwner" class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div>
                <p class="text-sm font-medium text-highlighted">{{ t('teams.settings.leaveTitle') }}</p>
                <p class="text-xs text-muted">{{ t('teams.settings.leaveDescription') }}</p>
              </div>
              <UButton
                color="error"
                variant="soft"
                class="min-h-11 shrink-0 sm:min-h-0"
                :label="t('teams.settings.leaveAction')"
                data-testid="leave-team-btn"
                @click="confirmLeaveOpen = true"
              />
            </div>

            <template v-else>
              <div class="flex flex-col gap-3 border-b border-default pb-4 sm:flex-row sm:items-center sm:justify-between">
                <div>
                  <p class="text-sm font-medium text-highlighted">{{ t('teams.settings.transferTitle') }}</p>
                  <p class="text-xs text-muted">{{ t('teams.settings.transferDescription') }}</p>
                </div>
                <UButton
                  color="warning"
                  variant="soft"
                  class="min-h-11 shrink-0 sm:min-h-0"
                  :disabled="team.status !== 'active' || !mayShowTeamAction(team, 'transfer') || transferCandidateOptions.length === 0"
                  :label="t('teams.settings.transferAction')"
                  data-testid="open-transfer-ownership-btn"
                  @click="openTransferDialog"
                />
              </div>

              <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div>
                  <p class="text-sm font-medium text-highlighted">{{ t('teams.settings.dissolveTitle') }}</p>
                  <p class="text-xs text-muted">{{ t('teams.settings.dissolveDescription') }}</p>
                </div>
                <UButton
                  color="error"
                  variant="soft"
                  class="min-h-11 shrink-0 sm:min-h-0"
                  :label="t('teams.settings.dissolveAction')"
                  data-testid="open-dissolve-team-btn"
                  @click="openDissolveDialog"
                />
              </div>
            </template>
          </div>
        </section>
      </template>
    </div>

    <!-- ==================== DIALOGS ==================== -->

    <!-- Edit Member Dialog -->
    <BaseDialog
      content-class="team-dialog"
      :show="Boolean(editingMember)"
      placement="right"
      :title="editingMember ? t('teams.members.editDialogTitle', { name: editingMember.username || `#${editingMember.user_id}` }) : ''"
      width="narrow"
      @close="editingMember = null"
    >
      <form v-if="editingMember" id="edit-team-member-form" class="space-y-4" @submit.prevent="handleSaveMember">
        <UFormField v-if="isOwner && mayShowTeamAction(editingMember, 'edit_role')" :label="t('teams.members.roleLabel')">
          <Select v-model="memberEditForm.role" :options="inviteRoleOptions" :searchable="false" />
        </UFormField>
        <UFormField :label="t('teams.members.statusLabel')">
          <Select v-model="memberEditForm.status" :options="memberStatusOptions" :searchable="false" />
        </UFormField>
        <TeamPolicyFields
          v-model:quota="memberEditForm.quota_limit"
          v-model:period="memberEditForm.quota_period"
          v-model:selected="memberEditForm.allowed_group_ids"
          :groups="bindableGroups"
          editing
          :was-restricted="!!editingMember?.allowed_group_ids?.length"
        />
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <UButton color="neutral" variant="subtle" :label="t('common.cancel')" @click="editingMember = null" />
          <UButton
            type="submit"
            form="edit-team-member-form"
            color="primary"
            :loading="savingMember"
            :label="t('common.save')"
          />
        </div>
      </template>
    </BaseDialog>

    <!-- Create Invitation Dialog -->
    <BaseDialog
      content-class="team-dialog"
      :show="inviteDialogOpen"
      :title="t('teams.invitations.createDialogTitle')"
      width="normal"
      @close="closeInviteDialog"
    >
      <div v-if="createdInviteToken" class="space-y-4" data-testid="created-invite-token-panel">
        <UAlert
          color="success"
          variant="subtle"
          icon="i-lucide-check-circle-2"
          :title="t('teams.invitations.createdTitle')"
          :description="t('teams.invitations.createdOnceHint')"
        />
        <p v-if="inviteForm.invite_type === 'direct'" class="text-sm" role="status" data-testid="delivery-status">
          {{ t(`teams.invitations.${createdDelivery}`) }}
        </p>
        <div class="space-y-2">
          <p class="text-xs font-medium text-muted">{{ t('teams.invitations.shareLinkLabel') }}</p>
          <div class="flex items-start gap-2 rounded-xl border border-default bg-muted p-3">
            <code class="min-w-0 flex-1 wrap-anywhere font-mono text-xs text-highlighted" data-testid="created-invite-url">
              {{ createdInviteUrl }}
            </code>
            <UButton
              color="primary"
              variant="soft"
              size="xs"
              icon="i-lucide-copy"
              :label="t('common.copy')"
              @click="copyInviteLink(createdInviteUrl)"
            />
          </div>
        </div>
        <div class="space-y-1">
          <p class="text-xs font-medium text-muted">{{ t('teams.invitations.tokenLabel') }}</p>
          <code class="block rounded-lg border border-default bg-muted/50 px-3 py-2 font-mono text-xs text-default wrap-anywhere" data-testid="created-invite-token">
            {{ createdInviteToken }}
          </code>
        </div>
      </div>

      <form v-else id="create-team-invite-form" class="space-y-4" @submit.prevent="handleCreateInvitation">
        <p v-if="team" class="break-words text-sm font-medium text-highlighted">{{ t('teams.workspace.targetTeam', { name: team.name, id: team.id }) }}</p>
        <UFormField :label="t('teams.invitations.typeLabel')">
          <Select v-model="inviteForm.invite_type" :options="inviteTypeOptions" :searchable="false" />
        </UFormField>

        <UFormField
          v-if="inviteForm.invite_type === 'direct'"
          :label="t('teams.invitations.emailLabel')"
          required
        >
          <UInput
            v-model.trim="inviteForm.invitee_email"
            type="email"
            required
            class="w-full"
            :placeholder="t('teams.invitations.emailPlaceholder')"
            data-testid="invite-email-input"
          />
        </UFormField>

        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <UFormField v-if="isOwner && inviteForm.invite_type === 'direct'" :label="t('teams.invitations.roleLabel')">
            <Select v-model="inviteForm.role" :options="inviteRoleOptions" :searchable="false" />
          </UFormField>
          <UFormField :label="t('teams.invitations.expiresHoursLabel')">
            <UInput v-model.number="inviteForm.expires_in_hours" type="number" min="1" max="720" step="1" class="w-full" />
          </UFormField>
        </div>

        <div v-if="inviteForm.invite_type === 'direct'" class="space-y-1">
          <label class="flex items-center gap-2 text-sm">
            <input v-model="inviteForm.send_email" type="checkbox" data-testid="invite-send-email" />
            {{ t('teams.invitations.sendEmail') }}
          </label>
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('teams.invitations.directHint') }}</p>
        </div>
        <TeamPolicyFields
          v-model:quota="inviteForm.quota_limit"
          v-model:period="inviteForm.quota_period"
          v-model:selected="inviteForm.allowed_group_ids"
          :groups="bindableGroups"
        />
        <UFormField v-if="inviteForm.invite_type === 'link'" :label="t('teams.invitations.maxUsesLabel')">
          <UInput v-model.number="inviteForm.max_uses" type="number" min="1" max="1000" step="1" class="w-full" />
        </UFormField>
      </form>

      <template #footer>
        <div class="flex justify-end gap-2">
          <UButton
            color="neutral"
            variant="subtle"
            :label="createdInviteToken ? t('common.close') : t('common.cancel')"
            @click="closeInviteDialog"
          />
          <UButton
            v-if="!createdInviteToken"
            type="submit"
            form="create-team-invite-form"
            color="primary"
            :loading="creatingInvite"
            :label="t('teams.invitations.submit')"
            data-testid="submit-create-invite-btn"
          />
        </div>
      </template>
    </BaseDialog>

    <!-- Create / Edit Team API Key Dialog -->
    <BaseDialog
      content-class="team-dialog"
      :show="keyModalOpen"
      :title="editingKey ? t('teams.keys.editDialogTitle') : t('teams.keys.createDialogTitle')"
      width="normal"
      @close="closeKeyModal"
    >
      <form id="team-api-key-form" class="space-y-4" @submit.prevent="handleSaveTeamKey">
        <p class="rounded-lg bg-gray-50 px-3 py-2 text-sm dark:bg-gray-800">{{ t('teams.keys.teamScope', { team: team?.name }) }}</p>
        <UFormField :label="t('teams.keys.nameLabel')" required>
          <UInput
            v-model.trim="keyForm.name"
            required
            class="w-full"
            :placeholder="t('teams.keys.namePlaceholder')"
            data-testid="team-key-name-input"
          />
        </UFormField>

        <UFormField :label="t('teams.keys.groupLabel')" required>
          <Select
            v-model="keyForm.group_id"
            :options="teamBindableGroupOptions"
            searchable
            :placeholder="t('teams.keys.groupPlaceholder')"
            data-testid="team-key-group-select"
          />
        </UFormField>

        <details :open="!!editingKey" class="space-y-3 rounded-xl border border-gray-200 p-3 dark:border-gray-700">
          <summary class="cursor-pointer text-sm font-medium">{{ t('teams.keys.advanced') }}</summary>
        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <UFormField :label="t('teams.keys.quotaLabel')">
            <UInput v-model.number="keyForm.quota" type="number" min="0" step="any" class="w-full" placeholder="0" />
          </UFormField>
          <UFormField :label="t('teams.keys.concurrencyLabel')">
            <UInput v-model.number="keyForm.concurrency_limit" type="number" min="0" step="1" class="w-full" placeholder="0" />
          </UFormField>
        </div>

        <div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <UFormField :label="t('teams.keys.rate5hLabel')">
            <UInput v-model.number="keyForm.rate_limit_5h" type="number" min="0" step="any" class="w-full" placeholder="0" />
          </UFormField>
          <UFormField :label="t('teams.keys.rate1dLabel')">
            <UInput v-model.number="keyForm.rate_limit_1d" type="number" min="0" step="any" class="w-full" placeholder="0" />
          </UFormField>
          <UFormField :label="t('teams.keys.rate7dLabel')">
            <UInput v-model.number="keyForm.rate_limit_7d" type="number" min="0" step="any" class="w-full" placeholder="0" />
          </UFormField>
        </div>

        <UFormField v-if="!editingKey" :label="t('teams.keys.expiresDaysLabel')" :hint="t('common.optional')">
          <UInput v-model.number="keyForm.expires_in_days" type="number" min="1" step="1" class="w-full" />
        </UFormField>

        <UFormField v-else :label="t('teams.keys.statusLabel')">
          <Select v-model="keyForm.status" :options="keyEditStatusOptions" :searchable="false" />
        </UFormField>

        <UFormField :label="t('teams.keys.ipWhitelistLabel')" :hint="t('common.optional')">
          <UTextarea
            v-model="keyForm.ip_whitelist"
            :rows="2"
            class="w-full"
            :placeholder="t('teams.keys.ipListPlaceholder')"
          />
        </UFormField>

        <label v-if="editingKey?.ip_whitelist?.length && !parseIpList(keyForm.ip_whitelist).length"
          class="flex items-center gap-2 text-sm text-amber-700 dark:text-amber-300">
          <input v-model="confirmClearIPs" type="checkbox" required />
          {{ t('teams.keys.clearIPs') }}
        </label>
        </details>

        <div
          v-if="!editingKey && requiresKeyVerification"
          class="rounded-xl border border-default bg-muted/25 p-3.5"
        >
          <KeyFactorVerification
            ref="createKeyVerificationRef"
            :factors="verificationFactors"
            mode="create"
            hide-description
          />
        </div>
      </form>

      <template #footer>
        <div class="flex justify-end gap-2">
          <UButton color="neutral" variant="subtle" :label="t('common.cancel')" @click="closeKeyModal" />
          <UButton
            type="submit"
            form="team-api-key-form"
            color="primary"
            :loading="savingKey"
            :label="editingKey ? t('common.save') : t('teams.keys.createSubmit')"
            data-testid="submit-team-key-btn"
          />
        </div>
      </template>
    </BaseDialog>

    <!-- Regenerate Team Key Verification Dialog -->
    <BaseDialog
      content-class="team-dialog"
      :show="Boolean(regenerateTargetKey)"
      :title="t('teams.keys.regenerateTitle')"
      width="narrow"
      @close="regenerateTargetKey = null"
    >
      <form id="regenerate-team-key-form" class="space-y-4" @submit.prevent="handleConfirmRegenerateKey">
        <p v-if="team" class="break-words text-sm font-medium text-highlighted">{{ t('teams.workspace.targetTeam', { name: team.name, id: team.id }) }}</p>
        <p class="text-sm text-muted">
          {{ t('teams.keys.regenerateHint', { name: regenerateTargetKey?.name || '' }) }}
        </p>
        <KeyFactorVerification
          v-if="requiresKeyVerification"
          ref="rotateKeyVerificationRef"
          :factors="verificationFactors"
          mode="create"
          hide-description
        />
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <UButton color="neutral" variant="subtle" :label="t('common.cancel')" @click="regenerateTargetKey = null" />
          <UButton
            type="submit"
            form="regenerate-team-key-form"
            color="warning"
            :loading="regeneratingKey"
            :label="t('teams.keys.regenerateAction')"
          />
        </div>
      </template>
    </BaseDialog>

    <!-- Deposit from Personal Wallet Dialog -->
    <BaseDialog
      content-class="team-dialog"
      :show="depositDialogOpen"
      :title="t('teams.billing.depositTitle')"
      :description="t('teams.billing.depositDescription')"
      :show-close-button="!transferringFunds"
      :close-on-escape="!transferringFunds"
      width="narrow"
      @close="closeDepositDialog"
    >
      <form id="team-deposit-form" class="space-y-4" @submit.prevent="handleDeposit">
        <p v-if="team" class="break-words text-sm font-medium text-highlighted">{{ t('teams.workspace.targetTeam', { name: team.name, id: team.id }) }}</p>
        <p v-if="!isOwner" class="rounded-lg bg-amber-50 p-3 text-sm text-amber-800 dark:bg-amber-950 dark:text-amber-200">{{ t('teams.billing.contribution') }}</p>
        <TeamDepositCheck
          v-if="depositDialogOpen && depositDialogTeamId"
          v-model="depositPreview"
          v-model:wait="waitForSettlement"
          :team-id="depositDialogTeamId"
          :amount="Number(depositForm.amount)"
          :busy="transferringFunds"
        />
        <div class="space-y-2">
          <label for="team-deposit-amount" class="text-sm font-medium">{{ t('teams.billing.amountLabel') }} *</label>
          <div class="flex items-center gap-2">
            <UInput
              id="team-deposit-amount"
              v-model.number="depositForm.amount"
              type="number"
              :disabled="transferringFunds"
              min="0.00000001"
              step="0.00000001"
              required
              class="min-w-0 flex-1"
              data-testid="deposit-amount-input"
            />
            <UButton
              v-if="depositPreview && depositPreview.available > 0 && !depositPreview.waiting_requests"
              variant="outline"
              class="shrink-0"
              :label="t('teams.billing.depositFunds.all')"
              :disabled="transferringFunds"
              data-testid="deposit-all"
              @click="depositForm.amount = depositPreview.available"
            />
          </div>
        </div>
        <UFormField :label="t('teams.billing.noteLabel')" :hint="t('common.optional')">
          <UInput v-model.trim="depositForm.note" class="w-full" maxlength="500" :disabled="transferringFunds" />
        </UFormField>
        <div v-if="hasAnyVerificationFactor" class="rounded-xl border border-default bg-muted/25 p-3.5">
          <KeyFactorVerification
            ref="depositVerificationRef"
            :factors="verificationFactors"
            mode="create"
            hide-description
          />
        </div>
        <UFormField v-else :label="t('teams.security.passwordOptional')">
          <UInput v-model="depositForm.password" type="password" class="w-full" autocomplete="current-password" :disabled="transferringFunds" />
        </UFormField>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <UButton color="neutral" variant="subtle" :label="t('common.cancel')" :disabled="transferringFunds" @click="closeDepositDialog" />
          <UButton
            type="submit"
            form="team-deposit-form"
            color="primary"
            :loading="transferringFunds"
            :disabled="!canDeposit"
            :label="waitForSettlement ? t(transferringFunds ? 'teams.billing.depositFunds.checking' : 'teams.billing.depositFunds.waitSubmit') : t('teams.billing.depositSubmit')"
            data-testid="submit-deposit-btn"
          />
        </div>
      </template>
    </BaseDialog>

    <!-- Withdraw to Personal Wallet Dialog -->
    <BaseDialog
      content-class="team-dialog"
      :show="withdrawDialogOpen"
      :title="t('teams.billing.withdrawTitle')"
      :description="t('teams.billing.withdrawDescription')"
      width="narrow"
      @close="closeWithdrawDialog"
    >
      <form id="team-withdraw-form" class="space-y-4" @submit.prevent="handleWithdraw">
        <p v-if="team" class="break-words text-sm font-medium text-highlighted">{{ t('teams.workspace.targetTeam', { name: team.name, id: team.id }) }}</p>
        <TeamWalletCheck v-if="withdrawDialogOpen" v-model="walletPreview" :team-id="teamId" action="withdraw" :amount="Number(withdrawForm.amount)" />
        <UFormField :label="t('teams.billing.amountLabel')" required>
          <UInput
            v-model.number="withdrawForm.amount"
            type="number"
            min="0.00000001"
            step="any"
            required
            class="w-full"
            data-testid="withdraw-amount-input"
          >
            <template #leading>
              <span class="text-xs text-muted">$</span>
            </template>
          </UInput>
        </UFormField>
        <UFormField :label="t('teams.billing.noteLabel')" :hint="t('common.optional')">
          <UInput v-model.trim="withdrawForm.note" class="w-full" maxlength="500" />
        </UFormField>
        <div v-if="hasAnyVerificationFactor" class="rounded-xl border border-default bg-muted/25 p-3.5">
          <KeyFactorVerification
            ref="withdrawVerificationRef"
            :factors="verificationFactors"
            mode="create"
            hide-description
          />
        </div>
        <UFormField v-else :label="t('teams.security.passwordOptional')">
          <UInput v-model="withdrawForm.password" type="password" class="w-full" autocomplete="current-password" />
        </UFormField>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <UButton color="neutral" variant="subtle" :label="t('common.cancel')" @click="closeWithdrawDialog" />
          <UButton
            type="submit"
            form="team-withdraw-form"
            color="primary"
            :loading="transferringFunds"
            :disabled="!walletPreview?.withdrawable || Number(withdrawForm.amount) > walletPreview.withdrawable"
            :label="t('teams.billing.withdrawSubmit')"
            data-testid="submit-withdraw-btn"
          />
        </div>
      </template>
    </BaseDialog>

    <!-- Transfer Ownership Dialog -->
    <BaseDialog
      content-class="team-dialog"
      :show="transferDialogOpen"
      :title="t('teams.settings.transferTitle')"
      :description="t('teams.settings.transferDescription')"
      width="narrow"
      @close="transferDialogOpen = false"
    >
      <form id="team-transfer-form" class="space-y-4" @submit.prevent="handleTransferOwnership">
        <p v-if="team" class="break-words text-sm font-medium text-highlighted">{{ t('teams.workspace.targetTeam', { name: team.name, id: team.id }) }}</p>
        <TeamWalletCheck v-if="transferDialogOpen" v-model="walletPreview" :team-id="teamId" action="transfer" />
        <UFormField :label="t('teams.settings.targetOwnerLabel')" required>
          <Select
            v-model="transferForm.target_user_id"
            :options="transferCandidateOptions"
            searchable
          />
        </UFormField>
        <div v-if="hasAnyVerificationFactor" class="rounded-xl border border-default bg-muted/25 p-3.5">
          <KeyFactorVerification
            ref="transferVerificationRef"
            :factors="verificationFactors"
            mode="create"
            hide-description
          />
        </div>
        <UFormField v-else :label="t('teams.security.passwordOptional')">
          <UInput v-model="transferForm.password" type="password" class="w-full" autocomplete="current-password" />
        </UFormField>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <UButton color="neutral" variant="subtle" :label="t('common.cancel')" @click="transferDialogOpen = false" />
          <UButton
            type="submit"
            form="team-transfer-form"
            color="warning"
            :loading="transferringOwnership"
            :disabled="!transferForm.target_user_id || !walletPreview?.can_transfer"
            :label="t('teams.settings.transferAction')"
          />
        </div>
      </template>
    </BaseDialog>

    <!-- Dissolve Team Dialog -->
    <BaseDialog
      content-class="team-dialog"
      :show="dissolveDialogOpen"
      :title="t('teams.settings.dissolveTitle')"
      width="narrow"
      @close="dissolveDialogOpen = false"
    >
      <form id="team-dissolve-form" class="space-y-4" @submit.prevent="handleDissolveTeam">
        <p v-if="team" class="break-words text-sm font-medium text-highlighted">{{ t('teams.workspace.targetTeam', { name: team.name, id: team.id }) }}</p>
        <TeamWalletCheck v-if="dissolveDialogOpen" v-model="walletPreview" :team-id="teamId" action="dissolve" />
        <UAlert
          color="error"
          variant="subtle"
          icon="i-lucide-triangle-alert"
          :title="t('teams.settings.dissolveWarning')"
        />
        <div v-if="hasAnyVerificationFactor" class="rounded-xl border border-default bg-muted/25 p-3.5">
          <KeyFactorVerification
            ref="dissolveVerificationRef"
            :factors="verificationFactors"
            mode="create"
            hide-description
          />
        </div>
        <UFormField v-else :label="t('teams.security.passwordOptional')">
          <UInput v-model="dissolvePassword" type="password" class="w-full" autocomplete="current-password" />
        </UFormField>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <UButton color="neutral" variant="subtle" :label="t('common.cancel')" @click="dissolveDialogOpen = false" />
          <UButton
            type="submit"
            form="team-dissolve-form"
            color="error"
            :loading="dissolving"
            :disabled="!walletPreview?.can_dissolve"
            :label="t('teams.settings.dissolveAction')"
            data-testid="confirm-dissolve-team-btn"
          />
        </div>
      </template>
    </BaseDialog>

    <ConfirmDialog
      :show="Boolean(confirmResetMember)"
      :title="t('teams.members.resetQuota')"
      :message="confirmResetMember ? t('teams.members.resetConfirm', {
        name: confirmResetMember.username || '#' + confirmResetMember.user_id,
        used: formatTeamUsd(confirmResetMember.quota_used ?? 0, 4),
      }) : ''"
      danger
      @confirm="handleResetMemberQuota"
      @cancel="confirmResetMember = null"
    />

    <!-- Confirm Remove Member -->
    <ConfirmDialog
      :show="Boolean(confirmRemoveMember)"
      :title="t('teams.members.removeConfirmTitle')"
      :message="confirmRemoveMember ? t('teams.members.removeConfirmMessage', { name: confirmRemoveMember.username || `#${confirmRemoveMember.user_id}` }) : ''"
      :danger="true"
      @confirm="handleRemoveMember"
      @cancel="confirmRemoveMember = null"
    />

    <!-- Confirm Revoke Invite -->
    <ConfirmDialog
      :show="Boolean(confirmRevokeInvite)"
      :title="t('teams.invitations.revokeConfirmTitle')"
      :message="t('teams.invitations.revokeConfirmMessage')"
      :danger="true"
      @confirm="handleRevokeInvite"
      @cancel="confirmRevokeInvite = null"
    />

    <!-- Confirm Delete Team API Key -->
    <ConfirmDialog
      :show="Boolean(confirmDeleteKey)"
      :title="t('teams.keys.deleteConfirmTitle')"
      :message="confirmDeleteKey ? t('teams.keys.deleteConfirmMessage', { name: confirmDeleteKey.name }) : ''"
      :danger="true"
      @confirm="handleDeleteTeamKey"
      @cancel="confirmDeleteKey = null"
    />

    <ConfirmDialog
      :show="confirmPauseOpen"
      :title="t('teams.settings.pauseTitle')"
      :message="t('teams.settings.pauseMessage')"
      danger
      @confirm="confirmPauseOpen = false; handleSaveSettings()"
      @cancel="confirmPauseOpen = false"
    />
    <ConfirmDialog
      :show="confirmDiscardOpen"
      :title="t('teams.settings.discardTitle')"
      :message="t('teams.settings.discardMessage')"
      danger
      @confirm="finishDiscard(true)"
      @cancel="finishDiscard(false)"
    />

    <!-- Confirm Leave Team -->
    <ConfirmDialog
      :show="confirmLeaveOpen"
      :title="t('teams.settings.leaveTitle')"
      :message="t('teams.settings.leaveConfirmMessage')"
      :danger="true"
      @confirm="handleLeaveTeam"
      @cancel="confirmLeaveOpen = false"
    />

    <!-- One-time Secret Receipt Dialog -->
    <ApiKeySecretDialog
      v-if="Boolean(secretDialogKey)"
      :show="Boolean(secretDialogKey)"
      :api-key="secretDialogKey"
      :secret="secretDialogPlaintext"
      :hide-ccs-import="true"
      :can-seal="false"
      @close="secretDialogKey = null; secretDialogPlaintext = ''"
      @use="openUseDialogFromSecret"
    />

    <!-- Detached One-time Secret Receipt Dialog (from a previous team visit) -->
    <BaseDialog
      content-class="team-dialog"
      :show="Boolean(activeDetachedReceipt)"
      :title="t('teams.keys.detachedReceiptTitle')"
      :description="activeDetachedReceipt ? t('teams.keys.detachedReceiptDescription', { team: activeDetachedReceipt.teamName, id: activeDetachedReceipt.teamId }) : ''"
      width="normal"
      :close-on-click-outside="false"
      :close-on-escape="false"
      @close="activeDetachedReceipt && dismissDetachedReceipt(activeDetachedReceipt.id)"
    >
      <div v-if="activeDetachedReceipt" class="space-y-3" data-testid="detached-secret-receipt-dialog">
        <div class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-default bg-muted/30 px-3 py-2 text-xs">
          <div class="min-w-0">
            <span class="text-muted">{{ t('teams.keys.detachedReceiptTeamLabel') }}: </span>
            <span class="font-semibold text-highlighted" data-testid="detached-secret-receipt-team">
              {{ activeDetachedReceipt.teamName }} (#{{ activeDetachedReceipt.teamId }})
            </span>
          </div>
          <UBadge
            :color="activeDetachedReceipt.action === 'created' ? 'success' : 'warning'"
            variant="subtle"
            size="xs"
          >
            {{
              activeDetachedReceipt.action === 'created'
                ? t('teams.keys.detachedReceiptCreatedBadge')
                : t('teams.keys.detachedReceiptRotatedBadge')
            }}
          </UBadge>
        </div>

        <div class="flex min-w-0 items-center gap-2 text-sm">
          <UIcon name="i-lucide-key-round" class="size-4 shrink-0 text-dimmed" aria-hidden="true" />
          <span class="text-xs text-muted">{{ t('teams.keys.detachedReceiptKeyLabel') }}:</span>
          <span class="truncate font-medium text-highlighted" data-testid="detached-secret-receipt-key-name">
            {{ activeDetachedReceipt.keyName }}
          </span>
        </div>

        <div class="flex items-start gap-2 rounded-lg bg-muted p-3 ring ring-inset ring-default">
          <code
            class="min-w-0 flex-1 wrap-anywhere font-mono text-xs leading-5 text-highlighted"
            data-testid="detached-secret-receipt-value"
          >{{ activeDetachedReceipt.secret }}</code>
          <UButton
            color="neutral"
            variant="soft"
            size="xs"
            icon="i-lucide-copy"
            :label="t('common.copy')"
            class="shrink-0"
            data-testid="detached-secret-receipt-copy"
            @click="copyTeamKeyPlaintext(activeDetachedReceipt.secret)"
          />
        </div>
      </div>

      <template #footer>
        <div v-if="activeDetachedReceipt" class="flex flex-wrap items-center justify-between gap-2">
          <UButton
            color="neutral"
            variant="outline"
            size="sm"
            icon="i-lucide-arrow-up-right"
            :label="t('teams.keys.detachedReceiptOpenTeam')"
            data-testid="detached-secret-receipt-open-team"
            @click="openDetachedReceiptTeam(activeDetachedReceipt)"
          />
          <UButton
            color="primary"
            icon="i-lucide-check"
            :label="t('teams.keys.detachedReceiptDone')"
            data-testid="detached-secret-receipt-done"
            @click="dismissDetachedReceipt(activeDetachedReceipt.id)"
          />
        </div>
      </template>
    </BaseDialog>

    <!-- Detached One-time Invite Receipt Dialog (from a previous team visit) -->
    <BaseDialog
      content-class="team-dialog"
      :show="Boolean(activeDetachedInviteReceipt)"
      :title="t('teams.invitations.detachedReceiptTitle')"
      :description="activeDetachedInviteReceipt ? t('teams.invitations.detachedReceiptDescription', { team: activeDetachedInviteReceipt.teamName, id: activeDetachedInviteReceipt.teamId }) : ''"
      width="normal"
      :close-on-click-outside="false"
      :close-on-escape="false"
      @close="activeDetachedInviteReceipt && dismissDetachedInviteReceipt(activeDetachedInviteReceipt.id)"
    >
      <div v-if="activeDetachedInviteReceipt" class="space-y-3" data-testid="detached-invite-receipt-dialog">
        <div class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-default bg-muted/30 px-3 py-2 text-xs">
          <div class="min-w-0">
            <span class="text-muted">{{ t('teams.invitations.detachedReceiptTeamLabel') }}: </span>
            <span class="font-semibold text-highlighted" data-testid="detached-invite-receipt-team">
              {{ activeDetachedInviteReceipt.teamName }} (#{{ activeDetachedInviteReceipt.teamId }})
            </span>
          </div>
          <UBadge color="info" variant="subtle" size="xs">
            {{ t(`teams.roles.${activeDetachedInviteReceipt.role}`) }}
          </UBadge>
        </div>

        <div class="space-y-1.5">
          <p class="text-xs font-medium text-muted">{{ t('teams.invitations.shareLinkLabel') }}</p>
          <div class="flex items-start gap-2 rounded-lg bg-muted p-3 ring ring-inset ring-default">
            <code
              class="min-w-0 flex-1 wrap-anywhere font-mono text-xs leading-5 text-highlighted"
              data-testid="detached-invite-receipt-url"
            >{{ activeDetachedInviteReceipt.url }}</code>
            <UButton
              color="neutral"
              variant="soft"
              size="xs"
              icon="i-lucide-copy"
              :label="t('common.copy')"
              class="shrink-0"
              data-testid="detached-invite-receipt-copy-link"
              @click="copyInviteLink(activeDetachedInviteReceipt.url)"
            />
          </div>
        </div>

        <div class="space-y-1">
          <p class="text-xs font-medium text-muted">{{ t('teams.invitations.tokenLabel') }}</p>
          <div class="flex items-start gap-2 rounded-lg bg-muted/50 p-2.5 ring ring-inset ring-default">
            <code
              class="min-w-0 flex-1 wrap-anywhere font-mono text-xs leading-5 text-default"
              data-testid="detached-invite-receipt-token"
            >{{ activeDetachedInviteReceipt.token }}</code>
            <UButton
              color="neutral"
              variant="soft"
              size="xs"
              icon="i-lucide-copy"
              :label="t('common.copy')"
              class="shrink-0"
              data-testid="detached-invite-receipt-copy-token"
              @click="copyToClipboard(activeDetachedInviteReceipt.token, t('teams.invitations.tokenCopied'))"
            />
          </div>
        </div>
      </div>

      <template #footer>
        <div v-if="activeDetachedInviteReceipt" class="flex flex-wrap items-center justify-between gap-2">
          <UButton
            color="neutral"
            variant="outline"
            size="sm"
            icon="i-lucide-arrow-up-right"
            :label="t('teams.invitations.detachedReceiptOpenTeam')"
            data-testid="detached-invite-receipt-open-team"
            @click="openDetachedInviteReceiptTeam(activeDetachedInviteReceipt)"
          />
          <UButton
            color="primary"
            icon="i-lucide-check"
            :label="t('teams.invitations.detachedReceiptDone')"
            data-testid="detached-invite-receipt-done"
            @click="dismissDetachedInviteReceipt(activeDetachedInviteReceipt.id)"
          />
        </div>
      </template>
    </BaseDialog>

    <!-- Use Team Key Modal -->
    <UseKeyModal
      v-if="Boolean(useKeyModalState)"
      :show="Boolean(useKeyModalState)"
      :api-key="useKeyModalState?.secret ?? ''"
      :base-url="apiBaseUrl"
      :platform="useKeyModalState?.platform ?? null"
      :allow-messages-dispatch="useKeyModalState?.allowMessagesDispatch"
      :template-only="useKeyModalState?.templateOnly"
      :one-time="!useKeyModalState?.templateOnly"
      @close="useKeyModalState = null"

    />
  </AppLayout>
</template>

<script setup lang="ts">
import '@/styles/teams.css'
import UAlert from '@/components/teams/Alert.vue'
import TeamOverviewPanel from '@/components/teams/TeamOverviewPanel.vue'
import TeamRequestsPanel from '@/components/teams/TeamRequestsPanel.vue'
import TeamPolicyFields from '@/components/teams/TeamPolicyFields.vue'
import TeamWalletCheck from '@/components/teams/TeamWalletCheck.vue'
import TeamDepositCheck from '@/components/teams/TeamDepositCheck.vue'
import { saveAs } from 'file-saver'
import { ledgerCSV } from '@/utils/teamUsageCSV'
import TeamActivityPanel from '@/components/teams/TeamActivityPanel.vue'
import TeamLoadError from '@/components/teams/TeamLoadError.vue'
import TeamUsagePanel from '@/components/teams/TeamUsagePanel.vue'
import UAvatar from '@/components/teams/Avatar.vue'
import UBadge from '@/components/teams/Badge.vue'
import UButton from '@/components/teams/Button.vue'
import UFormField from '@/components/teams/FormField.vue'
import UIcon from '@/components/teams/Icon.vue'
import UInput from '@/components/teams/Input.vue'
import USwitch from '@/components/teams/Switch.vue'
import UTextarea from '@/components/teams/Textarea.vue'
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { onBeforeRouteLeave, onBeforeRouteUpdate, useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import UserPageHeader from '@/components/user/UserPageHeader.vue'
import ConsoleTabs from '@/components/common/ConsoleTabs.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import Select, { type SelectOption } from '@/components/common/Select.vue'
import DataTable from '@/components/common/DataTable.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import Pagination from '@/components/common/Pagination.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import GroupBadge from '@/components/common/GroupBadge.vue'
import KeyFactorVerification from '@/components/teams/KeyFactorVerification.vue'
import { defineAsyncComponent } from 'vue'
const ApiKeySecretDialog=defineAsyncComponent(()=>import('@/components/teams/ApiKeySecretDialog.vue'))
const UseKeyModal=defineAsyncComponent(()=>import('@/components/keys/UseKeyModal.vue'))
const idleTeamModalsPrewarm={start:()=>{},cancel:()=>{}}
import type { Column } from '@/components/common/types'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { useTeamsStore } from '@/stores/teams'
import { teamKeyVerificationAPI as keysAPI } from '@/api/teamKeyVerification'
import { userGroupsAPI } from '@/api/groups'
import { teamsAPI } from '@/api/teams'
import { useClipboard } from '@/composables/useClipboard'
import { mayShowTeamAction, canManageTeamKeys, canManageTeamMember, memberChanges, keyChanges, defaultTeamPolicy, validQuota, type TeamPolicyForm } from '@/utils/teamPolicy'
import { teamInvitationPath } from '@/utils/embedded-url'
import { useDelayedLoading } from '@/composables/useDelayedLoading'
import {
  getViewCache,
  getViewCacheGeneration,
  invalidateViewCache,
  isViewCacheGenerationCurrent,
  setViewCache,
} from '@/utils/viewCache'
import { needsKeyVerification } from '@/api/teamKeyVerification'
import type {
  ApiKey,
  Group,
  GroupPlatform,
  UpdateApiKeyRequest,
} from '@/types'
import type {
  TeamAttention,
  TeamRequestMetrics,
  TeamRequestKind,
  TeamAPIKey,
  TeamDetail,
  TeamDeliveryStatus,
  TeamDepositPreview,
  TeamInvitation,
  TeamMember,
  TeamStatus,
  TeamUsageSummary,
  TeamWalletLedgerEntry,
  TeamWalletPreview,
  UpdateTeamRequest,
} from '@/types/teams'
import {
  extractTeamErrorMessage,
  formatTeamDateTime,
  formatTeamUsd,
  teamInviteStatusColor,
  teamKeyStatusColor,
  teamLedgerActionColor,
  teamMemberStatusColor,
  teamRoleColor,
  teamStatusColor,
} from '@/utils/teamFormat'

import type { ApiKeyVerificationFactors,ApiKeyVerificationPayload } from '@/api/teamKeyVerification'

type WorkspaceTab = 'overview' | 'requests' | 'members' | 'keys' | 'usage' | 'billing' | 'activity' | 'settings'
type FactorRef = InstanceType<typeof KeyFactorVerification> | null

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const appStore = useAppStore()
const authStore = useAuthStore()
const teamsStore = useTeamsStore()
const { copyToClipboard } = useClipboard()

const teamId = computed(() => {
  const parsed = Number.parseInt(String(route.params.id ?? ''), 10)
  return Number.isFinite(parsed) && parsed > 0 ? parsed : 0
})

const currentUserId = computed(() => authStore.user?.id ?? 0)
const apiBaseUrl = computed(() => appStore.apiBaseUrl || appStore.cachedPublicSettings?.api_base_url || '')

const teamDetailCacheKey = (id: number) => `user:teams:detail:${id}`
const initialCachedTeam = teamId.value > 0 ? getViewCache<TeamDetail>(teamDetailCacheKey(teamId.value)) : undefined

const loading = ref(!initialCachedTeam)
const refreshing = ref(false)
const loadError = ref('')
const team = ref<TeamDetail | null>(initialCachedTeam ?? null)
const showSkeleton = useDelayedLoading(loading, {
  delayMs: 180,
  hasData: () => team.value !== null,
})

const isOwner = computed(() => team.value?.my_role === 'owner')
const isAdminOrOwner = computed(() => team.value?.my_role === 'owner' || team.value?.my_role === 'admin')
const canCreateTeamKey = computed(() => canManageTeamKeys(team.value))

const activeTab = ref<WorkspaceTab>('overview')
const activityPanel = ref<InstanceType<typeof TeamActivityPanel> | null>(null)
const requestsPanel = ref<InstanceType<typeof TeamRequestsPanel> | null>(null)
const metrics = ref<TeamRequestMetrics | null>(null)
const taskCount = computed(() => (metrics.value?.pending_review || 0) + (metrics.value?.ready_to_claim || 0))

function openRequest(kind: TeamRequestKind) {
  setActiveTab('requests')
  requestsPanel.value?.request(kind)
}

function onRequestChanged() {
  if (team.value) invalidateViewCache(teamDetailCacheKey(team.value.id))
  membersLoaded.value = false
  void loadTeamDetailOnly().catch(() => appStore.showError(t('teams.workspace.loadFailed')))
}

// The server can mark a key claimed before its one-time plaintext reaches us.
const claimPending = ref(false)

function preventClaimUnload(event: BeforeUnloadEvent) {
  event.preventDefault()
  event.returnValue = true
}

async function claimApprovedKey(id: number, verification: ApiKeyVerificationPayload) {
  if (claimPending.value) throw new Error(t('teams.access.claimInProgress'))
  const targetTeamId = teamId.value
  const targetTeamName = team.value?.name || t('teams.fallbackName', { id: targetTeamId })
  const visit = workspaceVisitSeq
  claimPending.value = true
  window.addEventListener('beforeunload', preventClaimUnload)
  try {
    const created = await teamsAPI.claimKey(targetTeamId, id, verification)
    if (!created.key) throw new Error(t('teams.access.noCredential'))
    if (isUnmounted) return
    if (visit !== workspaceVisitSeq || teamId.value !== targetTeamId) {
      preserveDetachedSecretReceipt({ teamId: targetTeamId, teamName: targetTeamName, keyId: created.id,
        keyName: created.name, secret: created.key, action: 'created' })
      return
    }
    secretDialogKey.value = created
    secretDialogPlaintext.value = created.key
  } finally {
    claimPending.value = false
    window.removeEventListener('beforeunload', preventClaimUnload)
  }
}

const tabNotices: Record<string, string> = {
  requests: NEW_FEATURE_NOTICES.teamRequests,
  activity: NEW_FEATURE_NOTICES.teamActivity,
  usage: NEW_FEATURE_NOTICES.teamReports,
}
const tabItems = computed(() => {
  const items: Array<{ key: WorkspaceTab; label: string }> = [
    { key: 'overview', label: t('teams.tabs.overview') },
    { key: 'members', label: t(isAdminOrOwner.value ? 'teams.tabs.members' : 'teams.members.title') },
    ...(team.value?.status === 'active'
      ? [{ key: 'keys' as const, label: t(isAdminOrOwner.value ? 'teams.tabs.keys' : 'teams.overview.myKeysTab') }]
      : []),
    { key: 'usage', label: t(isAdminOrOwner.value ? 'teams.tabs.usage' : 'teams.overview.personalUse') },
  ]
  if (team.value?.status === 'active') {
    items.push({ key: 'requests', label: t(isAdminOrOwner.value ? 'teams.access.tab' : 'teams.overview.myTab') + (taskCount.value ? ` (${taskCount.value})` : '') })
  }
  if (isAdminOrOwner.value) {
    if (mayShowTeamAction(team.value, 'view_ledger')) items.push({ key: 'billing', label: t('teams.tabs.billing') })
    if (mayShowTeamAction(team.value, 'view_activity')) items.push({ key: 'activity', label: t('teams.activity.title') })
  }
  items.push({ key: 'settings', label: t('teams.tabs.settings') })
  return items
})

function normalizeTab(raw: unknown): WorkspaceTab {
  const val = typeof raw === 'string' ? raw : ''
  const allowed = new Set(tabItems.value.map((item) => item.key))
  return allowed.has(val as WorkspaceTab) ? (val as WorkspaceTab) : 'overview'
}

function setActiveTab(next: string): void {
  const resolved = normalizeTab(next)
  if (resolved !== 'usage') {
    drillMember.value = null
    drillKey.value = null
  }
  activeTab.value = resolved
  if (route.query.tab !== resolved) {
    void router.replace({ query: { ...route.query, tab: resolved } })
  }
  void ensureTabLoaded(resolved)
}

const teamSwitcherOptions = computed<SelectOption[]>(() =>
  teamsStore.myTeams.map((item) => ({
    value: item.id,
    label: item.name,
    icon: 'i-lucide-users-round',
    iconClass: 'text-primary',
  })),
)

function handleTeamSwitch(nextId: unknown): void {
  if (claimPending.value || depositSubmitting.value) return
  const id = typeof nextId === 'number' ? nextId : Number.parseInt(String(nextId ?? ''), 10)
  if (!Number.isFinite(id) || id <= 0 || id === teamId.value) return
  teamsStore.setActiveTeamId(id)
  void router.push({ path: `/teams/${id}`, query: { tab: activeTab.value } })
}

// ==================== Verification & Groups ====================
const verificationFactors = ref<ApiKeyVerificationFactors | null>(null)
const availableGroups = ref<Group[]>([])

const requiresKeyVerification = computed(() => needsKeyVerification(verificationFactors.value))
const hasAnyVerificationFactor = computed(() => (verificationFactors.value?.available_methods?.length ?? 0) > 0)

const bindableGroups = computed(() =>
  availableGroups.value.filter((g) => g.status === 'active' && g.subscription_type !== 'subscription'),
)

const myGroups = computed(() => {
  const allowed = team.value?.my_allowed_group_ids
  return allowed?.length ? bindableGroups.value.filter(g => allowed.includes(g.id)) : bindableGroups.value
})
const keyHolderGroups = computed(() => {
  const id = editingKey.value?.user_id
  if (!id || id === currentUserId.value) return myGroups.value
  const allowed = members.value.find(m => m.user_id === id)?.allowed_group_ids
  return allowed?.length ? bindableGroups.value.filter(g => allowed.includes(g.id)) : bindableGroups.value
})
const teamBindableGroupOptions = computed<SelectOption[]>(() =>
  keyHolderGroups.value.map((g) => ({
    value: g.id,
    label: `${g.name} (${g.platform} · ${g.rate_multiplier}x)`,
  })),
)

const keyGroupFilterOptions = computed<SelectOption[]>(() => [
  { value: '', label: t('teams.keys.allGroups') },
  ...bindableGroups.value.map((g) => ({ value: g.id, label: g.name })),
])

let auxReqSeq = 0

async function loadAuxiliaryData(): Promise<void> {
  const seq = ++auxReqSeq
  const [factorsRes, groupsRes] = await Promise.allSettled([
    keysAPI.getVerificationFactors(),
    userGroupsAPI.getAvailable(),
  ])
  if (seq !== auxReqSeq) return
  if (factorsRes.status === 'fulfilled') {
    verificationFactors.value = factorsRes.value
  }
  if (groupsRes.status === 'fulfilled') {
    availableGroups.value = Array.isArray(groupsRes.value) ? groupsRes.value : []
  }
}

// ==================== Members & Invitations ====================
const members = ref<TeamMember[]>([])
const membersLoading = ref(false)
const membersLoaded = ref(false)
let membersReqSeq = 0
const memberSearch = ref('')
const memberRole = ref('')
const memberStatus = ref('')
const membersPage = ref(1)
const membersPageSize = ref(20)
const membersError = ref('')
const invitationsError = ref('')
const keysError = ref('')
const ledgerError = ref('')
const filteredMembers = computed(() => {
  const term = memberSearch.value.toLowerCase()
  return members.value.filter(m => {
    if (memberRole.value && memberRole.value !== m.role) return false
    if (memberStatus.value && memberStatus.value !== m.status) return false
    const email = isAdminOrOwner.value || m.user_id === currentUserId.value ? m.email : ''
    return !term || `${m.username || ''} ${email || ''} #${m.user_id}`.toLowerCase().includes(term)
  })
})
const visibleMembers = computed(() => {
  const offset = (membersPage.value - 1) * membersPageSize.value
  return filteredMembers.value.slice(offset, offset + membersPageSize.value)
})
function resetMemberFilters() {
  memberSearch.value = ''
  memberRole.value = ''
  memberStatus.value = ''
  membersPage.value = 1
}
watch([memberSearch, memberRole, memberStatus], () => { membersPage.value = 1 })
watch(() => filteredMembers.value.length, n => {
  membersPage.value = Math.min(membersPage.value, Math.max(1, Math.ceil(n / membersPageSize.value)))
})

const invitations = ref<TeamInvitation[]>([])
const invitationsLoading = ref(false)
const invitationsTotal = ref(0)
const invitationsPage = ref(1)
const invitationsPageSize = ref(10)
let invitationsReqSeq = 0

const memberColumns = computed<Column[]>(() => [
  { key: 'member', label: t('teams.members.columns.member') },
  { key: 'role', label: t('teams.members.columns.role') },
  ...(isAdminOrOwner.value ? [{ key: 'quota', label: t('teams.members.columns.quota') }] : []),
  { key: 'status', label: t('common.status') },
  { key: 'joined_at', label: t('teams.members.columns.joinedAt') },
  ...(isAdminOrOwner.value && team.value?.status === 'active'
    ? [{ key: 'actions', label: t('common.actions'), class: 'text-right' }] : []),
])

const invitationColumns = computed<Column[]>(() => [
  { key: 'invite_type', label: t('teams.invitations.columns.type') },
  { key: 'target', label: t('teams.invitations.columns.target') },
  { key: 'role', label: t('teams.invitations.columns.role') },
  { key: 'uses', label: t('teams.invitations.columns.uses') },
  { key: 'status', label: t('common.status') },
  { key: 'expires_at', label: t('teams.invitations.columns.expiresAt') },
  { key: 'actions', label: t('common.actions'), class: 'text-right' },
])

function canManageMember(row: TeamMember): boolean {
  return canManageTeamMember(team.value, currentUserId.value, row)
}

function quotaPercent(used: number, limit: number): number {
  if (!limit || limit <= 0) return 0
  return Math.round((used / limit) * 100)
}

async function loadMembers(): Promise<void> {
  const targetTeamId = teamId.value
  if (!targetTeamId) return
  const seq = ++membersReqSeq
  membersLoading.value = true
  membersError.value = ''
  try {
    const items = await teamsAPI.listMembers(targetTeamId)
    if (seq !== membersReqSeq || teamId.value !== targetTeamId) return
    members.value = items
    membersLoaded.value = true
  } catch (err) {
    if (seq !== membersReqSeq || teamId.value !== targetTeamId) return
    members.value = []
    membersLoaded.value = false
    membersError.value = extractTeamErrorMessage(err, t('teams.members.loadFailed'))
  } finally {
    if (seq === membersReqSeq) {
      membersLoading.value = false
    }
  }
}

async function loadTeamInvitations(): Promise<void> {
  const targetTeamId = teamId.value
  if (!targetTeamId || !isAdminOrOwner.value) return
  const seq = ++invitationsReqSeq
  invitationsLoading.value = true
  invitationsError.value = ''
  try {
    const res = await teamsAPI.listTeamInvitations(targetTeamId, {
      page: invitationsPage.value,
      page_size: invitationsPageSize.value,
    })
    if (seq !== invitationsReqSeq || teamId.value !== targetTeamId) return
    invitations.value = Array.isArray(res?.items) ? res.items : []
    invitationsTotal.value = Number(res?.total ?? 0)
  } catch (err) {
    if (seq !== invitationsReqSeq || teamId.value !== targetTeamId) return
    invitations.value = []
    invitationsTotal.value = 0
    invitationsError.value = extractTeamErrorMessage(err, t('teams.invitations.loadFailed'))
  } finally {
    if (seq === invitationsReqSeq) {
      invitationsLoading.value = false
    }
  }
}

const editingMember = ref<TeamMember | null>(null)
const savingMember = ref(false)
const memberEditForm = reactive<TeamPolicyForm & { role: 'admin' | 'member'; status: 'active' | 'suspended'; quota_limit: string | number }>({
  role: 'member',
  status: 'active',
  ...defaultTeamPolicy(),
})

const inviteRoleOptions = computed<SelectOption[]>(() => [
  { value: 'member', label: t('teams.roles.member'), icon: 'i-lucide-user' },
  { value: 'admin', label: t('teams.roles.admin'), icon: 'i-lucide-shield' },
])

const memberStatusOptions = computed<SelectOption[]>(() => [
  { value: 'active', label: t('teams.memberStatus.active'), icon: 'i-lucide-circle-check', iconClass: 'text-emerald-500' },
  { value: 'suspended', label: t('teams.memberStatus.suspended'), icon: 'i-lucide-circle-pause', iconClass: 'text-amber-500' },
])

function openEditMemberDialog(row: TeamMember): void {
  editingMember.value = row
  memberEditForm.role = row.role === 'admin' ? 'admin' : 'member'
  memberEditForm.status = row.status === 'suspended' ? 'suspended' : 'active'
  memberEditForm.quota_limit = String(row.quota_limit ?? 0)
  memberEditForm.quota_period = row.quota_period || 'lifetime'
  memberEditForm.allowed_group_ids = [...(row.allowed_group_ids || [])]
}

async function handleSaveMember(): Promise<void> {
  const target = editingMember.value
  if (!target || savingMember.value || !canManageMember(target)) return
  const patch = memberChanges(target, memberEditForm, isOwner.value)
  if (!patch) {
    appStore.showError(t('teams.members.invalidQuota'))
    return
  }
  if (!Object.keys(patch).length) {
    editingMember.value = null
    return
  }
  const visit = workspaceVisitSeq
  savingMember.value = true
  try {
    await teamsAPI.updateMember(teamId.value, target.user_id, patch)
    if (visit !== workspaceVisitSeq) return
    appStore.showSuccess(t('teams.members.updated'))
    editingMember.value = null
    await Promise.all([loadMembers(), loadTeamDetailOnly()])
  } catch (err) {
    if (visit === workspaceVisitSeq) appStore.showError(extractTeamErrorMessage(err, t('teams.members.updateFailed')))
  } finally {
    if (visit === workspaceVisitSeq) savingMember.value = false
  }
}

const confirmResetMember = ref<TeamMember | null>(null)
async function handleResetMemberQuota(): Promise<void> {
  const row = confirmResetMember.value
  if (!row || !canManageMember(row)) return
  confirmResetMember.value = null
  const visit = workspaceVisitSeq
  try {
    await teamsAPI.resetMemberQuota(teamId.value, row.user_id)
    if (visit !== workspaceVisitSeq) return
    appStore.showSuccess(t('teams.members.quotaReset'))
    await loadMembers()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err, t('teams.members.resetQuotaFailed')))
  }
}

const confirmRemoveMember = ref<TeamMember | null>(null)
async function handleRemoveMember(): Promise<void> {
  if (!confirmRemoveMember.value) return
  const target = confirmRemoveMember.value
  const targetTeamId = teamId.value
  const visit = workspaceVisitSeq
  try {
    await teamsAPI.removeMember(targetTeamId, target.user_id)
    appStore.showSuccess(t('teams.members.removed'))
    if (!isUnmounted && visit === workspaceVisitSeq && teamId.value === targetTeamId) {
      confirmRemoveMember.value = null
      await Promise.all([loadTeamDetailOnly(targetTeamId, visit), loadMembers()])
    }
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err, t('teams.members.removeFailed')))
  }
}

interface DetachedInviteReceipt {
  id: string
  teamId: number
  teamName: string
  token: string
  url: string
  inviteType: 'direct' | 'link'
  role: 'admin' | 'member'
}

const inviteDialogOpen = ref(false)
const creatingInvite = ref(false)
const createdInviteToken = ref('')
const detachedInviteReceipts = ref<DetachedInviteReceipt[]>([])
const activeDetachedInviteReceipt = computed(() => detachedInviteReceipts.value[0] ?? null)
let inviteCreateReqSeq = 0
const createdDelivery = ref<TeamDeliveryStatus>('not_requested')
const inviteForm = reactive<TeamPolicyForm & {
  send_email: boolean
  invite_type: 'direct' | 'link'
  invitee_email: string
  role: 'admin' | 'member'
  max_uses: string | number
  expires_in_hours: string | number
}>({
  ...defaultTeamPolicy(),
  send_email: false,
  invite_type: 'direct',
  invitee_email: '',
  role: 'member',
  max_uses: '5',
  expires_in_hours: '168',
})

const inviteTypeOptions = computed<SelectOption[]>(() => [
  { value: 'direct', label: t('teams.inviteTypes.direct'), icon: 'i-lucide-mail' },
  { value: 'link', label: t('teams.inviteTypes.link'), icon: 'i-lucide-link' },
])

function buildInviteUrl(token: string): string {
  if (!token) return ''
  const origin = typeof window !== 'undefined' ? window.location.origin : ''
  return origin + teamInvitationPath(token)
}

const createdInviteUrl = computed(() => buildInviteUrl(createdInviteToken.value))

function preserveDetachedInviteReceipt(receipt: Omit<DetachedInviteReceipt, 'id'>): void {
  detachedInviteReceipts.value.push({
    ...receipt,
    id: `${receipt.teamId}-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
  })
}

function dismissDetachedInviteReceipt(id: string): void {
  detachedInviteReceipts.value = detachedInviteReceipts.value.filter((item) => item.id !== id)
}

function openDetachedInviteReceiptTeam(receipt: DetachedInviteReceipt): void {
  teamsStore.setActiveTeamId(receipt.teamId)
  void router.push({ path: `/teams/${receipt.teamId}`, query: { tab: 'members' } })
}

function openCreateInviteDialog(): void {
  createdInviteToken.value = ''
  Object.assign(inviteForm, defaultTeamPolicy(), { send_email: false })
  createdDelivery.value = 'not_requested'
  inviteForm.invite_type = 'direct'
  inviteForm.invitee_email = ''
  inviteForm.role = 'member'
  inviteForm.max_uses = '5'
  inviteForm.expires_in_hours = '168'
  inviteDialogOpen.value = true
}

function closeInviteDialog(): void {
  if (creatingInvite.value) return
  inviteDialogOpen.value = false
  createdInviteToken.value = ''
}

async function handleCreateInvitation(): Promise<void> {
  if (creatingInvite.value) return
  const targetTeamId = teamId.value
  if (!targetTeamId) return
  const targetTeamName = team.value?.name || t('teams.fallbackName', { id: targetTeamId })
  const visit = workspaceVisitSeq
  const inviteSeq = ++inviteCreateReqSeq
  if (!validQuota(inviteForm.quota_limit)) {
    appStore.showError(t('teams.members.invalidQuota'))
    return
  }
  const inviteTypeSnapshot = inviteForm.invite_type
  const inviteRoleSnapshot = isOwner.value && inviteTypeSnapshot === 'direct' ? inviteForm.role : 'member'
  creatingInvite.value = true
  try {
    const expires = Number.parseInt(String(inviteForm.expires_in_hours ?? '').trim(), 10)
    const maxUses = Number.parseInt(String(inviteForm.max_uses ?? '').trim(), 10)
    const created = await teamsAPI.createInvitation(targetTeamId, {
      invite_type: inviteTypeSnapshot,
      send_email: inviteTypeSnapshot === 'direct' && inviteForm.send_email,
      quota_limit: Number(inviteForm.quota_limit),
      quota_period: inviteForm.quota_period,
      allowed_group_ids: [...inviteForm.allowed_group_ids],
      invitee_email: inviteTypeSnapshot === 'direct' ? inviteForm.invitee_email.trim() : undefined,
      role: inviteRoleSnapshot,
      max_uses: inviteTypeSnapshot === 'link' && Number.isFinite(maxUses) && maxUses > 0 ? maxUses : undefined,
      expires_in_hours: Number.isFinite(expires) && expires > 0 ? expires : undefined,
    })
    if (created.token && !isUnmounted) {
      if (visit === workspaceVisitSeq && teamId.value === targetTeamId) {
        createdInviteToken.value = created.token
        createdDelivery.value = created.invitation?.delivery_status || 'not_requested'
      } else {
        preserveDetachedInviteReceipt({
          teamId: targetTeamId,
          teamName: targetTeamName,
          token: created.token,
          url: buildInviteUrl(created.token),
          inviteType: inviteTypeSnapshot,
          role: inviteRoleSnapshot,
        })
      }
    }
    appStore.showSuccess(t('teams.invitations.createdSuccess'))
    if (!isUnmounted && visit === workspaceVisitSeq && teamId.value === targetTeamId) {
      await loadTeamInvitations()
    }
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err, t('teams.invitations.createFailed')))
  } finally {
    if (inviteSeq === inviteCreateReqSeq) {
      creatingInvite.value = false
    }
  }
}

async function copyInviteLink(url: string): Promise<void> {
  await copyToClipboard(url, t('teams.invitations.linkCopied'))
}

const confirmRevokeInvite = ref<TeamInvitation | null>(null)
async function handleRevokeInvite(): Promise<void> {
  if (!confirmRevokeInvite.value) return
  try {
    await teamsAPI.revokeInvitation(teamId.value, confirmRevokeInvite.value.id)
    appStore.showSuccess(t('teams.invitations.revoked'))
    confirmRevokeInvite.value = null
    await loadTeamInvitations()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err, t('teams.invitations.revokeFailed')))
  }
}

// ==================== Team API Keys ====================
const teamKeys = ref<TeamAPIKey[]>([])
const keysLoading = ref(false)
const keysTotal = ref(0)
const keysPage = ref(1)
const keysPageSize = ref(20)
const keysFilterSearch = ref('')
const keysFilterStatus = ref('')
const keysFilterGroupId = ref<number | string>('')

let keysReqSeq = 0

const keyStatusOptions = computed<SelectOption[]>(() => [
  { value: '', label: t('teams.keys.allStatus'), icon: 'i-lucide-layers' },
  { value: 'active', label: t('common.active'), icon: 'i-lucide-circle-check', iconClass: 'text-emerald-500' },
  { value: 'inactive', label: t('common.inactive'), icon: 'i-lucide-circle-slash' },
  { value: 'quota_exhausted', label: t('keys.status.quota_exhausted') },
  { value: 'expired', label: t('keys.status.expired') },
])

function keyStatusLabel(status: string) {
  return keyStatusOptions.value.find(item => item.value === status)?.label || status
}

const keyEditStatusOptions = computed<SelectOption[]>(() => {
  const options: SelectOption[] = [
    { value: 'active', label: t('common.active'), icon: 'i-lucide-circle-check', iconClass: 'text-emerald-500' },
    { value: 'inactive', label: t('common.inactive'), icon: 'i-lucide-circle-slash' },
  ]
  const currentStatus = editingKey.value?.status
  if (currentStatus && currentStatus !== 'active' && currentStatus !== 'inactive') {
    options.unshift({
      value: currentStatus,
      label: t(`keys.status.${currentStatus}`),
      disabled: true,
    })
  }
  return options
})

const keyColumns = computed<Column[]>(() => [
  { key: 'name', label: t('common.name') },
  { key: 'key', label: t('teams.keys.columns.key') },
  { key: 'group', label: t('teams.keys.columns.group') },
  { key: 'creator', label: t('teams.keys.columns.creator') },
  { key: 'quota', label: t('teams.keys.columns.quota') },
  { key: 'status', label: t('common.status') },
  { key: 'actions', label: t('common.actions'), class: 'text-right' },
])

async function loadTeamKeys(): Promise<void> {
  const targetTeamId = teamId.value
  if (!targetTeamId) return
  const seq = ++keysReqSeq
  keysLoading.value = true
  keysError.value = ''
  try {
    const res = await teamsAPI.listTeamAPIKeys(targetTeamId, {
      page: keysPage.value,
      page_size: keysPageSize.value,
      search: keysFilterSearch.value || undefined,
      status: keysFilterStatus.value || undefined,
      group_id: keysFilterGroupId.value || undefined,
    })
    if (seq !== keysReqSeq || teamId.value !== targetTeamId) return
    teamKeys.value = Array.isArray(res?.items) ? res.items : []
    keysTotal.value = Number(res?.total ?? 0)
  } catch (err) {
    if (seq !== keysReqSeq || teamId.value !== targetTeamId) return
    teamKeys.value = []
    keysTotal.value = 0
    keysError.value = extractTeamErrorMessage(err, t('teams.keys.loadFailed'))
  } finally {
    if (seq === keysReqSeq) {
      keysLoading.value = false
    }
  }
}

const hasKeyFilters = computed(() => !!(keysFilterSearch.value || keysFilterStatus.value || keysFilterGroupId.value))
function clearKeyFilters() {
  keysFilterSearch.value = ''
  keysFilterStatus.value = ''
  keysFilterGroupId.value = ''
  handleKeysSearch()
}

function handleKeysSearch(): void {
  keysPage.value = 1
  void loadTeamKeys()
}

const confirmClearIPs = ref(false)
const keyModalOpen = ref(false)
const editingKey = ref<TeamAPIKey | null>(null)
const savingKey = ref(false)
const createKeyVerificationRef = ref<FactorRef>(null)
const keyForm = reactive<{
  name: string
  group_id: number | null
  quota: string | number
  concurrency_limit: string | number
  rate_limit_5h: string | number
  rate_limit_1d: string | number
  rate_limit_7d: string | number
  expires_in_days: string | number
  status: ApiKey['status']
  ip_whitelist: string
}>({
  name: '',
  group_id: null as number | null,
  quota: '0',
  concurrency_limit: '0',
  rate_limit_5h: '0',
  rate_limit_1d: '0',
  rate_limit_7d: '0',
  expires_in_days: '',
  status: 'active',
  ip_whitelist: '',
})

function openCreateKeyModal(): void {
  if (!canCreateTeamKey.value) return
  editingKey.value = null
  keyForm.name = ''
  keyForm.group_id = myGroups.value[0]?.id ?? null
  keyForm.quota = '0'
  keyForm.concurrency_limit = '0'
  keyForm.rate_limit_5h = '0'
  keyForm.rate_limit_1d = '0'
  keyForm.rate_limit_7d = '0'
  keyForm.expires_in_days = ''
  keyForm.status = 'active'
  keyForm.ip_whitelist = ''
  keyModalOpen.value = true
}

function openEditKeyModal(row: TeamAPIKey): void {
  if (!canCreateTeamKey.value) return
  confirmClearIPs.value = false
  editingKey.value = row
  keyForm.name = row.name
  keyForm.group_id = row.group_id
  keyForm.quota = String(row.quota ?? 0)
  keyForm.concurrency_limit = String(row.concurrency_limit ?? 0)
  keyForm.rate_limit_5h = String(row.rate_limit_5h ?? 0)
  keyForm.rate_limit_1d = String(row.rate_limit_1d ?? 0)
  keyForm.rate_limit_7d = String(row.rate_limit_7d ?? 0)
  keyForm.expires_in_days = ''
  keyForm.status = row.status
  keyForm.ip_whitelist = (row.ip_whitelist ?? []).join('\n')
  keyModalOpen.value = true
}

function closeKeyModal(): void {
  if (savingKey.value) return
  keyModalOpen.value = false
  editingKey.value = null
}

function parseIpList(raw: string): string[] {
  return raw
    .split(/[\n,]+/)
    .map((item) => item.trim())
    .filter(Boolean)
}

function parseNonNegNum(raw: string | number): number {
  const num = Number.parseFloat(String(raw ?? '').trim())
  return Number.isFinite(num) && num >= 0 ? num : 0
}

interface DetachedSecretReceipt {
  id: string
  teamId: number
  teamName: string
  keyId: number
  keyName: string
  secret: string
  action: 'created' | 'rotated'
}

const secretDialogKey = ref<TeamAPIKey | null>(null)
const secretDialogPlaintext = ref('')
const detachedSecretReceipts = ref<DetachedSecretReceipt[]>([])
const activeDetachedReceipt = computed(() => detachedSecretReceipts.value[0] ?? null)

function preserveDetachedSecretReceipt(receipt: Omit<DetachedSecretReceipt, 'id'>): void {
  detachedSecretReceipts.value.push({
    ...receipt,
    id: `${receipt.teamId}-${receipt.keyId}-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
  })
}

function dismissDetachedReceipt(id: string): void {
  detachedSecretReceipts.value = detachedSecretReceipts.value.filter((item) => item.id !== id)
}

function openDetachedReceiptTeam(receipt: DetachedSecretReceipt): void {
  teamsStore.setActiveTeamId(receipt.teamId)
  void router.push({ path: `/teams/${receipt.teamId}`, query: { tab: 'keys' } })
}

async function handleSaveTeamKey(): Promise<void> {
  if (savingKey.value) return
  const targetTeamId = teamId.value
  if (!targetTeamId) return
  const name = keyForm.name.trim()
  if (!name) return

  let verification: ApiKeyVerificationPayload | undefined
  if (!editingKey.value && requiresKeyVerification.value) {
    const built = createKeyVerificationRef.value?.buildVerification()
    if (!built) return
    verification = built
  }

  const targetTeamName = team.value?.name || t('teams.fallbackName', { id: targetTeamId })
  const visit = workspaceVisitSeq
  const saveSeq = ++keySaveReqSeq
  const targetEditKey = editingKey.value

  savingKey.value = true
  try {
    const ipWhitelist = parseIpList(keyForm.ip_whitelist)
    if (targetEditKey) {
      const payload: UpdateApiKeyRequest & {verification?:ApiKeyVerificationPayload} = {
        name,
        group_id: keyForm.group_id,
        quota: parseNonNegNum(keyForm.quota),
        concurrency_limit: Math.floor(parseNonNegNum(keyForm.concurrency_limit)),
        rate_limit_5h: parseNonNegNum(keyForm.rate_limit_5h),
        rate_limit_1d: parseNonNegNum(keyForm.rate_limit_1d),
        rate_limit_7d: parseNonNegNum(keyForm.rate_limit_7d),
        ip_whitelist: ipWhitelist,
      }
      if (
        keyForm.status !== targetEditKey.status &&
        (keyForm.status === 'active' || keyForm.status === 'inactive')
      ) {
        payload.status = keyForm.status
      }
      const changes = keyChanges(targetEditKey, payload)
      if (changes.ip_whitelist?.length === 0 && !confirmClearIPs.value) return
      if (!Object.keys(changes).length) {
        keyModalOpen.value = false
        return
      }
      await teamsAPI.updateTeamAPIKey(targetTeamId, targetEditKey.id, changes)
      appStore.showSuccess(t('teams.keys.updated'))
    } else {
      const expiresDays = Number.parseInt(String(keyForm.expires_in_days ?? '').trim(), 10)
      const created = await teamsAPI.createTeamAPIKey(targetTeamId, {
        name,
        group_id: keyForm.group_id,
        quota: parseNonNegNum(keyForm.quota),
        concurrency_limit: Math.floor(parseNonNegNum(keyForm.concurrency_limit)),
        rate_limit_5h: parseNonNegNum(keyForm.rate_limit_5h),
        rate_limit_1d: parseNonNegNum(keyForm.rate_limit_1d),
        rate_limit_7d: parseNonNegNum(keyForm.rate_limit_7d),
        expires_in_days: Number.isFinite(expiresDays) && expiresDays > 0 ? expiresDays : undefined,
        ip_whitelist: ipWhitelist.length > 0 ? ipWhitelist : undefined,
        verification,
      })
      if (created.key && !isUnmounted) {
        if (visit === workspaceVisitSeq && teamId.value === targetTeamId) {

          secretDialogKey.value = created
          secretDialogPlaintext.value = created.key
        } else {
          preserveDetachedSecretReceipt({
            teamId: targetTeamId,
            teamName: targetTeamName,
            keyId: created.id,
            keyName: created.name || name,
            secret: created.key,
            action: 'created',
          })
        }
      }
      appStore.showSuccess(t('teams.keys.created'))
    }
    if (!isUnmounted && visit === workspaceVisitSeq && teamId.value === targetTeamId) {
      keyModalOpen.value = false
      editingKey.value = null
      await loadTeamKeys()
    }
  } catch (err) {
    createKeyVerificationRef.value?.reset()
    appStore.showError(extractTeamErrorMessage(err, t('teams.keys.saveFailed')))
  } finally {
    if (saveSeq === keySaveReqSeq) {
      savingKey.value = false
    }
  }
}

const regenerateTargetKey = ref<TeamAPIKey | null>(null)
const regeneratingKey = ref(false)
const rotateKeyVerificationRef = ref<FactorRef>(null)

function openRegenerateKeyDialog(row: TeamAPIKey): void {
  regenerateTargetKey.value = row
}

async function handleConfirmRegenerateKey(): Promise<void> {
  const targetKey = regenerateTargetKey.value
  const targetTeamId = teamId.value
  if (!targetKey || !targetTeamId || regeneratingKey.value) return
  let verification: ApiKeyVerificationPayload | undefined
  if (requiresKeyVerification.value) {
    const built = rotateKeyVerificationRef.value?.buildVerification()
    if (!built) return
    verification = built
  }
  const targetTeamName = team.value?.name || t('teams.fallbackName', { id: targetTeamId })
  const visit = workspaceVisitSeq
  const rotateSeq = ++keyRotateReqSeq
  regeneratingKey.value = true
  try {
    const rotated = await teamsAPI.updateTeamAPIKey(targetTeamId, targetKey.id, {
      regenerate_key: true,
      verification,
    })
    if (rotated.key && !isUnmounted) {
      if (visit === workspaceVisitSeq && teamId.value === targetTeamId) {

        secretDialogKey.value = rotated
        secretDialogPlaintext.value = rotated.key
      } else {
        preserveDetachedSecretReceipt({
          teamId: targetTeamId,
          teamName: targetTeamName,
          keyId: rotated.id,
          keyName: rotated.name || targetKey.name,
          secret: rotated.key,
          action: 'rotated',
        })
      }
    }
    appStore.showSuccess(t('teams.keys.regenerated'))
    if (!isUnmounted && visit === workspaceVisitSeq && teamId.value === targetTeamId) {
      regenerateTargetKey.value = null
      await loadTeamKeys()
    }
  } catch (err) {
    rotateKeyVerificationRef.value?.reset()
    appStore.showError(extractTeamErrorMessage(err, t('teams.keys.regenerateFailed')))
  } finally {
    if (rotateSeq === keyRotateReqSeq) {
      regeneratingKey.value = false
    }
  }
}

const confirmDeleteKey = ref<TeamAPIKey | null>(null)
async function handleDeleteTeamKey(): Promise<void> {
  if (!confirmDeleteKey.value) return
  try {
    await teamsAPI.deleteTeamAPIKey(teamId.value, confirmDeleteKey.value.id)
    appStore.showSuccess(t('teams.keys.deleted'))
    confirmDeleteKey.value = null
    await loadTeamKeys()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err, t('teams.keys.deleteFailed')))
  }
}

async function copyTeamKeyPlaintext(secret: string): Promise<void> {
  await copyToClipboard(secret, t('common.copiedToClipboard'))
}

const useKeyModalState = ref<{
  secret: string
  platform: GroupPlatform | null
  allowMessagesDispatch?: boolean
  templateOnly: boolean
} | null>(null)

function openUseTeamKey(row: TeamAPIKey, secret?: string): void {
  const group = row.group || availableGroups.value.find(item => item.id === row.group_id)
  useKeyModalState.value = {
    secret: secret || 'YOUR_TEAM_API_KEY',
    platform: group?.platform ?? null,
    allowMessagesDispatch: group?.allow_messages_dispatch,
    templateOnly: !secret,
  }
}

function openUseDialogFromSecret(): void {
  if (!secretDialogKey.value) return
  openUseTeamKey(secretDialogKey.value, secretDialogPlaintext.value)
  secretDialogKey.value = null
  secretDialogPlaintext.value = ''
}

// Overview always uses settlement totals, not filters from the usage and keys tabs.
const usageSummary = ref<TeamUsageSummary | null>(null)
const overviewKeyCount = ref<number | null>(null)
const usageSummaryLoading = ref(false)
const overviewError = ref('')
const usagePanel = ref<InstanceType<typeof TeamUsagePanel> | null>(null)
const drillMember = ref<number | null>(null)
const drillKey = ref<number | null>(null)
let usageSummaryReqSeq = 0

const attention = ref<TeamAttention | null>(null)

function showUsage(member: number | null, key: number | null = null) {
  drillMember.value = member
  drillKey.value = key
  setActiveTab('usage')
}

async function loadOverview(): Promise<void> {
  const id = teamId.value
  const seq = ++usageSummaryReqSeq
  usageSummaryLoading.value = true
  overviewError.value = ''
  const [usage, keys, stats] = await Promise.allSettled([
    teamsAPI.getTeamUsageSummary(id),
    team.value?.status === 'active' ? teamsAPI.listTeamAPIKeys(id, { page: 1, page_size: 1 }) : Promise.resolve(null),
    isAdminOrOwner.value ? teamsAPI.attention(id) : Promise.resolve(null),
  ])
  if (seq !== usageSummaryReqSeq || teamId.value !== id) return
  usageSummaryLoading.value = false
  overviewKeyCount.value = keys.status === 'fulfilled' ? keys.value?.total ?? null : null
  attention.value = stats.status === 'fulfilled' ? stats.value : null
  usageSummary.value = usage.status === 'fulfilled' ? usage.value : null
  if (usage.status === 'rejected') {
    overviewError.value = extractTeamErrorMessage(usage.reason, t('teams.usage.loadFailed'))
  }
}

// ==================== Billing & Ledger ====================
const ledgerItems = ref<TeamWalletLedgerEntry[]>([])
const ledgerLoading = ref(false)
const ledgerTotal = ref(0)
const ledgerPage = ref(1)
const ledgerPageSize = ref(20)
let ledgerReqSeq = 0

const ledgerColumns = computed<Column[]>(() => [
  { key: 'created_at', label: t('teams.billing.columns.time') },
  { key: 'action', label: t('teams.billing.columns.action') },
  { key: 'actor', label: t('teams.billing.columns.actor') },
  { key: 'amount', label: t('teams.billing.columns.amount'), class: 'text-right' },
  { key: 'team_balance_after', label: t('teams.billing.columns.balanceAfter'), class: 'text-right' },
  { key: 'note', label: t('teams.billing.columns.note') },
])

const ledgerExporting = ref(false)
async function exportLedger() {
  if (ledgerExporting.value || !isAdminOrOwner.value || !ledgerTotal.value) return
  const team = teamId.value
  const visit = workspaceVisitSeq
  ledgerExporting.value = true
  try {
    const csv = await teamsAPI.exportWalletLedger(team)
    if (!(csv instanceof Blob) || !csv.type.startsWith('text/csv')) throw new Error()
    if (!isUnmounted && visit === workspaceVisitSeq && team === teamId.value && isAdminOrOwner.value) {
      saveAs(csv, `team-${team}-wallet.csv`)
    }
  } catch {
    if (!isUnmounted && visit === workspaceVisitSeq) appStore.showError(t('teams.billing.exportFailed'))
  } finally {
    if (visit === workspaceVisitSeq) ledgerExporting.value = false
  }
}
function exportLedgerPage() {
  if (!isAdminOrOwner.value || !ledgerItems.value.length) return
  saveAs(new Blob([ledgerCSV(ledgerItems.value)], { type: 'text/csv;charset=utf-8' }),
    `team-${teamId.value}-wallet-p${ledgerPage.value}.csv`)
}

async function loadWalletLedger(): Promise<void> {
  const targetTeamId = teamId.value
  if (!targetTeamId || !isAdminOrOwner.value) return
  const seq = ++ledgerReqSeq
  ledgerLoading.value = true
  ledgerError.value = ''
  try {
    const res = await teamsAPI.listWalletLedger(targetTeamId, {
      page: ledgerPage.value,
      page_size: ledgerPageSize.value,
    })
    if (seq !== ledgerReqSeq || teamId.value !== targetTeamId) return
    ledgerItems.value = Array.isArray(res?.items) ? res.items : []
    ledgerTotal.value = Number(res?.total ?? 0)
  } catch (err) {
    if (seq !== ledgerReqSeq || teamId.value !== targetTeamId) return
    ledgerItems.value = []
    ledgerTotal.value = 0
    ledgerError.value = extractTeamErrorMessage(err, t('teams.billing.loadLedgerFailed'))
  } finally {
    if (seq === ledgerReqSeq) {
      ledgerLoading.value = false
    }
  }
}

const depositDialogOpen = ref(false)
const depositPreview = ref<TeamDepositPreview | null>(null)
const waitForSettlement = ref(false)
const walletPreview = ref<TeamWalletPreview | null>(null)
const withdrawDialogOpen = ref(false)
const depositDialogTeamId = ref<number | null>(null)
const withdrawDialogTeamId = ref<number | null>(null)
const depositRefId = ref('')
const withdrawRefId = ref('')
let depositDialogSession = 0
let withdrawDialogSession = 0
let transferReqSeq = 0
const transferringFunds = ref(false)
const depositSubmitting = computed(() => depositDialogOpen.value && transferringFunds.value)
const depositForm = reactive<{ amount: string | number; note: string; password: string }>({ amount: '', note: '', password: '' })
const withdrawForm = reactive<{ amount: string | number; note: string; password: string }>({ amount: '', note: '', password: '' })
const depositVerificationRef = ref<FactorRef>(null)
const withdrawVerificationRef = ref<FactorRef>(null)
const canDeposit = computed(() => {
  const funds = depositPreview.value
  const amount = Number(depositForm.amount)
  if (!funds || funds.frozen_mismatch || funds.review_requests || transferringFunds.value) return false
  if (!Number.isFinite(amount) || amount <= 0) return false
  if (funds.waiting_requests) return waitForSettlement.value && amount <= (funds.waiting_limit ?? 0)
  return amount <= funds.available
})

function createWalletTransferRefId(prefix: 'dep' | 'wd'): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return `${prefix}_${crypto.randomUUID()}`
  }
  return `${prefix}_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 10)}`
}

function openDepositDialog(): void {
  depositDialogSession += 1
  depositPreview.value = null
  waitForSettlement.value = false
  depositDialogTeamId.value = teamId.value
  depositRefId.value = createWalletTransferRefId('dep')
  depositForm.amount = ''
  depositForm.note = ''
  depositForm.password = ''
  depositDialogOpen.value = true
}

function closeDepositDialog(): void {
  depositDialogSession += 1
  depositForm.password = ''
  depositPreview.value = null
  waitForSettlement.value = false
  depositDialogOpen.value = false
  depositDialogTeamId.value = null
  depositRefId.value = ''
}

function openWithdrawDialog(): void {
  withdrawDialogSession += 1
  withdrawDialogTeamId.value = teamId.value
  withdrawRefId.value = createWalletTransferRefId('wd')
  withdrawForm.amount = ''
  withdrawForm.note = ''
  withdrawForm.password = ''
  walletPreview.value = null
  withdrawDialogOpen.value = true
}

function closeWithdrawDialog(): void {
  withdrawDialogSession += 1
  withdrawDialogOpen.value = false
  withdrawDialogTeamId.value = null
  withdrawRefId.value = ''
}

async function handleDeposit(): Promise<void> {
  const targetTeamId = depositDialogTeamId.value
  if (!targetTeamId || targetTeamId !== teamId.value) {
    closeDepositDialog()
    return
  }
  const amount = Number.parseFloat(String(depositForm.amount ?? '').trim())
  if (!canDeposit.value) return

  let verification: ApiKeyVerificationPayload | undefined
  if (hasAnyVerificationFactor.value) {
    const built = depositVerificationRef.value?.buildVerification()
    if (!built) return
    verification = built
  }

  if (!depositRefId.value) {
    depositRefId.value = createWalletTransferRefId('dep')
  }
  const refId = depositRefId.value
  const session = depositDialogSession
  const visit = workspaceVisitSeq
  const reqSeq = ++transferReqSeq
  transferringFunds.value = true
  try {
    await teamsAPI.depositToTeam(targetTeamId, {
      amount,
      wait_for_settlement: waitForSettlement.value || undefined,
      note: depositForm.note.trim() || undefined,
      ref_id: refId,
      password: !verification && depositForm.password ? depositForm.password : undefined,
      verification,
    })
    invalidateViewCache('user:teams')
    invalidateViewCache('user:billing')
    invalidateViewCache('user:dashboard')
    if (session === depositDialogSession) {
      closeDepositDialog()
    }
    appStore.showSuccess(t('teams.billing.depositSuccess'))
    if (!isUnmounted && visit === workspaceVisitSeq && teamId.value === targetTeamId) {
      await Promise.allSettled([
        loadTeamDetailOnly(targetTeamId, visit),
        loadWalletLedger(),
        authStore.refreshUser(),
      ])
    } else {
      await authStore.refreshUser().catch(() => {})
    }
  } catch (err) {
    if (session !== depositDialogSession || visit !== workspaceVisitSeq || isUnmounted) return
    depositVerificationRef.value?.reset()
    depositForm.password = ''
    waitForSettlement.value = false
    const reason = (err as { reason?: string } | null)?.reason
    if (reason === 'TEAM_UNSETTLED_PERSONAL_BILLING') {
      appStore.showError(t('teams.billing.depositFunds.blocked'))
    } else if (reason === 'USER_INSUFFICIENT_BALANCE') {
      appStore.showError(t('teams.billing.depositFunds.updated'))
    } else {
      appStore.showError(extractTeamErrorMessage(err, t('teams.billing.depositFailed')))
    }
  } finally {
    if (reqSeq === transferReqSeq) {
      transferringFunds.value = false
    }
  }
}

async function handleWithdraw(): Promise<void> {
  const targetTeamId = withdrawDialogTeamId.value
  if (!targetTeamId || targetTeamId !== teamId.value) {
    closeWithdrawDialog()
    return
  }
  const amount = Number(String(withdrawForm.amount ?? '').trim())
  if (!walletPreview.value?.withdrawable || amount > walletPreview.value.withdrawable) return
  if (!Number.isFinite(amount) || amount <= 0 || transferringFunds.value) return

  let verification: ApiKeyVerificationPayload | undefined
  if (hasAnyVerificationFactor.value) {
    const built = withdrawVerificationRef.value?.buildVerification()
    if (!built) return
    verification = built
  }

  if (!withdrawRefId.value) {
    withdrawRefId.value = createWalletTransferRefId('wd')
  }
  const refId = withdrawRefId.value
  const session = withdrawDialogSession
  const visit = workspaceVisitSeq
  const reqSeq = ++transferReqSeq
  transferringFunds.value = true
  try {
    await teamsAPI.withdrawFromTeam(targetTeamId, {
      amount,
      note: withdrawForm.note.trim() || undefined,
      ref_id: refId,
      password: !verification && withdrawForm.password ? withdrawForm.password : undefined,
      verification,
    })
    invalidateViewCache('user:teams')
    invalidateViewCache('user:billing')
    invalidateViewCache('user:dashboard')
    if (session === withdrawDialogSession) {
      withdrawDialogOpen.value = false
      withdrawDialogTeamId.value = null
      withdrawRefId.value = ''
    }
    appStore.showSuccess(t('teams.billing.withdrawSuccess'))
    if (!isUnmounted && visit === workspaceVisitSeq && teamId.value === targetTeamId) {
      await Promise.allSettled([
        loadTeamDetailOnly(targetTeamId, visit),
        loadWalletLedger(),
        authStore.refreshUser(),
      ])
    } else {
      await authStore.refreshUser().catch(() => {})
    }
  } catch (err) {
    withdrawVerificationRef.value?.reset()
    appStore.showError(extractTeamErrorMessage(err, t('teams.billing.withdrawFailed')))
  } finally {
    if (reqSeq === transferReqSeq) {
      transferringFunds.value = false
    }
  }
}

// ==================== Settings & Lifecycle ====================
const savingSettings = ref(false)
interface SettingsFormState {
  name: string
  description: string
  max_members: string | number
  max_api_keys: string | number
  daily_limit_usd: string | number
  monthly_limit_usd: string | number
  allow_member_key_creation: boolean
  status: TeamStatus
}
type SettingsFormKey = keyof SettingsFormState
const SETTINGS_FORM_KEYS: readonly SettingsFormKey[] = [
  'name',
  'description',
  'max_members',
  'max_api_keys',
  'daily_limit_usd',
  'monthly_limit_usd',
  'allow_member_key_creation',
  'status',
]
const settingsForm = reactive<SettingsFormState>({
  name: '',
  description: '',
  max_members: '20',
  max_api_keys: '50',
  daily_limit_usd: '',
  monthly_limit_usd: '',
  allow_member_key_creation: true,
  status: 'active',
})
const settingsBaseline = ref<SettingsFormState | null>(null)
const confirmPauseOpen = ref(false)
const confirmDiscardOpen = ref(false)
let resolveDiscard: ((leave: boolean) => void) | null = null

function settingChanged(key: SettingsFormKey): boolean {
  const base = settingsBaseline.value
  return !!base && !isSettingsFieldEqual(settingsForm[key], base[key])
}
const hasSettingsChanges = computed(() => isAdminOrOwner.value && SETTINGS_FORM_KEYS.some(settingChanged))

function confirmWorkspaceExit(): boolean | Promise<boolean> {
  if (depositSubmitting.value) {
    appStore.showWarning(t('teams.billing.depositFunds.submitting'))
    return false
  }
  if (claimPending.value) {
    appStore.showWarning(t('teams.access.claimInProgress'))
    return false
  }
  if (!hasSettingsChanges.value) return true
  if (confirmDiscardOpen.value || savingSettings.value) return false
  confirmDiscardOpen.value = true
  return new Promise(resolve => { resolveDiscard = resolve })
}
function finishDiscard(leave: boolean) {
  confirmDiscardOpen.value = false
  resolveDiscard?.(leave)
  resolveDiscard = null
}
onBeforeRouteLeave(() => confirmWorkspaceExit())
onBeforeRouteUpdate((to, from) => to.params.id === from.params.id || confirmWorkspaceExit())

function submitSettings() {
  if (!hasSettingsChanges.value) return
  if (settingChanged('status') && settingsForm.status === 'disabled') {
    confirmPauseOpen.value = true
    return
  }
  void handleSaveSettings()
}

const teamStatusOptions = computed<SelectOption[]>(() => [
  { value: 'active', label: t('teams.status.active'), icon: 'i-lucide-circle-check', iconClass: 'text-emerald-500' },
  { value: 'disabled', label: team.value?.status === 'disabled' && !team.value.paused_by_owner ? t('teams.status.disabled') : t('teams.settings.pause'), icon: 'i-lucide-ban', iconClass: 'text-error' },
])

function buildSettingsSnapshot(detail: TeamDetail): SettingsFormState {
  return {
    name: detail.name,
    description: detail.description || '',
    max_members: String(detail.max_members),
    max_api_keys: String(detail.max_api_keys),
    daily_limit_usd: detail.daily_limit_usd != null ? String(detail.daily_limit_usd) : '',
    monthly_limit_usd: detail.monthly_limit_usd != null ? String(detail.monthly_limit_usd) : '',
    allow_member_key_creation: detail.allow_member_key_creation,
    status: detail.status,
  }
}

function isSettingsFieldEqual(a: string | number | boolean, b: string | number | boolean): boolean {
  if (typeof a === 'boolean' || typeof b === 'boolean') return Boolean(a) === Boolean(b)
  return String(a ?? '') === String(b ?? '')
}

function assignSettingsField<K extends SettingsFormKey>(target: SettingsFormState, key: K, value: SettingsFormState[K]): void {
  target[key] = value
}

function syncSettingsForm(detail: TeamDetail, preserveDirty = false): void {
  const next = buildSettingsSnapshot(detail)
  const base = settingsBaseline.value
  if (!preserveDirty || !base || !isAdminOrOwner.value) {
    for (const key of SETTINGS_FORM_KEYS) assignSettingsField(settingsForm, key, next[key])
    settingsBaseline.value = next
    return
  }
  for (const key of SETTINGS_FORM_KEYS) {
    // Keep only explicit edits on refresh. A reverted field follows the server again.
    const ownerOnly = !['name', 'description', 'allow_member_key_creation'].includes(key)
    if ((!isOwner.value && ownerOnly) || !settingChanged(key) || isSettingsFieldEqual(settingsForm[key], next[key])) {
      assignSettingsField(settingsForm, key, next[key])
      assignSettingsField(base, key, next[key])
    }
  }
}

let settingsSaveReqSeq = 0
let ownershipTransferReqSeq = 0

async function handleSaveSettings(): Promise<void> {
  if (!team.value || savingSettings.value || !hasSettingsChanges.value) return
  const targetTeamId = teamId.value
  const name = settingsForm.name.trim()
  if (!name) return
  const visit = workspaceVisitSeq
  const saveSeq = ++settingsSaveReqSeq
  savingSettings.value = true
  try {
    const payload: UpdateTeamRequest = {}
    if (settingChanged('name')) payload.name = name
    if (settingChanged('description')) payload.description = settingsForm.description.trim()
    if (settingChanged('allow_member_key_creation')) payload.allow_member_key_creation = settingsForm.allow_member_key_creation
    if (isOwner.value) {
      if (settingChanged('max_members')) payload.max_members = Number(settingsForm.max_members)
      if (settingChanged('max_api_keys')) payload.max_api_keys = Number(settingsForm.max_api_keys)
      if (settingChanged('status')) payload.status = settingsForm.status
      if (settingChanged('daily_limit_usd')) {
        const daily = String(settingsForm.daily_limit_usd ?? '').trim()
        if (!daily) payload.clear_daily_limit = true
        else payload.daily_limit_usd = Number(daily)
      }
      if (settingChanged('monthly_limit_usd')) {
        const monthly = String(settingsForm.monthly_limit_usd ?? '').trim()
        if (!monthly) payload.clear_monthly_limit = true
        else payload.monthly_limit_usd = Number(monthly)
      }
    }

    await teamsAPI.updateTeam(targetTeamId, payload)
    invalidateViewCache('user:teams')
    const isStillActiveVisit = !isUnmounted && visit === workspaceVisitSeq && teamId.value === targetTeamId
    if (isStillActiveVisit) {
      settingsBaseline.value = { ...settingsForm }
    }
    appStore.showSuccess(t('teams.settings.saved'))
    const followUps: Promise<unknown>[] = [teamsStore.fetchMyTeams(true)]
    if (isStillActiveVisit) {
      followUps.push(loadTeamDetailOnly(targetTeamId, visit, false))
    }
    await Promise.allSettled(followUps)
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err, t('teams.settings.saveFailed')))
  } finally {
    if (saveSeq === settingsSaveReqSeq) {
      savingSettings.value = false
    }
  }
}

const confirmLeaveOpen = ref(false)
async function handleLeaveTeam(): Promise<void> {
  const targetTeamId = teamId.value
  const visit = workspaceVisitSeq
  try {
    await teamsAPI.leaveTeam(targetTeamId)
    invalidateViewCache('user:teams')
    appStore.showSuccess(t('teams.settings.leftSuccess'))
    if (!isUnmounted && visit === workspaceVisitSeq) {
      confirmLeaveOpen.value = false
    }
    await teamsStore.fetchMyTeams(true).catch(() => {})
    if (!isUnmounted && visit === workspaceVisitSeq) {
      settingsBaseline.value = null
      await router.push('/teams')
    }
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err, t('teams.settings.leaveFailed')))
  }
}

const transferDialogOpen = ref(false)
const transferringOwnership = ref(false)
const transferVerificationRef = ref<FactorRef>(null)
const transferForm = reactive<{ target_user_id: number | null; password: string }>({
  target_user_id: null,
  password: '',
})

const transferCandidateOptions = computed<SelectOption[]>(() =>
  members.value
    .filter((m) => m.status === 'active' && m.user_id !== currentUserId.value)
    .map((m) => ({
      value: m.user_id,
      label: `${m.username || m.email || `#${m.user_id}`} (${t(`teams.roles.${m.role}`)})`,
    })),
)

function openTransferDialog(): void {
  if (!membersLoaded.value) void loadMembers()
  transferForm.target_user_id = null
  transferForm.password = ''
  walletPreview.value = null
  transferDialogOpen.value = true
}

async function handleTransferOwnership(): Promise<void> {
  if (!transferForm.target_user_id || transferringOwnership.value || !walletPreview.value?.can_transfer) return
  const targetTeamId = teamId.value
  let verification: ApiKeyVerificationPayload | undefined
  if (hasAnyVerificationFactor.value) {
    const built = transferVerificationRef.value?.buildVerification()
    if (!built) return
    verification = built
  }
  const visit = workspaceVisitSeq
  const transferSeq = ++ownershipTransferReqSeq
  transferringOwnership.value = true
  try {
    await teamsAPI.transferOwnership(targetTeamId, {
      target_user_id: transferForm.target_user_id,
      password: !verification && transferForm.password ? transferForm.password : undefined,
      verification,
    })
    invalidateViewCache('user:teams')
    appStore.showSuccess(t('teams.settings.transferSuccess'))
    const followUps: Promise<unknown>[] = [teamsStore.fetchMyTeams(true)]
    if (!isUnmounted && visit === workspaceVisitSeq && teamId.value === targetTeamId) {
      transferDialogOpen.value = false
      followUps.push(loadTeamDetailOnly(targetTeamId, visit), loadMembers())
    }
    await Promise.allSettled(followUps)
  } catch (err) {
    transferVerificationRef.value?.reset()
    appStore.showError(extractTeamErrorMessage(err, t('teams.settings.transferFailed')))
  } finally {
    if (transferSeq === ownershipTransferReqSeq) {
      transferringOwnership.value = false
    }
  }
}

const dissolveDialogOpen = ref(false)
const dissolving = ref(false)
const dissolvePassword = ref('')
const dissolveVerificationRef = ref<FactorRef>(null)

function openDissolveDialog(): void {
  dissolvePassword.value = ''
  walletPreview.value = null
  dissolveDialogOpen.value = true
}

async function handleDissolveTeam(): Promise<void> {
  if (dissolving.value || !walletPreview.value?.can_dissolve) return
  let verification: ApiKeyVerificationPayload | undefined
  if (hasAnyVerificationFactor.value) {
    const built = dissolveVerificationRef.value?.buildVerification()
    if (!built) return
    verification = built
  }
  const targetTeamId = teamId.value
  const visit = workspaceVisitSeq
  dissolving.value = true
  try {
    await teamsAPI.dissolveTeam(targetTeamId, {
      password: !verification && dissolvePassword.value ? dissolvePassword.value : undefined,
      verification,
    })
    invalidateViewCache('user:teams')
    invalidateViewCache('user:billing')
    invalidateViewCache('user:dashboard')
    if (!isUnmounted && visit === workspaceVisitSeq) {
      dissolveDialogOpen.value = false
    }
    appStore.showSuccess(t('teams.settings.dissolvedSuccess'))
    await Promise.allSettled([
      teamsStore.fetchMyTeams(true),
      authStore.refreshUser(),
    ])
    if (!isUnmounted && visit === workspaceVisitSeq) {
      settingsBaseline.value = null
      await router.push('/teams')
    }
  } catch (err) {
    dissolveVerificationRef.value?.reset()
    appStore.showError(extractTeamErrorMessage(err, t('teams.settings.dissolveFailed')))
  } finally {
    dissolving.value = false
  }
}

// ==================== Orchestration ====================
let workspaceVisitSeq = 0
let detailReqSeq = 0
let loadTeamDataReqSeq = 0
let refreshReqSeq = 0
let keySaveReqSeq = 0
let keyRotateReqSeq = 0
let isUnmounted = false

async function loadTeamDetailOnly(
  targetTeamId = teamId.value,
  expectedVisit = workspaceVisitSeq,
  preserveDirtySettings = true,
): Promise<void> {
  if (!targetTeamId || targetTeamId !== teamId.value || expectedVisit !== workspaceVisitSeq) return
  const seq = ++detailReqSeq
  const cacheGen = getViewCacheGeneration()
  const detail = await teamsAPI.getTeamDetail(targetTeamId)
  if (!isViewCacheGenerationCurrent(cacheGen)) return
  setViewCache(teamDetailCacheKey(targetTeamId), detail, { generation: cacheGen })
  if (isUnmounted || seq !== detailReqSeq || expectedVisit !== workspaceVisitSeq || teamId.value !== targetTeamId) return
  team.value = detail
  activeTab.value = normalizeTab(activeTab.value)
  syncSettingsForm(detail, preserveDirtySettings)
  teamsStore.setActiveTeamId(detail.id)
}

async function ensureTabLoaded(tab: WorkspaceTab): Promise<void> {
  if (!team.value) return
  if (tab === 'overview') {
    await loadOverview()
  } else if (tab === 'members') {
    await Promise.all([loadMembers(), isAdminOrOwner.value ? loadTeamInvitations() : Promise.resolve()])
  } else if (tab === 'keys' && team.value.status === 'active') {
    await Promise.all([loadTeamKeys(), isAdminOrOwner.value && !membersLoaded.value ? loadMembers() : Promise.resolve()])
  } else if (tab === 'usage') {
    if (!membersLoaded.value && isAdminOrOwner.value) await loadMembers()
  } else if (tab === 'billing') {
    await loadWalletLedger()
  } else if (tab === 'settings' && !membersLoaded.value) {
    await loadMembers()
  }
}

async function loadTeamData(silent = false): Promise<void> {
  const isSilent = silent === true
  const targetTeamId = teamId.value
  const seq = ++loadTeamDataReqSeq
  const visit = workspaceVisitSeq
  if (!targetTeamId) {
    loading.value = false
    loadError.value = t('teams.workspace.invalidId')
    return
  }
  if (!isSilent) {
    loading.value = true
  }
  loadError.value = ''
  try {
    await Promise.all([
      loadTeamDetailOnly(targetTeamId, visit),
      teamsStore.fetchMyTeams().catch(() => []),
      loadAuxiliaryData(),
    ])
    if (seq !== loadTeamDataReqSeq || visit !== workspaceVisitSeq || teamId.value !== targetTeamId) return
    activeTab.value = normalizeTab(route.query.tab)
    await ensureTabLoaded(activeTab.value)
  } catch (err) {
    if (seq !== loadTeamDataReqSeq || visit !== workspaceVisitSeq || teamId.value !== targetTeamId) return
    if (!isSilent || !team.value) {
      loadError.value = extractTeamErrorMessage(err, t('teams.workspace.loadFailed'))
    }
  } finally {
    if (seq === loadTeamDataReqSeq) {
      loading.value = false
    }
  }
}

async function refreshAll(): Promise<void> {
  const targetTeamId = teamId.value
  if (refreshing.value || !targetTeamId) return
  const seq = ++refreshReqSeq
  const visit = workspaceVisitSeq
  refreshing.value = true
  try {
    await loadTeamDetailOnly(targetTeamId, visit)
    if (seq !== refreshReqSeq || visit !== workspaceVisitSeq || teamId.value !== targetTeamId) return
    await ensureTabLoaded(activeTab.value)
    await Promise.all([usagePanel.value?.refresh(), requestsPanel.value?.refresh(), activityPanel.value?.refresh()])
  } catch (err) {
    if (seq === refreshReqSeq && visit === workspaceVisitSeq && teamId.value === targetTeamId) {
      appStore.showError(extractTeamErrorMessage(err, t('teams.workspace.loadFailed')))
    }
  } finally {
    if (seq === refreshReqSeq) {
      refreshing.value = false
    }
  }
}

function resetWorkspaceStateForTeamSwitch(): void {
  metrics.value = null
  walletPreview.value = null
  workspaceVisitSeq += 1
  detailReqSeq += 1
  loadTeamDataReqSeq += 1
  refreshReqSeq += 1
  keySaveReqSeq += 1
  keyRotateReqSeq += 1
  inviteCreateReqSeq += 1
  transferReqSeq += 1
  settingsSaveReqSeq += 1
  ownershipTransferReqSeq += 1
  depositDialogSession += 1
  withdrawDialogSession += 1
  membersReqSeq += 1
  invitationsReqSeq += 1
  keysReqSeq += 1
  usageSummaryReqSeq += 1
  overviewKeyCount.value = null
  attention.value = null
  overviewError.value = ''
  drillKey.value = null
  drillMember.value = null
  ledgerReqSeq += 1

  team.value = null
  settingsBaseline.value = null
  confirmPauseOpen.value = false
  finishDiscard(false)
  loadError.value = ''
  refreshing.value = false
  creatingInvite.value = false
  transferringFunds.value = false
  savingSettings.value = false
  transferringOwnership.value = false
  savingKey.value = false
  regeneratingKey.value = false

  members.value = []
  membersLoaded.value = false
  membersLoading.value = false
  resetMemberFilters()
  membersError.value = ''
  invitationsError.value = ''
  keysError.value = ''
  ledgerError.value = ''

  invitations.value = []
  invitationsTotal.value = 0
  invitationsPage.value = 1
  invitationsLoading.value = false

  teamKeys.value = []
  keysTotal.value = 0
  keysPage.value = 1
  keysLoading.value = false
  keysFilterSearch.value = ''
  keysFilterStatus.value = ''
  keysFilterGroupId.value = ''
  usageSummary.value = null
  usageSummaryLoading.value = false

  ledgerItems.value = []
  ledgerTotal.value = 0
  ledgerPage.value = 1
  ledgerLoading.value = false
  ledgerExporting.value = false

  depositDialogOpen.value = false
  withdrawDialogOpen.value = false
  depositPreview.value = null
  waitForSettlement.value = false
  depositForm.password = ''
  depositDialogTeamId.value = null
  withdrawDialogTeamId.value = null
  depositRefId.value = ''
  withdrawRefId.value = ''
  depositForm.amount = ''
  depositForm.note = ''
  withdrawForm.amount = ''
  withdrawForm.note = ''
  withdrawForm.password = ''

  editingMember.value = null
  savingMember.value = false
  confirmResetMember.value = null
  confirmRemoveMember.value = null
  inviteDialogOpen.value = false
  createdInviteToken.value = ''
  confirmRevokeInvite.value = null
  keyModalOpen.value = false
  editingKey.value = null
  regenerateTargetKey.value = null
  confirmDeleteKey.value = null
  secretDialogKey.value = null
  secretDialogPlaintext.value = ''
  useKeyModalState.value = null
  confirmLeaveOpen.value = false
  transferDialogOpen.value = false
  dissolveDialogOpen.value = false
}

watch(
  () => route.params.id,
  (nextId, prevId) => {
    if (nextId !== prevId) {
      resetWorkspaceStateForTeamSwitch()
      const cachedNext = teamId.value > 0 ? getViewCache<TeamDetail>(teamDetailCacheKey(teamId.value)) : undefined
      if (cachedNext) {
        team.value = cachedNext
        syncSettingsForm(cachedNext)
        loading.value = false
        void loadTeamData(true)
      } else {
        void loadTeamData()
      }
    }
  },
)

watch(
  () => route.query.tab,
  (nextTab) => {
    if (!team.value) return
    const resolved = normalizeTab(nextTab)
    if (resolved !== activeTab.value) {
      activeTab.value = resolved
      void ensureTabLoaded(resolved)
    }
  },
)

onMounted(() => {
  if (initialCachedTeam) {
    syncSettingsForm(initialCachedTeam)
  }
  void loadTeamData(Boolean(initialCachedTeam))
  idleTeamModalsPrewarm.start()
})

onUnmounted(() => {
  isUnmounted = true
  window.removeEventListener('beforeunload', preventClaimUnload)
  idleTeamModalsPrewarm.cancel()
  workspaceVisitSeq += 1
  refreshReqSeq += 1
  keySaveReqSeq += 1
  keyRotateReqSeq += 1
  inviteCreateReqSeq += 1
  transferReqSeq += 1
  settingsSaveReqSeq += 1
  ownershipTransferReqSeq += 1
  depositDialogSession += 1
  withdrawDialogSession += 1
})
</script>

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
          <div v-if="teamSwitcherOptions.length > 1" class="w-44 sm:w-52">
            <Select
              :model-value="teamId"
              size="sm"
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
          :title="t('teams.workspace.disabledNotice')"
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
          />
        </div>

        <!-- ==================== TAB 1: OVERVIEW ==================== -->
        <section
          v-show="activeTab === 'overview'"
          id="team-workspace-panel-overview"
          role="tabpanel"
          aria-labelledby="team-workspace-tab-overview"
          class="space-y-5"
          data-testid="team-panel-overview"
        >
          <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
            <div class="surface-card flex flex-col justify-between p-5">
              <p class="flex items-center gap-1.5 text-xs font-medium uppercase tracking-wide text-muted">
                <UIcon name="i-lucide-wallet" class="size-4 text-primary" aria-hidden="true" />
                {{ isAdminOrOwner ? t('teams.overview.balanceLabel') : t('teams.overview.myQuotaLabel') }}
              </p>
              <template v-if="isAdminOrOwner">
                <p class="mt-2 text-2xl font-semibold tabular-nums text-highlighted" data-testid="kpi-team-balance">
                  {{ formatTeamUsd(team.balance ?? 0, 4) }}
                </p>
                <p class="mt-1 text-xs tabular-nums text-muted">
                  {{ t('teams.overview.frozenHint', { amount: formatTeamUsd(team.frozen_balance ?? 0, 4) }) }}
                </p>
              </template>
              <template v-else>
                <p class="mt-2 text-2xl font-semibold tabular-nums text-highlighted">
                  {{ formatTeamUsd(team.my_quota_used, 4) }}
                </p>
                <p class="mt-1 text-xs tabular-nums text-muted">
                  {{
                    team.my_quota_limit > 0
                      ? t('teams.overview.quotaLimitHint', { limit: formatTeamUsd(team.my_quota_limit, 2) })
                      : t('teams.common.unlimited')
                  }}
                </p>
              </template>
            </div>

            <div class="surface-card flex flex-col justify-between p-5">
              <p class="flex items-center gap-1.5 text-xs font-medium uppercase tracking-wide text-muted">
                <UIcon name="i-lucide-users" class="size-4 text-primary" aria-hidden="true" />
                {{ t('teams.overview.membersLabel') }}
              </p>
              <p class="mt-2 text-2xl font-semibold tabular-nums text-highlighted" data-testid="kpi-team-members">
                {{ team.member_count }}
                <span class="text-sm font-normal text-muted">/ {{ team.max_members }}</span>
              </p>
              <p class="mt-1 text-xs text-muted">
                {{ t('teams.overview.membersHint', { role: t(`teams.roles.${team.my_role}`) }) }}
              </p>
            </div>

            <div class="surface-card flex flex-col justify-between p-5">
              <p class="flex items-center gap-1.5 text-xs font-medium uppercase tracking-wide text-muted">
                <UIcon name="i-lucide-key-round" class="size-4 text-primary" aria-hidden="true" />
                {{ t('teams.overview.keysLabel') }}
              </p>
              <p class="mt-2 text-2xl font-semibold tabular-nums text-highlighted" data-testid="kpi-team-keys">
                {{ keysTotal }}
                <span class="text-sm font-normal text-muted">/ {{ team.max_api_keys }}</span>
              </p>
              <p class="mt-1 text-xs text-muted">
                {{
                  team.allow_member_key_creation
                    ? t('teams.cards.memberKeysAllowed')
                    : t('teams.cards.adminKeysOnly')
                }}
              </p>
            </div>

            <div class="surface-card flex flex-col justify-between p-5">
              <p class="flex items-center gap-1.5 text-xs font-medium uppercase tracking-wide text-muted">
                <UIcon name="i-lucide-activity" class="size-4 text-success" aria-hidden="true" />
                {{ t('teams.overview.spendLabel') }}
              </p>
              <p class="mt-2 text-2xl font-semibold tabular-nums text-highlighted" data-testid="kpi-team-spend">
                {{ formatTeamUsd(usageSummary?.actual_cost ?? team.monthly_usage_usd ?? 0, 4) }}
              </p>
              <p class="mt-1 text-xs tabular-nums text-muted">
                {{
                  isAdminOrOwner
                    ? t('teams.overview.todaySpendHint', { amount: formatTeamUsd(team.daily_usage_usd ?? 0, 4) })
                    : t('teams.overview.requestsHint', { count: usageSummary?.requests ?? 0 })
                }}
              </p>
            </div>
          </div>

          <!-- Quick Actions -->
          <div class="surface-card flex flex-wrap items-center justify-between gap-3 p-4 sm:p-5">
            <div>
              <h2 class="text-sm font-semibold text-highlighted">{{ t('teams.overview.quickActionsTitle') }}</h2>
              <p class="mt-0.5 text-xs text-muted">{{ t('teams.overview.quickActionsDesc') }}</p>
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <UButton
                v-if="isAdminOrOwner"
                color="primary"
                variant="soft"
                icon="i-lucide-arrow-down-to-line"
                class="min-h-11 sm:min-h-0"
                :label="t('teams.billing.depositAction')"
                data-testid="overview-deposit-btn"
                @click="openDepositDialog"
              />
              <UButton
                v-if="isAdminOrOwner"
                color="neutral"
                variant="outline"
                icon="i-lucide-user-plus"
                class="min-h-11 sm:min-h-0"
                :label="t('teams.invitations.createAction')"
                @click="setActiveTab('members'); openCreateInviteDialog()"
              />
              <UButton
                v-if="canCreateTeamKey"
                color="neutral"
                variant="outline"
                icon="i-lucide-key-round"
                class="min-h-11 sm:min-h-0"
                :label="t('teams.keys.createAction')"
                @click="setActiveTab('keys'); openCreateKeyModal()"
              />
              <UButton
                color="neutral"
                variant="ghost"
                icon="i-lucide-bar-chart-3"
                class="min-h-11 sm:min-h-0"
                :label="t('teams.overview.viewUsage')"
                @click="setActiveTab('usage')"
              />
            </div>
          </div>

          <!-- Top Member Spend Summary -->
          <div class="surface-card space-y-3 p-4 sm:p-5">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <h2 class="text-sm font-semibold text-highlighted">{{ t('teams.overview.topMembersTitle') }}</h2>
              <UButton
                color="neutral"
                variant="link"
                size="xs"
                :label="t('teams.overview.seeAllUsage')"
                @click="setActiveTab('usage')"
              />
            </div>

            <div v-if="usageSummaryLoading && topMemberBreakdown.length === 0" class="space-y-2">
              <div
                v-for="n in 3"
                :key="n"
                class="h-12 animate-pulse rounded-lg bg-elevated/60 motion-reduce:animate-none"
              ></div>
            </div>
            <EmptyState
              v-else-if="topMemberBreakdown.length === 0"
              icon="i-lucide-bar-chart-2"
              :title="t('teams.usage.noData')"
            />
            <ul v-else class="divide-y divide-default rounded-xl border border-default">
              <li
                v-for="item in topMemberBreakdown"
                :key="item.user_id"
                class="flex flex-wrap items-center justify-between gap-3 px-4 py-3"
              >
                <div class="flex min-w-0 items-center gap-2.5">
                  <UAvatar :alt="item.username || item.email || String(item.user_id)" size="sm" />
                  <div class="min-w-0">
                    <div class="flex items-center gap-2">
                      <span class="truncate text-sm font-medium text-highlighted">
                        {{ item.username || item.email || `#${item.user_id}` }}
                      </span>
                      <UBadge :color="teamRoleColor(item.role)" variant="subtle" size="xs">
                        {{ t(`teams.roles.${item.role}`) }}
                      </UBadge>
                    </div>
                    <p class="text-xs tabular-nums text-muted">
                      {{ t('teams.usage.requestsCount', { count: item.requests }) }}
                    </p>
                  </div>
                </div>
                <span class="text-sm font-semibold tabular-nums text-highlighted">
                  {{ formatTeamUsd(item.actual_cost, 4) }}
                </span>
              </li>
            </ul>
          </div>
        </section>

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
                v-if="isAdminOrOwner"
                color="primary"
                icon="i-lucide-user-plus"
                size="sm"
                class="min-h-11 sm:min-h-0"
                :label="t('teams.invitations.createAction')"
                data-testid="create-invite-btn"
                @click="openCreateInviteDialog"
              />
            </div>

            <DataTable
              :columns="memberColumns"
              :data="members"
              :loading="membersLoading"
              :sticky-actions-column="false"
              row-key="user_id"
            >
              <template #cell-member="{ row }">
                <div class="flex min-w-0 items-center gap-2.5">
                  <UAvatar :alt="row.username || row.email || String(row.user_id)" size="sm" />
                  <div class="min-w-0">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <span class="truncate font-medium text-highlighted">
                        {{ row.username || `#${row.user_id}` }}
                      </span>
                      <UBadge v-if="row.user_id === currentUserId" color="primary" variant="soft" size="xs">
                        {{ t('teams.members.youBadge') }}
                      </UBadge>
                    </div>
                    <p v-if="row.email" class="truncate text-xs text-muted">{{ row.email }}</p>
                  </div>
                </div>
              </template>

              <template #cell-role="{ row }">
                <UBadge :color="teamRoleColor(row.role)" variant="subtle" size="sm">
                  {{ t(`teams.roles.${row.role}`) }}
                </UBadge>
              </template>

              <template #cell-quota="{ row }">
                <div v-if="row.quota_limit !== undefined || row.quota_used !== undefined" class="min-w-32 space-y-1">
                  <div class="flex items-center justify-between gap-2 text-xs tabular-nums">
                    <span class="font-medium text-highlighted">{{ formatTeamUsd(row.quota_used ?? 0, 2) }}</span>
                    <span class="text-muted">
                      {{ (row.quota_limit ?? 0) > 0 ? formatTeamUsd(row.quota_limit, 2) : t('teams.common.unlimited') }}
                    </span>
                  </div>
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
                    :data-testid="`reset-member-quota-${row.user_id}`"
                    @click="handleResetMemberQuota(row)"
                  />
                  <UButton
                    color="error"
                    variant="ghost"
                    size="xs"
                    icon="i-lucide-user-minus"
                    :title="t('teams.members.remove')"
                    :aria-label="t('teams.members.remove')"
                    :data-testid="`remove-member-${row.user_id}`"
                    @click="confirmRemoveMember = row"
                  />
                </div>
                <span v-else class="text-xs text-dimmed">—</span>
              </template>

              <template #empty>
                <EmptyState icon="i-lucide-users" :title="t('teams.members.empty')" />
              </template>
            </DataTable>
          </div>

          <!-- Team Invitations Panel (Owner / Admin) -->
          <div v-if="isAdminOrOwner" class="surface-card overflow-hidden" data-testid="team-invitations-panel">
            <div class="flex flex-wrap items-center justify-between gap-3 border-b border-default p-4 sm:px-5">
              <div>
                <h2 class="text-sm font-semibold text-highlighted">{{ t('teams.invitations.title') }}</h2>
                <p class="mt-0.5 text-xs text-muted">{{ t('teams.invitations.subtitle') }}</p>
              </div>
              <UButton
                color="neutral"
                variant="outline"
                size="sm"
                icon="i-lucide-link-2"
                class="min-h-11 sm:min-h-0"
                :label="t('teams.invitations.createAction')"
                @click="openCreateInviteDialog"
              />
            </div>

            <DataTable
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
                    v-if="row.status === 'pending'"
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
                <EmptyState icon="i-lucide-mail" :title="t('teams.invitations.empty')" />
              </template>
            </DataTable>

            <Pagination
              v-if="invitationsTotal > 0"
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
            </div>

            <DataTable
              :columns="keyColumns"
              :data="teamKeys"
              :loading="keysLoading"
              :sticky-actions-column="false"
              row-key="id"
            >
              <template #cell-name="{ row }">
                <div class="space-y-1">
                  <div class="flex items-center gap-1.5">
                    <span class="font-medium text-highlighted wrap-anywhere">{{ row.name }}</span>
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
                    {{ row.key_masked }}
                  </code>
                  <UButton
                    v-if="sessionPlaintexts[row.id]"
                    color="neutral"
                    variant="ghost"
                    size="xs"
                    icon="i-lucide-copy"
                    :title="t('common.copy')"
                    :aria-label="t('common.copy')"
                    @click.stop="copyTeamKeyPlaintext(sessionPlaintexts[row.id])"
                  />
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
                  {{ row.status }}
                </UBadge>
              </template>

              <template #cell-actions="{ row }">
                <div class="flex flex-wrap items-center justify-end gap-1">
                  <UButton
                    color="neutral"
                    variant="ghost"
                    size="xs"
                    icon="i-lucide-square-terminal"
                    :disabled="!sessionPlaintexts[row.id]"
                    :title="sessionPlaintexts[row.id] ? t('teams.keys.useAction') : t('teams.keys.useUnavailableHint')"
                    :aria-label="sessionPlaintexts[row.id] ? t('teams.keys.useAction') : t('teams.keys.useUnavailableHint')"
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
                    :data-testid="`delete-team-key-${row.id}`"
                    @click="confirmDeleteKey = row"
                  />
                </div>
              </template>

              <template #empty>
                <EmptyState
                  icon="i-lucide-key-round"
                  :title="t('teams.keys.emptyTitle')"
                  :description="t('teams.keys.emptyDescription')"
                  :action-text="canCreateTeamKey ? t('teams.keys.createAction') : undefined"
                  @action="openCreateKeyModal"
                />
              </template>
            </DataTable>

            <Pagination
              v-if="keysTotal > 0"
              :page="keysPage"
              :total="keysTotal"
              :page-size="keysPageSize"
              @update:page="(p) => { keysPage = p; loadTeamKeys() }"
              @update:pageSize="(ps) => { keysPageSize = ps; keysPage = 1; loadTeamKeys() }"
            />
          </div>
        </section>

        <!-- ==================== TAB 4: USAGE & ATTRIBUTION ==================== -->
        <section
          v-show="activeTab === 'usage'"
          id="team-workspace-panel-usage"
          role="tabpanel"
          aria-labelledby="team-workspace-tab-usage"
          class="space-y-5"
          data-testid="team-panel-usage"
        >
          <!-- Usage Filter Toolbar -->
          <div class="surface-card flex flex-col gap-3 p-4 sm:flex-row sm:flex-wrap sm:items-end">
            <UFormField :label="t('teams.usage.startDate')">
              <UInput
                v-model="usageFilter.start_date"
                type="date"
                class="w-full sm:w-40"
                @change="() => { usagePage = 1; loadUsageTab() }"
              />
            </UFormField>
            <UFormField :label="t('teams.usage.endDate')">
              <UInput
                v-model="usageFilter.end_date"
                type="date"
                class="w-full sm:w-40"
                @change="() => { usagePage = 1; loadUsageTab() }"
              />
            </UFormField>
            <UFormField v-if="isAdminOrOwner" :label="t('teams.usage.memberFilter')" class="min-w-44">
              <Select
                v-model="usageFilter.user_id"
                :options="usageMemberOptions"
                searchable
                @change="() => { usagePage = 1; loadUsageLogs() }"
              />
            </UFormField>
            <UFormField :label="t('teams.usage.modelFilter')">
              <UInput
                v-model.trim="usageFilter.model"
                class="w-full sm:w-44"
                :placeholder="t('teams.usage.modelPlaceholder')"
                @keyup.enter="() => { usagePage = 1; loadUsageLogs() }"
              />
            </UFormField>
            <div class="flex items-center gap-2 sm:ml-auto">
              <UButton
                color="neutral"
                variant="outline"
                size="sm"
                :label="t('common.search')"
                @click="() => { usagePage = 1; loadUsageTab() }"
              />
            </div>
          </div>

          <!-- Team Usage KPI Strip -->
          <div class="grid grid-cols-2 gap-4 lg:grid-cols-4">
            <div class="surface-card p-4">
              <p class="text-xs font-medium text-muted">{{ t('teams.usage.totalRequests') }}</p>
              <p class="mt-1.5 text-xl font-semibold tabular-nums text-highlighted">
                {{ (usageSummary?.requests ?? 0).toLocaleString() }}
              </p>
            </div>
            <div class="surface-card p-4">
              <p class="text-xs font-medium text-muted">{{ t('teams.usage.totalTokens') }}</p>
              <p class="mt-1.5 text-xl font-semibold tabular-nums text-highlighted">
                {{ ((usageSummary?.input_tokens ?? 0) + (usageSummary?.output_tokens ?? 0) + (usageSummary?.cache_tokens ?? 0)).toLocaleString() }}
              </p>
            </div>
            <div class="surface-card p-4">
              <p class="text-xs font-medium text-muted">{{ t('teams.usage.standardCost') }}</p>
              <p class="mt-1.5 text-xl font-semibold tabular-nums text-highlighted">
                {{ formatTeamUsd(usageSummary?.total_cost ?? 0, 4) }}
              </p>
            </div>
            <div class="surface-card p-4">
              <p class="text-xs font-medium text-muted">{{ t('teams.usage.actualCost') }}</p>
              <p class="mt-1.5 text-xl font-semibold tabular-nums text-success">
                {{ formatTeamUsd(usageSummary?.actual_cost ?? 0, 4) }}
              </p>
            </div>
          </div>

          <!-- Member Spend Breakdown -->
          <div class="surface-card overflow-hidden">
            <div class="border-b border-default p-4 sm:px-5">
              <h2 class="text-sm font-semibold text-highlighted">{{ t('teams.usage.breakdownTitle') }}</h2>
            </div>
            <DataTable
              :columns="memberBreakdownColumns"
              :data="memberBreakdown"
              :loading="usageSummaryLoading"
              :sticky-actions-column="false"
              row-key="user_id"
            >
              <template #cell-member="{ row }">
                <div class="min-w-0">
                  <div class="flex items-center gap-1.5">
                    <span class="font-medium text-highlighted">{{ row.username || `#${row.user_id}` }}</span>
                    <UBadge :color="teamRoleColor(row.role)" variant="subtle" size="xs">
                      {{ t(`teams.roles.${row.role}`) }}
                    </UBadge>
                  </div>
                  <p v-if="row.email" class="text-xs text-muted">{{ row.email }}</p>
                </div>
              </template>
              <template #cell-requests="{ row }">
                <span class="tabular-nums">{{ row.requests.toLocaleString() }}</span>
              </template>
              <template #cell-tokens="{ row }">
                <span class="tabular-nums text-xs text-default">
                  {{ (row.input_tokens + row.output_tokens + row.cache_tokens).toLocaleString() }}
                </span>
              </template>
              <template #cell-actual_cost="{ row }">
                <span class="font-medium tabular-nums text-highlighted">{{ formatTeamUsd(row.actual_cost, 4) }}</span>
              </template>
              <template #empty>
                <EmptyState icon="i-lucide-users" :title="t('teams.usage.noData')" />
              </template>
            </DataTable>
          </div>

          <!-- Usage Logs Table -->
          <div class="surface-card overflow-hidden">
            <div class="border-b border-default p-4 sm:px-5">
              <h2 class="text-sm font-semibold text-highlighted">{{ t('teams.usage.logsTitle') }}</h2>
            </div>
            <DataTable
              :columns="usageLogColumns"
              :data="usageLogs"
              :loading="usageLogsLoading"
              :sticky-actions-column="false"
              row-key="id"
            >
              <template #cell-created_at="{ row }">
                <span class="text-xs tabular-nums text-muted">{{ formatTeamDateTime(row.created_at) }}</span>
              </template>
              <template #cell-user="{ row }">
                <span class="text-xs text-default wrap-anywhere">
                  {{ row.user?.username || row.user?.email || `#${row.user_id}` }}
                </span>
              </template>
              <template #cell-model="{ row }">
                <span class="font-mono text-xs text-highlighted wrap-anywhere">{{ row.model }}</span>
              </template>
              <template #cell-api_key="{ row }">
                <span class="text-xs text-muted">{{ row.api_key?.name || `#${row.api_key_id}` }}</span>
              </template>
              <template #cell-tokens="{ row }">
                <span class="text-xs tabular-nums text-default">
                  {{ (row.input_tokens + row.output_tokens).toLocaleString() }}
                </span>
              </template>
              <template #cell-actual_cost="{ row }">
                <span class="text-xs font-medium tabular-nums text-highlighted">{{ formatTeamUsd(row.actual_cost, 6) }}</span>
              </template>
              <template #empty>
                <EmptyState icon="i-lucide-file-text" :title="t('teams.usage.noLogs')" />
              </template>
            </DataTable>

            <Pagination
              v-if="usageLogsTotal > 0"
              :page="usagePage"
              :total="usageLogsTotal"
              :page-size="usagePageSize"
              @update:page="(p) => { usagePage = p; loadUsageLogs() }"
              @update:pageSize="(ps) => { usagePageSize = ps; usagePage = 1; loadUsageLogs() }"
            />
          </div>
        </section>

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
                  limit: team.daily_limit_usd != null ? formatTeamUsd(team.daily_limit_usd, 2) : t('teams.common.unlimited'),
                }) }}
              </p>
              <p class="mt-1 text-xs tabular-nums text-muted">
                {{ t('teams.billing.monthlyLimitStatus', {
                  used: formatTeamUsd(team.monthly_usage_usd ?? 0, 4),
                  limit: team.monthly_limit_usd != null ? formatTeamUsd(team.monthly_limit_usd, 2) : t('teams.common.unlimited'),
                }) }}
              </p>
            </div>
          </div>

          <div class="surface-card overflow-hidden">
            <div class="border-b border-default p-4 sm:px-5">
              <h2 class="text-sm font-semibold text-highlighted">{{ t('teams.billing.ledgerTitle') }}</h2>
            </div>

            <DataTable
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
                <EmptyState icon="i-lucide-receipt-text" :title="t('teams.billing.emptyLedger')" />
              </template>
            </DataTable>

            <Pagination
              v-if="ledgerTotal > 0"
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
            @submit.prevent="handleSaveSettings"
          >
            <h2 class="text-base font-semibold text-highlighted">{{ t('teams.settings.profileTitle') }}</h2>

            <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <UFormField :label="t('teams.fields.name')" required>
                <UInput v-model.trim="settingsForm.name" class="w-full" maxlength="100" required />
              </UFormField>
              <UFormField :label="t('teams.fields.status')">
                <Select
                  v-model="settingsForm.status"
                  :options="teamStatusOptions"
                  :searchable="false"
                  :disabled="!isOwner || team.status === 'disabled'"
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
                  :disabled="transferCandidateOptions.length === 0"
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
      :show="Boolean(editingMember)"
      :title="editingMember ? t('teams.members.editDialogTitle', { name: editingMember.username || `#${editingMember.user_id}` }) : ''"
      width="narrow"
      @close="editingMember = null"
    >
      <form v-if="editingMember" id="edit-team-member-form" class="space-y-4" @submit.prevent="handleSaveMember">
        <UFormField :label="t('teams.members.roleLabel')">
          <Select v-model="memberEditForm.role" :options="inviteRoleOptions" :searchable="false" />
        </UFormField>
        <UFormField :label="t('teams.members.statusLabel')">
          <Select v-model="memberEditForm.status" :options="memberStatusOptions" :searchable="false" />
        </UFormField>
        <UFormField :label="t('teams.members.quotaLimitLabel')" :hint="t('teams.members.quotaLimitHint')">
          <UInput v-model.number="memberEditForm.quota_limit" type="number" min="0" step="any" class="w-full">
            <template #leading>
              <span class="text-xs text-muted">$</span>
            </template>
          </UInput>
        </UFormField>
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
          <UFormField :label="t('teams.invitations.roleLabel')">
            <Select v-model="inviteForm.role" :options="inviteRoleOptions" :searchable="false" />
          </UFormField>
          <UFormField :label="t('teams.invitations.expiresHoursLabel')">
            <UInput v-model.number="inviteForm.expires_in_hours" type="number" min="1" max="720" step="1" class="w-full" />
          </UFormField>
        </div>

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
      :show="keyModalOpen"
      :title="editingKey ? t('teams.keys.editDialogTitle') : t('teams.keys.createDialogTitle')"
      width="normal"
      @close="closeKeyModal"
    >
      <form id="team-api-key-form" class="space-y-4" @submit.prevent="handleSaveTeamKey">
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
      :show="Boolean(regenerateTargetKey)"
      :title="t('teams.keys.regenerateTitle')"
      width="narrow"
      @close="regenerateTargetKey = null"
    >
      <form id="regenerate-team-key-form" class="space-y-4" @submit.prevent="handleConfirmRegenerateKey">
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
      :show="depositDialogOpen"
      :title="t('teams.billing.depositTitle')"
      :description="t('teams.billing.depositDescription')"
      width="narrow"
      @close="closeDepositDialog"
    >
      <form id="team-deposit-form" class="space-y-4" @submit.prevent="handleDeposit">
        <UFormField :label="t('teams.billing.amountLabel')" required>
          <UInput
            v-model.number="depositForm.amount"
            type="number"
            min="0.0001"
            step="any"
            required
            class="w-full"
            data-testid="deposit-amount-input"
          >
            <template #leading>
              <span class="text-xs text-muted">$</span>
            </template>
          </UInput>
        </UFormField>
        <UFormField :label="t('teams.billing.noteLabel')" :hint="t('common.optional')">
          <UInput v-model.trim="depositForm.note" class="w-full" maxlength="500" />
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
          <UInput v-model="depositForm.password" type="password" class="w-full" autocomplete="current-password" />
        </UFormField>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <UButton color="neutral" variant="subtle" :label="t('common.cancel')" @click="closeDepositDialog" />
          <UButton
            type="submit"
            form="team-deposit-form"
            color="primary"
            :loading="transferringFunds"
            :label="t('teams.billing.depositSubmit')"
            data-testid="submit-deposit-btn"
          />
        </div>
      </template>
    </BaseDialog>

    <!-- Withdraw to Personal Wallet Dialog -->
    <BaseDialog
      :show="withdrawDialogOpen"
      :title="t('teams.billing.withdrawTitle')"
      :description="t('teams.billing.withdrawDescription')"
      width="narrow"
      @close="closeWithdrawDialog"
    >
      <form id="team-withdraw-form" class="space-y-4" @submit.prevent="handleWithdraw">
        <UFormField :label="t('teams.billing.amountLabel')" required>
          <UInput
            v-model.number="withdrawForm.amount"
            type="number"
            min="0.0001"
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
            :label="t('teams.billing.withdrawSubmit')"
            data-testid="submit-withdraw-btn"
          />
        </div>
      </template>
    </BaseDialog>

    <!-- Transfer Ownership Dialog -->
    <BaseDialog
      :show="transferDialogOpen"
      :title="t('teams.settings.transferTitle')"
      :description="t('teams.settings.transferDescription')"
      width="narrow"
      @close="transferDialogOpen = false"
    >
      <form id="team-transfer-form" class="space-y-4" @submit.prevent="handleTransferOwnership">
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
            :disabled="!transferForm.target_user_id"
            :label="t('teams.settings.transferAction')"
          />
        </div>
      </template>
    </BaseDialog>

    <!-- Dissolve Team Dialog -->
    <BaseDialog
      :show="dissolveDialogOpen"
      :title="t('teams.settings.dissolveTitle')"
      width="narrow"
      @close="dissolveDialogOpen = false"
    >
      <form id="team-dissolve-form" class="space-y-4" @submit.prevent="handleDissolveTeam">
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
            :label="t('teams.settings.dissolveAction')"
            data-testid="confirm-dissolve-team-btn"
          />
        </div>
      </template>
    </BaseDialog>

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
      :show-guide-link="false"
      @close="useKeyModalState = null"
      @assign-group="handleAssignGroupFromUseModal"
    />
  </AppLayout>
</template>

<script setup lang="ts">
import UAlert from '@/components/teams/Alert.vue'
import UAvatar from '@/components/teams/Avatar.vue'
import UBadge from '@/components/teams/Badge.vue'
import UButton from '@/components/teams/Button.vue'
import UFormField from '@/components/teams/FormField.vue'
import UIcon from '@/components/teams/Icon.vue'
import UInput from '@/components/teams/Input.vue'
import USwitch from '@/components/teams/Switch.vue'
import UTextarea from '@/components/teams/Textarea.vue'
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import UserPageHeader from '@/components/user/UserPageHeader.vue'
import ConsoleTabs from '@/components/common/ConsoleTabs.vue'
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
  TeamAPIKey,
  TeamDetail,
  TeamInvitation,
  TeamMember,
  TeamMemberUsageItem,
  TeamStatus,
  TeamUsageLog,
  TeamUsageSummary,
  TeamWalletLedgerEntry,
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

type WorkspaceTab = 'overview' | 'members' | 'keys' | 'usage' | 'billing' | 'settings'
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
const canCreateTeamKey = computed(
  () => isAdminOrOwner.value || Boolean(team.value?.allow_member_key_creation),
)

const activeTab = ref<WorkspaceTab>('overview')

const tabItems = computed(() => {
  const items: Array<{ key: WorkspaceTab; label: string }> = [
    { key: 'overview', label: t('teams.tabs.overview') },
    { key: 'members', label: t('teams.tabs.members') },
    { key: 'keys', label: t('teams.tabs.keys') },
    { key: 'usage', label: t('teams.tabs.usage') },
  ]
  if (isAdminOrOwner.value) {
    items.push({ key: 'billing', label: t('teams.tabs.billing') })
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

const teamBindableGroupOptions = computed<SelectOption[]>(() =>
  bindableGroups.value.map((g) => ({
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

const invitations = ref<TeamInvitation[]>([])
const invitationsLoading = ref(false)
const invitationsTotal = ref(0)
const invitationsPage = ref(1)
const invitationsPageSize = ref(10)
let invitationsReqSeq = 0

const memberColumns = computed<Column[]>(() => [
  { key: 'member', label: t('teams.members.columns.member') },
  { key: 'role', label: t('teams.members.columns.role') },
  { key: 'quota', label: t('teams.members.columns.quota') },
  { key: 'status', label: t('common.status') },
  { key: 'joined_at', label: t('teams.members.columns.joinedAt') },
  { key: 'actions', label: t('common.actions'), class: 'text-right' },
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
  if (!isAdminOrOwner.value) return false
  if (row.role === 'owner' || row.user_id === currentUserId.value) return false
  return true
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
  try {
    const items = await teamsAPI.listMembers(targetTeamId)
    if (seq !== membersReqSeq || teamId.value !== targetTeamId) return
    members.value = items
    membersLoaded.value = true
  } catch (err) {
    if (seq !== membersReqSeq || teamId.value !== targetTeamId) return
    appStore.showError(extractTeamErrorMessage(err, t('teams.members.loadFailed')))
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
    appStore.showError(extractTeamErrorMessage(err, t('teams.invitations.loadFailed')))
  } finally {
    if (seq === invitationsReqSeq) {
      invitationsLoading.value = false
    }
  }
}

const editingMember = ref<TeamMember | null>(null)
const savingMember = ref(false)
const memberEditForm = reactive<{ role: 'admin' | 'member'; status: 'active' | 'suspended'; quota_limit: string | number }>({
  role: 'member',
  status: 'active',
  quota_limit: '0',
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
}

async function handleSaveMember(): Promise<void> {
  if (!editingMember.value || savingMember.value) return
  savingMember.value = true
  try {
    const parsedQuota = Number.parseFloat(String(memberEditForm.quota_limit ?? '').trim())
    await teamsAPI.updateMember(teamId.value, editingMember.value.user_id, {
      role: memberEditForm.role,
      status: memberEditForm.status,
      quota_limit: Number.isFinite(parsedQuota) && parsedQuota >= 0 ? parsedQuota : 0,
    })
    appStore.showSuccess(t('teams.members.updated'))
    editingMember.value = null
    await loadMembers()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err, t('teams.members.updateFailed')))
  } finally {
    savingMember.value = false
  }
}

async function handleResetMemberQuota(row: TeamMember): Promise<void> {
  try {
    await teamsAPI.resetMemberQuota(teamId.value, row.user_id)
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
const inviteForm = reactive<{
  invite_type: 'direct' | 'link'
  invitee_email: string
  role: 'admin' | 'member'
  max_uses: string | number
  expires_in_hours: string | number
}>({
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
  return `${origin}/teams/invite/${encodeURIComponent(token)}`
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
  const inviteTypeSnapshot = inviteForm.invite_type
  const inviteRoleSnapshot = inviteForm.role
  creatingInvite.value = true
  try {
    const expires = Number.parseInt(String(inviteForm.expires_in_hours ?? '').trim(), 10)
    const maxUses = Number.parseInt(String(inviteForm.max_uses ?? '').trim(), 10)
    const created = await teamsAPI.createInvitation(targetTeamId, {
      invite_type: inviteTypeSnapshot,
      invitee_email: inviteTypeSnapshot === 'direct' ? inviteForm.invitee_email.trim() : undefined,
      role: inviteRoleSnapshot,
      max_uses: inviteTypeSnapshot === 'link' && Number.isFinite(maxUses) && maxUses > 0 ? maxUses : undefined,
      expires_in_hours: Number.isFinite(expires) && expires > 0 ? expires : undefined,
    })
    if (created.token && !isUnmounted) {
      if (visit === workspaceVisitSeq && teamId.value === targetTeamId) {
        createdInviteToken.value = created.token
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
const sessionPlaintexts = reactive<Record<number, string>>({})
let keysReqSeq = 0

const keyStatusOptions = computed<SelectOption[]>(() => [
  { value: '', label: t('teams.keys.allStatus'), icon: 'i-lucide-layers' },
  { value: 'active', label: t('common.active'), icon: 'i-lucide-circle-check', iconClass: 'text-emerald-500' },
  { value: 'inactive', label: t('common.inactive'), icon: 'i-lucide-circle-slash' },
])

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
    appStore.showError(extractTeamErrorMessage(err, t('teams.keys.loadFailed')))
  } finally {
    if (seq === keysReqSeq) {
      keysLoading.value = false
    }
  }
}

function handleKeysSearch(): void {
  keysPage.value = 1
  void loadTeamKeys()
}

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
  editingKey.value = null
  keyForm.name = ''
  keyForm.group_id = bindableGroups.value[0]?.id ?? null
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
      await teamsAPI.updateTeamAPIKey(targetTeamId, targetEditKey.id, payload)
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
          sessionPlaintexts[created.id] = created.key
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
        sessionPlaintexts[rotated.id] = rotated.key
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
  key: TeamAPIKey | null
  secret: string
  platform: GroupPlatform | null
  allowMessagesDispatch?: boolean
} | null>(null)

function openUseTeamKey(row: TeamAPIKey): void {
  const secret = sessionPlaintexts[row.id]
  if (!secret) {
    appStore.showInfo(t('teams.keys.useUnavailableHint'))
    return
  }
  useKeyModalState.value = {
    key: row,
    secret,
    platform: row.group?.platform ?? null,
    allowMessagesDispatch: row.group?.allow_messages_dispatch,
  }
}

function openUseDialogFromSecret(): void {
  if (!secretDialogKey.value) return
  useKeyModalState.value = {
    key: secretDialogKey.value,
    secret: secretDialogPlaintext.value,
    platform: secretDialogKey.value.group?.platform ?? null,
    allowMessagesDispatch: secretDialogKey.value.group?.allow_messages_dispatch,
  }
}

function handleAssignGroupFromUseModal(): void {
  const target = useKeyModalState.value?.key
  useKeyModalState.value = null
  if (target) openEditKeyModal(target)
}

// ==================== Usage & Attribution ====================
const usageSummary = ref<TeamUsageSummary | null>(null)
const memberBreakdown = ref<TeamMemberUsageItem[]>([])
const usageSummaryLoading = ref(false)
const usageLogs = ref<TeamUsageLog[]>([])
const usageLogsLoading = ref(false)
const usageLogsTotal = ref(0)
const usagePage = ref(1)
const usagePageSize = ref(20)
let usageSummaryReqSeq = 0
let usageLogsReqSeq = 0

const usageFilter = reactive<{
  start_date: string
  end_date: string
  user_id: number | null
  model: string
}>({
  start_date: '',
  end_date: '',
  user_id: null,
  model: '',
})

const topMemberBreakdown = computed(() =>
  [...memberBreakdown.value]
    .sort((a, b) => b.actual_cost - a.actual_cost)
    .slice(0, 5),
)

const usageMemberOptions = computed<SelectOption[]>(() => [
  { value: null, label: t('teams.usage.allMembers') },
  ...members.value.map((m) => ({
    value: m.user_id,
    label: m.username || m.email || `#${m.user_id}`,
  })),
])

const memberBreakdownColumns = computed<Column[]>(() => [
  { key: 'member', label: t('teams.usage.columns.member') },
  { key: 'requests', label: t('teams.usage.columns.requests'), class: 'text-right' },
  { key: 'tokens', label: t('teams.usage.columns.tokens'), class: 'text-right' },
  { key: 'actual_cost', label: t('teams.usage.columns.actualCost'), class: 'text-right' },
])

const usageLogColumns = computed<Column[]>(() => [
  { key: 'created_at', label: t('teams.usage.columns.time') },
  { key: 'user', label: t('teams.usage.columns.member') },
  { key: 'model', label: t('teams.usage.columns.model') },
  { key: 'api_key', label: t('teams.usage.columns.apiKey') },
  { key: 'tokens', label: t('teams.usage.columns.tokens'), class: 'text-right' },
  { key: 'actual_cost', label: t('teams.usage.columns.actualCost'), class: 'text-right' },
])

async function loadUsageSummary(): Promise<void> {
  const targetTeamId = teamId.value
  if (!targetTeamId) return
  const seq = ++usageSummaryReqSeq
  usageSummaryLoading.value = true
  try {
    const summary = await teamsAPI.getTeamUsageSummary(targetTeamId, {
      start_date: usageFilter.start_date || undefined,
      end_date: usageFilter.end_date || undefined,
    })
    if (seq !== usageSummaryReqSeq || teamId.value !== targetTeamId) return
    usageSummary.value = summary
    memberBreakdown.value = Array.isArray(summary?.members) ? summary.members : []
  } catch (err) {
    if (seq !== usageSummaryReqSeq || teamId.value !== targetTeamId) return
    appStore.showError(extractTeamErrorMessage(err, t('teams.usage.loadFailed')))
  } finally {
    if (seq === usageSummaryReqSeq) {
      usageSummaryLoading.value = false
    }
  }
}

async function loadUsageLogs(): Promise<void> {
  const targetTeamId = teamId.value
  if (!targetTeamId) return
  const seq = ++usageLogsReqSeq
  usageLogsLoading.value = true
  try {
    const res = await teamsAPI.getTeamUsage(targetTeamId, {
      page: usagePage.value,
      page_size: usagePageSize.value,
      user_id: usageFilter.user_id ?? undefined,
      model: usageFilter.model || undefined,
      start_date: usageFilter.start_date || undefined,
      end_date: usageFilter.end_date || undefined,
    })
    if (seq !== usageLogsReqSeq || teamId.value !== targetTeamId) return
    usageLogs.value = Array.isArray(res?.items) ? res.items : []
    usageLogsTotal.value = Number(res?.total ?? 0)
  } catch (err) {
    if (seq !== usageLogsReqSeq || teamId.value !== targetTeamId) return
    appStore.showError(extractTeamErrorMessage(err, t('teams.usage.loadFailed')))
  } finally {
    if (seq === usageLogsReqSeq) {
      usageLogsLoading.value = false
    }
  }
}

async function loadUsageTab(): Promise<void> {
  await Promise.all([
    loadUsageSummary(),
    loadUsageLogs(),
    membersLoaded.value ? Promise.resolve() : loadMembers(),
  ])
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

async function loadWalletLedger(): Promise<void> {
  const targetTeamId = teamId.value
  if (!targetTeamId || !isAdminOrOwner.value) return
  const seq = ++ledgerReqSeq
  ledgerLoading.value = true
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
    appStore.showError(extractTeamErrorMessage(err, t('teams.billing.loadLedgerFailed')))
  } finally {
    if (seq === ledgerReqSeq) {
      ledgerLoading.value = false
    }
  }
}

const depositDialogOpen = ref(false)
const withdrawDialogOpen = ref(false)
const depositDialogTeamId = ref<number | null>(null)
const withdrawDialogTeamId = ref<number | null>(null)
const depositRefId = ref('')
const withdrawRefId = ref('')
let depositDialogSession = 0
let withdrawDialogSession = 0
let transferReqSeq = 0
const transferringFunds = ref(false)
const depositForm = reactive<{ amount: string | number; note: string; password: string }>({ amount: '', note: '', password: '' })
const withdrawForm = reactive<{ amount: string | number; note: string; password: string }>({ amount: '', note: '', password: '' })
const depositVerificationRef = ref<FactorRef>(null)
const withdrawVerificationRef = ref<FactorRef>(null)

function createWalletTransferRefId(prefix: 'dep' | 'wd'): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return `${prefix}_${crypto.randomUUID()}`
  }
  return `${prefix}_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 10)}`
}

function openDepositDialog(): void {
  depositDialogSession += 1
  depositDialogTeamId.value = teamId.value
  depositRefId.value = createWalletTransferRefId('dep')
  depositForm.amount = ''
  depositForm.note = ''
  depositForm.password = ''
  depositDialogOpen.value = true
}

function closeDepositDialog(): void {
  depositDialogSession += 1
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
  if (!Number.isFinite(amount) || amount <= 0 || transferringFunds.value) return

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
      note: depositForm.note.trim() || undefined,
      ref_id: refId,
      password: !verification && depositForm.password ? depositForm.password : undefined,
      verification,
    })
    invalidateViewCache('user:teams')
    invalidateViewCache('user:billing')
    invalidateViewCache('user:dashboard')
    if (session === depositDialogSession) {
      depositDialogOpen.value = false
      depositDialogTeamId.value = null
      depositRefId.value = ''
    }
    appStore.showSuccess(t('teams.billing.depositSuccess'))
    if (!isUnmounted && visit === workspaceVisitSeq && teamId.value === targetTeamId) {
      await Promise.allSettled([
        loadTeamDetailOnly(targetTeamId, visit),
        loadWalletLedger(),
        authStore.refreshUser({ force: true }),
      ])
    } else {
      await authStore.refreshUser({ force: true }).catch(() => {})
    }
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err, t('teams.billing.depositFailed')))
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
  const amount = Number.parseFloat(String(withdrawForm.amount ?? '').trim())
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
        authStore.refreshUser({ force: true }),
      ])
    } else {
      await authStore.refreshUser({ force: true }).catch(() => {})
    }
  } catch (err) {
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
let settingsBaseline: SettingsFormState | null = null
const dirtySettingsFields = new Set<SettingsFormKey>()

const teamStatusOptions = computed<SelectOption[]>(() => [
  { value: 'active', label: t('teams.status.active'), icon: 'i-lucide-circle-check', iconClass: 'text-emerald-500' },
  { value: 'disabled', label: t('teams.status.disabled'), icon: 'i-lucide-ban', iconClass: 'text-error' },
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
  if (!preserveDirty || !settingsBaseline) {
    for (const key of SETTINGS_FORM_KEYS) {
      assignSettingsField(settingsForm, key, next[key])
    }
    settingsBaseline = { ...next }
    dirtySettingsFields.clear()
    return
  }

  for (const key of SETTINGS_FORM_KEYS) {
    if (!isSettingsFieldEqual(settingsForm[key], settingsBaseline[key])) {
      dirtySettingsFields.add(key)
    }
    if (!dirtySettingsFields.has(key)) {
      assignSettingsField(settingsForm, key, next[key])
      assignSettingsField(settingsBaseline, key, next[key])
    }
  }
}

let settingsSaveReqSeq = 0
let ownershipTransferReqSeq = 0

async function handleSaveSettings(): Promise<void> {
  if (!team.value || savingSettings.value) return
  const targetTeamId = teamId.value
  const name = settingsForm.name.trim()
  if (!name) return
  const visit = workspaceVisitSeq
  const saveSeq = ++settingsSaveReqSeq
  savingSettings.value = true
  try {
    const payload: UpdateTeamRequest = {
      name,
      description: settingsForm.description.trim(),
      allow_member_key_creation: settingsForm.allow_member_key_creation,
    }
    if (isOwner.value) {
      payload.max_members = Number.parseInt(String(settingsForm.max_members ?? '').trim(), 10) || undefined
      payload.max_api_keys = Number.parseInt(String(settingsForm.max_api_keys ?? '').trim(), 10) || undefined
      if (settingsForm.status !== team.value.status) {
        payload.status = settingsForm.status
      }
      const dailyRaw = String(settingsForm.daily_limit_usd ?? '').trim()
      if (!dailyRaw) {
        payload.clear_daily_limit = true
      } else {
        const val = Number.parseFloat(dailyRaw)
        if (Number.isFinite(val) && val >= 0) payload.daily_limit_usd = val
      }
      const monthlyRaw = String(settingsForm.monthly_limit_usd ?? '').trim()
      if (!monthlyRaw) {
        payload.clear_monthly_limit = true
      } else {
        const val = Number.parseFloat(monthlyRaw)
        if (Number.isFinite(val) && val >= 0) payload.monthly_limit_usd = val
      }
    }

    await teamsAPI.updateTeam(targetTeamId, payload)
    invalidateViewCache('user:teams')
    const isStillActiveVisit = !isUnmounted && visit === workspaceVisitSeq && teamId.value === targetTeamId
    if (isStillActiveVisit) {
      dirtySettingsFields.clear()
      settingsBaseline = null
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
  transferForm.target_user_id = transferCandidateOptions.value[0]?.value as number ?? null
  transferForm.password = ''
  transferDialogOpen.value = true
}

async function handleTransferOwnership(): Promise<void> {
  if (!transferForm.target_user_id || transferringOwnership.value) return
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
  dissolveDialogOpen.value = true
}

async function handleDissolveTeam(): Promise<void> {
  if (dissolving.value) return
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
      authStore.refreshUser({ force: true }),
    ])
    if (!isUnmounted && visit === workspaceVisitSeq) {
      await router.push('/teams')
    }
  } catch (err) {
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
  syncSettingsForm(detail, preserveDirtySettings)
  teamsStore.setActiveTeamId(detail.id)
}

async function ensureTabLoaded(tab: WorkspaceTab): Promise<void> {
  if (!team.value) return
  if (tab === 'overview') {
    await Promise.all([loadUsageSummary(), loadTeamKeys()])
  } else if (tab === 'members') {
    await Promise.all([loadMembers(), isAdminOrOwner.value ? loadTeamInvitations() : Promise.resolve()])
  } else if (tab === 'keys') {
    await loadTeamKeys()
  } else if (tab === 'usage') {
    await loadUsageTab()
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
  usageLogsReqSeq += 1
  ledgerReqSeq += 1

  team.value = null
  settingsBaseline = null
  dirtySettingsFields.clear()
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
  for (const keyId of Object.keys(sessionPlaintexts)) {
    delete sessionPlaintexts[Number(keyId)]
  }

  usageSummary.value = null
  memberBreakdown.value = []
  usageSummaryLoading.value = false
  usageLogs.value = []
  usageLogsTotal.value = 0
  usagePage.value = 1
  usageLogsLoading.value = false
  usageFilter.start_date = ''
  usageFilter.end_date = ''
  usageFilter.user_id = null
  usageFilter.model = ''

  ledgerItems.value = []
  ledgerTotal.value = 0
  ledgerPage.value = 1
  ledgerLoading.value = false

  depositDialogOpen.value = false
  withdrawDialogOpen.value = false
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

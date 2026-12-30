<template>
  <header class="glass sticky top-0 z-30 max-w-full border-b border-gray-200/50 dark:border-dark-700/50">
    <div
      ref="headerInnerRef"
      class="flex h-16 items-center justify-between gap-2 px-2 sm:px-4 md:px-6"
    >
      <!-- Left: Mobile Menu Toggle (never shrinks below lg) + Page Title -->
      <div class="flex shrink-0 items-center gap-2 sm:gap-4 lg:min-w-0 lg:shrink">
        <button
          @click="toggleMobileSidebar"
          class="btn-ghost btn-icon shrink-0 lg:hidden"
          :aria-label="t('common.toggleMenu')"
        >
          <Icon name="menu" size="md" />
        </button>

        <div class="hidden min-w-0 lg:block">
          <h1 class="truncate text-lg font-semibold text-gray-900 dark:text-white">
            {{ pageTitle }}
          </h1>
          <p v-if="pageDescription" class="truncate text-xs text-gray-500 dark:text-dark-400" :title="pageDescription">
            {{ pageDescription }}
          </p>
        </div>
      </div>

      <AnnouncementTicker v-if="user" @open="announcementBell?.openDetail($event)" />

      <!-- Right: Adaptive secondary tools + core priority tools (Notifications, Balance, More, Avatar) -->
      <div class="flex shrink-0 items-center gap-1 sm:gap-2.5">
        <!-- Public data shortcut: keep this discoverable without adding another
             primary navigation item to the admin sidebar. -->
        <router-link
          v-if="authStore.isAdmin && !isOverflowed('publicTransit')"
          to="/admin/public-transit"
          class="flex items-center gap-1.5 whitespace-nowrap rounded-lg px-2.5 py-1.5 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-dark-400 dark:hover:bg-dark-800 dark:hover:text-white"
        >
          <Icon name="globe" size="sm" />
          <span>{{ t('publicTransit.nav') }}</span>
        </router-link>
        <NewFeatureBadge
          v-if="authStore.isAdmin && !isOverflowed('publicTransit')"
          class="inline-flex shrink-0"
          :notice-id="NEW_FEATURE_NOTICES.publicTransit"
          :user-id="authStore.user?.id"
        />

        <!-- Docs Link -->
        <a
          v-if="docUrl && !isOverflowed('docs')"
          :href="docUrl"
          target="_blank"
          rel="noopener noreferrer"
          class="flex items-center gap-1.5 whitespace-nowrap rounded-lg px-2.5 py-1.5 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-dark-400 dark:hover:bg-dark-800 dark:hover:text-white"
        >
          <Icon name="book" size="sm" />
          <span>{{ t('nav.docs') }}</span>
        </a>

        <!-- Model Plaza Entry (icon only below sm) -->
        <router-link
          v-if="user && modelPlazaEnabled && !isOverflowed('modelPlaza')"
          :to="{ path: '/model-plaza', query: { embedded: '1' } }"
          :title="t('nav.modelPlaza')"
          :aria-label="t('nav.modelPlaza')"
          class="flex items-center gap-1.5 whitespace-nowrap rounded-lg px-2 py-1.5 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-dark-400 dark:hover:bg-dark-800 dark:hover:text-white sm:px-2.5"
        >
          <Icon name="grid" size="sm" />
          <span class="hidden sm:inline">{{ t('nav.modelPlaza') }}</span>
        </router-link>

        <!-- Subscription Progress (for users with active subscriptions; not mounted at all when the feature is off) -->
        <SubscriptionProgressMini
          v-if="user && subscriptionFeatureEnabled && !isOverflowed('subscription')"
          @active-change="handleActiveSubscriptionsChange"
        />

        <ThemePicker v-if="!isOverflowed('theme')" />

        <!-- Language Switcher -->
        <LocaleSwitcher v-if="!isOverflowed('locale')" />

        <!-- Core Priority 1: Announcement Bell -->
        <AnnouncementBell v-if="user" ref="announcementBell" />

        <!-- Core Priority 2: Balance Display (always prioritized across mobile and desktop) -->
        <div
          v-if="user"
          class="group relative flex items-center gap-1.5 rounded-xl bg-primary-50 px-2.5 py-1 dark:bg-primary-900/20 sm:gap-2 sm:px-3 sm:py-1.5"
        >
          <svg
            class="hidden h-4 w-4 shrink-0 text-primary-600 dark:text-primary-400 sm:block"
            fill="none"
            viewBox="0 0 24 24"
            stroke="currentColor"
            stroke-width="1.5"
          >
            <path
              stroke-linecap="round"
              stroke-linejoin="round"
              d="M2.25 18.75a60.07 60.07 0 0115.797 2.101c.727.198 1.453-.342 1.453-1.096V18.75M3.75 4.5v.75A.75.75 0 013 6h-.75m0 0v-.375c0-.621.504-1.125 1.125-1.125H20.25M2.25 6v9m18-10.5v.75c0 .414.336.75.75.75h.75m-1.5-1.5h.375c.621 0 1.125.504 1.125 1.125v9.75c0 .621-.504 1.125-1.125 1.125h-.375m1.5-1.5H21a.75.75 0 00-.75.75v.75m0 0H3.75m0 0h-.375a1.125 1.125 0 01-1.125-1.125V15m1.5 1.5v-.75A.75.75 0 003 15h-.75M15 10.5a3 3 0 11-6 0 3 3 0 016 0zm3 0h.008v.008H18V10.5zm-12 0h.008v.008H6V10.5z"
            />
          </svg>
          <span class="max-w-[96px] truncate text-xs font-semibold text-primary-700 dark:text-primary-300 sm:max-w-none sm:text-sm" data-testid="header-balance">
            {{ formatHeaderMoney(availableBalance) }}
          </span>
          <span
            v-if="frozenBalance > 0 && showInlineFrozenBadge"
            class="whitespace-nowrap rounded-full bg-amber-100 px-1.5 py-0.5 text-xs font-medium text-amber-700 dark:bg-amber-900/40 dark:text-amber-200"
          >
            {{ balanceFrozenLabel }}
          </span>
          <div
            class="pointer-events-none absolute right-0 top-full mt-2 hidden w-56 rounded-lg border border-gray-200 bg-white p-3 text-xs shadow-lg group-hover:block dark:border-dark-700 dark:bg-dark-800"
          >
            <div class="flex items-center justify-between">
              <span class="text-gray-500 dark:text-dark-400">{{ balanceAvailableText }}</span>
              <span class="font-medium text-gray-900 dark:text-white">{{ formatHeaderMoney(availableBalance) }}</span>
            </div>
            <div class="mt-2 flex items-center justify-between">
              <span class="text-gray-500 dark:text-dark-400">{{ balanceFrozenText }}</span>
              <span class="font-medium text-amber-700 dark:text-amber-200">{{ formatHeaderMoney(frozenBalance) }}</span>
            </div>
            <div class="mt-2 border-t border-gray-100 pt-2 dark:border-dark-700">
              <div class="flex items-center justify-between">
                <span class="text-gray-500 dark:text-dark-400">{{ balanceTotalText }}</span>
                <span class="font-semibold text-gray-900 dark:text-white">{{ formatHeaderMoney(totalBalance) }}</span>
              </div>
            </div>
          </div>
        </div>

        <!-- Overflow "More" Menu (auto-appears when secondary tools exceed available width) -->
        <div v-if="hasOverflowTools" class="relative" ref="moreMenuRef">
          <button
            type="button"
            data-testid="header-more-button"
            class="btn-ghost btn-icon relative shrink-0"
            :aria-label="t('common.more')"
            :title="t('common.more')"
            aria-haspopup="menu"
            :aria-expanded="moreMenuOpen"
            @click.stop="toggleMoreMenu"
          >
            <Icon name="more" size="md" />
            <span
              v-if="authStore.isAdmin && isOverflowed('publicTransit')"
              class="absolute right-1.5 top-1.5 h-1.5 w-1.5 rounded-full bg-amber-500"
              aria-hidden="true"
            />
          </button>

          <!-- Headless popover hosts anchored to More button -->
          <ThemePicker v-if="isOverflowed('theme')" ref="themePickerHostRef" hide-trigger />
          <SubscriptionProgressMini
            v-if="user && subscriptionFeatureEnabled && isOverflowed('subscription')"
            ref="subscriptionHostRef"
            hide-trigger
            @active-change="handleActiveSubscriptionsChange"
          />

          <transition name="dropdown">
            <div
              v-if="moreMenuOpen"
              data-testid="header-more-menu"
              role="menu"
              class="dropdown fixed right-2 top-16 z-50 mt-1 w-64 max-w-[calc(100vw-1rem)] sm:absolute sm:right-0 sm:top-full"
            >
              <div class="py-1">
                <!-- Admin-only Public Data Shortcut -->
                <router-link
                  v-if="authStore.isAdmin && isOverflowed('publicTransit')"
                  to="/admin/public-transit"
                  role="menuitem"
                  data-testid="more-item-public-transit"
                  class="dropdown-item justify-between"
                  @click="closeMoreMenu"
                >
                  <span class="flex min-w-0 items-center gap-2">
                    <Icon name="globe" size="sm" class="shrink-0" />
                    <span class="truncate">{{ t('publicTransit.nav') }}</span>
                  </span>
                  <NewFeatureBadge
                    class="shrink-0"
                    :notice-id="NEW_FEATURE_NOTICES.publicTransit"
                    :user-id="authStore.user?.id"
                  />
                </router-link>

                <!-- Docs Link -->
                <a
                  v-if="docUrl && isOverflowed('docs')"
                  :href="docUrl"
                  target="_blank"
                  rel="noopener noreferrer"
                  role="menuitem"
                  data-testid="more-item-docs"
                  class="dropdown-item"
                  @click="closeMoreMenu"
                >
                  <Icon name="book" size="sm" class="shrink-0" />
                  <span class="truncate">{{ t('nav.docs') }}</span>
                </a>

                <!-- Model Plaza -->
                <router-link
                  v-if="user && modelPlazaEnabled && isOverflowed('modelPlaza')"
                  :to="{ path: '/model-plaza', query: { embedded: '1' } }"
                  role="menuitem"
                  data-testid="more-item-model-plaza"
                  class="dropdown-item"
                  @click="closeMoreMenu"
                >
                  <Icon name="grid" size="sm" class="shrink-0" />
                  <span class="truncate">{{ t('nav.modelPlaza') }}</span>
                </router-link>

                <!-- Subscription Progress -->
                <button
                  v-if="user && subscriptionFeatureEnabled && activeSubscriptionCount > 0 && isOverflowed('subscription')"
                  type="button"
                  role="menuitem"
                  data-testid="more-item-subscription"
                  class="dropdown-item w-full justify-between"
                  @click.stop="openOverflowSubscriptions"
                >
                  <span class="flex min-w-0 items-center gap-2">
                    <Icon name="creditCard" size="sm" class="shrink-0 text-purple-600 dark:text-purple-400" />
                    <span class="truncate">{{ t('subscriptionProgress.title') }}</span>
                  </span>
                  <span class="shrink-0 rounded-full bg-purple-100 px-1.5 py-0.5 text-xs font-medium text-purple-700 dark:bg-purple-900/40 dark:text-purple-300">
                    {{ activeSubscriptionCount }}
                  </span>
                </button>

                <!-- Theme Picker Trigger -->
                <button
                  v-if="isOverflowed('theme')"
                  type="button"
                  role="menuitem"
                  data-testid="more-item-theme"
                  class="dropdown-item w-full justify-between"
                  @click.stop="openOverflowThemePicker"
                >
                  <span class="flex min-w-0 items-center gap-2">
                    <Icon name="sun" size="sm" class="shrink-0" />
                    <span class="truncate">{{ themePickerLabel }}</span>
                  </span>
                  <Icon name="chevronRight" size="xs" class="shrink-0 text-gray-400" />
                </button>

                <!-- Language Switcher Section -->
                <div
                  v-if="isOverflowed('locale')"
                  data-testid="more-item-locale"
                  class="mt-1 border-t border-gray-100 px-3 pb-1.5 pt-2 dark:border-dark-700"
                >
                  <div class="mb-1.5 px-1 text-[11px] font-medium text-gray-500 dark:text-dark-400">
                    {{ languageLabel }}
                  </div>
                  <div class="flex flex-wrap gap-1.5">
                    <button
                      v-for="item in availableLocales"
                      :key="item.code"
                      type="button"
                      role="menuitemradio"
                      :aria-checked="item.code === locale"
                      :disabled="localeSwitching"
                      class="inline-flex items-center gap-1 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors"
                      :class="item.code === locale
                        ? 'border-primary-500 bg-primary-50 text-primary-700 dark:border-primary-500/60 dark:bg-primary-900/30 dark:text-primary-300'
                        : 'border-gray-200 text-gray-600 hover:bg-gray-100 dark:border-dark-600 dark:text-dark-300 dark:hover:bg-dark-700'"
                      @click.stop="selectOverflowLocale(item.code)"
                    >
                      <span v-if="item.flag" aria-hidden="true">{{ item.flag }}</span>
                      <span>{{ item.name }}</span>
                      <Icon v-if="item.code === locale" name="check" size="xs" />
                    </button>
                  </div>
                </div>
              </div>
            </div>
          </transition>
        </div>

        <!-- Core Priority 3: User Dropdown (Avatar always visible) -->
        <div v-if="user" class="relative" ref="dropdownRef">
          <button
            @click="toggleDropdown"
            class="flex items-center gap-2 rounded-xl p-1.5 transition-colors hover:bg-gray-100 dark:hover:bg-dark-800"
            :aria-label="t('common.userMenu')"
          >
            <div class="flex h-8 w-8 shrink-0 items-center justify-center overflow-hidden rounded-xl bg-gradient-to-br from-primary-500 to-primary-600 text-sm font-medium text-white shadow-sm">
              <img
                v-if="avatarUrl"
                :src="avatarUrl"
                :alt="displayName"
                class="h-full w-full object-cover"
              >
              <span v-else>{{ userInitials }}</span>
            </div>
            <div v-if="showUserMeta" class="hidden text-left md:block">
              <div class="max-w-[120px] truncate text-sm font-medium text-gray-900 dark:text-white">
                {{ displayName }}
              </div>
              <div class="text-xs text-gray-500 dark:text-dark-400">
                {{ t('admin.users.roles.' + user.role) }}
              </div>
            </div>
            <Icon v-if="showUserMeta" name="chevronDown" size="sm" class="hidden text-gray-400 md:block" />
          </button>

          <!-- Dropdown Menu -->
          <transition name="dropdown">
            <div v-if="dropdownOpen" class="dropdown right-0 mt-2 w-56">
              <!-- User Info -->
              <div class="border-b border-gray-100 px-4 py-3 dark:border-dark-700">
                <div class="text-sm font-medium text-gray-900 dark:text-white">
                  {{ displayName }}
                </div>
                <div class="text-xs text-gray-500 dark:text-dark-400">{{ user.email }}</div>
                <div class="mt-2 flex items-center gap-2">
                  <button
                    type="button"
                    :aria-label="t('common.copyUserId', { id: user.id })"
                    :title="t('common.copyUserId', { id: user.id })"
                    class="inline-flex min-w-0 items-center gap-1.5 rounded text-xs text-gray-500 transition-colors hover:text-primary-600 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 dark:text-dark-400 dark:hover:text-primary-400"
                    @click="copyToClipboard(String(user.id))"
                  >
                    <span>{{ t('common.userId') }}: {{ user.id }}</span>
                    <Icon name="copy" size="sm" class="shrink-0" aria-hidden="true" />
                  </button>
                  <NewFeatureBadge
                    v-if="authStore.isAdmin"
                    :notice-id="NEW_FEATURE_NOTICES.userIdCopy"
                    :user-id="user.id"
                  />
                </div>
              </div>

              <!-- Balance details (shown when frozen badge is folded or on compact mobile) -->
              <div
                v-if="frozenBalance > 0 && !showInlineFrozenBadge"
                class="border-b border-gray-100 px-4 py-2 dark:border-dark-700"
              >
                <div class="text-xs text-gray-500 dark:text-dark-400">
                  {{ t('common.balance') }}
                </div>
                <div class="text-sm font-semibold text-primary-600 dark:text-primary-400">
                  {{ formatHeaderMoney(availableBalance) }}
                </div>
                <div class="mt-1 text-xs text-amber-600 dark:text-amber-300">
                  {{ balanceFrozenText }} {{ formatHeaderMoney(frozenBalance) }}
                </div>
              </div>
              <div v-else class="border-b border-gray-100 px-4 py-2 dark:border-dark-700 sm:hidden">
                <div class="text-xs text-gray-500 dark:text-dark-400">
                  {{ t('common.balance') }}
                </div>
                <div class="text-sm font-semibold text-primary-600 dark:text-primary-400">
                  {{ formatHeaderMoney(availableBalance) }}
                </div>
                <div v-if="frozenBalance > 0" class="mt-1 text-xs text-amber-600 dark:text-amber-300">
                  {{ balanceFrozenText }} {{ formatHeaderMoney(frozenBalance) }}
                </div>
              </div>

              <div class="py-1">
                <router-link to="/profile" @click="closeDropdown" class="dropdown-item">
                  <Icon name="user" size="sm" />
                  {{ t('nav.profile') }}
                </router-link>

                <router-link to="/keys" @click="closeDropdown" class="dropdown-item">
                  <Icon name="key" size="sm" />
                  {{ t('nav.apiKeys') }}
                </router-link>

                <div v-if="yesterdaySiteRank" class="dropdown-item" data-testid="yesterday-site-rank">
                  <Icon name="trophy" size="sm" aria-hidden="true" />
                  <span>{{ t('common.yesterdaySiteRank', { rank: yesterdaySiteRank.rank }) }}</span>
                </div>

                <a
                  v-if="authStore.isAdmin"
                  href="https://github.com/Wei-Shaw/sub2api"
                  target="_blank"
                  rel="noopener noreferrer"
                  @click="closeDropdown"
                  class="dropdown-item"
                >
                  <svg class="h-4 w-4" fill="currentColor" viewBox="0 0 24 24">
                    <path
                      fill-rule="evenodd"
                      clip-rule="evenodd"
                      d="M12 2C6.477 2 2 6.477 2 12c0 4.42 2.865 8.17 6.839 9.49.5.092.682-.217.682-.482 0-.237-.008-.866-.013-1.7-2.782.604-3.369-1.34-3.369-1.34-.454-1.156-1.11-1.464-1.11-1.464-.908-.62.069-.608.069-.608 1.003.07 1.531 1.03 1.531 1.03.892 1.529 2.341 1.087 2.91.831.092-.646.35-1.086.636-1.336-2.22-.253-4.555-1.11-4.555-4.943 0-1.091.39-1.984 1.029-2.683-.103-.253-.446-1.27.098-2.647 0 0 .84-.269 2.75 1.025A9.578 9.578 0 0112 6.836c.85.004 1.705.114 2.504.336 1.909-1.294 2.747-1.025 2.747-1.025.546 1.377.203 2.394.1 2.647.64.699 1.028 1.592 1.028 2.683 0 3.842-2.339 4.687-4.566 4.935.359.309.678.919.678 1.852 0 1.336-.012 2.415-.012 2.743 0 .267.18.578.688.48C19.138 20.167 22 16.418 22 12c0-5.523-4.477-10-10-10z"
                    />
                  </svg>
                  {{ t('nav.github') }}
                </a>

              </div>

              <!-- Contact Support (only show if configured) -->
              <div
                v-if="contactInfo"
                class="border-t border-gray-100 px-4 py-2.5 dark:border-dark-700"
              >
                <div class="flex items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
                  <svg
                    class="h-3.5 w-3.5 flex-shrink-0"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                    stroke-width="1.5"
                  >
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      d="M20.25 8.511c.884.284 1.5 1.128 1.5 2.097v4.286c0 1.136-.847 2.1-1.98 2.193-.34.027-.68.052-1.02.072v3.091l-3-3c-1.354 0-2.694-.055-4.02-.163a2.115 2.115 0 01-.825-.242m9.345-8.334a2.126 2.126 0 00-.476-.095 48.64 48.64 0 00-8.048 0c-1.131.094-1.976 1.057-1.976 2.192v4.286c0 .837.46 1.58 1.155 1.951m9.345-8.334V6.637c0-1.621-1.152-3.026-2.76-3.235A48.455 48.455 0 0011.25 3c-2.115 0-4.198.137-6.24.402-1.608.209-2.76 1.614-2.76 3.235v6.226c0 1.621 1.152 3.026 2.76 3.235.577.075 1.157.14 1.74.194V21l4.155-4.155"
                    />
                  </svg>
                  <span>{{ t('common.contactSupport') }}:</span>
                  <span class="font-medium text-gray-700 dark:text-gray-300">{{
                    contactInfo
                  }}</span>
                </div>
              </div>

              <div v-if="showOnboardingButton" class="border-t border-gray-100 py-1 dark:border-dark-700">
                <button @click="handleReplayGuide" class="dropdown-item w-full">
                  <svg class="h-4 w-4" fill="currentColor" viewBox="0 0 24 24">
                    <path
                      d="M12 2a10 10 0 100 20 10 10 0 000-20zm0 14a1 1 0 110 2 1 1 0 010-2zm1.07-7.75c0-.6-.49-1.25-1.32-1.25-.7 0-1.22.4-1.43 1.02a1 1 0 11-1.9-.62A3.41 3.41 0 0111.8 5c2.02 0 3.25 1.4 3.25 2.9 0 2-1.83 2.55-2.43 3.12-.43.4-.47.75-.47 1.23a1 1 0 01-2 0c0-1 .16-1.82 1.1-2.7.69-.64 1.82-1.05 1.82-2.06z"
                    />
                  </svg>
                  {{ $t('onboarding.restartTour') }}
                </button>
              </div>

              <div class="border-t border-gray-100 py-1 dark:border-dark-700">
                <button
                  @click="handleLogout"
                  class="dropdown-item w-full text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-900/20"
                >
                  <svg
                    class="h-4 w-4"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                    stroke-width="1.5"
                  >
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      d="M15.75 9V5.25A2.25 2.25 0 0013.5 3h-6a2.25 2.25 0 00-2.25 2.25v13.5A2.25 2.25 0 007.5 21h6a2.25 2.25 0 002.25-2.25V15M12 9l-3 3m0 0l3 3m-3-3h12.75"
                    />
                  </svg>
                  {{ t('nav.logout') }}
                </button>
              </div>
            </div>
          </transition>
        </div>
      </div>
    </div>
  </header>
</template>

<script setup lang="ts">
import ThemePicker from './ThemePicker.vue'
import { ref, computed, nextTick, onMounted, onBeforeUnmount } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAppStore, useAuthStore, useOnboardingStore } from '@/stores'
import { settlementSymbol } from '@/utils/settlementCurrency'
import { useAdminSettingsStore } from '@/stores/adminSettings'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import SubscriptionProgressMini from '@/components/common/SubscriptionProgressMini.vue'
import AnnouncementBell from '@/components/common/AnnouncementBell.vue'
import AnnouncementTicker from '@/components/common/AnnouncementTicker.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import Icon from '@/components/icons/Icon.vue'
import { useCustomerSummary } from '@/composables/useCustomerSummary'
import { useClipboard } from '@/composables/useClipboard'
import { setLocale, availableLocales } from '@/i18n'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { sanitizeUrl } from '@/utils/url'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'
import { resolveRouteMetaKeys } from '@/router/title'
import { resolveSiteBillingMode } from '@/utils/siteBillingMode'
import { getCustomMenuLabel } from '@/utils/customMenu'

type SecondaryToolKey =
  | 'theme'
  | 'locale'
  | 'subscription'
  | 'modelPlaza'
  | 'docs'
  | 'publicTransit'

const router = useRouter()
const route = useRoute()
const { t, locale } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const adminSettingsStore = useAdminSettingsStore()
const onboardingStore = useOnboardingStore()
const { copyToClipboard } = useClipboard()

const headerInnerRef = ref<HTMLElement | null>(null)
const moreMenuRef = ref<HTMLElement | null>(null)
const announcementBell = ref<InstanceType<typeof AnnouncementBell> | null>(null)
const themePickerHostRef = ref<InstanceType<typeof ThemePicker> | null>(null)
const subscriptionHostRef = ref<InstanceType<typeof SubscriptionProgressMini> | null>(null)
const dropdownOpen = ref(false)
const moreMenuOpen = ref(false)
const localeSwitching = ref(false)
const activeSubscriptionCount = ref(0)
const headerInnerWidth = ref(0)
const viewportWidth = ref(typeof window !== 'undefined' ? window.innerWidth : 0)
let headerResizeObserver: ResizeObserver | null = null
// Share the dashboard and billing snapshot so opening the menu never starts a ranking query.
const { stats: customerSummary, refresh: refreshCustomerSummary } = useCustomerSummary()
const beijingCalendar = new Intl.DateTimeFormat('en-CA', { timeZone: 'Asia/Shanghai', year: 'numeric', month: '2-digit', day: '2-digit' })
const yesterdaySiteRank = computed(() => {
  const entry = customerSummary.value?.yesterday_site_rank
  if (!dropdownOpen.value || !entry || !Number.isSafeInteger(entry.rank) || entry.rank <= 0) return null
  const parts = beijingCalendar.formatToParts(Date.now() - 86_400_000)
  const part = (type: string) => parts.find(p => p.type === type)?.value
  return entry.day === `${part('year')}-${part('month')}-${part('day')}` ? entry : null
})
const user = computed(() => authStore.user)
const dropdownRef = ref<HTMLElement | null>(null)
const contactInfo = computed(() => appStore.contactInfo)
const docUrl = computed(() => sanitizeUrl(appStore.docUrl))
const modelPlazaEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.modelPlaza))
const avatarUrl = computed(() => user.value?.avatar_url?.trim() || '')
const availableBalance = computed(() => Number(user.value?.balance || 0))
const frozenBalance = computed(() => Number(user.value?.frozen_balance || 0))
const totalBalance = computed(() => availableBalance.value + frozenBalance.value)
const balanceAvailableText = computed(() => t('common.availableBalance') === 'common.availableBalance' ? '可用余额' : t('common.availableBalance'))
const balanceFrozenText = computed(() => t('common.frozenBalance') === 'common.frozenBalance' ? '冻结金额' : t('common.frozenBalance'))
const balanceTotalText = computed(() => t('common.totalBalance') === 'common.totalBalance' ? '总余额' : t('common.totalBalance'))
const balanceFrozenLabel = computed(() => `${balanceFrozenText.value} ${formatHeaderMoney(frozenBalance.value)}`)

// 只在标准模式的管理员下显示新手引导按钮
const showOnboardingButton = computed(() => {
  return !authStore.isSimpleMode && user.value?.role === 'admin'
})

const userInitials = computed(() => {
  if (!user.value) return ''
  // Prefer username, fallback to email
  if (user.value.username) {
    return user.value.username.substring(0, 2).toUpperCase()
  }
  if (user.value.email) {
    // Get the part before @ and take first 2 chars
    const localPart = user.value.email.split('@')[0]
    return localPart.substring(0, 2).toUpperCase()
  }
  return ''
})

const displayName = computed(() => {
  if (!user.value) return ''
  return user.value.username || user.value.email?.split('@')[0] || ''
})

// 订阅功能关闭时不挂载顶栏订阅徽章（组件 onMounted 会拉取订阅接口）。
const subscriptionFeatureEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.subscription))
const isZh = computed(() => locale.value.startsWith('zh'))
const themePickerLabel = computed(() => (isZh.value ? '外观与主题' : 'Appearance & theme'))
const languageLabel = computed(() => (isZh.value ? '切换语言' : 'Language'))

/**
 * Adaptive header toolbar budget:
 * - Protects the mobile menu toggle (<1024px) from ever being collapsed or covered.
 * - Prioritizes Notification Bell, Balance, and User Avatar in the header row.
 * - Moves overflowing secondary tools into the "More" dropdown based on actual header width.
 * - When headerInnerWidth === 0 (SSR / unmeasured jsdom), keeps all tools inline by default.
 */
const adaptiveLayout = computed(() => {
  const containerW = headerInnerWidth.value
  const vpW = viewportWidth.value || containerW
  if (containerW <= 0) {
    return {
      overflowSet: new Set<SecondaryToolKey>(),
      showUserMeta: true,
      showInlineFrozenBadge: true,
    }
  }

  const isDesktopLg = vpW >= 1024
  const isSm = vpW >= 640
  const isMd = vpW >= 768
  const hPad = isMd ? 48 : isSm ? 32 : 16
  const gap = isSm ? 10 : 4
  const leftReserve = !isDesktopLg ? 52 : pageTitle.value ? 148 : 0
  const rightBudget = Math.max(0, containerW - hPad - leftReserve - 8)

  const hasUser = Boolean(user.value)
  const balanceTextLen = formatHeaderMoney(availableBalance.value).length
  const balanceBaseW = hasUser
    ? Math.max(72, Math.min(132, balanceTextLen * 9 + (isSm ? 52 : 22)))
    : 0
  const bellW = hasUser ? 36 : 0
  const avatarW = hasUser ? 44 : 0
  const coreCount = hasUser ? 3 : 0
  const coreUsed = bellW + balanceBaseW + avatarW + Math.max(0, coreCount - 1) * gap

  const userMetaW =
    hasUser && isMd ? Math.min(156, Math.max(108, displayName.value.length * 8 + 44)) : 0
  const frozenBadgeW = hasUser && frozenBalance.value > 0 && isSm ? 120 : 0

  // Ordered from highest priority (stays inline longest) to lowest priority (folds into More first).
  const activeSecondary: Array<{ key: SecondaryToolKey; width: number }> = [
    { key: 'theme', width: 40 },
    { key: 'locale', width: isSm ? 78 : 56 },
  ]
  if (hasUser && subscriptionFeatureEnabled.value && activeSubscriptionCount.value > 0) {
    activeSecondary.push({ key: 'subscription', width: 90 })
  }
  if (hasUser && modelPlazaEnabled.value) {
    activeSecondary.push({ key: 'modelPlaza', width: isSm ? 102 : 40 })
  }
  if (docUrl.value) {
    activeSecondary.push({ key: 'docs', width: 82 })
  }
  if (authStore.isAdmin) {
    activeSecondary.push({ key: 'publicTransit', width: 164 })
  }

  const totalSecondaryW = activeSecondary.reduce((sum, item) => sum + item.width + gap, 0)
  if (coreUsed + userMetaW + frozenBadgeW + totalSecondaryW <= rightBudget) {
    return {
      overflowSet: new Set<SecondaryToolKey>(),
      showUserMeta: userMetaW > 0,
      showInlineFrozenBadge: frozenBadgeW > 0,
    }
  }

  const moreBtnW = 40 + gap
  let avail = rightBudget - coreUsed - moreBtnW
  let showUserMeta = false
  if (userMetaW > 0 && avail >= userMetaW + 140) {
    showUserMeta = true
    avail -= userMetaW
  }

  const overflowSet = new Set<SecondaryToolKey>()
  for (const item of activeSecondary) {
    const need = item.width + gap
    if (avail >= need) {
      avail -= need
    } else {
      overflowSet.add(item.key)
    }
  }

  let showInlineFrozenBadge = false
  if (frozenBadgeW > 0 && avail >= frozenBadgeW) {
    showInlineFrozenBadge = true
    avail -= frozenBadgeW
  }

  return { overflowSet, showUserMeta, showInlineFrozenBadge }
})

const hasOverflowTools = computed(() => adaptiveLayout.value.overflowSet.size > 0)
const showUserMeta = computed(() => adaptiveLayout.value.showUserMeta)
const showInlineFrozenBadge = computed(() => adaptiveLayout.value.showInlineFrozenBadge)

function isOverflowed(key: SecondaryToolKey): boolean {
  return adaptiveLayout.value.overflowSet.has(key)
}

function handleActiveSubscriptionsChange(count: number) {
  activeSubscriptionCount.value = count
}

function updateHeaderMetrics() {
  if (typeof window !== 'undefined') {
    viewportWidth.value = window.innerWidth
  }
  if (headerInnerRef.value) {
    const measured = Math.round(headerInnerRef.value.clientWidth)
    if (measured > 0) {
      headerInnerWidth.value = measured
    }
  }
}

// /purchase 的标题/描述随站点计费模式切换，与 document.title 共用同一解析。
const routeMetaKeys = computed(() => resolveRouteMetaKeys(route, {
  billingMode: resolveSiteBillingMode(appStore.cachedPublicSettings),
}))

const pageTitle = computed(() => {
  // For custom pages, use the menu item's label instead of generic "自定义页面"
  if (route.name === 'CustomPage') {
    const id = route.params.id as string
    const publicItems = appStore.cachedPublicSettings?.custom_menu_items ?? []
    const menuItem = publicItems.find((item) => item.id === id)
      ?? (authStore.isAdmin ? adminSettingsStore.customMenuItems.find((item) => item.id === id) : undefined)
    if (menuItem) return getCustomMenuLabel(menuItem, locale.value)
  }
  const titleKey = routeMetaKeys.value.titleKey
  if (titleKey) {
    return t(titleKey)
  }
  return (route.meta.title as string) || ''
})

const pageDescription = computed(() => {
  const descKey = routeMetaKeys.value.descriptionKey
  if (descKey) {
    return t(descKey)
  }
  return (route.meta.description as string) || ''
})

function toggleMobileSidebar() {
  appStore.toggleMobileSidebar()
}

function toggleDropdown() {
  dropdownOpen.value = !dropdownOpen.value
  if (dropdownOpen.value) {
    moreMenuOpen.value = false
  }
}

function closeDropdown() {
  dropdownOpen.value = false
}

function toggleMoreMenu() {
  moreMenuOpen.value = !moreMenuOpen.value
  if (moreMenuOpen.value) {
    dropdownOpen.value = false
  }
}

function closeMoreMenu() {
  moreMenuOpen.value = false
}

function openOverflowThemePicker() {
  closeMoreMenu()
  void nextTick(() => {
    themePickerHostRef.value?.openPicker()
  })
}

function openOverflowSubscriptions() {
  closeMoreMenu()
  void nextTick(() => {
    subscriptionHostRef.value?.openTooltip()
  })
}

async function selectOverflowLocale(code: string) {
  if (localeSwitching.value || code === locale.value) {
    closeMoreMenu()
    return
  }
  localeSwitching.value = true
  try {
    await setLocale(code)
    closeMoreMenu()
    window.location.reload()
  } finally {
    localeSwitching.value = false
  }
}

async function handleLogout() {
  closeDropdown()
  try {
    await authStore.logout()
  } catch (error) {
    // Ignore logout errors - still redirect to login
    console.error('Logout error:', error)
  }
  await router.push('/login')
}

function handleReplayGuide() {
  closeDropdown()
  onboardingStore.replay()
}

function formatHeaderMoney(value: number) {
  const symbol = settlementSymbol(appStore.cachedPublicSettings?.billing_settlement_currency)
  if (!Number.isFinite(value)) return `${symbol}0.00`
  return `${symbol}${value.toFixed(2)}`
}

function handleClickOutside(event: MouseEvent) {
  const target = event.target as Node
  if (dropdownRef.value && !dropdownRef.value.contains(target)) {
    closeDropdown()
  }
  if (moreMenuRef.value && !moreMenuRef.value.contains(target)) {
    closeMoreMenu()
  }
}

function handleKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    closeDropdown()
    closeMoreMenu()
  }
}

onMounted(() => {
  document.addEventListener('click', handleClickOutside)
  window.addEventListener('keydown', handleKeydown)
  window.addEventListener('resize', updateHeaderMetrics)
  updateHeaderMetrics()
  if (typeof ResizeObserver !== 'undefined' && headerInnerRef.value) {
    headerResizeObserver = new ResizeObserver(() => {
      updateHeaderMetrics()
    })
    headerResizeObserver.observe(headerInnerRef.value)
  }
  if (user.value && !authStore.isAdmin && !authStore.isSimpleMode && !appStore.backendModeEnabled) {
    void refreshCustomerSummary()
  }
})

onBeforeUnmount(() => {
  document.removeEventListener('click', handleClickOutside)
  window.removeEventListener('keydown', handleKeydown)
  window.removeEventListener('resize', updateHeaderMetrics)
  headerResizeObserver?.disconnect()
  headerResizeObserver = null
})
</script>

<style scoped>
.dropdown-enter-active,
.dropdown-leave-active {
  transition: all 0.2s ease;
}

.dropdown-enter-from,
.dropdown-leave-to {
  opacity: 0;
  transform: scale(0.95) translateY(-4px);
}
</style>

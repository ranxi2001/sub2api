import { loadLocaleScopes } from '@/i18n'
import { resolveRouteLocaleScopes } from '@/i18n/scopes'
import { settingsLocation } from '@/utils/settingsSearch'
/**
 * Vue Router configuration for Sub2API frontend
 * Defines all application routes with lazy loading and navigation guards
 */

import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import { useAdminSettingsStore } from '@/stores/adminSettings'
import { useAdminComplianceStore } from '@/stores/adminCompliance'
import { useNavigationLoadingState } from '@/composables/useNavigationLoading'
import { useRoutePrefetch } from '@/composables/useRoutePrefetch'
import { getSetupStatus } from '@/api/setup'
import { resolveCompletedSetupRedirectPath } from './setupRedirect'
import { resolveRouteDocumentTitle } from './title'
import { isLegacyRedeemNavigation, redirectLegacyRedeem } from './legacyRedeemRedirect'

/**
 * Route definitions with lazy loading
 */
const routes: RouteRecordRaw[] = [
  // ==================== Setup Routes ====================
  {
    path: '/setup',
    name: 'Setup',
    component: () => import('@/views/setup/SetupWizardView.vue'),
    meta: {
      requiresAuth: false,
      title: 'Setup'
    }
  },

  // ==================== Public Routes ====================
  {
    path: '/home',
    name: 'Home',
    component: () => import('@/views/HomeView.vue'),
    meta: {
      requiresAuth: false,
      title: 'Home'
    }
  },
  {
    path: '/login',
    name: 'Login',
    component: () => import('@/views/auth/LoginView.vue'),
    meta: {
      requiresAuth: false,
      title: 'Login',
      titleKey: 'home.login'
    }
  },
  {
    path: '/register',
    name: 'Register',
    component: () => import('@/views/auth/RegisterView.vue'),
    meta: {
      requiresAuth: false,
      title: 'Register',
      titleKey: 'auth.createAccount'
    }
  },
  {
    path: '/email-verify',
    name: 'EmailVerify',
    component: () => import('@/views/auth/EmailVerifyView.vue'),
    meta: {
      requiresAuth: false,
      title: 'Verify Email'
    }
  },
  {
    path: '/auth/callback',
    name: 'OAuthCallback',
    alias: '/auth/oauth/callback',
    component: () => import('@/views/auth/OAuthCallbackView.vue'),
    meta: {
      requiresAuth: false,
      title: 'OAuth Callback',
      titleKey: 'auth.oauthCallbackPageTitle'
    }
  },
  {
    path: '/auth/linuxdo/callback',
    name: 'LinuxDoOAuthCallback',
    component: () => import('@/views/auth/LinuxDoCallbackView.vue'),
    meta: {
      requiresAuth: false,
      title: 'LinuxDo OAuth Callback',
      titleKey: 'auth.linuxdoCallbackPageTitle'
    }
  },
  {
    path: '/auth/qq/callback',
    name: 'QQOAuthCallback',
    component: () => import('@/views/auth/QQCallbackView.vue'),
    meta: {
      requiresAuth: false,
      title: 'QQ OAuth Callback',
      titleKey: 'auth.qqCallbackPageTitle'
    }
  },
  {
    path: '/auth/wechat/callback',
    name: 'WeChatOAuthCallback',
    component: () => import('@/views/auth/WechatCallbackView.vue'),
    meta: {
      requiresAuth: false,
      title: 'WeChat OAuth Callback',
      titleKey: 'auth.wechatCallbackPageTitle'
    }
  },
  {
    path: '/auth/wechat/payment/callback',
    name: 'WeChatPaymentOAuthCallback',
    component: () => import('@/views/auth/WechatPaymentCallbackView.vue'),
    meta: {
      requiresAuth: false,
      title: 'WeChat Payment Callback',
      titleKey: 'auth.wechatPaymentCallbackPageTitle'
    }
  },
  {
    path: '/auth/dingtalk/callback',
    name: 'DingTalkOAuthCallback',
    component: () => import('@/views/auth/DingTalkCallbackView.vue'),
    meta: {
      requiresAuth: false,
      title: 'DingTalk OAuth Callback',
      titleKey: 'auth.dingtalkCallbackPageTitle'
    }
  },
  {
    path: '/auth/dingtalk/email-completion',
    name: 'dingtalk-email-completion',
    component: () => import('@/views/auth/DingTalkEmailCompletionView.vue'),
    meta: {
      requiresAuth: false,
      title: 'DingTalk Email Completion'
    }
  },
  {
    path: '/auth/oidc/callback',
    name: 'OIDCOAuthCallback',
    component: () => import('@/views/auth/OidcCallbackView.vue'),
    meta: {
      requiresAuth: false,
      title: 'OIDC OAuth Callback',
      titleKey: 'auth.oidcCallbackPageTitle'
    }
  },
  {
    path: '/forgot-password',
    name: 'ForgotPassword',
    component: () => import('@/views/auth/ForgotPasswordView.vue'),
    meta: {
      requiresAuth: false,
      title: 'Forgot Password',
      titleKey: 'auth.forgotPasswordTitle'
    }
  },
  {
    path: '/reset-password',
    name: 'ResetPassword',
    component: () => import('@/views/auth/ResetPasswordView.vue'),
    meta: {
      requiresAuth: false,
      title: 'Reset Password'
    }
  },
  {
    path: '/key-usage',
    name: 'KeyUsage',
    component: () => import('@/views/KeyUsageView.vue'),
    meta: {
      requiresAuth: false,
      title: 'Key Usage',
    }
  },
  {
    path: '/legal/:documentId',
    name: 'LegalDocument',
    component: () => import('@/views/public/LegalDocumentView.vue'),
    meta: {
      requiresAuth: false,
      title: 'Legal Document'
    }
  },
  {
    path: '/model-plaza',
    name: 'ModelPlaza',
    component: () => import('@/views/ModelPlazaView.vue'),
    meta: {
      requiresAuth: false,
      title: 'Model Plaza',
      titleKey: 'modelPlaza.title'
    }
  },
  {
    path: '/public/transit',
    name: 'PublicTransit',
    component: () => import('@/views/public/PublicTransitView.vue'),
    meta: { requiresAuth: false, title: 'Public Transit', titleKey: 'publicTransit.title' }
  },

  // ==================== User Routes ====================
  {
    path: '/',
    redirect: '/home'
  },
  {
    path: '/dashboard',
    name: 'Dashboard',
    component: () => import('@/views/user/DashboardView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      title: 'Dashboard',
      titleKey: 'dashboard.title',
      descriptionKey: 'dashboard.welcomeMessage'
    }
  },
  { path: '/supplier/:section?', name: 'SupplierPortal', component: () => import('@/views/supplier/SupplierView.vue'), meta: { requiresAuth: true, title: 'Supplier portal', titleKey: 'supplierPortal.title' } },
  {
    path: '/connect',
    name: 'ConnectHub',
    component: () => import('@/views/user/ConnectHubView.vue'),
    meta: { requiresAuth: true, requiresAdmin: false, title: 'Connection Hub', titleKey: 'connectHub.title' }
  },
  {
    path: '/my-sites',
    name: 'SubsiteConsole',
    component: () => import('@/views/user/SubsiteConsoleView.vue'),
    meta: { requiresAuth: true, title: 'Subsites', titleKey: 'companySites.settings' }
  },
  {
    path: '/my-sites/pricing',
    name: 'SubsitePricing',
    component: () => import('@/views/user/SubsitePricingView.vue'),
    meta: { requiresAuth: true, title: 'Channel pricing', titleKey: 'companySites.groups' }
  },
  {
    path: '/my-sites/customers',
    name: 'SubsiteCustomers',
    component: () => import('@/views/user/SubsiteCustomersView.vue'),
    meta: { requiresAuth: true, title: 'Customers and settlements', titleKey: 'companySites.customerLedger' }
  },
  {
    path: '/my-sites/announcements',
    name: 'SubsiteAnnouncements',
    component: () => import('@/views/user/SubsiteAnnouncementsView.vue'),
    meta: { requiresAuth: true, title: 'Subsite announcements', titleKey: 'companySites.announcements' }
  },
  {path:'/teams',name:'Teams',component:()=>import('@/views/user/TeamsView.vue'),meta:{requiresAuth:true,title:'Teams',titleKey:'teams.title'}},
  {path:'/teams/invite/:token',name:'TeamInviteAccept',component:()=>import('@/views/user/TeamInviteAcceptView.vue'),meta:{requiresAuth:false,title:'Team invitation',titleKey:'teams.invitePage.title'}},
  {path:'/teams/:id',name:'TeamWorkspace',component:()=>import('@/views/user/TeamWorkspaceView.vue'),meta:{requiresAuth:true,title:'Team',titleKey:'teams.workspace.title'}},
  {
    path: '/keys',
    name: 'Keys',
    component: () => import('@/views/user/KeysView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      title: 'API Keys',
      titleKey: 'keys.title',
      descriptionKey: 'keys.description'
    }
  },
  {
    path: '/batch-image',
    name: 'BatchImageGuide',
    alias: '/docs/batch-image',
    component: () => import('@/views/user/BatchImageGuideView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      title: 'Batch Image Guide',
      titleKey: 'batchImageGuide.title',
      descriptionKey: 'batchImageGuide.description'
    }
  },
  {
    path: '/video-tasks',
    name: 'VideoTasks',
    component: () => import('@/views/user/VideoTasksView.vue'),
    meta: { requiresAuth: true, title: 'Video tasks', titleKey: 'videoTasks.title', descriptionKey: 'videoTasks.description' }
  },
  {
    path: '/usage',
    name: 'Usage',
    component: () => import('@/views/user/UsageEntryView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      title: 'Usage Records',
      titleKey: 'usage.title',
      descriptionKey: 'usage.description'
    }
  },
  {
    path: '/billing',
    name: 'Billing',
    component: () => import('@/views/user/BillingView.vue'),
    meta: { requiresAuth: true, requiresAdmin: false, title: 'Billing', titleKey: 'billing.title', descriptionKey: 'billing.description' }
  },
  {
    path: '/catfk',
    name: 'CatfkRecharge',
    component: () => import('@/views/user/CatfkRechargeView.vue'),
    meta: { requiresAuth: true, requiresAdmin: false, title: 'Card top-up', titleKey: 'billing.catfk.title' }
  },
  {
    path: '/redeem',
    name: 'LegacyRedeemRedirect',
    redirect: redirectLegacyRedeem,
  },
  {
    path: '/lottery',
    name: 'Lottery',
    component: () => import('@/views/user/LotteryView.vue'),
    meta: { requiresAuth: true, requiresAdmin: false, title: 'Recharge Draws', titleKey: 'lottery.title' }
  },
  {
    path: '/admin/lottery',
    name: 'AdminLottery',
    component: () => import('@/views/admin/LotteryView.vue'),
    meta: { requiresAuth: true, requiresAdmin: true, title: 'Prize Draw Management', titleKey: 'lottery.adminTitle' }
  },
  {
    path: '/affiliate',
    name: 'Affiliate',
    component: () => import('@/views/user/AffiliateView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      title: 'Affiliate',
      titleKey: 'affiliate.title',
      descriptionKey: 'affiliate.description'
    }
  },
  {
    path: '/support-tickets',
    name: 'SupportTickets',
    component: () => import('@/views/user/SupportTicketsView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      requiresSupportTickets: true,
      title: 'Support Tickets',
      titleKey: 'supportTickets.title',
      descriptionKey: 'supportTickets.description'
    }
  },
  {
    path: '/support-tickets/:id(\\d+)',
    name: 'SupportTicketDetail',
    component: () => import('@/views/user/SupportTicketDetailView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      requiresSupportTickets: true,
      title: 'Support Tickets',
      titleKey: 'supportTickets.title'
    }
  },
  {
    path: '/available-channels',
    name: 'UserAvailableChannels',
    component: () => import('@/views/user/AvailableChannelsView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      title: 'Available Channels',
      titleKey: 'availableChannels.title',
      descriptionKey: 'availableChannels.description'
    }
  },
  {
    path: '/settings/mcp',
    name: 'MCP',
    component: () => import('@/views/user/MCPView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      title: 'MCP Connection',
      titleKey: 'mcp.title',
      descriptionKey: 'mcp.description'
    }
  },
  {
    path: '/app-oauth/authorize',
    name: 'AppOAuthAuthorize',
    component: () => import('@/features/appOAuth/AppOAuthView.vue'),
    meta: { requiresAuth: true, requiresAdmin: false, title: 'Authorize application', titleKey: 'apps.authorize' }
  },
  {
    path: '/settings/app-grants',
    name: 'AppGrants',
    component: () => import('@/features/appOAuth/AppOAuthView.vue'),
    meta: { requiresAuth: true, requiresAdmin: false, title: 'Authorized apps', titleKey: 'apps.grants' }
  },
  {
    path: '/admin/oauth-apps',
    name: 'OAuthApps',
    component: () => import('@/features/appOAuth/AppOAuthView.vue'),
    meta: { requiresAuth: true, requiresAdmin: true, title: 'OAuth apps', titleKey: 'apps.title' }
  },
  {
    path: '/oauth/mcp/authorize',
    name: 'MCPOAuthAuthorize',
    component: () => import('@/views/auth/MCPOAuthAuthorizeView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      title: 'Authorize MCP Application',
      titleKey: 'mcp.consentTitle'
    }
  },
  {
    path: '/profile',
    name: 'Profile',
    component: () => import('@/views/user/ProfileView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      title: 'Profile',
      titleKey: 'profile.title',
      descriptionKey: 'profile.description'
    }
  },
  {
    path: '/subscriptions',
    name: 'Subscriptions',
    component: () => import('@/views/user/SubscriptionsView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      title: 'My Subscriptions',
      titleKey: 'userSubscriptions.title',
      descriptionKey: 'userSubscriptions.description',
      requiresSubscription: true
    }
  },
  {
    path: '/purchase',
    name: 'PurchaseSubscription',
    component: () => import('@/views/user/PaymentView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      title: 'Purchase Subscription',
      titleKey: 'nav.buySubscription',
      descriptionKey: 'purchase.description',
      requiresPayment: true
    }
  },
  {
    path: '/orders',
    name: 'OrderList',
    component: () => import('@/views/user/UserOrdersView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      title: 'My Orders',
      titleKey: 'nav.myOrders',
      requiresPayment: true
    }
  },
  {
    path: '/payment/binance',
    name: 'BinancePayment',
    component: () => import('@/views/user/BinancePaymentView.vue'),
    meta: { requiresAuth: true, requiresAdmin: false, requiresPayment: true, title: 'Binance UID', titleKey: 'payment.binancePay.title' }
  },
  {
    path: '/payment/okx',
    name: 'OKXPayment',
    component: () => import('@/views/user/OKXPaymentView.vue'),
    meta: { requiresAuth: true, requiresAdmin: false, requiresPayment: true, title: 'OKX UID', titleKey: 'payment.okxPay.title' }
  },
  {
    path: '/payment/qrcode',
    name: 'PaymentQRCode',
    component: () => import('@/views/user/PaymentQRCodeView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      title: 'Payment',
      titleKey: 'payment.qr.scanToPay',
      requiresPayment: true
    }
  },
  {
    path: '/payment/result',
    name: 'PaymentResult',
    component: () => import('@/views/user/PaymentResultView.vue'),
    meta: {
      requiresAuth: false,
      requiresAdmin: false,
      title: 'Payment Result',
      titleKey: 'payment.result.title',
      requiresPayment: false
    }
  },
  {
    path: '/payment/crypto/:outTradeNo',
    name: 'CryptoPayment',
    component: () => import('@/views/user/CryptoPaymentView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      title: 'Crypto Payment',
      titleKey: 'payment.cryptoCheckout.title',
      requiresPayment: false
    }
  },
  {
    path: '/payment/stripe',
    name: 'StripePayment',
    component: () => import('@/views/user/StripePaymentView.vue'),
    meta: {
      requiresAuth: false,
      requiresAdmin: false,
      title: 'Stripe Payment',
      titleKey: 'payment.stripePay',
      requiresPayment: false
    }
  },
  {
    path: '/payment/airwallex',
    name: 'AirwallexPayment',
    component: () => import('@/views/user/AirwallexPaymentView.vue'),
    meta: {
      requiresAuth: false,
      requiresAdmin: false,
      title: 'Airwallex Payment',
      titleKey: 'payment.airwallexPay',
      requiresPayment: false
    }
  },
  {
    path: '/payment/stripe-popup',
    name: 'StripePopup',
    component: () => import('@/views/user/StripePopupView.vue'),
    meta: {
      requiresAuth: false,
      requiresAdmin: false,
      title: 'Payment',
      requiresPayment: false
    }
  },
  {
    path: '/custom/:id',
    name: 'CustomPage',
    component: () => import('@/views/user/CustomPageView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      title: 'Custom Page',
      titleKey: 'customPage.title',
    }
  },

  // ==================== Admin Routes ====================
  { path: '/admin/load-balancer', name: 'AdminLoadBalancer', component: () => import('@/views/admin/LoadBalancerView.vue'), meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'loadBalancer.title', descriptionKey: 'loadBalancer.description' } },
  {
    path: '/admin',
    redirect: '/admin/dashboard'
  },
  {
    path: '/admin/dashboard',
    name: 'AdminDashboard',
    component: () => import('@/views/admin/DashboardView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Admin Dashboard',
      titleKey: 'admin.dashboard.title',
      descriptionKey: 'admin.dashboard.description'
    }
  },
  {
    path: '/admin/request-captures',
    name: 'AdminRequestCaptures',
    component: () => import('@/views/admin/RequestCaptureView.vue'),
    meta: { requiresAuth: true, requiresAdmin: true, requiresRequestCapture: true, titleKey: 'admin.requestCapture.title' }
  },
  {
    path: '/admin/public-transit',
    name: 'AdminPublicTransit',
    component: () => import('@/views/admin/PublicTransitPreviewView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Public Transit Preview',
      titleKey: 'publicTransit.title',
      descriptionKey: 'publicTransit.subtitle'
    }
  },
  {
    path: '/admin/ops',
    name: 'AdminOps',
    component: () => import('@/views/admin/ops/OpsDashboard.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Ops Monitoring',
      titleKey: 'admin.ops.title',
      descriptionKey: 'admin.ops.description'
    }
  },
  {
    path: '/admin/audit-logs',
    name: 'AdminAuditLogs',
    component: () => import('@/views/admin/AuditLogView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Audit Logs',
      titleKey: 'admin.audit.title',
      descriptionKey: 'admin.audit.description'
    }
  },
  {
    path: '/admin/users',
    name: 'AdminUsers',
    component: () => import('@/views/admin/UsersView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'User Management',
      titleKey: 'admin.users.title',
      descriptionKey: 'admin.users.description'
    }
  },
  {
    path: '/admin/media-generation',
    name: 'AdminMediaGeneration',
    component: () => import('@/views/admin/MediaGenerationView.vue'),
    meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'mediaGeneration.title', descriptionKey: 'mediaGeneration.description' }
  },
  {
    path: '/admin/groups',
    name: 'AdminGroups',
    component: () => import('@/views/admin/GroupsView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Group Management',
      titleKey: 'admin.groups.title',
      descriptionKey: 'admin.groups.description'
    }
  },
  {
    path: '/admin/price-catalog',
    name: 'AdminPriceCatalog',
    component: () => import('@/views/admin/PriceCatalogView.vue'),
    meta: { requiresAuth: true, requiresAdmin: true, title: 'Global model settings', titleKey: 'priceCatalog.title' }
  },
  {
    path: '/admin/custom-upstream',
    name: 'AdminCustomUpstream',
    component: () => import('@/views/admin/CustomUpstreamView.vue'),
    meta: { requiresAuth: true, requiresAdmin: true, title: 'Custom interfaces and rewriting', titleKey: 'customUpstream.title' }
  },
  {
    path: '/admin/channels',
    redirect: '/admin/channels/pricing'
  },
  {
    path: '/admin/channels/pricing',
    name: 'AdminChannels',
    component: () => import('@/views/admin/ChannelsView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Channel Management',
      titleKey: 'admin.channels.title',
      descriptionKey: 'admin.channels.description'
    }
  },
  {
    path: '/admin/channels/monitor',
    name: 'AdminChannelMonitor',
    component: () => import('@/views/admin/ChannelMonitorView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Channel Monitor',
      titleKey: 'admin.channelMonitor.title',
      descriptionKey: 'admin.channelMonitor.description'
    }
  },
  {
    path: '/monitor',
    name: 'ChannelStatus',
    component: () => import('@/views/user/ChannelStatusView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      title: 'Channel Status',
      titleKey: 'nav.channelStatus'
    }
  },
  {
    path: '/pelican-showcase',
    name: 'PelicanShowcase',
    component: () => import('@/views/user/PelicanShowcaseView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: false,
      title: 'Pelican Showcase',
      titleKey: 'pelicanShowcase.title',
      descriptionKey: 'pelicanShowcase.description'
    }
  },
  {
    path: '/admin/subscriptions',
    name: 'AdminSubscriptions',
    component: () => import('@/views/admin/SubscriptionsView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Subscription Management',
      titleKey: 'admin.subscriptions.title',
      descriptionKey: 'admin.subscriptions.description'
    }
  },
  { path: '/admin/priority-scheduling', name: 'AdminPriorityScheduling', component: () => import('@/views/admin/PrioritySchedulingView.vue'), meta: { requiresAuth: true, requiresAdmin: true, title: 'Priority scheduling', titleKey: 'priorityScheduling.title' } },
  { path: '/admin/auto-config', name: 'AdminAutoConfig', component: () => import('@/views/admin/AutoConfigView.vue'), meta: { requiresAuth: true, requiresAdmin: true, title: 'Auto Configuration', titleKey: 'autoConfig.title' } },
  { path: '/admin/group-cache-tests', name: 'AdminGroupCacheTests', component: () => import('@/views/admin/GroupCacheTestView.vue'), meta: { requiresAuth: true, requiresAdmin: true, title: 'Group cache test', titleKey: 'admin.groupCacheTest.title', descriptionKey: 'admin.groupCacheTest.description' } },
  { path: '/coupons', name: 'UserCoupons', component: () => import('@/views/user/UserCouponsView.vue'), meta: { requiresAuth: true, titleKey: 'coupon.title' } },
  { path: '/admin/orders/coupons', name: 'AdminCoupons', component: () => import('@/views/admin/orders/AdminCouponsView.vue'), meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'coupon.adminTitle' } },
  { path: '/qqbot/bind', name: 'QQBotBind', component: () => import('@/views/auth/QQBotBindView.vue'), meta: { requiresAuth: false, titleKey: 'qqbot.emailBindTitle' } },
  { path: '/qqbot/transfer', name: 'QQBotTransfer', component: () => import('@/views/auth/QQBotTransferView.vue'), meta: { requiresAuth: false, titleKey: 'qqbot.transferConfirmTitle' } },
  { path: '/admin/qqbot', redirect: '/admin/qqbot/overview' },
  { path: '/admin/qqbot/overview', name: 'AdminQQBotOverview', component: () => import('@/views/admin/QQBotOverviewView.vue'), meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'qqbot.workspace.overview' } },
  { path: '/admin/qqbot/groups', name: 'AdminQQBotGroups', component: () => import('@/views/admin/QQBotView.vue'), meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'qqbot.workspace.groups' } },
  { path: '/admin/qqbot/setup', name: 'AdminQQBotSetup', component: () => import('@/views/admin/QQBotSetupView.vue'), meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'qqbot.simple.setup' } },
  { path: '/admin/qqbot/config', name: 'AdminQQBotConfig', component: () => import('@/views/admin/QQBotView.vue'), meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'qqbot.basicConfig' } },
  { path: '/admin/qqbot/bindings', name: 'AdminQQBotBindings', component: () => import('@/views/admin/QQBotBindingsView.vue'), meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'qqbot.bindingsTitle' } },
  { path: '/admin/qqbot/records', name: 'AdminQQBotRecords', component: () => import('@/views/admin/QQBotRecordsView.vue'), meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'qqbot.recordsTitle' } },
  { path: '/admin/qqbot/activities', name: 'AdminQQBotActivities', component: () => import('@/views/admin/QQBotActivitiesView.vue'), meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'qqbot.activitiesTitle' } },
  { path: '/admin/qqbot/runtime', redirect: '/admin/qqbot/records' },
  { path: '/admin/qqbot/checkin', redirect: { path: '/admin/qqbot/activities', query: { tab: 'checkin' } } },
  { path: '/admin/qqbot/lottery', redirect: { path: '/admin/qqbot/activities', query: { tab: 'lottery' } } },
  { path: '/admin/channel-config', name: 'AdminChannelConfig', component: () => import('@/views/admin/ChannelConfigView.vue'), meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'channelConfig.title' } },
  { path: '/admin/channel-operations', redirect: to => ({ path: '/admin/channel-config', query: { ...to.query, panel: 'channels' }, hash: to.hash }), meta: { requiresAuth: true, requiresAdmin: true } },
  { path: '/admin/upstream-channels', redirect: to => ({ path: '/admin/channel-config', query: { ...to.query, panel: 'channels' }, hash: to.hash }), meta: { requiresAuth: true, requiresAdmin: true } },
  { path: '/admin/profit-operations', name: 'AdminProfitOperations', component: () => import('@/views/admin/ProfitOperationsView.vue'), meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'profitOps.title', descriptionKey: 'profitOps.description' } },
  { path: '/admin/smart-ops', redirect: '/admin/account-quality', meta: { requiresAuth: true, requiresAdmin: true } },
  { path: '/admin/ai-ops', name: 'AdminAIOps', component: () => import('@/views/admin/AIOpsView.vue'), meta: { requiresAuth: true, requiresAdmin: true, title: 'AI operations', titleKey: 'aiOps.title', descriptionKey: 'aiOps.description' } },
  { path: '/admin/usage-discount', name: 'AdminUsageDiscountPreview', component: () => import('@/views/admin/UsageDiscountPreview.vue'), meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'usageDiscount.title' } },
  { path: '/admin/controlled-experiments', name: 'AdminControlledExperiments', component: () => import('@/views/admin/ControlledExperimentsView.vue'), meta: { requiresAuth: true, requiresAdmin: true, title: 'Controlled experiments', titleKey: 'controlledExperiments.title', descriptionKey: 'controlledExperiments.description' } },
  { path: '/admin/pelican-tests', name: 'AdminPelicanTests', component: () => import('@/views/admin/PelicanTestsView.vue'), meta: { requiresAuth: true, requiresAdmin: true, title: 'Pelican Showcase', titleKey: 'pelicanTests.title', descriptionKey: 'pelicanTests.description' } },
  { path: '/admin/token-guard-v2', name: 'AdminTokenGuardV2', component: () => import('@/views/admin/ops/TokenGuardV2View.vue'), meta: { requiresAuth: true, requiresAdmin: true, title: 'Credential Operations', titleKey: 'tokenGuardV2.title', descriptionKey: 'tokenGuardV2.description' } },
  { path: '/admin/account-ops', redirect: to => ({ path: '/admin/channel-config', query: { ...to.query, panel: 'accounts' }, hash: to.hash }), meta: { requiresAuth: true, requiresAdmin: true } },
  {
    path: '/admin/account-quality',
    name: 'AdminAccountQuality',
    component: () => import('@/views/admin/AccountQualityView.vue'),
    meta: { requiresAuth: true, requiresAdmin: true, title: 'Account Quality Operations', titleKey: 'qualityOps.title', descriptionKey: 'qualityOps.description' }
  },
  {
    path: '/admin/accounts',
    name: 'AdminAccounts',
    component: () => import('@/views/admin/AccountsView.vue'),
    meta: {
      requiresAuth: true,
      requiresAccountManagement: true,
      title: 'Account Management',
      titleKey: 'admin.accounts.title',
      descriptionKey: 'admin.accounts.description'
    }
  },
  { path: '/admin/suppliers', name: 'AdminSuppliers', component: () => import('@/views/admin/SuppliersView.vue'), meta: { requiresAuth: true, requiresAdmin: true, title: 'Suppliers', titleKey: 'supplierPortal.adminTitle' } },
  { path: '/admin/supplier-board', name: 'AdminSupplierBoard', component: () => import('@/views/admin/SupplierBoardView.vue'), meta: { requiresAuth: true, requiresAdmin: true, title: 'Supplier group board', titleKey: 'supplierPortal.board' } },
  { path: '/admin/supplier-settings', name: 'AdminSupplierSettings', component: () => import('@/views/admin/SupplierSettingsView.vue'), meta: { requiresAuth: true, requiresAdmin: true, title: 'Supplier settings', titleKey: 'supplierPortal.settings' } },
  {
    path: '/admin/plugins',
    name: 'AdminPlugins',
    component: () => import('@/views/admin/PluginsView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Plugin Management',
      titleKey: 'admin.plugins.title',
      descriptionKey: 'admin.plugins.description'
    }
  },
  {
    path: '/admin/announcements',
    name: 'AdminAnnouncements',
    component: () => import('@/views/admin/AnnouncementsView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Announcements',
      titleKey: 'admin.announcements.title',
      descriptionKey: 'admin.announcements.description'
    }
  },
  {
    path: '/admin/support-tickets',
    name: 'AdminSupportTickets',
    component: () => import('@/views/admin/SupportTicketsView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      requiresSupportTickets: true,
      title: 'Support Tickets',
      titleKey: 'supportTickets.title',
      descriptionKey: 'supportTickets.adminDescription'
    }
  },
  {
    path: '/admin/support-tickets/:id(\\d+)',
    name: 'AdminSupportTicketDetail',
    component: () => import('@/views/admin/SupportTicketDetailView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      requiresSupportTickets: true,
      title: 'Support Tickets',
      titleKey: 'supportTickets.title'
    }
  },
  {
    path: '/admin/proxies',
    name: 'AdminProxies',
    component: () => import('@/views/admin/ProxiesView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Proxy Management',
      titleKey: 'admin.proxies.title',
      descriptionKey: 'admin.proxies.description'
    }
  },
  {
    path: '/admin/redeem',
    name: 'AdminRedeem',
    component: () => import('@/views/admin/RedeemView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Redeem Code Management',
      titleKey: 'admin.redeem.title',
      descriptionKey: 'admin.redeem.description'
    }
  },
  {
    path: '/admin/promo-codes',
    name: 'AdminPromoCodes',
    component: () => import('@/views/admin/PromoCodesView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Promo Code Management',
      titleKey: 'admin.promo.title',
      descriptionKey: 'admin.promo.description'
    }
  },
  {path:'/admin/collaboration',name:'Collaboration',component:()=>import('@/views/admin/CollaborationView.vue'),meta:{requiresAuth:true,requiresAdmin:true,title:'Teams and subsites',titleKey:'companySites.adminTitle'}},
  {
    path: '/admin/settings',
    name: 'AdminSettings',
    component: () => import('@/views/admin/SettingsView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'System Settings',
      titleKey: 'admin.settings.title',
      descriptionKey: 'admin.settings.description'
    }
  },
  {
    path: '/admin/risk-control',
    name: 'AdminRiskControl',
    component: () => import('@/views/admin/RiskControlView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Risk Control',
      titleKey: 'admin.riskControl.title',
      descriptionKey: 'admin.riskControl.description',
      requiresRiskControl: true
    }
  },
  {
    path: '/security-records', name: 'SecurityRecords',
    component: () => import('@/features/security-penalties/SecurityRecordsView.vue'),
    meta: { requiresAuth: true, title: 'Security records', titleKey: 'securityRecords.title' }
  },
  {
    path: '/admin/ip-audit',
    name: 'AdminIPAudit',
    component: () => import('@/features/ip-audit/IPAuditView.vue'),
    meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'ipAudit.title' }
  },
  {
    path: '/admin/prompt-audit',
    name: 'AdminPromptAudit',
    component: () => import('@/features/prompt-audit/PromptAuditView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Prompt Audit',
      titleKey: 'admin.promptAudit.title',
      descriptionKey: 'admin.promptAudit.description',
      requiresRiskControl: true
    }
  },
  {
    path: '/admin/safety-prompt-audit',
    name: 'AdminSafetyPromptAudit',
    component: () => import('@/views/admin/SafetyPromptAuditView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Safety Injection Audit',
      titleKey: 'admin.safetyPromptAudit.title',
      descriptionKey: 'admin.safetyPromptAudit.description',
      requiresRiskControl: true
    }
  },
  {
    path: '/admin/usage',
    name: 'AdminUsage',
    component: () => import('@/views/admin/UsageView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Usage Records',
      titleKey: 'admin.usage.title',
      descriptionKey: 'admin.usage.description'
    }
  },
  {
    path: '/admin/affiliates',
    redirect: '/admin/affiliates/invites'
  },
  {
    path: '/admin/affiliates/agents',
    name: 'AdminAgentReseller',
    component: () => import('@/views/admin/affiliates/AdminAgentResellerView.vue'),
    meta: { requiresAuth: true, requiresAdmin: true, title: 'Agent Reseller', titleKey: 'nav.agentReseller' }
  },
  {
    path: '/admin/affiliates/invites',
    name: 'AdminAffiliateInvites',
    component: () => import('@/views/admin/affiliates/AdminAffiliateInvitesView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Affiliate Invite Records',
      titleKey: 'nav.affiliateInviteRecords',
      descriptionKey: 'admin.affiliates.invitesDescription'
    }
  },
  {
    path: '/admin/affiliates/rebates',
    name: 'AdminAffiliateRebates',
    component: () => import('@/views/admin/affiliates/AdminAffiliateRebatesView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Affiliate Rebate Records',
      titleKey: 'nav.affiliateRebateRecords',
      descriptionKey: 'admin.affiliates.rebatesDescription'
    }
  },
  {
    path: '/admin/affiliates/transfers',
    name: 'AdminAffiliateTransfers',
    component: () => import('@/views/admin/affiliates/AdminAffiliateTransfersView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Affiliate Transfer Records',
      titleKey: 'nav.affiliateTransferRecords',
      descriptionKey: 'admin.affiliates.transfersDescription'
    }
  },


  // ==================== Payment Admin Routes ====================
  {
    path: '/admin/orders/dashboard',
    name: 'AdminPaymentDashboard',
    component: () => import('@/views/admin/orders/AdminPaymentDashboardView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Payment Dashboard',
      titleKey: 'nav.paymentDashboard',
      requiresPayment: true
    }
  },
  {
    path: '/admin/orders',
    name: 'AdminOrders',
    component: () => import('@/views/admin/orders/AdminOrdersView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Order Management',
      titleKey: 'nav.orderManagement',
      requiresPayment: true
    }
  },
  {
    path: '/admin/orders/plans',
    name: 'AdminPaymentPlans',
    component: () => import('@/views/admin/orders/AdminPaymentPlansView.vue'),
    meta: {
      requiresAuth: true,
      requiresAdmin: true,
      title: 'Subscription Plans',
      titleKey: 'nav.paymentPlans',
      requiresPayment: true
    }
  },

  // ==================== 404 Not Found ====================
  {
    path: '/:pathMatch(.*)*',
    name: 'NotFound',
    component: () => import('@/views/NotFoundView.vue'),
    meta: {
      title: '404 Not Found'
    }
  }
]

/**
 * Create router instance
 */
const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes,
  scrollBehavior(to, from, savedPosition) {
    // The plaza keeps its filters and the open model in the address.
    if (to.path === '/model-plaza' && from.path === to.path) return false
    // SettingsView waits for its async form and reveals the target tab first.
    if (to.path === '/admin/settings' && settingsLocation(to.query.tab, to.hash).linked) return false
    // Scroll to saved position when using browser back/forward
    if (savedPosition) {
      return savedPosition
    }
    // Scroll to top for new routes
    return { top: 0 }
  }
})

/**
 * Navigation guard: Authentication check
 */
let authInitialized = false

// 初始化导航加载状态和预加载
const navigationLoading = useNavigationLoadingState()
// 延迟初始化预加载，传入 router 实例
let routePrefetch: ReturnType<typeof useRoutePrefetch> | null = null
const BACKEND_MODE_ALLOWED_PATHS = ['/login', '/key-usage', '/setup', '/payment/result', '/payment/airwallex', '/legal', '/public/transit']
const BACKEND_MODE_CALLBACK_PATHS = [
  '/auth/callback',
  '/auth/linuxdo/callback',
  '/auth/dingtalk/callback',
  '/auth/dingtalk/email-completion',
  '/auth/oidc/callback',
  '/auth/wechat/callback',
  '/auth/qq/callback',
  '/auth/wechat/payment/callback',
]
const BACKEND_MODE_PENDING_AUTH_PATHS = ['/register', '/email-verify']

function isBackendModePublicRouteAllowed(path: string, hasPendingAuthSession: boolean): boolean {
  if (BACKEND_MODE_ALLOWED_PATHS.some((allowedPath) => path === allowedPath || path.startsWith(allowedPath))) {
    return true
  }

  if (BACKEND_MODE_CALLBACK_PATHS.some((callbackPath) => path === callbackPath)) {
    return true
  }

  if (hasPendingAuthSession && BACKEND_MODE_PENDING_AUTH_PATHS.some((allowedPath) => path === allowedPath)) {
    return true
  }

  return false
}

router.beforeEach(async (to, _from, next) => {
  // 开始导航加载状态
  navigationLoading.startNavigation()

  const authStore = useAuthStore()

  // Restore auth state from localStorage on first navigation (page refresh)
  if (!authInitialized) {
    authStore.checkAuth()
    authInitialized = true
  }

  // Old IP tabs are now a separate page. Normalize before auth/feature checks
  // so refresh, same-route query navigation and login return URLs agree.
  if (to.path === '/admin/prompt-audit' && to.query.tab === 'ip') {
    const query = { ...to.query }
    delete query.tab
    next({ path: '/admin/ip-audit', query, hash: to.hash, replace: true })
    return
  }

  // The former settings form now lives on IP Audit. Match the exact anchor
  // so unrelated Security settings and their deep links stay on Settings.
  if (to.path === '/admin/settings' && to.hash === '#ip-risk-settings') {
    next({ path: '/admin/ip-audit', query: { ...to.query, tab: 'config' }, hash: to.hash, replace: true })
    return
  }

  // Load translations before titles or component setup; console shared labels also
  // cover public payment/model pages. Existing chunk-error handling owns failures.
  await loadLocaleScopes(resolveRouteLocaleScopes(to.path, authStore.isAuthenticated, authStore.isAdmin || authStore.isObserver))

  // Set page title
  const appStore = useAppStore()
  const adminSettingsStore = useAdminSettingsStore()
  const customMenuItems = [
    ...(appStore.cachedPublicSettings?.custom_menu_items ?? []),
    ...(authStore.isAdmin ? adminSettingsStore.customMenuItems : []),
  ]
  document.title = resolveRouteDocumentTitle(to, appStore.siteName, customMenuItems)

  // Check if route requires authentication
  const requiresAuth = to.meta.requiresAuth !== false // Default to true
  const requiresAdmin = to.meta.requiresAdmin === true

  if (to.path === '/setup') {
    try {
      const status = await getSetupStatus()
      if (!status.needs_setup) {
        next(resolveCompletedSetupRedirectPath(authStore.isAuthenticated, authStore.isAdmin, authStore.isObserver))
        return
      }
    } catch {
      // If setup status cannot be determined, keep the setup page reachable.
    }
  }

  // If route doesn't require auth, allow access
  if (!requiresAuth) {
    // If already authenticated and trying to access login/register, redirect to appropriate dashboard
    if (authStore.isAuthenticated && (to.path === '/login' || to.path === '/register')) {
      if (authStore.user?.supplier_id) { next('/supplier'); return }
      // In backend mode, non-admin users should NOT be redirected away from login
      // (they are blocked from all protected routes, so redirecting would cause a loop)
      if (appStore.backendModeEnabled && !authStore.isAdmin) {
        if (authStore.isObserver) {
          next('/admin/accounts')
        } else {
          next()
        }
        return
      }
      // Admin users go to admin dashboard, regular users go to user dashboard
      next(authStore.isAdmin ? '/admin/dashboard' : authStore.isObserver ? '/admin/accounts' : '/dashboard')
      return
    }
    // Model Plaza:公开路由但受「启用开关 + 可选强制登录」双重控制(后端同口径 fail-closed)
    if (to.path === '/model-plaza') {
      if (!appStore.publicSettingsLoaded) {
        try {
          await appStore.fetchPublicSettings()
        } catch (error) {
          console.warn('Failed to load public settings in route guard', error)
        }
      }
      const plazaSettings = appStore.cachedPublicSettings
      // 仅在设置成功加载且明确为 false 时拦截(瞬时加载失败视为未知,由后端 404 兜底)
      if (appStore.publicSettingsLoaded && plazaSettings?.model_plaza_enabled === false) {
        next(
          authStore.isAuthenticated
            ? authStore.isAdmin
              ? '/admin/dashboard'
              : '/dashboard'
            : '/home'
        )
        return
      }
      if (plazaSettings?.model_plaza_require_auth === true && !authStore.isAuthenticated) {
        next({ path: '/login', query: { redirect: to.fullPath } })
        return
      }
      // Backend mode:登录的非管理员也不可见(匿名由下方公共拦截处理,广场不在白名单)
      if (appStore.backendModeEnabled && authStore.isAuthenticated && !authStore.isAdmin) {
        next('/login')
        return
      }
    }
    // Public transit: keep the API and the visual page independently
    // configurable. Administrators can still open the public route while
    // tuning it; anonymous and regular users are redirected when the page is
    // explicitly disabled.
    if (to.path === '/public/transit' && !authStore.isAdmin) {
      if (!appStore.publicSettingsLoaded) {
        try {
          await appStore.fetchPublicSettings()
        } catch (error) {
          console.warn('Failed to load public transit settings in route guard', error)
        }
      }
      if (appStore.cachedPublicSettings?.public_transit_page_enabled !== true) {
        next(authStore.isAuthenticated ? '/dashboard' : '/home')
        return
      }
    }
    // Backend mode: block public pages for unauthenticated users (except login, key-usage, setup)
    if (appStore.backendModeEnabled && !authStore.isAuthenticated) {
      const isAllowed = isBackendModePublicRouteAllowed(to.path, authStore.hasPendingAuthSession)
      if (!isAllowed) {
        next('/login')
        return
      }
    }
    next()
    return
  }

  // Route requires authentication
  if (!authStore.isAuthenticated) {
    // Not authenticated, redirect to login
    next({
      path: '/login',
      query: { redirect: to.fullPath } // Save intended destination
    })
    return
  }

  if (authStore.user?.supplier_id && !to.path.startsWith('/supplier')) {
    next('/supplier')
    return
  }
  if (!authStore.user?.supplier_id && to.path.startsWith('/supplier')) {
    next('/dashboard')
    return
  }

  if (to.meta.requiresAccountManagement && !authStore.canManageAccounts) {
    next('/dashboard')
    return
  }

  // Check admin requirement
  if (requiresAdmin && !authStore.isAdmin) {
    // User is authenticated but not admin, redirect to user dashboard
    next('/dashboard')
    return
  }

  if (requiresAdmin && authStore.isAdmin && to.meta.requiresRequestCapture) {
    await adminSettingsStore.fetch(true)
    if (!adminSettingsStore.requestCaptureEnabled) { next('/admin/settings'); return }
  }

  if ((requiresAdmin || to.meta.requiresAccountManagement) && authStore.isAdmin) {
    const adminComplianceStore = useAdminComplianceStore()
    if (!adminComplianceStore.initialized) {
      try {
        await adminComplianceStore.fetchStatus()
      } catch (error) {
        const err = error as { status?: number; code?: string; metadata?: Record<string, string> }
        if (err.status === 423 && err.code === 'ADMIN_COMPLIANCE_ACK_REQUIRED') {
          adminComplianceStore.requireAcknowledgement(err.metadata)
        }
      }
    }
  }


  // 公共设置可能尚未加载（App.vue 的 onMounted 异步拉取晚于首次导航，且纯静态部署
  // 无 __APP_CONFIG__ 注入）。此时 cachedPublicSettings 为空会把 payment/risk_control
  // 误判为“未启用”而错误拦截，故这里先确保设置加载完成。
  if ((to.name === 'CatfkRecharge' || to.meta.requiresPayment || to.meta.requiresRiskControl || to.meta.requiresSubscription || to.meta.requiresSupportTickets) && !appStore.publicSettingsLoaded) {
    try {
      await appStore.fetchPublicSettings()
    } catch (error) {
      console.warn('Failed to load public settings in route guard', error)
    }
  }

  if (to.name === 'CatfkRecharge' && appStore.cachedPublicSettings?.catfk_enabled !== true) {
    next('/dashboard')
    return
  }

  // Only an explicit value from successfully loaded settings can disable a route.
  // A transient settings failure is unknown state, not a confirmed feature toggle.
  if (
    to.meta.requiresPayment &&
    appStore.publicSettingsLoaded &&
    appStore.cachedPublicSettings?.payment_enabled === false
  ) {
    next(authStore.isAdmin ? '/admin/dashboard' : '/dashboard')
    return
  }

  if (
    to.meta.requiresRiskControl &&
    appStore.publicSettingsLoaded &&
    appStore.cachedPublicSettings?.risk_control_enabled === false
  ) {
    next(authStore.isAdmin ? '/admin/settings' : '/dashboard')
    return
  }

  // 网站工单是 opt-in 开关：设置加载成功且未开启时拦截直达。
  if (
    to.meta.requiresSupportTickets &&
    appStore.publicSettingsLoaded &&
    appStore.cachedPublicSettings?.support_ticket_enabled !== true
  ) {
    next(authStore.isAdmin ? '/admin/settings' : '/dashboard')
    return
  }

  // 订阅功能是 opt-out 开关：只有显式 false 才拦截「我的订阅」页直达。
  if (
    to.meta.requiresSubscription &&
    appStore.publicSettingsLoaded &&
    appStore.cachedPublicSettings?.subscription_enabled === false
  ) {
    next(authStore.isAdmin ? '/admin/dashboard' : '/dashboard')
    return
  }

  // 简易模式下限制访问某些页面
  if (authStore.isSimpleMode) {
    const restrictedPaths = [
      '/admin/subscriptions',
      '/admin/redeem',
      '/subscriptions'
    ]

    if (restrictedPaths.some((path) => to.path.startsWith(path)) || isLegacyRedeemNavigation(to)) {
      // 简易模式下访问受限页面,重定向到仪表板
      next(authStore.isAdmin ? '/admin/dashboard' : '/dashboard')
      return
    }
  }

  // Backend mode: admins get full access; observers may use account management and their own usage.
  if (appStore.backendModeEnabled) {
    if (authStore.isAuthenticated && (authStore.isAdmin || (authStore.isObserver && (to.meta.requiresAccountManagement || to.path === '/usage')))) {
      next()
      return
    }
    const isAllowed = isBackendModePublicRouteAllowed(to.path, authStore.hasPendingAuthSession)
    if (!isAllowed) {
      next('/login')
      return
    }
  }

  // All checks passed, allow navigation
  next()
})

/**
 * Navigation guard: End loading and trigger prefetch
 */
router.afterEach((to) => {
  // 结束导航加载状态
  navigationLoading.endNavigation()

  // 懒初始化预加载（首次导航时创建，传入 router 实例）
  if (!routePrefetch) {
    routePrefetch = useRoutePrefetch(router)
  }
  // 触发路由预加载（在浏览器空闲时执行）
  routePrefetch.triggerPrefetch(to)
})

/**
 * Navigation guard: Error handling
 * Handles dynamic import failures caused by deployment updates
 */
router.onError((error) => {
  console.error('Router error:', error)

  // Check if this is a dynamic import failure (chunk loading error)
  const isChunkLoadError =
    error.message?.includes('Failed to fetch dynamically imported module') ||
    error.message?.includes('Loading chunk') ||
    error.message?.includes('Loading CSS chunk') ||
    error.name === 'ChunkLoadError'

  if (isChunkLoadError) {
    // Avoid infinite reload loop by checking sessionStorage
    const reloadKey = 'chunk_reload_attempted'
    const lastReload = sessionStorage.getItem(reloadKey)
    const now = Date.now()

    // Allow reload if never attempted or more than 10 seconds ago
    if (!lastReload || now - parseInt(lastReload) > 10000) {
      sessionStorage.setItem(reloadKey, now.toString())
      console.warn('Chunk load error detected, reloading page to fetch latest version...')
      window.location.reload()
    } else {
      console.error('Chunk load error persists after reload. Please clear browser cache.')
    }
  }
})

export default router

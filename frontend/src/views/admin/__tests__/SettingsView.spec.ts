import { excelBPSImageLimits } from "@/utils/excelBPSImageLimits";
import { createPinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h, reactive } from "vue";
import { enableAutoUnmount, flushPromises, mount, RouterLinkStub } from "@vue/test-utils";

import enCommon from "@/i18n/locales/en/common";
import enSettings from "@/i18n/locales/en/admin/settings";
import zhCommon from "@/i18n/locales/zh/common";
import zhSettings from "@/i18n/locales/zh/admin/settings";
import TotpStepUpDialog from "@/components/auth/TotpStepUpDialog.vue";
import SettingsView from "../SettingsView.vue";
import { apiClient } from "@/api/client";
import NewFeatureBadge from "@/components/common/NewFeatureBadge.vue";
import PaymentProviderDialog from "@/components/payment/PaymentProviderDialog.vue";
import PaymentProviderList from "@/components/payment/PaymentProviderList.vue";
import { NEW_FEATURE_NOTICES } from "@/constants/newFeatureNotices";
import ThemeCustomizer from "@/components/admin/theme/ThemeCustomizer.vue";

enableAutoUnmount(afterEach);

const settingsRoute = reactive({ query: {} as Record<string, unknown>, hash: '' });
vi.mock('vue-router', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-router')>(),
  useRoute: () => settingsRoute,
  useRouter: () => ({ replace: vi.fn(async (location) => Object.assign(settingsRoute, location)) }),
}));
beforeEach(() => {
  settingsRoute.query = {};
  settingsRoute.hash = '';
  Element.prototype.scrollIntoView = vi.fn();
  getOpenAIResponseHeaderTimeoutSettings.mockReset().mockResolvedValue({ enabled: false, seconds: 20 });
  updateOpenAIResponseHeaderTimeoutSettings.mockReset().mockImplementation(async (payload) => payload);
  getOpenAIWebSocketIngressSettings.mockReset().mockResolvedValue({ mode: 'auto', enabled: true });
  updateOpenAIWebSocketIngressSettings.mockReset().mockImplementation(async (payload) => ({ ...payload, enabled: payload.mode !== 'disabled' }));
  getAccountPerformanceSettings.mockReset().mockResolvedValue({ window_minutes: 60 });
});

const {
  useAuthStore,
  getSettings,
  updateSettings,
  sendTestEmail,
  getWebSearchEmulationConfig,
  updateWebSearchEmulationConfig,
  getAdminApiKey,
  getOverloadCooldownSettings,
  getRateLimit429CooldownSettings,
  updateRateLimit429CooldownSettings,
  getPanelRateLimitSettings,
  updatePanelRateLimitSettings,
  getStreamTimeoutSettings,
  getOpenAIResponseHeaderTimeoutSettings,
  updateOpenAIResponseHeaderTimeoutSettings,
  getRequestFailoverSettings,
  getOpenAIWebSocketIngressSettings,
  updateOpenAIWebSocketIngressSettings,
  getAccountPerformanceSettings,
  updateAccountPerformanceSettings,
  getRectifierSettings,
  getBetaPolicySettings,
  updateBetaPolicySettings,
  listBetaAccounts,
  listBetaGroups,
  getUpstreamBillingProbeSettings,
  updateUpstreamBillingProbeSettings,
  getOllamaCloudUsageSettings,
  updateOllamaCloudUsageSettings,
  getGroups,
  listProxies,
  getProviders,
  updateProvider,
  createProvider,
  deleteProvider,
  fetchPublicSettings,
  adminSettingsFetch,
  showError,
  showSuccess,
} = vi.hoisted(() => ({
  useAuthStore: () => ({ user: { id: 41 }, isAdmin: true }),
  getSettings: vi.fn(),
  updateSettings: vi.fn(),
  sendTestEmail: vi.fn(),
  getWebSearchEmulationConfig: vi.fn(),
  updateWebSearchEmulationConfig: vi.fn(),
  getAdminApiKey: vi.fn(),
  getOverloadCooldownSettings: vi.fn(),
  getRateLimit429CooldownSettings: vi.fn(),
  updateRateLimit429CooldownSettings: vi.fn(),
  getPanelRateLimitSettings: vi.fn().mockResolvedValue({
    enabled: true,
    user_rpm: 240,
    heavy_rpm: 60,
    exempt_admin: true,
    public_ip_rpm: 300,
  }),
  updatePanelRateLimitSettings: vi.fn().mockImplementation(async (payload) => payload),
  getStreamTimeoutSettings: vi.fn(),
  getOpenAIResponseHeaderTimeoutSettings: vi.fn(),
  updateOpenAIResponseHeaderTimeoutSettings: vi.fn(),
  getRequestFailoverSettings: vi.fn().mockResolvedValue({ enabled: false, first_output_seconds: 30, high_effort_first_output_seconds: 120, max_timeout_switches: 2 }),
  getOpenAIWebSocketIngressSettings: vi.fn(),
  updateOpenAIWebSocketIngressSettings: vi.fn(),
  getAccountPerformanceSettings: vi.fn(),
  updateAccountPerformanceSettings: vi.fn().mockImplementation(async (payload) => payload),
  getRectifierSettings: vi.fn(),
  getBetaPolicySettings: vi.fn(),
  updateBetaPolicySettings: vi.fn(),
  listBetaAccounts: vi.fn(),
  listBetaGroups: vi.fn(),
  getUpstreamBillingProbeSettings: vi.fn().mockResolvedValue({
    enabled: true,
    interval_minutes: 30,
  }),
  updateUpstreamBillingProbeSettings: vi.fn().mockImplementation(async (payload) => payload),
  getOllamaCloudUsageSettings: vi.fn().mockResolvedValue({
    enabled: false,
    interval_minutes: 60,
    debounce_minutes: 1,
  }),
  updateOllamaCloudUsageSettings: vi.fn().mockImplementation(async (payload) => payload),
  getGroups: vi.fn(),
  listProxies: vi.fn(),
  getProviders: vi.fn(),
  updateProvider: vi.fn(),
  createProvider: vi.fn(),
  deleteProvider: vi.fn(),
  fetchPublicSettings: vi.fn(),
  adminSettingsFetch: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn(),
}));

const localeRef = vi.hoisted(() => ({ value: "zh-CN" }));

vi.mock("@/api", () => ({
  adminAPI: {
    settings: {
      getSettings,
      updateSettings,
      sendTestEmail,
      getWebSearchEmulationConfig,
      updateWebSearchEmulationConfig,
      getAdminApiKey,
      getOverloadCooldownSettings,
      getRateLimit429CooldownSettings,
      updateRateLimit429CooldownSettings,
      getPanelRateLimitSettings,
      updatePanelRateLimitSettings,
      getStreamTimeoutSettings,
      getOpenAIResponseHeaderTimeoutSettings,
      updateOpenAIResponseHeaderTimeoutSettings,
      getRequestFailoverSettings,
      getOpenAIWebSocketIngressSettings,
      updateOpenAIWebSocketIngressSettings,
      getAccountPerformanceSettings,
      updateAccountPerformanceSettings,
      getRectifierSettings,
      getBetaPolicySettings,
      updateBetaPolicySettings,
    },
    accounts: {
      list: listBetaAccounts,
      getUpstreamBillingProbeSettings,
      updateUpstreamBillingProbeSettings,
      getOllamaCloudUsageSettings,
      updateOllamaCloudUsageSettings,
    },
    groups: {
      list: listBetaGroups,
      getAll: getGroups,
    },
    proxies: {
      list: listProxies,
      getAll: async () => (await listProxies())?.items ?? [],
    },
    payment: {
      getProviders,
      updateProvider,
      createProvider,
      deleteProvider,
    },
  },
}));

vi.mock("@/stores/auth", () => ({ useAuthStore }));
vi.mock("@/stores", () => ({
  useAuthStore,
  useAppStore: () => ({
    showError,
    showSuccess,
    showWarning: vi.fn(),
    showInfo: vi.fn(),
    fetchPublicSettings,
  }),
}));

vi.mock("@/stores/adminSettings", () => ({
  useAdminSettingsStore: () => ({
    fetch: adminSettingsFetch,
  }),
}));

vi.mock("@/composables/useClipboard", () => ({
  useClipboard: () => ({
    copyToClipboard: vi.fn(),
  }),
}));

vi.mock("@/utils/apiError", () => ({
  extractApiErrorMessage: () => "error",
  extractI18nErrorMessage: () => "error",
}));

vi.mock("vue-i18n", async () => {
  const actual = await vi.importActual<typeof import("vue-i18n")>("vue-i18n");
  const translations: Record<string, string> = {
    "admin.settings.wechatConnect.title": "微信登录",
    "admin.settings.wechatConnect.description": "用于微信开放平台或公众号/小程序的第三方登录配置。",
    "admin.settings.wechatConnect.enabledLabel": "启用微信登录",
    "admin.settings.smtp.resendAPIKey": "Resend API Key",
    "admin.settings.wechatConnect.enabledHint": "开启后可使用微信第三方登录回调与授权配置。",
    "admin.settings.wechatConnect.appIdLabel": "AppID",
    "admin.settings.wechatConnect.appIdPlaceholder": "微信开放平台 AppID",
    "admin.settings.wechatConnect.appSecretLabel": "AppSecret",
    "admin.settings.wechatConnect.appSecretConfiguredPlaceholder": "密钥已配置，留空以保留当前值。",
    "admin.settings.wechatConnect.appSecretPlaceholder": "微信开放平台 AppSecret",
    "admin.settings.wechatConnect.appSecretConfiguredHint": "密钥已配置，留空以保留当前值。",
    "admin.settings.wechatConnect.appSecretHint": "填写后会覆盖当前微信密钥。",
    "admin.settings.wechatConnect.modeLabel": "模式",
    "admin.settings.wechatConnect.openModeLabel": "非微信环境使用开放平台",
    "admin.settings.wechatConnect.openModeHint": "浏览器不在微信内时，自动走开放平台扫码授权。",
    "admin.settings.wechatConnect.mpModeLabel": "微信环境使用公众号",
    "admin.settings.wechatConnect.mpModeHint": "浏览器在微信内时，自动走公众号授权。",
    "admin.settings.wechatConnect.redirectUrlLabel": "回调地址",
    "admin.settings.wechatConnect.redirectUrlPlaceholder": "https://your-site.com/api/v1/auth/oauth/wechat/callback",
    "admin.settings.wechatConnect.generateAndCopy": "使用当前站点生成并复制",
    "admin.settings.wechatConnect.redirectUrlSetAndCopied": "已使用当前站点生成回调地址并复制到剪贴板",
    "admin.settings.wechatConnect.frontendRedirectUrlLabel": "前端回调地址",
    "admin.settings.wechatConnect.frontendRedirectUrlPlaceholder": "/auth/wechat/callback",
    "admin.settings.wechatConnect.frontendRedirectUrlHint": "通常用于前端路由回调地址，需与后端配置保持一致。",
    "admin.settings.authSourceDefaults.title": "认证来源默认值",
    "admin.settings.authSourceDefaults.description": "按注册来源配置新用户默认余额、并发、订阅与授权策略。",
    "admin.settings.authSourceDefaults.requireEmailLabel": "第三方注册强制补充邮箱",
    "admin.settings.authSourceDefaults.requireEmailHint": "启用后，Linux DO、OIDC、微信注册缺少邮箱时必须先补充邮箱地址。",
    "admin.settings.authSourceDefaults.enabledHint": "以下默认值会在该来源注册新用户时发放；首次绑定时授权仅作用于已有账号绑定该来源。",
    "admin.settings.authSourceDefaults.sources.email.title": "邮箱注册",
    "admin.settings.authSourceDefaults.sources.email.description": "适用于邮箱密码注册的新用户默认配额。",
    "admin.settings.authSourceDefaults.sources.linuxdo.title": "Linux DO 登录",
    "admin.settings.authSourceDefaults.sources.linuxdo.description": "适用于 Linux DO 第三方注册的新用户默认配额。",
    "admin.settings.authSourceDefaults.sources.oidc.title": "OIDC 登录",
    "admin.settings.authSourceDefaults.sources.oidc.description": "适用于 OIDC 第三方注册的新用户默认配额。",
    "admin.settings.authSourceDefaults.sources.wechat.title": "微信登录",
    "admin.settings.authSourceDefaults.sources.wechat.description": "适用于微信第三方注册的新用户默认配额。",
    "admin.settings.authSourceDefaults.grantOnFirstBindLabel": "首次绑定时授权",
    "admin.settings.authSourceDefaults.grantOnFirstBindHint": "已有账号首次绑定该来源时发放默认权益。",
    "admin.settings.authSourceDefaults.defaultSubscriptionsLabel": "默认订阅",
    "admin.settings.authSourceDefaults.defaultSubscriptionsHint": "仅对当前认证来源生效，未配置时不追加来源专属订阅。",
    "admin.settings.authSourceDefaults.noSourceSubscriptions": "当前来源未配置专属默认订阅。",
    "admin.settings.paymentVisibleMethods.methodLabel": "{title} 可见方式",
    "admin.settings.paymentVisibleMethods.methodHint": "控制前台结算页是否展示该方式，以及展示时使用的来源键。",
    "admin.settings.paymentVisibleMethods.sourceLabel": "支付来源",
    "admin.settings.paymentVisibleMethods.sourceHint": "启用后必须明确选择一个来源；未配置状态不会对外展示该支付方式。",
    "admin.settings.paymentVisibleMethods.sourceRequiredError": "{title} 已启用，请先选择支付来源。",
    "admin.settings.payment.configGuide": "查看支付配置说明",
    "admin.settings.payment.findProvider": "查看支持的支付方式",
    "admin.settings.openaiExperimentalScheduler.title": "OpenAI 实验调度策略",
    "admin.settings.openaiExperimentalScheduler.description": "默认关闭。开启后仅影响本网关在 OpenAI 账号间的实验性调度选择逻辑，不代表上游 OpenAI 官方能力。",
    "admin.settings.openaiExperimentalScheduler.lowRatePriorityTitle": "低倍率优先",
    "admin.settings.openaiExperimentalScheduler.lowRatePriorityDescription": "开启后优先选择计费倍率较低的账号；倍率相同时，再比较账号优先级和当前负载等。启用实验调度策略后，此开关不生效。",
    "admin.settings.openaiExperimentalScheduler.oauthRateTitle": "OAuth 调度参考倍率",
    "admin.settings.openaiExperimentalScheduler.oauthRatePriorityDescription": "OAuth 账号按此参考倍率参与低倍率优先排序；留空时使用各自的账号倍率。API Key 账号优先使用有效探测倍率，无有效探测时使用账号倍率。",
    "admin.settings.openaiExperimentalScheduler.oauthRateWeightedDescription": "计算“计费倍率”得分时，OAuth 账号使用此参考倍率；留空时使用各自的账号倍率。API Key 账号优先使用有效探测倍率，无有效探测时使用账号倍率。",
    "admin.settings.openaiExperimentalScheduler.oauthRateInvalid": "OAuth 调度参考倍率必须是非负数字，或留空以使用账号倍率。",
    "admin.settings.openaiExperimentalScheduler.stickyWeightedTitle": "粘性加权",
    "admin.settings.openaiExperimentalScheduler.stickyWeightedDescription": "开启后 previous_response_id 和 session_hash 粘性进入高级调度打分；关闭时仍按旧逻辑硬命中粘性账号。",
    "admin.settings.openaiExperimentalScheduler.subscriptionPriorityTitle": "订阅优先",
    "admin.settings.openaiExperimentalScheduler.subscriptionPriorityDescription": "开启后先在 ChatGPT 订阅账号池中按权值选取；订阅池拿不到席位时再回退到非订阅账号池。",
    "admin.settings.openaiExperimentalScheduler.weightsTitle": "调度权值覆盖",
    "admin.settings.openaiExperimentalScheduler.weightsDescription": "留空时使用配置/环境变量值；配置未设置时使用内置默认值。页面非空设置优先。",
    "admin.settings.openaiExperimentalScheduler.defaultPlaceholder": "配置/默认：{value}",
    "admin.settings.openaiExperimentalScheduler.topKLabel": "TopK",
    "admin.settings.openaiExperimentalScheduler.priorityWeight": "优先级",
    "admin.settings.openaiExperimentalScheduler.loadWeight": "负载",
    "admin.settings.openaiExperimentalScheduler.queueWeight": "排队",
    "admin.settings.openaiExperimentalScheduler.errorRateWeight": "错误率",
    "admin.settings.openaiExperimentalScheduler.ttftWeight": "首包延迟",
    "admin.settings.openaiExperimentalScheduler.resetWeight": "重置窗口",
    "admin.settings.openaiExperimentalScheduler.quotaHeadroomWeight": "额度余量",
    "admin.settings.openaiExperimentalScheduler.upstreamCostWeight": "计费倍率",
    "admin.settings.openaiExperimentalScheduler.previousResponseWeight": "previous_response 粘性",
    "admin.settings.openaiExperimentalScheduler.sessionStickyWeight": "session_hash 粘性",
    "admin.settings.upstreamBillingProbe.title": "上游倍率自动探测",
    "admin.settings.upstreamBillingProbe.balanceRecoveryHint": "余额不足 403 充值后自动恢复；人工关闭调度保持关闭。",
    "admin.settings.upstreamBillingProbe.description": "定期获取 OpenAI API Key 所连接上游 Sub2API 站点声明的计费倍率。",
    "admin.settings.upstreamBillingProbe.enabled": "启用全局自动探测",
    "admin.settings.upstreamBillingProbe.enabledHint": "开启后，仅对账号自身已启用自动检测的账号执行定时探测。",
    "admin.settings.upstreamBillingProbe.intervalMinutes": "探测周期（分钟）",
    "admin.settings.upstreamBillingProbe.intervalHint": "范围 5–1440 分钟。",
    "admin.settings.upstreamBillingProbe.saved": "上游倍率自动探测设置已保存",
    "admin.settings.upstreamBillingProbe.saveFailed": "保存上游倍率自动探测设置失败",
    "admin.settings.openaiFastPolicy.summaryTargetModels": "目标模型",
    "admin.settings.openaiFastPolicy.summaryAllModels": "全部模型",
    "admin.settings.openaiFastPolicy.summaryOtherModels": "其他模型",
    "admin.settings.openaiFastPolicy.summaryAction.filter": "过滤",
    "admin.settings.openaiFastPolicy.summaryAction.pass": "透传",
    "admin.settings.security.passkeyDeploymentHint":
      "请由服务器运维在部署配置中将 webauthn.enabled 设为 true，填写 webauthn.rp_id（仅域名）与 webauthn.rp_origins（完整 HTTPS 来源），然后重启服务。",
    "admin.settings.site.uploadImage": "上传图片",
    "admin.settings.site.remove": "移除",
    "admin.settings.platformQuota.platform": "平台",
    "admin.settings.platformQuota.daily": "日限额 (USD)",
    "admin.settings.platformQuota.weekly": "周限额 (USD)",
    "admin.settings.platformQuota.monthly": "月限额 (USD, 30天滚动)",
    "admin.settings.platformQuota.placeholder": "不限",
    "admin.settings.defaults.defaultPlatformQuotas": "默认平台限额（注册时分配）",
    "admin.settings.defaults.defaultPlatformQuotasHint": "新用户注册时自动写入平台限额记录；已有用户不受影响。留空 = 该平台该窗口不限制。",
    "admin.settings.defaults.platformQuotaNotice": "月限额为 30 天滚动窗口，非自然月",
    "admin.settings.authSourceDefaults.platformQuotasOverride": "平台限额覆盖",
    "admin.settings.authSourceDefaults.platformQuotasOverrideHint": "留空的字段继承「系统默认平台限额」；填 0 表示禁止该窗口使用。",
  };
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, string>) =>
        (translations[key] ?? key).replace(/\{(\w+)\}/g, (_, token) => params?.[token] ?? `{${token}}`),
      locale: localeRef,
    }),
  };
});

const AppLayoutStub = { template: "<div><slot /></div>" };
const ToggleStub = defineComponent({
  props: {
    modelValue: {
      type: Boolean,
      default: false,
    },
  },
  emits: ["update:modelValue"],
  inheritAttrs: false,
  setup(props, { attrs, emit }) {
    return () =>
      h("input", {
        ...attrs,
        class: "toggle-stub",
        type: "checkbox",
        checked: props.modelValue,
        onChange: (event: Event) => {
          emit("update:modelValue", (event.target as HTMLInputElement).checked);
        },
      });
  },
});

const SelectStub = defineComponent({
  props: {
    modelValue: {
      type: [String, Number, Boolean, null],
      default: "",
    },
    options: {
      type: Array,
      default: () => [],
    },
    placeholder: {
      type: String,
      default: "",
    },
  },
  emits: ["update:modelValue", "change"],
  setup(props, { emit }) {
    const onChange = (event: Event) => {
      const target = event.target as HTMLSelectElement;
      emit("update:modelValue", target.value);
      const option =
        (props.options as Array<Record<string, unknown>>).find(
          (item) => String(item.value ?? "") === target.value,
        ) ?? null;
      emit("change", target.value, option);
    };

    return () =>
      h(
        "select",
        {
          class: "select-stub",
          value: props.modelValue ?? "",
          "data-placeholder": props.placeholder,
          onChange,
        },
        (props.options as Array<Record<string, unknown>>).map((option) =>
          h(
            "option",
            {
              key: `${String(option.value ?? "")}:${String(option.label ?? "")}`,
              value: option.value as string,
            },
            String(option.label ?? ""),
          ),
        ),
      );
  },
});

const ImageUploadStub = defineComponent({
  props: {
    modelValue: {
      type: String,
      default: "",
    },
    uploadLabel: {
      type: String,
      default: "",
    },
    removeLabel: {
      type: String,
      default: "",
    },
    placeholder: {
      type: String,
      default: "",
    },
  },
  setup(props) {
    return () =>
      h("div", {
        class: "image-upload-stub",
        "data-model-value": props.modelValue,
        "data-upload-label": props.uploadLabel,
        "data-remove-label": props.removeLabel,
        "data-placeholder": props.placeholder,
      });
  },
});

const baseSettingsResponse = {
  registration_enabled: true,
  login_rate_limit_enabled: true,
  email_verify_enabled: false,
  registration_email_suffix_whitelist: [],
  promo_code_enabled: true,
  invitation_code_enabled: false,
  password_reset_enabled: false,
  totp_enabled: false,
  totp_encryption_key_configured: false,
  passkey_enabled: true,
  passkey_configured: true,
  passkey_rp_id: "sub3.nebula-spaces.com",
  passkey_rp_origins: ["https://sub3.nebula-spaces.com"],
  default_balance: 0,
  default_concurrency: 1,
  default_subscriptions: [],
  site_name: "Sub2API",
  site_logo: "",
  site_subtitle: "",
  api_base_url: "",
  contact_info: "",
  doc_url: "",
  home_content: "",
  compact_home_enabled: false,
  excel_bps_enabled: true,
  excel_bps_image_mode: 'native',
  excel_bps_image_relay_enabled: true,
  excel_bps_image_base_url: '',
  excel_bps_image_max_image_mib: 20,
  excel_bps_image_max_images: 20,
  excel_bps_image_max_total_mib: 32,
  excel_bps_image_storage_mib: 1024,
  excel_bps_image_storage_entries: 512,
  excel_bps_image_ttl_minutes: 30,

  hide_ccs_import_button: false,
  table_default_page_size: 20,
  table_page_size_options: [10, 20, 50, 100],
  backend_mode_enabled: false,
  custom_menu_items: [],
  custom_endpoints: [],
  frontend_url: "",
  frontend_url_allowlist: [],
  smtp_host: "",
  email_provider: "smtp",
  resend_api_key_configured: false,
  smtp_port: 587,
  smtp_username: "",
  smtp_password_configured: false,
  smtp_from_email: "",
  smtp_from_name: "",
  smtp_use_tls: true,
  turnstile_enabled: false,
  turnstile_site_key: "",
  turnstile_secret_key_configured: false,
  turnstile_login_exempt_threshold: 100,
  tencent_captcha_enabled: false,
  tencent_captcha_app_id: "",
  tencent_captcha_app_secret_key_configured: false,
  tencent_captcha_cloud_secret_id_configured: false,
  tencent_captcha_cloud_secret_key_configured: false,
  api_key_acl_trust_forwarded_ip: true,
  forwarded_client_ip_headers: [],
  linuxdo_connect_enabled: false,
  linuxdo_connect_client_id: "",
  linuxdo_connect_client_secret_configured: false,
  linuxdo_connect_redirect_url: "",
  wechat_connect_enabled: true,
  wechat_connect_app_id: "wx-app-id-123",
  wechat_connect_app_secret_configured: true,
  wechat_connect_open_enabled: false,
  wechat_connect_mp_enabled: true,
  wechat_connect_mode: "mp",
  wechat_connect_scopes: "",
  wechat_connect_redirect_url:
    "https://admin.example.com/api/v1/auth/oauth/wechat/callback",
  wechat_connect_frontend_redirect_url: "/auth/wechat/callback",
  oidc_connect_enabled: false,
  oidc_connect_provider_name: "OIDC",
  oidc_connect_client_id: "",
  oidc_connect_client_secret_configured: false,
  oidc_connect_issuer_url: "",
  oidc_connect_discovery_url: "",
  oidc_connect_authorize_url: "",
  oidc_connect_token_url: "",
  oidc_connect_userinfo_url: "",
  oidc_connect_jwks_url: "",
  oidc_connect_scopes: "openid email profile",
  oidc_connect_redirect_url: "",
  oidc_connect_frontend_redirect_url: "/auth/oidc/callback",
  oidc_connect_token_auth_method: "client_secret_post",
  oidc_connect_use_pkce: true,
  oidc_connect_validate_id_token: true,
  oidc_connect_allowed_signing_algs: "RS256,ES256,PS256",
  oidc_connect_clock_skew_seconds: 120,
  oidc_connect_require_email_verified: false,
  oidc_connect_userinfo_email_path: "",
  oidc_connect_userinfo_id_path: "",
  oidc_connect_userinfo_username_path: "",
  enable_model_fallback: false,
  fallback_model_anthropic: "",
  fallback_model_openai: "",
  fallback_model_gemini: "",
  fallback_model_antigravity: "",
  grok_default_text_model: "grok-4.5",
  grok_cross_client_model_map_enabled: false,
  grok_video_source_url_enabled: false,
  enable_identity_patch: false,
  identity_patch_prompt: "",
  ops_monitoring_enabled: false,
  ops_realtime_monitoring_enabled: false,
  ops_query_mode_default: "auto",
  ops_metrics_interval_seconds: 60,
  balance_merge_settlement_enabled: false,
  balance_merge_settlement_user_ids: [],
  min_claude_code_version: "",
  max_claude_code_version: "",
  allow_ungrouped_key_scheduling: false,
  retry_mode: "safe",
  openai_ttft_mode: "semantic",
  enable_fingerprint_unification: true,
  enable_metadata_passthrough: false,
  enable_cch_signing: false,
  enable_claude_oauth_system_prompt_injection: true,
  claude_oauth_system_prompt: "",
  claude_oauth_system_prompt_blocks: "",
  enable_anthropic_cache_ttl_1h_injection: false,
  rewrite_message_cache_control: false,
  enable_client_dateline_normalization: true,
  antigravity_user_agent_version: "",
  openai_codex_user_agent: "",
  payment_enabled: true,
  payment_min_amount: 1,
  payment_max_amount: 10000,
  payment_daily_limit: 50000,
  payment_order_timeout_minutes: 30,
  payment_max_pending_orders: 3,
  payment_enabled_types: [],
  payment_balance_disabled: false,
  payment_balance_recharge_multiplier: 1,
  payment_subscription_usd_to_cny_rate: 0,
  payment_recharge_fee_rate: 0,
  payment_recharge_bonus_tiers: [],
  payment_recharge_bonus_mode: "bonus",
  payment_recharge_bonus_notice: "",
  payment_load_balance_strategy: "round-robin",
  payment_product_name_prefix: "",
  payment_product_name_suffix: "",
  payment_help_image_url: "",
  payment_help_text: "",
  payment_cancel_rate_limit_enabled: false,
  payment_cancel_rate_limit_max: 10,
  payment_cancel_rate_limit_window: 1,
  payment_cancel_rate_limit_unit: "day",
  payment_cancel_rate_limit_window_mode: "rolling",
  payment_visible_method_alipay_source: "alipay_direct",
  payment_visible_method_wxpay_source: "invalid-source",
  payment_visible_method_alipay_enabled: true,
  payment_visible_method_wxpay_enabled: true,
  openai_low_upstream_rate_priority_enabled: false,
  openai_oauth_scheduling_rate_multiplier: 1,
  openai_advanced_scheduler_enabled: false,
  openai_advanced_scheduler_sticky_weighted_enabled: false,
  openai_advanced_scheduler_subscription_priority_enabled: false,
  openai_advanced_scheduler_lb_top_k: "",
  openai_advanced_scheduler_weight_priority: "",
  openai_advanced_scheduler_weight_load: "",
  openai_advanced_scheduler_weight_queue: "",
  openai_advanced_scheduler_weight_error_rate: "",
  openai_advanced_scheduler_weight_ttft: "",
  openai_advanced_scheduler_weight_reset: "",
  openai_advanced_scheduler_weight_quota_headroom: "",
  openai_advanced_scheduler_weight_upstream_cost: "",
  openai_advanced_scheduler_weight_previous_response: "",
  openai_advanced_scheduler_weight_session_sticky: "",
  openai_advanced_scheduler_effective_lb_top_k: "7",
  openai_advanced_scheduler_effective_weight_priority: "1",
  openai_advanced_scheduler_effective_weight_load: "1",
  openai_advanced_scheduler_effective_weight_queue: "0.7",
  openai_advanced_scheduler_effective_weight_error_rate: "0.8",
  openai_advanced_scheduler_effective_weight_ttft: "0.5",
  openai_advanced_scheduler_effective_weight_reset: "0",
  openai_advanced_scheduler_effective_weight_quota_headroom: "0",
  openai_advanced_scheduler_effective_weight_upstream_cost: "0",
  openai_advanced_scheduler_effective_weight_previous_response: "5",
  openai_advanced_scheduler_effective_weight_session_sticky: "3",
  balance_low_notify_enabled: false,
  balance_low_notify_threshold: 0,
  balance_low_notify_recharge_url: "",
  subscription_expiry_notify_enabled: true,
  account_quota_notify_enabled: false,
  account_quota_notify_emails: [],
  // 平台限额嵌套字段（新后端契约）
  default_platform_quotas: {
    anthropic:   { daily: null, weekly: null, monthly: null },
    openai:      { daily: null, weekly: 12.5, monthly: null },
    gemini:      { daily: null, weekly: null, monthly: 200 },
    antigravity: { daily: null, weekly: null, monthly: null },
  },
};

function mountView() {
  return mount(SettingsView, {
    global: {
      stubs: {
        teleport: true,
        ThemeCustomizer: true,
        AppLayout: AppLayoutStub,
        RouterLink: RouterLinkStub,
        AdminAccessKeysSettings: true,
        Select: SelectStub,
        Toggle: ToggleStub,
        Icon: true,
        ConfirmDialog: true,
        PaymentProviderList: true,
        PaymentProviderDialog: true,
        GroupBadge: true,
        GroupOptionItem: true,
        ProxySelector: true,
        ImageUpload: ImageUploadStub,
        BackupSettings: true,
        EmailTemplateEditor: true,
      },
      plugins: [createPinia()],
    },
  });
}

async function openPaymentTab(wrapper: ReturnType<typeof mountView>) {
  const paymentTabButton = wrapper
    .findAll("button")
    .find((node) => node.text().includes("admin.settings.tabs.payment"));

  expect(paymentTabButton).toBeDefined();
  await paymentTabButton?.trigger("click");
  await flushPromises();
}

async function openSecurityTab(wrapper: ReturnType<typeof mountView>) {
  const securityTabButton = wrapper
    .findAll("button")
    .find((node) => node.text().includes("admin.settings.tabs.security"));

  expect(securityTabButton).toBeDefined();
  await securityTabButton?.trigger("click");
  await flushPromises();
}

async function openGatewayTab(wrapper: ReturnType<typeof mountView>) {
  const gatewayTabButton = wrapper
    .findAll("button")
    .find((node) => node.text().includes("admin.settings.tabs.gateway"));

  expect(gatewayTabButton).toBeDefined();
  await gatewayTabButton?.trigger("click");
  await flushPromises();
}

async function openUsersTab(wrapper: ReturnType<typeof mountView>) {
  const usersTabButton = wrapper
    .findAll("button")
    .find((node) => node.text().includes("admin.settings.tabs.users"));

  expect(usersTabButton).toBeDefined();
  await usersTabButton?.trigger("click");
  await flushPromises();
}

describe("admin SettingsView email domain quota copy", () => {
  it("documents the email domain quota and empty-whitelist behavior in both locales", () => {
    expect(zhCommon.auth.emailDomainRegistrationLimit).toContain("主流邮箱");
    expect(zhCommon.auth.emailDomainRegistrationLimit).toContain("联系客服");
    expect(enCommon.auth.emailDomainRegistrationLimit).toContain("mainstream email");
    expect(enCommon.auth.emailDomainRegistrationLimit).toContain("contact support");

    // 白名单 hint 描述严格默认语义；额度语义移入独立开关的 hint。
    const zhWhitelistHint = zhSettings.settings.registration.emailSuffixWhitelistHint;
    const enWhitelistHint = enSettings.settings.registration.emailSuffixWhitelistHint;
    expect(zhWhitelistHint).toContain("留空则不限制");
    expect(enWhitelistHint).toContain("leave empty for no restriction");

    const zhQuotaHint = zhSettings.settings.registration.emailDomainQuotaHint;
    const enQuotaHint = enSettings.settings.registration.emailDomainQuotaHint;
    expect(zhQuotaHint).toContain("其他可注册主域名各限注册一个账户");
    expect(zhQuotaHint).toContain("关闭时非白名单域名直接拒绝");
    expect(enQuotaHint).toContain("one account");
    expect(enQuotaHint).toContain("When disabled");
  });
});

describe("admin SettingsView Resend provider", () => {
  beforeEach(() => {
    localStorage.removeItem("sub2api:new-feature-notices:v1:41");
    let saved = {
      ...baseSettingsResponse,
      email_verify_enabled: true,
      email_provider: "smtp",
      resend_api_key_configured: false,
    };
    getSettings.mockReset().mockImplementation(async () => structuredClone(saved));
    updateSettings.mockReset().mockImplementation(async (payload) => {
      const publicPayload = JSON.parse(JSON.stringify(payload));
      const configured = saved.resend_api_key_configured || Boolean(publicPayload.resend_api_key);
      // The server never echoes write-only secrets in PUT or GET responses.
      delete publicPayload.resend_api_key;
      delete publicPayload.smtp_password;
      saved = { ...saved, ...publicPayload, resend_api_key_configured: configured };
      return structuredClone(saved);
    });
    sendTestEmail.mockReset().mockResolvedValue({ message: "Fixture test email accepted" });
    getWebSearchEmulationConfig.mockResolvedValue({ enabled: false, providers: [] });
    updateWebSearchEmulationConfig.mockResolvedValue({ enabled: false, providers: [] });
    getGroups.mockResolvedValue([]);
    getProviders.mockResolvedValue({ data: [] });
    fetchPublicSettings.mockResolvedValue(undefined);
    adminSettingsFetch.mockResolvedValue(undefined);
  });

  it('persists the opt-in supplier operations switch through admin settings', async () => {
    settingsRoute.query = { tab: 'features' };
    const wrapper = mountView();
    await flushPromises();
    const toggle = wrapper.get<HTMLInputElement>('#paofu-ops-enabled');
    expect(toggle.element.checked).toBe(false);
    await toggle.setValue(true);
    await wrapper.get('form').trigger('submit');
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledWith(expect.objectContaining({ paofu_ops_enabled: true }));
    wrapper.unmount();
    const reloaded = mountView();
    await flushPromises();
    expect(reloaded.get<HTMLInputElement>('#paofu-ops-enabled').element.checked).toBe(true);
    reloaded.unmount();
  });

  it('persists the error balance display mode and resolves its settings anchor', async () => {
    settingsRoute.query = { tab: 'features' };
    settingsRoute.hash = '#settings-section-error-requests';
    const wrapper = mountView();
    await flushPromises();
    const selector = '[name="error-requests-balance-mode"]';
    expect(wrapper.get<HTMLInputElement>(`${selector}[value="hide"]`).element.checked).toBe(true);
    await wrapper.get(`${selector}[value="collapse"]`).setValue();
    await wrapper.get('form').trigger('submit');
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledWith(expect.objectContaining({ error_requests_balance_mode: 'collapse' }));
    wrapper.unmount();
    const reloaded = mountView();
    await flushPromises();
    expect(reloaded.get<HTMLInputElement>(`${selector}[value="collapse"]`).element.checked).toBe(true);
    expect(reloaded.get('#settings-section-error-requests').isVisible()).toBe(true);
  });

  async function openEmailTab(wrapper: ReturnType<typeof mountView>) {
    await wrapper.get('#settings-tab-email').trigger('click');
    await flushPromises();
  }

  it("saves explicit provider/key, clears the key, reloads configured-only, omits blank saves, and tests saved or replacement keys", async () => {
    const wrapper = mountView();
    await flushPromises();
    await openEmailTab(wrapper);
    expect(wrapper.find('[data-testid="resend-api-key"]').exists()).toBe(false);
    await wrapper.get('[data-testid="email-provider-select"]').setValue('resend');
    const key = wrapper.get<HTMLInputElement>('[data-testid="resend-api-key"]');
    expect(key.attributes('type')).toBe('password');
    await key.setValue('re_fictional_first');
    await wrapper.get('form').trigger('submit');
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings.mock.calls[0]![0]).toMatchObject({ email_provider: 'resend', resend_api_key: 're_fictional_first' });
    expect(key.element.value).toBe('');
    expect(key.attributes('placeholder')).toBe('admin.settings.smtp.resendKeyConfiguredPlaceholder');
    const response = await getSettings();
    expect(response).toMatchObject({ email_provider: 'resend', resend_api_key_configured: true });
    expect(response).not.toHaveProperty('resend_api_key');
    expect(JSON.stringify(response)).not.toContain('re_fictional_first');
    wrapper.unmount();

    const reloaded = mountView();
    await flushPromises();
    await openEmailTab(reloaded);
    expect(reloaded.get<HTMLSelectElement>('[data-testid="email-provider-select"]').element.value).toBe('resend');
    const reloadedKey = reloaded.get<HTMLInputElement>('[data-testid="resend-api-key"]');
    expect(reloadedKey.element.value).toBe('');
    expect(reloadedKey.attributes('placeholder')).toBe('admin.settings.smtp.resendKeyConfiguredPlaceholder');
    await reloaded.get('form').trigger('submit');
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledTimes(2);
    const blankSave = JSON.parse(JSON.stringify(updateSettings.mock.calls[1]![0]));
    expect(blankSave.email_provider).toBe('resend');
    expect(blankSave).not.toHaveProperty('resend_api_key');
    expect(await getSettings()).toMatchObject({ resend_api_key_configured: true });

    const testCard = reloaded.get('#settings-section-test-email').element.closest('.card')!;
    const recipient = reloaded.findAll('input').find(node => testCard.contains(node.element) && node.attributes('type') === 'email')!;
    const send = reloaded.findAll('button').find(node => testCard.contains(node.element))!;
    await recipient.setValue('recipient@example.net');
    await send.trigger('click');
    await flushPromises();
    expect(sendTestEmail).toHaveBeenCalledTimes(1);
    const savedKeyTest = JSON.parse(JSON.stringify(sendTestEmail.mock.calls[0]![0]));
    expect(savedKeyTest).toMatchObject({ email: 'recipient@example.net', email_provider: 'resend' });
    expect(savedKeyTest).not.toHaveProperty('resend_api_key');
    await reloadedKey.setValue('re_fictional_replacement');
    await send.trigger('click');
    await flushPromises();
    expect(sendTestEmail).toHaveBeenCalledTimes(2);
    expect(sendTestEmail.mock.calls[1]![0]).toMatchObject({ email: 'recipient@example.net', email_provider: 'resend', resend_api_key: 're_fictional_replacement' });
    expect(await getSettings()).not.toHaveProperty('resend_api_key');
  });

  it.each([0, 1])("dismisses Resend at entry %s and preserves A/B/C notice persistence", async (index) => {
    const old = NEW_FEATURE_NOTICES.protocolFeatureSwitches;
    localStorage.setItem('sub2api:new-feature-notices:v1:41', JSON.stringify([old]));
    const wrapper = mountView();
    await flushPromises();
    await openEmailTab(wrapper);

    const provider = wrapper.get<HTMLSelectElement>('[data-testid="email-provider-select"]');
    expect(provider.element.value).toBe("smtp");
    await provider.setValue("resend");
    await flushPromises();
    expect(wrapper.find('[data-testid="resend-api-key"]').exists()).toBe(true);
    expect(wrapper.text()).toContain("Resend API Key");
    const emailNoticeBadges = () => wrapper.findAllComponents(NewFeatureBadge)
      .filter((badge) => badge.props("noticeId") === NEW_FEATURE_NOTICES.resendEmailProvider)
      .flatMap((badge) => badge.findAll('[data-testid="new-feature-badge"]'));
    expect(emailNoticeBadges()).toHaveLength(2);
    await emailNoticeBadges()[index]!.trigger("click");
    await flushPromises();
    expect(emailNoticeBadges()).toHaveLength(0);
    expect(JSON.parse(localStorage.getItem("sub2api:new-feature-notices:v1:41") ?? "[]"))
      .toContain(NEW_FEATURE_NOTICES.resendEmailProvider);
    wrapper.unmount();
    const reloaded = mountView();
    await flushPromises();
    await openEmailTab(reloaded);
    expect(reloaded.findAllComponents(NewFeatureBadge)
      .filter(b => [old, NEW_FEATURE_NOTICES.resendEmailProvider].includes(b.props('noticeId')))
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]'))).toHaveLength(0);
    const future = mount(NewFeatureBadge, { props: { noticeId: 'fixture-future-mail-provider-C', userId: 41 }, global: { plugins: [createPinia()] } });
    expect(future.find('[data-testid="new-feature-badge"]').exists()).toBe(true);
    expect(updateSettings).not.toHaveBeenCalled();
  });

  it("registers the new notice separately and provides English and Chinese setup guidance", () => {
    expect(NEW_FEATURE_NOTICES.resendEmailProvider).toBe("resend-transactional-email-provider-v1");
    expect(zhSettings.settings.smtp.resendHint).toContain("验证发件域名");
    expect(enSettings.settings.smtp.resendHint).toContain("verify the sender domain");
    expect(zhSettings.settings.smtp.resendKeyConfiguredHint).toContain("留空");
    expect(enSettings.settings.smtp.resendKeyConfiguredHint).toContain("Leave empty");
  });
});

describe("admin SettingsView payment visible method controls", () => {
  beforeEach(() => {
    getSettings.mockReset();
    updateSettings.mockReset();
    getWebSearchEmulationConfig.mockReset();
    updateWebSearchEmulationConfig.mockReset();
    getAdminApiKey.mockReset();
    getOverloadCooldownSettings.mockReset();
    getRateLimit429CooldownSettings.mockReset();
    updateRateLimit429CooldownSettings.mockReset();
    getStreamTimeoutSettings.mockReset();
    getRectifierSettings.mockReset();
    getBetaPolicySettings.mockReset();
    getUpstreamBillingProbeSettings.mockReset();
    updateUpstreamBillingProbeSettings.mockReset();
    getOllamaCloudUsageSettings.mockReset();
    updateOllamaCloudUsageSettings.mockReset();
    getGroups.mockReset();
    listProxies.mockReset();
    getProviders.mockReset();
    updateProvider.mockReset();
    createProvider.mockReset();
    deleteProvider.mockReset();
    fetchPublicSettings.mockReset();
    adminSettingsFetch.mockReset();
    showError.mockReset();
    showSuccess.mockReset();
    localeRef.value = "zh-CN";
    localStorage.removeItem("sub2api:new-feature-notices:v1:41");

    getSettings.mockResolvedValue({ ...baseSettingsResponse });
    updateSettings.mockImplementation(async (payload) => ({
      ...baseSettingsResponse,
      ...payload,
    }));
    getWebSearchEmulationConfig.mockResolvedValue({
      enabled: false,
      providers: [],
    });
    updateWebSearchEmulationConfig.mockResolvedValue({
      enabled: false,
      providers: [],
    });
    getAdminApiKey.mockResolvedValue({
      exists: false,
      masked_key: "",
    });
    getOverloadCooldownSettings.mockResolvedValue({
      enabled: true,
      cooldown_minutes: 10,
    });
    getRateLimit429CooldownSettings.mockResolvedValue({
      enabled: true,
      cooldown_seconds: 5,
    });
    updateRateLimit429CooldownSettings.mockImplementation(async (payload) => payload);
    getStreamTimeoutSettings.mockResolvedValue({
      enabled: true,
      action: "temp_unsched",
      temp_unsched_minutes: 5,
      threshold_count: 3,
      threshold_window_minutes: 10,
    });
    getRectifierSettings.mockResolvedValue({
      enabled: true,
      thinking_signature_enabled: true,
      thinking_budget_enabled: true,
      apikey_signature_enabled: false,
      apikey_signature_patterns: [],
    });
    getBetaPolicySettings.mockResolvedValue({
      rules: [],
    });
    getUpstreamBillingProbeSettings.mockResolvedValue({
      enabled: true,
      interval_minutes: 30,
    });
    updateUpstreamBillingProbeSettings.mockImplementation(async (payload) => payload);
    getOllamaCloudUsageSettings.mockResolvedValue({
      enabled: false,
      interval_minutes: 60,
      debounce_minutes: 1,
    });
    updateOllamaCloudUsageSettings.mockImplementation(async (payload) => payload);
    getGroups.mockResolvedValue([]);
    listProxies.mockResolvedValue({
      items: [],
    });
    getProviders.mockResolvedValue({
      data: [],
    });
    fetchPublicSettings.mockResolvedValue(undefined);
    adminSettingsFetch.mockResolvedValue(undefined);
  });

  it("offers DeepSeek alongside existing search providers and saves its settings", async () => {
    getWebSearchEmulationConfig.mockResolvedValue({ enabled: true, providers: [] });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const add = wrapper.findAll('button').find(b => b.text() === 'admin.settings.webSearchEmulation.addProvider');
    await add!.trigger('click');
    const providerSelect = wrapper.findAll('select').find(s => s.find('option[value="deepseek"]').exists())!;
    expect(providerSelect.findAll('option').map(o => o.attributes('value'))).toEqual(['brave', 'tavily', 'deepseek', 'exa', 'searchapi']);
    await providerSelect.setValue('deepseek');
    expect(wrapper.text()).toContain('admin.settings.webSearchEmulation.deepSeekHint');
    await wrapper.get('input[placeholder="admin.settings.webSearchEmulation.apiKeyPlaceholder"]').setValue('fictional-deepseek-key');
    await wrapper.get('form').trigger('submit');
    await flushPromises();
    expect(updateWebSearchEmulationConfig).toHaveBeenCalledWith({ enabled: true, providers: [expect.objectContaining({ type: 'deepseek', api_key: 'fictional-deepseek-key', proxy_id: null })] });
    expect(zhSettings.settings.webSearchEmulation.deepSeekHint).toContain('1–128');
    expect(enSettings.settings.webSearchEmulation.deepSeekHint).toContain('standalone DeepSeek Search API');
  });

  it.each([0, 1, 2])("dismisses DeepSeek notice at entry %s, persists it, and preserves other announcements", async (index) => {
    const old = NEW_FEATURE_NOTICES.protocolFeatureSwitches;
    const future = 'fixture-next-search-provider-announcement';
    localStorage.setItem('sub2api:new-feature-notices:v1:41', JSON.stringify([old]));
    getWebSearchEmulationConfig.mockResolvedValue({ enabled: true, providers: [{ type: 'deepseek', api_key: '', api_key_configured: true, quota_limit: null, proxy_id: null }] });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const badges = () => wrapper.findAllComponents(NewFeatureBadge)
      .filter(b => b.props('noticeId') === NEW_FEATURE_NOTICES.deepSeekSearch)
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]'));
    expect(badges()).toHaveLength(3);
    await badges()[index]!.trigger('click');
    expect(badges()).toHaveLength(0);
    expect(updateWebSearchEmulationConfig).not.toHaveBeenCalled();
    wrapper.unmount();
    const refreshed = mountView();
    await flushPromises();
    expect(refreshed.findAllComponents(NewFeatureBadge)
      .filter(b => b.props('noticeId') === old || b.props('noticeId') === NEW_FEATURE_NOTICES.deepSeekSearch)
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]'))).toHaveLength(0);
    expect(refreshed.findAllComponents(NewFeatureBadge)
      .filter(b => b.props('noticeId') === NEW_FEATURE_NOTICES.serverlessIPRouting)
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]')).length).toBeGreaterThan(0);
    const later = mount(NewFeatureBadge, { props: { noticeId: future, userId: 41 }, global: { plugins: [createPinia()] } });
    expect(later.find('[data-testid="new-feature-badge"]').exists()).toBe(true);
  });

  it("shows the Mistral budget notice independently and keeps its dismissal on remount", async () => {
    localStorage.setItem("sub2api:new-feature-notices:v1:41", JSON.stringify([NEW_FEATURE_NOTICES.protocolFeatureSwitches]));
    const wrapper = mountView();
    await flushPromises();
    const badge = wrapper.findAllComponents(NewFeatureBadge)
      .find(b => b.props('noticeId') === NEW_FEATURE_NOTICES.mistralBudgetUsage);
    expect(badge).toBeDefined();
    await badge!.get('[data-testid="new-feature-badge"]').trigger('click');
    await flushPromises();
    expect(badge!.find('[data-testid="new-feature-badge"]').exists()).toBe(false);
    wrapper.unmount();
    const refreshed = mountView();
    await flushPromises();
    expect(refreshed.findAllComponents(NewFeatureBadge)
      .filter(b => b.props('noticeId') === NEW_FEATURE_NOTICES.mistralBudgetUsage)
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]'))).toHaveLength(0);
    refreshed.unmount();
  });

  it.each([0, 1, 2])("dismisses the BEpusdt notice from real entry %s without changing payment settings", async (index) => {
    const oldNotice = NEW_FEATURE_NOTICES.protocolFeatureSwitches;
    localStorage.setItem("sub2api:new-feature-notices:v1:41", JSON.stringify([oldNotice]));
    getSettings.mockResolvedValue({ ...baseSettingsResponse, payment_enabled_types: ["bepusdt"] });
    const wrapper = mountView();
    await flushPromises();
    await openPaymentTab(wrapper);
    const badges = () => wrapper.findAllComponents(NewFeatureBadge)
      .filter(b => b.props('noticeId') === NEW_FEATURE_NOTICES.bepusdtPayment)
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]'));
    expect(badges()).toHaveLength(3);
    await badges()[index]!.trigger('click');
    await flushPromises();
    expect(badges()).toHaveLength(0);
    expect(wrapper.get('[data-testid="bepusdt-payment-type"]').classes()).toContain('bg-primary-500');
    expect((wrapper.findComponent({ name: 'BEpusdtManager' }).get('details').element as HTMLDetailsElement).open).toBe(false);
    expect(updateSettings).not.toHaveBeenCalled();
    wrapper.unmount();
    const refreshed = mountView();
    await flushPromises();
    expect(refreshed.findAllComponents(NewFeatureBadge)
      .filter(b => b.props('noticeId') === oldNotice || b.props('noticeId') === NEW_FEATURE_NOTICES.bepusdtPayment)
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]'))).toHaveLength(0);
    expect(JSON.parse(localStorage.getItem("sub2api:new-feature-notices:v1:41") ?? '[]'))
      .toEqual([oldNotice, NEW_FEATURE_NOTICES.bepusdtPayment]);
  });

  it("ignores retired forecast settings while saving amount notifications", async () => {
    getSettings.mockResolvedValue({ ...baseSettingsResponse,
      balance_forecast_enabled: true, balance_forecast_threshold_hours: -1,
      balance_forecast_max_notifications: 99, balance_low_notify_enabled: true });
    const wrapper = mountView();
    await flushPromises();
    expect(wrapper.find('[data-testid="balance-forecast-settings"]').exists()).toBe(false);
    expect(wrapper.findAllComponents(NewFeatureBadge)
      .some(b => b.props('noticeId') === 'balance-exhaustion-forecast-initial-announcement')).toBe(false);
    await wrapper.get('form').trigger('submit');
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledWith(expect.objectContaining({ balance_low_notify_enabled: true }));
    const payload = updateSettings.mock.calls[0]![0];
    for (const field of ['balance_forecast_enabled', 'balance_forecast_threshold_hours', 'balance_forecast_max_notifications']) {
      expect(payload).not.toHaveProperty(field);
    }
  });

  it("edits the balance merge allowlist, validates and reloads normalized IDs", async () => {
    let saved = { ...baseSettingsResponse };
    getSettings.mockImplementation(async () => structuredClone(saved));
    updateSettings.mockImplementation(async payload => {
      saved = { ...saved, ...JSON.parse(JSON.stringify(payload)) };
      return structuredClone(saved);
    });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const input = wrapper.get('[data-testid="balance-merge-settlement-user-ids"]');
    const toggle = wrapper.get('[data-testid="balance-merge-settlement-toggle"]');
    const save = async () => {
      await wrapper.get("form").trigger("submit");
      await flushPromises();
    };
    await save();
    expect(updateSettings.mock.calls[0]?.[0]).not.toHaveProperty("balance_merge_settlement_enabled");
    updateSettings.mockClear();
    await toggle.setValue(true);
    await save();
    expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({
      balance_merge_settlement_enabled: true, balance_merge_settlement_user_ids: [],
    }));
    updateSettings.mockClear();
    await input.setValue(",，");
    await save();
    expect(updateSettings).not.toHaveBeenCalled();
    await input.setValue("41 -7");
    await save();
    expect(updateSettings).not.toHaveBeenCalled();
    await input.setValue("41，42 41");
    await save();
    expect(updateSettings).toHaveBeenCalledWith(expect.objectContaining({
      balance_merge_settlement_enabled: true, balance_merge_settlement_user_ids: [41, 42],
    }));
    wrapper.unmount();
    const reloaded = mountView();
    await flushPromises();
    expect(reloaded.get<HTMLInputElement>('[data-testid="balance-merge-settlement-user-ids"]').element.value).toBe("41, 42");
    await reloaded.get('[data-testid="balance-merge-settlement-user-ids"]').setValue("");
    await reloaded.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({
      balance_merge_settlement_enabled: true, balance_merge_settlement_user_ids: [],
    }));
    await reloaded.get('[data-testid="balance-merge-settlement-toggle"]').setValue(false);
    await reloaded.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({
      balance_merge_settlement_enabled: false, balance_merge_settlement_user_ids: [],
    }));
    reloaded.unmount();
  });

  it("shares the balance merge notice across gateway entries and reloads", async () => {
    const wrapper = mountView();
    await flushPromises();
    const badges = wrapper.findAllComponents(NewFeatureBadge)
      .filter(badge => badge.props("noticeId") === NEW_FEATURE_NOTICES.balanceMergeSettlement);
    expect(badges).toHaveLength(2);
    await badges[1]!.trigger("click");
    await flushPromises();
    expect(badges.flatMap(badge => badge.findAll('[data-testid="new-feature-badge"]'))).toHaveLength(0);
    wrapper.unmount();
    const reloaded = mountView();
    await flushPromises();
    expect(reloaded.findAllComponents(NewFeatureBadge)
      .filter(badge => badge.props("noticeId") === NEW_FEATURE_NOTICES.balanceMergeSettlement)
      .flatMap(badge => badge.findAll('[data-testid="new-feature-badge"]'))).toHaveLength(0);
    reloaded.unmount();
  });

  it("shares one dismissible notice between the feature tab and its settings section", async () => {
    const wrapper = mountView();
    await flushPromises();

    const badges = wrapper.findAllComponents(NewFeatureBadge)
      .filter((badge) => badge.props('noticeId') === NEW_FEATURE_NOTICES.protocolFeatureSwitches);
    expect(badges).toHaveLength(2);
    await badges[0]!.trigger("click");
    await flushPromises();
    expect(wrapper.findAllComponents(NewFeatureBadge)
      .filter((badge) => badge.props('noticeId') === NEW_FEATURE_NOTICES.protocolFeatureSwitches)
      .flatMap((badge) => badge.findAll('[data-testid="new-feature-badge"]'))).toHaveLength(0);
    expect(wrapper.findAllComponents(NewFeatureBadge)
      .filter((badge) => badge.props('noticeId') === NEW_FEATURE_NOTICES.serverlessIPRouting)
      .flatMap((badge) => badge.findAll('[data-testid="new-feature-badge"]'))).toHaveLength(1);
    expect(wrapper.get("#settings-tab-features").attributes("aria-selected")).toBe("false");
    expect(updateSettings).not.toHaveBeenCalled();
  });

  it("saves and clears each Beta's account and group exceptions independently", async () => {
    const first = { beta_token: "test-a", action: "filter", scope: "all" };
    const second = {
      beta_token: "test-b", action: "pass", scope: "apikey",
      model_whitelist: ["example-*"], fallback_action: "filter", allow_group_ids: [77],
    };
    getBetaPolicySettings.mockResolvedValue({ rules: [first, second] });
    updateBetaPolicySettings.mockReset().mockImplementation(async payload => payload);
    listBetaAccounts.mockReset().mockResolvedValue({
      pages: 1, items: [{ id: 12, name: "Account A", platform: "anthropic" }],
    });
    listBetaGroups.mockReset().mockResolvedValue({
      pages: 1, items: [{ id: 34, name: "Group X", platform: "anthropic" }],
    });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    expect(listBetaAccounts).not.toHaveBeenCalled();
    expect(listBetaGroups).not.toHaveBeenCalled();
    const pickers = wrapper.findAll("fieldset[data-kind]");
    expect(pickers).toHaveLength(4);
    for (const picker of pickers.slice(0, 2)) {
      await picker.get("button").trigger("click");
      const choice = await vi.waitFor(() => picker.get('input[type="checkbox"]'));
      await choice.setValue(true);
    }
    const save = wrapper.get('[data-testid="save-beta-policy"]');
    await save.trigger("click");
    await flushPromises();
    expect(updateBetaPolicySettings).toHaveBeenCalledWith({ rules: [
      expect.objectContaining({ ...first, allow_account_ids: [12], allow_group_ids: [34] }),
      expect.objectContaining({ ...second, allow_account_ids: [] }),
    ] });
    expect(pickers[3].get("[data-selected-id]").text()).toContain("#77");
    for (const picker of pickers.slice(0, 2)) {
      await picker.get("[data-selected-id]").trigger("click");
    }
    await save.trigger("click");
    await flushPromises();
    expect(updateBetaPolicySettings).toHaveBeenLastCalledWith({ rules: [
      expect.objectContaining({ allow_account_ids: [], allow_group_ids: [] }),
      expect.objectContaining({ allow_group_ids: [77] }),
    ] });
  });

  it("prevents a failed policy read from overwriting the Beta rules", async () => {
    getBetaPolicySettings.mockRejectedValueOnce(new Error("offline")).mockResolvedValue({ rules: [] });
    const wrapper = mountView();
    await flushPromises();
    expect(wrapper.find('[data-testid="save-beta-policy"]').exists()).toBe(false);
    await wrapper.get('[data-testid="retry-beta-policy"]').trigger("click");
    await flushPromises();
    expect(wrapper.find('[data-testid="save-beta-policy"]').exists()).toBe(true);
  });

  it("shares the Beta allowlist announcement between the gateway tab and each rule", async () => {
    getBetaPolicySettings.mockResolvedValue({ rules: ["a", "b"].map(beta_token => ({
      beta_token, scope: "all", action: "filter",
    })) });
    const notices = (view: ReturnType<typeof mountView>) => view.findAllComponents(NewFeatureBadge)
      .filter(b => b.props("noticeId") === NEW_FEATURE_NOTICES.betaPolicyAllowlists)
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]'));
    const wrapper = mountView();
    await flushPromises();
    expect(notices(wrapper)).toHaveLength(3);
    await notices(wrapper)[1].trigger("click");
    await flushPromises();
    expect(notices(wrapper)).toHaveLength(0);
    wrapper.unmount();
    const reloaded = mountView();
    await flushPromises();
    expect(notices(reloaded)).toHaveLength(0);
  });

  it("keeps tab badges in the normal tab flow so dismissing one reserves no space", async () => {
    const wrapper = mountView();
    await flushPromises();
    const tabBadge = (tab: string) => wrapper.find(`#settings-tab-${tab} + [data-testid="new-feature-badge"]`);
    const tabBar = wrapper.get(".settings-tabs").element;

    expect(["features", "gateway", "payment", "email"].filter((tab) => tabBadge(tab).exists())).toHaveLength(4);
    expect(tabBadge("email").exists()).toBe(true);
    expect(tabBar.querySelector("[style]")).toBeNull();
    expect(tabBar.querySelector(".absolute")).toBeNull();

    await tabBadge("gateway").trigger("click");
    await flushPromises();

    // Each of the ten gateway notices occupies its own place in tab flow.
    for (let remaining = 9; remaining > 0; remaining--) {
      expect(tabBadge("gateway").exists()).toBe(true);
      await tabBadge("gateway").trigger("click");
      await flushPromises();
    }
    expect(tabBadge("gateway").exists()).toBe(false);
    expect(tabBadge("payment").exists()).toBe(true);
    expect(tabBar.querySelector("[style]")).toBeNull();
  });

  it("dismisses the gateway notice across the tab and both routing controls without dismissing protocol settings", async () => {
    const get = vi.spyOn(apiClient, 'get').mockResolvedValue({ data: { config: { enabled: false, pods: [], regions: [] }, pods: [], stats: {} } });
    try {
      const wrapper = mountView();
      await flushPromises();
      await openGatewayTab(wrapper);
      const gatewayBadges = () => wrapper.findAllComponents(NewFeatureBadge)
        .filter((badge) => badge.props('noticeId') === NEW_FEATURE_NOTICES.serverlessIPRouting)
        .flatMap((badge) => badge.findAll('[data-testid="new-feature-badge"]'));
      expect(gatewayBadges()).toHaveLength(3);
      await gatewayBadges()[0]!.trigger('click');
      await flushPromises();
      expect(gatewayBadges()).toHaveLength(0);
      expect(wrapper.findAllComponents(NewFeatureBadge)
        .filter((badge) => badge.props('noticeId') === NEW_FEATURE_NOTICES.protocolFeatureSwitches)
        .flatMap((badge) => badge.findAll('[data-testid="new-feature-badge"]'))).toHaveLength(2);
      expect(wrapper.get('#settings-tab-gateway').attributes('aria-selected')).toBe('true');
      expect(updateSettings).not.toHaveBeenCalled();
    } finally {
      get.mockRestore();
    }
  });

  it("keeps the IP risk form on IP Audit without loading or saving it from Settings", async () => {
    settingsRoute.query = { tab: 'security' };
    const get = vi.spyOn(apiClient, 'get').mockResolvedValue({ data: {} });
    const put = vi.spyOn(apiClient, 'put').mockResolvedValue({ data: {} });
    try {
      const wrapper = mountView();
      await flushPromises();
      expect(wrapper.find('[data-testid="ip-risk-settings"]').exists()).toBe(false);
      expect(wrapper.find('#settings-section-registration').exists()).toBe(true);
      expect(get.mock.calls.some(([url]) => String(url).startsWith('/admin/settings/ip-risk'))).toBe(false);
      expect(put).not.toHaveBeenCalled();
      expect(updateSettings).not.toHaveBeenCalled();
    } finally {
      get.mockRestore();
      put.mockRestore();
    }
  });

  it('focuses the requested field after loading and when only the field changes', async () => {
    settingsRoute.query = { tab: 'email', field: 'smtp.port' }
    settingsRoute.hash = '#settings-section-smtp'
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, email_verify_enabled: true, email_provider: 'smtp' })
    const wrapper = mountView()
    document.body.appendChild(wrapper.element)
    await flushPromises()
    expect(document.activeElement).toBe(wrapper.get('[data-settings-field="smtp.port"]').element)
    settingsRoute.query.field = 'smtp.fromEmail'
    await flushPromises()
    expect(document.activeElement).toBe(wrapper.get('[data-settings-field="smtp.fromEmail"]').element)
    await wrapper.get('#settings-tab-general').trigger('click')
    await flushPromises()
    expect(settingsRoute.query.field).toBeUndefined()
    expect(updateSettings).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('leaves hidden settings disabled and focuses their section', async () => {
    settingsRoute.query = { tab: 'features', field: 'features.affiliate.rebateRate' }
    settingsRoute.hash = '#settings-section-features-affiliate'
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, affiliate_enabled: false })
    const wrapper = mountView()
    document.body.appendChild(wrapper.element)
    await flushPromises()
    expect(wrapper.find('[data-settings-field="features.affiliate.rebateRate"]').exists()).toBe(false)
    expect(document.activeElement).toBe(wrapper.get(settingsRoute.hash).element)
    expect(updateSettings).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it("opens the risk settings from a deep link after loading without changing switches", async () => {
    settingsRoute.query = { tab: 'features' };
    settingsRoute.hash = '#settings-section-features-risk-control';
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, risk_control_enabled: false, cyber_session_block_enabled: false });
    const wrapper = mountView();
    document.body.appendChild(wrapper.element);
    await flushPromises();
    expect(wrapper.get('#settings-tab-features').attributes('aria-selected')).toBe('true');
    const heading = wrapper.get('#settings-section-features-risk-control');
    expect(heading.isVisible()).toBe(true);
    expect(Element.prototype.scrollIntoView).toHaveBeenCalled();
    const vm = wrapper.vm as unknown as { form: { risk_control_enabled: boolean; cyber_session_block_enabled: boolean } };
    expect(vm.form.risk_control_enabled).toBe(false);
    expect(vm.form.cyber_session_block_enabled).toBe(false);
    expect(updateSettings).not.toHaveBeenCalled();

    await wrapper.get('#settings-tab-general').trigger('click');
    await flushPromises();
    expect(settingsRoute.hash).toBe('');
    settingsRoute.query = { tab: 'features' };
    settingsRoute.hash = '#settings-section-features-risk-control';
    await flushPromises();
    expect(heading.isVisible()).toBe(true);
    expect(document.activeElement).toBe(heading.element);

    settingsRoute.query = { tab: 'invalid' };
    settingsRoute.hash = '#unknown';
    await flushPromises();
    expect(wrapper.get('#settings-tab-general').attributes('aria-selected')).toBe('true');
    expect(updateSettings).not.toHaveBeenCalled();
    wrapper.unmount();
    document.body.innerHTML = '';
  });

  it("points to Smart Ops for the Pelican showcase and never saves its settings", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      pelican_showcase_enabled: true,
      pelican_showcase_config: { max_items: 30, auto_cleanup: true, retention_days: 7 },
    });
    const wrapper = mountView();
    await flushPromises();
    const card = wrapper.get('[data-testid="pelican-showcase-moved"]');
    expect(card.getComponent(RouterLinkStub).props("to")).toBe("/admin/pelican-tests");

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    const payload = updateSettings.mock.calls[0]?.[0];
    expect(payload).toBeDefined();
    // Saving system settings must not overwrite what the Smart Ops page saved.
    expect(payload).not.toHaveProperty("pelican_showcase_enabled");
    expect(payload).not.toHaveProperty("pelican_showcase_config");
    wrapper.unmount();
  });

  it("leaves the monitor mode alone unless it was changed here", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, channel_monitor_enabled: true, channel_monitor_mode: "v3" });
    const wrapper = mountView();
    await flushPromises();
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    // The monitor page may have switched the mode since this page loaded.
    expect(updateSettings.mock.calls[0]?.[0]?.channel_monitor_mode).toBeUndefined();

    const featuresTab = wrapper.findAll("button").find((node) => node.text().includes("admin.settings.tabs.features"));
    await featuresTab?.trigger("click");
    await flushPromises();
    await wrapper.get('[data-testid="settings-monitor-mode-v1"]').trigger("click");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings.mock.calls[1]?.[0]).toMatchObject({ channel_monitor_mode: "v1" });
    wrapper.unmount();
  });

  it("defaults the model plaza to V1 and saves V2 customer prices without overwriting hidden V1 settings", async () => {
    const savedCurrency = {
      wallet_currency: "USD", wallet_unit_value: 1, customer_currency: "USD", official_currency: "CNY",
      official_platform_currencies: { custom: "CNY" }, official_model_currencies: { example: "USD" },
    };
    const settings = {
      ...baseSettingsResponse,
      model_plaza_enabled: false,
      model_plaza_require_auth: true,
      model_plaza_usd_to_cny_rate: 7.2,
      model_plaza_description: "Sample pricing",
      model_plaza_currency: savedCurrency,
    };
    getSettings.mockResolvedValueOnce(settings);
    const wrapper = mountView();
    await flushPromises();
    await wrapper.get("#settings-tab-features").trigger("click");
    const v1 = '[data-testid="settings-model-plaza-mode-v1"]';
    const v2 = '[data-testid="settings-model-plaza-mode-v2"]';
    expect(wrapper.find(v1).exists()).toBe(false);
    await wrapper.get("#model-plaza-enabled").setValue(true);
    expect(wrapper.get(v1).attributes("aria-pressed")).toBe("true");
    const official = '[data-testid="plaza-official-currency"]';
    await wrapper.get(official).setValue("USD");
    await wrapper.get("[data-rule-target]").setValue("draft");
    await wrapper.get("[data-rule-target]").setValue("");
    await wrapper.get(v2).trigger("click");
    expect(wrapper.find(official).exists()).toBe(false);
    expect(wrapper.find("[data-rule-target]").exists()).toBe(false);
    await wrapper.get('[data-testid="plaza-customer-currency"]').setValue("CNY");
    await wrapper.get("#plaza-wallet-value").setValue("2");
    expect(wrapper.get(v2).attributes("aria-pressed")).toBe("true");
    expect(wrapper.get(v1).attributes("aria-pressed")).toBe("false");
    expect(updateSettings).not.toHaveBeenCalled();
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0]).toMatchObject({
      model_plaza_enabled: true,
      model_plaza_mode: "v2",
      model_plaza_require_auth: true,
      model_plaza_usd_to_cny_rate: 7.2,
      model_plaza_description: "Sample pricing",
    });
    const saved = updateSettings.mock.calls[0]![0];
    expect(saved.model_plaza_currency).toEqual({ ...savedCurrency, customer_currency: "CNY", wallet_unit_value: 2 });
    expect(fetchPublicSettings).toHaveBeenCalledWith(true);
    wrapper.unmount();

    getSettings.mockResolvedValueOnce({ ...settings, model_plaza_enabled: true, model_plaza_mode: "v2", model_plaza_currency: saved.model_plaza_currency });
    const reloaded = mountView();
    await flushPromises();
    expect(reloaded.get(v2).attributes("aria-pressed")).toBe("true");
    expect(reloaded.find(official).exists()).toBe(false);
    await reloaded.get(v1).trigger("click");
    expect(reloaded.get(official).element).toHaveProperty("value", "CNY");
    expect(reloaded.findAll("[data-rule-target]").map(row => (row.element as HTMLInputElement).value)).toEqual(["custom", "example"]);
    await reloaded.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.calls[1]?.[0]).toMatchObject({ model_plaza_mode: "v1" });
  });

  it("falls back to V1 for unknown model plaza versions and omits an unchanged selection", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, model_plaza_enabled: true, model_plaza_mode: "unknown" });
    const wrapper = mountView();
    await flushPromises();
    expect(wrapper.get('[data-testid="settings-model-plaza-mode-v1"]').attributes("aria-pressed")).toBe("true");
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings.mock.calls[0]?.[0]?.model_plaza_mode).toBeUndefined();
  });

  it("only edits model plaza performance in V2 and preserves the saved preference across V1", async () => {
    const key = "model_plaza_performance_enabled";
    const selector = "#model-plaza-performance-enabled";
    const v1 = '[data-testid="settings-model-plaza-mode-v1"]';
    const v2 = '[data-testid="settings-model-plaza-mode-v2"]';
    const settings = { ...baseSettingsResponse, model_plaza_enabled: false };
    getSettings.mockImplementation(async () => ({ ...settings }));
    updateSettings.mockImplementation(async payload => {
      Object.assign(settings, JSON.parse(JSON.stringify(payload)));
      return { ...settings };
    });
    const wrapper = mountView();
    await flushPromises();
    await wrapper.get("#settings-tab-features").trigger("click");
    expect(wrapper.find(selector).exists()).toBe(false);
    await wrapper.get("#model-plaza-enabled").setValue(true);
    expect(wrapper.find(selector).exists()).toBe(false);
    await wrapper.get(v2).trigger("click");
    const toggle = () => wrapper.get<HTMLInputElement>(selector);
    expect(toggle().element.checked).toBe(false);
    await toggle().setValue(true);
    await wrapper.get(v1).trigger("click");
    expect(wrapper.find(selector).exists()).toBe(false);
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.calls[0]![0]).not.toHaveProperty(key);

    await wrapper.get(v2).trigger("click");
    expect(toggle().element.checked).toBe(false);
    await toggle().setValue(true);
    await wrapper.get(v1).trigger("click");
    await wrapper.get(v2).trigger("click");
    expect(toggle().element.checked).toBe(true);
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.calls[1]![0]).toMatchObject({ [key]: true, model_plaza_mode: "v2" });
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.calls[2]![0]).not.toHaveProperty(key);
    await wrapper.get(v1).trigger("click");
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.calls[3]![0]).toHaveProperty("model_plaza_mode", "v1");
    expect(updateSettings.mock.calls[3]![0]).not.toHaveProperty(key);
    wrapper.unmount();

    const reloaded = mountView();
    await flushPromises();
    expect(reloaded.find(selector).exists()).toBe(false);
    await reloaded.get(v2).trigger("click");
    expect(reloaded.get<HTMLInputElement>(selector).element.checked).toBe(true);
    await reloaded.get(selector).setValue(false);
    await reloaded.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.calls[4]![0]).toHaveProperty(key, false);
  });

  it("shows independent scores unless they were turned off, and only sends a changed choice", async () => {
    const key = "model_plaza_scores_enabled";
    const settings = { ...baseSettingsResponse, model_plaza_enabled: true, model_plaza_mode: "v2" };
    getSettings.mockResolvedValue(settings);
    updateSettings.mockImplementation(async payload => ({ ...settings, ...JSON.parse(JSON.stringify(payload)) }));
    const wrapper = mountView();
    await flushPromises();
    await wrapper.get("#settings-tab-features").trigger("click");
    const toggle = () => wrapper.get<HTMLInputElement>("#model-plaza-scores-enabled");
    expect(toggle().element.checked).toBe(true);
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.calls[0]![0]).not.toHaveProperty(key);
    await toggle().setValue(false);
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.calls[1]![0]).toHaveProperty(key, false);
  });

  const { modelPlazaCurrency, modelPlazaMode, modelPlazaPerformance, modelPlazaDetails } = NEW_FEATURE_NOTICES;
  it.each([
    { previous: modelPlazaCurrency, notice: modelPlazaMode, entry: ".settings-tabs", enabled: true },
    { previous: modelPlazaCurrency, notice: modelPlazaMode, entry: "#settings-section-features-model-plaza", enabled: false },
    { previous: modelPlazaCurrency, notice: modelPlazaMode, entry: "legend", enabled: true },
    { previous: modelPlazaMode, notice: modelPlazaPerformance, entry: ".settings-tabs", enabled: true },
    { previous: modelPlazaMode, notice: modelPlazaPerformance, entry: "#settings-section-features-model-plaza", enabled: false },
    { previous: modelPlazaMode, notice: modelPlazaPerformance, entry: "#model-plaza-performance", enabled: true },
    { previous: modelPlazaPerformance, notice: modelPlazaDetails, entry: ".settings-tabs", enabled: true },
    { previous: modelPlazaPerformance, notice: modelPlazaDetails, entry: "#settings-section-features-model-plaza", enabled: false },
    { previous: modelPlazaPerformance, notice: modelPlazaDetails, entry: "#model-plaza-scores", enabled: true },
  ])("shares model plaza notice $notice dismissal from $entry across toggles and reloads", async ({ previous, notice, entry, enabled }) => {
    localStorage.setItem("sub2api:new-feature-notices:v1:41", JSON.stringify([previous]));
    const mode = notice === modelPlazaMode ? "v1" : "v2";
    getSettings.mockResolvedValue({ ...baseSettingsResponse, model_plaza_enabled: true, model_plaza_mode: mode });
    const badges = (view: ReturnType<typeof mountView>, id: string) => view.findAllComponents(NewFeatureBadge)
      .filter(b => b.props("noticeId") === id)
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]'));
    const wrapper = mountView();
    await flushPromises();
    await wrapper.get("#settings-tab-features").trigger("click");
    expect(badges(wrapper, previous)).toHaveLength(0);
    if (mode === "v2") {
      await wrapper.get('[data-testid="settings-model-plaza-mode-v1"]').trigger("click");
      expect(badges(wrapper, notice)).toHaveLength(0);
      await wrapper.get('[data-testid="settings-model-plaza-mode-v2"]').trigger("click");
    } else {
      expect(badges(wrapper, modelPlazaPerformance)).toHaveLength(0);
    }
    if (!enabled) await wrapper.get("#model-plaza-enabled").setValue(false);
    if (mode === "v1") expect(badges(wrapper, modelPlazaPerformance)).toHaveLength(0);
    expect(badges(wrapper, notice)).toHaveLength(2);
    await badges(wrapper, notice).find(b => b.element.closest(entry))!.trigger("click");
    expect(badges(wrapper, notice)).toHaveLength(0);
    await wrapper.get("#model-plaza-enabled").setValue(!enabled);
    expect(badges(wrapper, notice)).toHaveLength(0);
    expect(updateSettings).not.toHaveBeenCalled();
    wrapper.unmount();
    const reloaded = mountView();
    await flushPromises();
    expect(badges(reloaded, previous)).toHaveLength(0);
    expect(badges(reloaded, notice)).toHaveLength(0);
  });

  it("edits the support ticket card and sends a cleaned config", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      support_ticket_enabled: false,
      support_ticket_config: { categories: ["账户与充值", "其他"], max_open_per_user: 5, notice: "" },
    });
    const wrapper = mountView();
    await flushPromises();
    const card = wrapper.get('[data-testid="support-ticket-settings"]');
    expect(card.find('[data-testid="support-ticket-categories"]').exists()).toBe(false);
    await wrapper.get("#support-ticket-enabled").setValue(true);
    const inputs = () => wrapper.get('[data-testid="support-ticket-categories"]').findAll("input");
    expect(inputs().map((input) => (input.element as HTMLInputElement).value)).toEqual(["账户与充值", "其他"]);
    await wrapper.get('[data-testid="support-ticket-add-category"]').trigger("click");
    await inputs()[2].setValue("  退款  ");
    await wrapper.get('[data-testid="support-ticket-add-category"]').trigger("click");
    await wrapper.get("#support-ticket-max-open").setValue("8");
    await wrapper.get("#support-ticket-notice").setValue("工作时间 9–21 点");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0]).toMatchObject({
      support_ticket_enabled: true,
      support_ticket_config: { categories: ["账户与充值", "其他", "退款"], max_open_per_user: 8, notice: "工作时间 9–21 点" },
    });
    wrapper.unmount();
  });

  it("saves expanded image capacity and rejects values above each ceiling", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, excel_bps_image_mode: 'relay' });
    const wrapper = mountView();
    await flushPromises();
    await wrapper.get('#excel-bps-image-enabled').setValue(true);
    await wrapper.get('#excel-bps-image-base-url').setValue('https://images.example');
    const fields = [
      ['body-limit', 'body_limit_mib', excelBPSImageLimits.bodyMiB],
      ['budget', 'budget_mib', excelBPSImageLimits.budgetMiB],
      ['max-requests', 'max_requests', excelBPSImageLimits.requests],
      ['max-image-mib', 'max_image_mib', excelBPSImageLimits.imageMiB],
      ['max-total-mib', 'max_total_mib', excelBPSImageLimits.totalMiB],
      ['max-images', 'max_images', excelBPSImageLimits.images],
      ['storage-mib', 'storage_mib', excelBPSImageLimits.storageMiB],
      ['storage-entries', 'storage_entries', excelBPSImageLimits.storageEntries],
      ['ttl-minutes', 'ttl_minutes', excelBPSImageLimits.ttlMinutes],
    ] as const;
    for (const [id, , maximum] of fields) {
      const input = wrapper.get('#excel-bps-image-' + id);
      expect(input.attributes('max')).toBe(String(maximum));
      await input.setValue(String(maximum));
    }
    // Check each invalid field independently while all other fields are valid.
    for (const [id, , maximum] of fields) {
      const input = wrapper.get('#excel-bps-image-' + id);
      await input.setValue(String(maximum + 1));
      await wrapper.find('form').trigger('submit.prevent');
      await flushPromises();
      expect(updateSettings).not.toHaveBeenCalled();
      await input.setValue(String(maximum));
    }
    showError.mockClear();
    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledTimes(1);
    for (const [, key, maximum] of fields) {
      expect(updateSettings.mock.calls[0]?.[0]).toHaveProperty('excel_bps_image_' + key, maximum);
    }
    expect(showError).not.toHaveBeenCalled();
    wrapper.unmount();
  });

  it("saves Excel BPS image relay from the feature switches tab", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, excel_bps_image_mode: 'relay', excel_bps_image_relay_enabled: false });
    const wrapper = mountView();
    await flushPromises();
    const tab = wrapper.findAll('button').find((node) => node.text().includes('admin.settings.tabs.features'));
    expect(tab).toBeDefined();
    await tab?.trigger('click');
    const card = wrapper.get('[data-testid="excel-bps-image-settings"]');
    expect(card.isVisible()).toBe(true);
    expect(card.find('#excel-bps-image-base-url').exists()).toBe(false);
    await card.get('#excel-bps-image-enabled').setValue(true);
    await card.get('#excel-bps-image-base-url').setValue(' https://images.example/ ');
    await card.get('#excel-bps-image-body-limit').setValue('32');
    await card.get('#excel-bps-image-budget').setValue('768');
    await card.get('#excel-bps-image-max-requests').setValue('512');
    await card.get('#excel-bps-image-max-image-mib').setValue('30');
    await card.get('#excel-bps-image-max-images').setValue('100');
    await card.get('#excel-bps-image-max-total-mib').setValue('64');
    await card.get('#excel-bps-image-storage-mib').setValue('2048');
    await card.get('#excel-bps-image-storage-entries').setValue('2048');
    await card.get('#excel-bps-image-ttl-minutes').setValue('60');

    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0]).toMatchObject({
      excel_bps_image_relay_enabled: true,
      excel_bps_image_base_url: 'https://images.example',
      excel_bps_image_body_limit_mib: 32,
      excel_bps_image_budget_mib: 768,
      excel_bps_image_max_requests: 512,
      excel_bps_image_max_image_mib: 30,
      excel_bps_image_max_images: 100,
      excel_bps_image_max_total_mib: 64,
      excel_bps_image_storage_mib: 2048,
      excel_bps_image_storage_entries: 2048,
      excel_bps_image_ttl_minutes: 60,

    });
    expect(showError).not.toHaveBeenCalled();
    expect(showSuccess).toHaveBeenCalledWith('admin.settings.settingsSaved');
    wrapper.unmount();
  });

  it.each([undefined, true, false])("Issue1081 defaults, saves and reloads multi-group policy %s", async enabled => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, ...(enabled === undefined ? {} : { api_key_multi_group_enabled: enabled }) });
    const wrapper = mountView();
    await flushPromises();
    const input = wrapper.get<HTMLInputElement>('#api-key-multi-group-enabled');
    expect(input.element.checked).toBe(enabled !== false);
    await input.setValue(false);
    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0]).toMatchObject({ api_key_multi_group_enabled: false });
    wrapper.unmount();
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, api_key_multi_group_enabled: false });
    const loaded = mountView();
    await flushPromises();
    expect(loaded.get<HTMLInputElement>('#api-key-multi-group-enabled').element.checked).toBe(false);
    loaded.unmount();
  });

  it.each([undefined, true, false])("Issue1445 loads, saves and reloads group failover %s", async enabled => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, api_key_multi_group_enabled: true, ...(enabled === undefined ? {} : { api_key_group_failover_enabled: enabled }) });
    const wrapper = mountView();
    await flushPromises();
    const input = wrapper.get<HTMLInputElement>('#group-failover');
    expect(input.element.checked).toBe(enabled === true);
    const next = enabled !== true;
    await input.setValue(next);
    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0]).toMatchObject({ api_key_group_failover_enabled: next });
    wrapper.unmount();
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, api_key_multi_group_enabled: true, api_key_group_failover_enabled: next });
    const loaded = mountView();
    await flushPromises();
    expect(loaded.get<HTMLInputElement>('#group-failover').element.checked).toBe(next);
    loaded.unmount();
  });

  it("Issue1445 retains saved failover preference when multi-group is disabled", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, api_key_multi_group_enabled: false, api_key_group_failover_enabled: true });
    const wrapper = mountView();
    await flushPromises();
    const input = wrapper.get<HTMLInputElement>('#group-failover');
    expect(input.element.checked).toBe(true);
    expect(input.element.disabled).toBe(true);
    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0]).toMatchObject({ api_key_multi_group_enabled: false, api_key_group_failover_enabled: true });
    wrapper.unmount();
  });

  it.each([0, 1])("Issue1445 dismisses both failover entries persistently without reviving A or hiding C (%s)", async index => {
    const previous = NEW_FEATURE_NOTICES.apiKeyMultiGroupPolicy;
    const notice = NEW_FEATURE_NOTICES.groupFailover;
    const unrelated = NEW_FEATURE_NOTICES.groupQualityRouting;
    localStorage.setItem('sub2api:new-feature-notices:v1:41', JSON.stringify([previous]));
    const wrapper = mountView();
    await flushPromises();
    await wrapper.get('#settings-tab-features').trigger('click');
    const badges = (view: typeof wrapper, id: string) => view.findAllComponents(NewFeatureBadge)
      .filter(b => b.props('noticeId') === id)
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]'));
    expect(badges(wrapper, previous)).toHaveLength(0);
    expect(badges(wrapper, notice)).toHaveLength(2);
    expect(badges(wrapper, unrelated).length).toBeGreaterThan(0);
    await badges(wrapper, notice)[index]!.trigger('click');
    expect(badges(wrapper, notice)).toHaveLength(0);
    expect(badges(wrapper, previous)).toHaveLength(0);
    expect(badges(wrapper, unrelated).length).toBeGreaterThan(0);
    wrapper.unmount();
    const reloaded = mountView(); // a fresh Pinia store loads this administrator's localStorage
    await flushPromises();
    await reloaded.get('#settings-tab-features').trigger('click');
    expect(badges(reloaded, notice)).toHaveLength(0);
    expect(badges(reloaded, previous)).toHaveLength(0);
    expect(badges(reloaded, unrelated).length).toBeGreaterThan(0);
    const future = mount(NewFeatureBadge, {
      props: { noticeId: 'fixture-group-routing-next-announcement', userId: 41 },
      global: { plugins: [createPinia()] },
    });
    expect(future.find('[data-testid="new-feature-badge"]').exists()).toBe(true);
    future.unmount();
    reloaded.unmount();
  });

  it.each([0, 1])("Issue1081 dismisses either real settings badge entry %s persistently", async index => {
    localStorage.setItem('sub2api:new-feature-notices:v1:41', JSON.stringify([NEW_FEATURE_NOTICES.protocolFeatureSwitches]));
    const wrapper = mountView();
    await flushPromises();
    await wrapper.get('#settings-tab-features').trigger('click');
    const badges = () => wrapper.findAllComponents(NewFeatureBadge)
      .filter(b => b.props('noticeId') === NEW_FEATURE_NOTICES.apiKeyMultiGroupPolicy)
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]'));
    expect(badges()).toHaveLength(2);
    await badges()[index]!.trigger('click');
    expect(badges()).toHaveLength(0);
    wrapper.unmount();
    const reloaded = mountView();
    await flushPromises();
    expect(reloaded.findAllComponents(NewFeatureBadge)
      .filter(b => [NEW_FEATURE_NOTICES.apiKeyMultiGroupPolicy, NEW_FEATURE_NOTICES.protocolFeatureSwitches].includes(b.props('noticeId')))
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]'))).toHaveLength(0);
    reloaded.unmount();
  });

  it("saves the BPS and Prism protocol switches", async () => {
    const wrapper = mountView();
    await flushPromises();
    const tab = wrapper.findAll('button').find((node) => node.text().includes('admin.settings.tabs.features'));
    await tab?.trigger('click');
    const protocolSwitches = wrapper.get('[data-testid="protocol-feature-switches"]');
    await protocolSwitches.get('input').setValue(false);
    await protocolSwitches.findAll('input')[1].setValue(true);
    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0]).toMatchObject({ excel_bps_enabled: false, prism_browser_enabled: true });
    wrapper.unmount();
  });

  it("defaults to native image uploads without a public origin and reloads the mode", async () => {
    const settings: Partial<typeof baseSettingsResponse> = { ...baseSettingsResponse };
    delete settings.excel_bps_image_mode;
    delete settings.excel_bps_image_relay_enabled;
    getSettings.mockResolvedValueOnce(settings);
    const wrapper = mountView();
    await flushPromises();
    expect((wrapper.get('#excel-bps-image-enabled').element as HTMLInputElement).checked).toBe(true);
    expect((wrapper.get('#excel-bps-image-mode').element as HTMLSelectElement).value).toBe('native');
    expect(wrapper.find('#excel-bps-image-base-url').exists()).toBe(false);
    expect(wrapper.find('#excel-bps-image-max-images').exists()).toBe(true);
    expect(wrapper.find('#excel-bps-image-storage-mib').exists()).toBe(false);
    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0]).toMatchObject({ excel_bps_image_mode: 'native', excel_bps_image_relay_enabled: true, excel_bps_image_base_url: '' });
    expect(showError).not.toHaveBeenCalled();
    wrapper.unmount();
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, excel_bps_image_mode: 'native', excel_bps_image_relay_enabled: true });
    const loaded = mountView();
    await flushPromises();
    expect((loaded.get('#excel-bps-image-mode').element as HTMLSelectElement).value).toBe('native');
    expect(loaded.find('#excel-bps-image-base-url').exists()).toBe(false);
    expect(loaded.find('#excel-bps-image-max-images').exists()).toBe(true);
    await loaded.get('#excel-bps-image-mode').setValue('relay');
    expect(loaded.find('#excel-bps-image-max-images').exists()).toBe(true);
    loaded.unmount();
  });

  it("preserves explicitly disabled BPS image support", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, excel_bps_image_relay_enabled: false });
    const wrapper = mountView();
    await flushPromises();
    expect((wrapper.get('#excel-bps-image-enabled').element as HTMLInputElement).checked).toBe(false);
    expect(wrapper.find('#excel-bps-image-mode').exists()).toBe(false);
    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0]).toMatchObject({ excel_bps_image_relay_enabled: false });
    wrapper.unmount();
  });

  it("defaults the image policy off and saves auto compaction", async () => {
    const wrapper = mountView();
    await flushPromises();
    await wrapper.get('#excel-bps-image-enabled').setValue(true);
    await wrapper.get('#excel-bps-image-mode').setValue('native');
    expect((wrapper.get('#bps-image-limit-policy').element as HTMLSelectElement).value).toBe('off');
    await wrapper.get('#bps-image-limit-policy').setValue('auto_compact');
    expect(wrapper.find('#bps-image-compact-reserve').exists()).toBe(false);
    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0]).toMatchObject({ excel_bps_image_limit_policy: 'auto_compact', excel_bps_image_warning_remaining: 8, excel_bps_image_compact_reserve: 3 });
    expect(showError).not.toHaveBeenCalled();
    wrapper.unmount();
  });

  it("validates warning margins and reloads the policy", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, excel_bps_image_relay_enabled: true, excel_bps_image_mode: 'native', excel_bps_image_limit_policy: 'warn', excel_bps_image_warning_remaining: 8, excel_bps_image_compact_reserve: 3 });
    const wrapper = mountView();
    await flushPromises();
    expect((wrapper.get('#bps-image-limit-policy').element as HTMLSelectElement).value).toBe('warn');
    for (const [selector, value, original] of [
      ['#bps-image-warning-remaining', '20', '8'],
      ['#bps-image-compact-reserve', '8', '3'],
      ['#bps-image-compact-reserve', '0', '3'],
      ['#bps-image-warning-remaining', '8.5', '8'],
    ]) {
      await wrapper.get(selector).setValue(value);
      await wrapper.find('form').trigger('submit.prevent');
      await flushPromises();
      expect(updateSettings).not.toHaveBeenCalled();
      expect(showError).toHaveBeenLastCalledWith('admin.settings.features.excelBpsImages.invalidLimits');
      await wrapper.get(selector).setValue(original);
    }
    await wrapper.get('#bps-image-warning-remaining').setValue('9');
    await wrapper.get('#bps-image-compact-reserve').setValue('4');
    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0]).toMatchObject({ excel_bps_image_limit_policy: 'warn', excel_bps_image_warning_remaining: 9, excel_bps_image_compact_reserve: 4 });
    wrapper.unmount();
  });

  it("loads saved Excel BPS image settings and preserves the address when disabled", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, excel_bps_image_mode: 'relay', excel_bps_image_relay_enabled: true, excel_bps_image_base_url: 'https://saved.example', excel_bps_image_body_limit_mib: 24, excel_bps_image_budget_mib: 896, excel_bps_image_max_requests: 40 });
    const wrapper = mountView();
    await flushPromises();
    expect((wrapper.get('#excel-bps-image-base-url').element as HTMLInputElement).value).toBe('https://saved.example');
    expect((wrapper.get('#excel-bps-image-body-limit').element as HTMLInputElement).value).toBe('24');
    expect((wrapper.get('#excel-bps-image-budget').element as HTMLInputElement).value).toBe('896');
    expect((wrapper.get('#excel-bps-image-max-requests').element as HTMLInputElement).value).toBe('40');
    await wrapper.get('#excel-bps-image-enabled').setValue(false);
    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0]).toMatchObject({ excel_bps_image_relay_enabled: false, excel_bps_image_base_url: 'https://saved.example', excel_bps_image_body_limit_mib: 24, excel_bps_image_budget_mib: 896, excel_bps_image_max_requests: 40 });
    wrapper.unmount();
  });

  it("rejects inconsistent image limits and preserves saved limits when disabling", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, excel_bps_image_mode: 'relay', excel_bps_image_relay_enabled: true, excel_bps_image_base_url: 'https://images.example', excel_bps_image_max_images: 100, excel_bps_image_ttl_minutes: 60 });
    const wrapper = mountView();
    await flushPromises();
    expect((wrapper.get('#excel-bps-image-max-images').element as HTMLInputElement).value).toBe('100');
    for (const [id, value, original] of [
      ['max-images', '0', '100'], ['max-images', String(excelBPSImageLimits.images + 1), '100'], ['ttl-minutes', String(excelBPSImageLimits.ttlMinutes + 1), '60'],
      ['max-total-mib', '1', '32'], ['storage-entries', '99', '512'], ['storage-mib', '1', '1024'],
    ]) {
      await wrapper.get(`#excel-bps-image-${id}`).setValue(value);
      await wrapper.find('form').trigger('submit.prevent');
      await flushPromises();
      expect(updateSettings).not.toHaveBeenCalled();
      expect(showError).toHaveBeenLastCalledWith('admin.settings.features.excelBpsImages.invalidLimits');
      await wrapper.get(`#excel-bps-image-${id}`).setValue(original);
    }
    await wrapper.get('#excel-bps-image-enabled').setValue(false);
    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0]).toMatchObject({ excel_bps_image_relay_enabled: false, excel_bps_image_max_images: 100, excel_bps_image_ttl_minutes: 60 });
    wrapper.unmount();
  });

  it("rejects missing or unsafe Excel BPS image origins before saving", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, excel_bps_image_mode: 'relay' });
    const wrapper = mountView();
    await flushPromises();
    await wrapper.get('#excel-bps-image-enabled').setValue(true);
    for (const value of ['', 'http://images.example', 'https://images.example/v1', 'https://user:secret@images.example', 'https://images.example?token=secret', 'https://images.example#']) {
      await wrapper.get('#excel-bps-image-base-url').setValue(value);
      await wrapper.find('form').trigger('submit.prevent');
      await flushPromises();
      expect(updateSettings).not.toHaveBeenCalled();
      expect(showError).toHaveBeenLastCalledWith('admin.settings.features.excelBpsImages.invalidBaseUrl');
    }
    wrapper.unmount();
  });

  it("rejects out-of-range image relay capacity before saving", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, excel_bps_image_mode: 'relay' });
    const wrapper = mountView();
    await flushPromises();
    await wrapper.get('#excel-bps-image-enabled').setValue(true);
    await wrapper.get('#excel-bps-image-base-url').setValue('https://images.example');
    for (const [selector, value] of [
      ['#excel-bps-image-body-limit', String(excelBPSImageLimits.bodyMiB + 1)],
      ['#excel-bps-image-budget', '511'],
      ['#excel-bps-image-max-requests', '0'],
      ['#excel-bps-image-max-requests', String(excelBPSImageLimits.requests + 1)],
      ['#excel-bps-image-max-requests', '1.5'],
    ]) {
      const input = wrapper.get(selector);
      const original = (input.element as HTMLInputElement).value;
      await input.setValue(value);
      await wrapper.find('form').trigger('submit.prevent');
      await flushPromises();
      expect(updateSettings).not.toHaveBeenCalled();
      expect(showError).toHaveBeenLastCalledWith('admin.settings.features.excelBpsImages.invalidCapacity');
      await input.setValue(original);
    }
    await wrapper.get('#excel-bps-image-body-limit').setValue('128');
    await wrapper.get('#excel-bps-image-budget').setValue('512');
    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();
    expect(updateSettings).not.toHaveBeenCalled();
    expect(showError).toHaveBeenLastCalledWith('admin.settings.features.excelBpsImages.invalidCapacity');
    wrapper.unmount();
  });

  it.each([false, true])("loads and toggles request timezone binding from %s", async (enabled) => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, openai_request_timezone_enabled: enabled });
    const wrapper = mountView();
    await flushPromises();
    const toggle = wrapper.get<HTMLInputElement>("#request-timezone-enabled");
    expect(toggle.element.checked).toBe(enabled);
    await toggle.setValue(!enabled);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0].openai_request_timezone_enabled).toBe(!enabled);
  });

  it.each([false, true])("loads and saves timezone source from %s", async (auto) => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, openai_request_timezone_enabled: true, openai_request_timezone_auto: auto });
    const wrapper = mountView();
    await flushPromises();
    expect(wrapper.get<HTMLSelectElement>('#request-timezone-mode').element.value).toBe(auto ? 'auto' : 'manual');
    await wrapper.get('#request-timezone-mode').setValue(auto ? 'manual' : 'auto');
    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0].openai_request_timezone_auto).toBe(!auto);
    wrapper.unmount();
  });

  it("keeps harvest policy and exit settings in their dedicated pages", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse,
      openai_codex_ticket_enabled: true,
      openai_codex_ticket_harvest_proxy_url: "ippool://active",
    });
    const wrapper = mountView();
    await flushPromises();
    expect(wrapper.find("#codex-ticket-enabled").exists()).toBe(false);
    expect(wrapper.find("#codex-ticket-harvest-proxy").exists()).toBe(false);
    expect(wrapper.find('[data-testid="codex-management-links"]').exists()).toBe(true);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(Object.keys(updateSettings.mock.calls[0]?.[0] ?? {}).filter(key => key.startsWith('openai_codex_ticket_'))).toEqual([]);
    wrapper.unmount();
  });

  it.each([0, 1])("dismisses the sidebar visibility notice from either settings section (%s)", async (index) => {
    const wrapper = mountView();
    await flushPromises();
    const badges = () => wrapper.findAllComponents(NewFeatureBadge)
      .filter(badge => badge.props('noticeId') === NEW_FEATURE_NOTICES.sidebarVisibility)
      .flatMap(badge => badge.findAll('[data-testid="new-feature-badge"]'));
    expect(badges()).toHaveLength(2);
    await badges()[index]!.trigger('click');
    expect(badges()).toHaveLength(0);
    expect(updateSettings).not.toHaveBeenCalled();
    wrapper.unmount();
  });

  it("loads and saves sidebar and open button visibility for each custom menu", async () => {
    const menuItems = [
      { id: "docs", label: "Docs", url: "https://example.com/docs", icon_svg: "", visibility: "user", sort_order: 0 },
      { id: "help", label: "Help", url: "https://example.com/help", icon_svg: "", visibility: "user", sort_order: 1, hide_open_button: true },
    ];
    getSettings.mockResolvedValue({ ...baseSettingsResponse, custom_menu_items: menuItems });
    const wrapper = mountView();
    await flushPromises();

    const toggles = wrapper.findAll<HTMLInputElement>('[data-testid="custom-menu-hide-open-button"]');
    expect(toggles.map(toggle => toggle.element.checked)).toEqual([false, true]);
    const visibility = wrapper.findAll<HTMLInputElement>('[data-testid="custom-menu-hide-in-sidebar"]');
    expect(visibility.map(toggle => toggle.element.checked)).toEqual([false, false]);
    await visibility[1].setValue(true);
    await toggles[0].setValue(true);
    await toggles[1].setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(expect.objectContaining({
      custom_menu_items: [
        { ...menuItems[0], hide_open_button: true },
        { ...menuItems[1], hide_open_button: false, hide_in_sidebar: true },
      ],
    }));
    wrapper.unmount();
  });

  it("saves localized custom menu names with a legacy fallback", async () => {
    getSettings.mockResolvedValue({ ...baseSettingsResponse, custom_menu_items: [] });
    const wrapper = mountView();
    await flushPromises();

    await wrapper.get('[data-testid="custom-menu-add"]').trigger("click");
    await wrapper.get('[data-testid="custom-menu-label-zh"]').setValue("充值中心");
    await wrapper.get('[data-testid="custom-menu-label-en"]').setValue("Recharge Center");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings.mock.calls[0]?.[0].custom_menu_items).toEqual([
      expect.objectContaining({
        label: "充值中心",
        label_zh: "充值中心",
        label_en: "Recharge Center",
      }),
    ]);
    wrapper.unmount();
  });

  it.each(["tab", "card"])("dismisses both Liandong badges from the %s across remounts", async (entry) => {
    const current = NEW_FEATURE_NOTICES.liandongDirectPayment;
    const old = NEW_FEATURE_NOTICES.catfkRecharge;
    const badges = (view: ReturnType<typeof mountView>, id: string) => view.findAllComponents(NewFeatureBadge)
      .filter(b => b.props("noticeId") === id)
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]'));
    const wrapper = mountView();
    await flushPromises();
    await openPaymentTab(wrapper);
    const visible = badges(wrapper, current);
    expect(visible).toHaveLength(2);
    const tab = visible.find(b => b.classes().includes("settings-tab-badge"));
    const card = wrapper.get('#ld-title + [data-testid="new-feature-badge"]');
    expect(visible.map(b => b.element)).toContain(card.element);
    await (entry === "tab" ? tab! : card).trigger("click");
    expect(badges(wrapper, current)).toHaveLength(0);
    expect(badges(wrapper, old)).toHaveLength(2);
    wrapper.unmount();

    const reloaded = mountView();
    await flushPromises();
    await openPaymentTab(reloaded);
    expect(badges(reloaded, current)).toHaveLength(0);
    expect(badges(reloaded, old)).toHaveLength(2);
    reloaded.unmount();
    const later = mount(NewFeatureBadge, {
      props: { noticeId: "fixture-future-liandong", userId: 41 },
      global: { plugins: [createPinia()] },
    });
    expect(later.find('[data-testid="new-feature-badge"]').exists()).toBe(true);
    later.unmount();
    expect(updateSettings).not.toHaveBeenCalled();
  });

  it("loads Liandong settings and clears transient credentials after saving", async () => {
    const saved = {
      ...baseSettingsResponse, liandong_enabled: true, liandong_proxy_id: 7,
      liandong_merchant_cookie_configured: true, liandong_goods_map: [{ goods_key: "card", face: 20 }],
    };
    getSettings.mockResolvedValue(saved);
    updateSettings.mockResolvedValueOnce({
      ...saved, liandong_merchant_token_configured: true, liandong_merchant_cookie_configured: false,
    });
    const wrapper = mountView();
    await flushPromises();
    await openPaymentTab(wrapper);
    await wrapper.get("#liandong_merchant_token").setValue("temporary");
    const cookie = wrapper.get("#liandong_merchant_cookie");
    (cookie.element.nextElementSibling as HTMLButtonElement).click();
    await wrapper.get("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledWith(expect.objectContaining({
      liandong_enabled: true, liandong_proxy_id: 7, liandong_goods_map: saved.liandong_goods_map,
      liandong_merchant_token: "temporary", liandong_clear_merchant_cookie: true,
    }));
    expect((wrapper.get("#liandong_merchant_token").element as HTMLInputElement).value).toBe("");
    expect(wrapper.get("#liandong_merchant_cookie").attributes("disabled")).toBeUndefined();
    wrapper.unmount();
  });

  it("requires explicit Catfk opt-in on the payment tab even with an existing shop URL", async () => {
    const shopURL = "https://catfk.com/shop/store/category";
    getSettings.mockResolvedValue({ ...baseSettingsResponse, payment_enabled: false, catfk_shop_url: shopURL });
    const wrapper = mountView();
    await flushPromises();

    await openPaymentTab(wrapper);
    const toggle = wrapper.get('[data-testid="catfk-enabled-toggle"]');
    const badges = () => wrapper.findAllComponents(NewFeatureBadge)
      .filter(badge => badge.props('noticeId') === NEW_FEATURE_NOTICES.catfkRecharge)
      .flatMap(badge => badge.findAll('[data-testid="new-feature-badge"]'));
    expect(badges()).toHaveLength(2);
    await wrapper.get('#catfk-enabled-label + [data-testid="new-feature-badge"]').trigger('click');
    expect(badges()).toHaveLength(0);
    expect(toggle.isVisible()).toBe(true);
    expect((toggle.element as HTMLInputElement).checked).toBe(false);
    expect(wrapper.find("#catfk-shop-url").exists()).toBe(false);

    await toggle.setValue(true);
    const input = wrapper.get("#catfk-shop-url");
    expect((input.element as HTMLInputElement).value).toBe(shopURL);
    await input.setValue(" https://catfk.com/shop/new ");
    await wrapper.get("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledWith(expect.objectContaining({
      catfk_enabled: true, catfk_shop_url: "https://catfk.com/shop/new", payment_enabled: false,
    }));
    wrapper.unmount();
  });

  it("keeps the configured shop URL when disabling Catfk", async () => {
    const shopURL = "https://catfk.com/shop/store";
    getSettings.mockResolvedValue({ ...baseSettingsResponse, catfk_enabled: true, catfk_shop_url: shopURL });
    const wrapper = mountView();
    await flushPromises();
    await openPaymentTab(wrapper);
    expect(wrapper.get("#catfk-shop-url").isVisible()).toBe(true);
    await wrapper.get('[data-testid="catfk-enabled-toggle"]').setValue(false);
    await wrapper.get("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledWith(expect.objectContaining({
      catfk_enabled: false, catfk_shop_url: shopURL,
    }));
    wrapper.unmount();
  });

  it("submits the compact home page toggle", async () => {
    const wrapper = mountView();
    await flushPromises();

    const toggle = wrapper.get('[data-testid="compact-home-toggle"]');
    expect((toggle.element as HTMLInputElement).checked).toBe(false);

    await toggle.setValue(true);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({ compact_home_enabled: true }),
    );
  });

  it("starts with the OpenAI header timeout disabled and retains seconds for manual enabling", async () => {
    const wrapper = mountView();
    const vm = wrapper.vm as unknown as {
      openAIResponseHeaderTimeoutForm: { enabled: boolean; seconds: number };
    };
    expect(vm.openAIResponseHeaderTimeoutForm).toEqual({ enabled: false, seconds: 20, image_group_ids: [], image_seconds: 180 });

    await flushPromises();
    await openGatewayTab(wrapper);
    expect((wrapper.get('[data-testid="openai-header-timeout-enabled"]').element as HTMLInputElement).checked).toBe(false);
    expect(wrapper.find('[data-testid="openai-header-timeout-seconds"]').exists()).toBe(false);
    await wrapper.get('[data-testid="openai-header-timeout-save"]').trigger('click');
    await flushPromises();
    expect(updateOpenAIResponseHeaderTimeoutSettings).toHaveBeenLastCalledWith({ enabled: false, seconds: 20, image_group_ids: [], image_seconds: 180 });

    await wrapper.get('[data-testid="openai-header-timeout-enabled"]').setValue(true);
    expect((wrapper.get('[data-testid="openai-header-timeout-seconds"]').element as HTMLInputElement).value).toBe('20');
    await wrapper.get('[data-testid="openai-header-timeout-save"]').trigger('click');
    await flushPromises();
    expect(updateOpenAIResponseHeaderTimeoutSettings).toHaveBeenLastCalledWith({ enabled: true, seconds: 20, image_group_ids: [], image_seconds: 180 });
  });

  it("saves the image timeout groups with the OpenAI header timeout", async () => {
    getOpenAIResponseHeaderTimeoutSettings.mockResolvedValueOnce({ enabled: true, seconds: 60, image_group_ids: [7], image_seconds: 150 });
    getGroups.mockResolvedValue([
      { id: 7, name: "image-a", platform: "openai", status: "active", rate_multiplier: 1, subscription_type: "standard" },
      { id: 8, name: "image-b", platform: "openai", status: "active", rate_multiplier: 1, subscription_type: "standard" },
      { id: 9, name: "claude", platform: "anthropic", status: "active", rate_multiplier: 1, subscription_type: "standard" },
    ]);
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const selector = wrapper.get('[data-testid="openai-image-header-timeout-groups"]');
    const checkboxes = selector.findAll('input[type="checkbox"]');
    expect(checkboxes).toHaveLength(2);
    expect((checkboxes[0].element as HTMLInputElement).checked).toBe(true);
    await checkboxes[1].setValue(true);
    expect((wrapper.get('[data-testid="openai-image-header-timeout-seconds"]').element as HTMLInputElement).value).toBe('150');
    await wrapper.get('[data-testid="openai-image-header-timeout-seconds"]').setValue('200');
    await wrapper.get('[data-testid="openai-header-timeout-save"]').trigger('click');
    await flushPromises();
    expect(updateOpenAIResponseHeaderTimeoutSettings).toHaveBeenLastCalledWith({ enabled: true, seconds: 60, image_group_ids: [7, 8], image_seconds: 200 });
  });

  it("keeps the image timeout announcement independent and dismissed after remount", async () => {
    const oldNotice = NEW_FEATURE_NOTICES.protocolFeatureSwitches;
    const notice = NEW_FEATURE_NOTICES.openaiImageHeaderTimeoutGroups;
    localStorage.setItem('sub2api:new-feature-notices:v1:41', JSON.stringify([oldNotice]));
    getOpenAIResponseHeaderTimeoutSettings.mockResolvedValue({ enabled: true, seconds: 60, image_group_ids: [], image_seconds: 180 });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const badge = wrapper.findAllComponents(NewFeatureBadge).find(b => b.props('noticeId') === notice);
    expect(badge).toBeDefined();
    await badge!.get('[data-testid="new-feature-badge"]').trigger('click');
    await flushPromises();
    expect(badge!.find('[data-testid="new-feature-badge"]').exists()).toBe(false);
    wrapper.unmount();
    const refreshed = mountView();
    await flushPromises();
    expect(refreshed.findAllComponents(NewFeatureBadge).filter(b => b.props('noticeId') === notice)
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]'))).toHaveLength(0);
    const dismissed = JSON.parse(localStorage.getItem('sub2api:new-feature-notices:v1:41') ?? '[]');
    expect(dismissed).toEqual(expect.arrayContaining([oldNotice, notice]));
    refreshed.unmount();
  });

  it("loads, disables, enables and saves the OpenAI header timeout with server readback", async () => {
    getOpenAIResponseHeaderTimeoutSettings.mockResolvedValueOnce({ enabled: false, seconds: 45 });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    expect(wrapper.find('[data-testid="openai-header-timeout-seconds"]').exists()).toBe(false);
    await wrapper.get('[data-testid="openai-header-timeout-enabled"]').setValue(true);
    await wrapper.get('[data-testid="openai-header-timeout-seconds"]').setValue('60');
    updateOpenAIResponseHeaderTimeoutSettings.mockResolvedValueOnce({ enabled: true, seconds: 61 });
    await wrapper.get('[data-testid="openai-header-timeout-save"]').trigger('click');
    await flushPromises();
    expect(updateOpenAIResponseHeaderTimeoutSettings).toHaveBeenLastCalledWith({ enabled: true, seconds: 60, image_group_ids: [], image_seconds: 180 });
    expect((wrapper.get('[data-testid="openai-header-timeout-seconds"]').element as HTMLInputElement).value).toBe('61');
    expect(showSuccess).toHaveBeenCalledWith('admin.settings.openaiResponseHeaderTimeout.saved');
    await wrapper.get('[data-testid="openai-header-timeout-enabled"]').setValue(false);
    await wrapper.get('[data-testid="openai-header-timeout-save"]').trigger('click');
    await flushPromises();
    expect(updateOpenAIResponseHeaderTimeoutSettings).toHaveBeenLastCalledWith({ enabled: false, seconds: 61, image_group_ids: [], image_seconds: 180 });
  });

  it('loads and saves all OpenAI WebSocket ingress modes with read-back verification', async () => {
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);

    expect(wrapper.get('[data-testid="openai-ws-ingress-mode-auto"] input').element.checked).toBe(true);
    for (const mode of ['disabled', 'enabled', 'auto'] as const) {
      await wrapper.get(`[data-testid="openai-ws-ingress-mode-${mode}"] input`).setValue(true);
      await wrapper.get('[data-testid="openai-ws-ingress-save"]').trigger('click');
      await flushPromises();
      expect(updateOpenAIWebSocketIngressSettings).toHaveBeenLastCalledWith({ mode });
      expect(wrapper.get(`[data-testid="openai-ws-ingress-mode-${mode}"] input`).element.checked).toBe(true);
    }
  });

  it('shares and persists the OpenAI WebSocket ingress announcement across tab and card', async () => {
    const oldNotice = NEW_FEATURE_NOTICES.protocolFeatureSwitches;
    const notice = NEW_FEATURE_NOTICES.openaiWebSocketIngress;
    localStorage.setItem('sub2api:new-feature-notices:v1:41', JSON.stringify([oldNotice]));
    const wrapper = mountView();
    await flushPromises();
    const badges = wrapper.findAllComponents(NewFeatureBadge).filter(b => b.props('noticeId') === notice);
    expect(badges).toHaveLength(2);
    expect(badges.every(b => b.find('[data-testid="new-feature-badge"]').exists())).toBe(true);
    await badges[0].get('[data-testid="new-feature-badge"]').trigger('click');
    await flushPromises();
    expect(badges.every(b => !b.find('[data-testid="new-feature-badge"]').exists())).toBe(true);
    wrapper.unmount();
    const remounted = mountView();
    await flushPromises();
    expect(remounted.findAllComponents(NewFeatureBadge).filter(b => b.props('noticeId') === notice)
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]'))).toHaveLength(0);
    const dismissed = JSON.parse(localStorage.getItem('sub2api:new-feature-notices:v1:41') ?? '[]');
    expect(dismissed).toEqual(expect.arrayContaining([oldNotice, notice]));
    expect(dismissed).not.toContain('future-openai-websocket-ingress-C');
    remounted.unmount();
  });

  it("keeps the edited timeout after a save error and allows retry", async () => {
    getOpenAIResponseHeaderTimeoutSettings.mockResolvedValueOnce({ enabled: true, seconds: 20 });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    await wrapper.get('[data-testid="openai-header-timeout-seconds"]').setValue('42');
    updateOpenAIResponseHeaderTimeoutSettings.mockRejectedValueOnce(new Error('synthetic save failure'));
    await wrapper.get('[data-testid="openai-header-timeout-save"]').trigger('click');
    await flushPromises();
    expect(showError).toHaveBeenCalledWith('error');
    expect((wrapper.get('[data-testid="openai-header-timeout-seconds"]').element as HTMLInputElement).value).toBe('42');
    expect(wrapper.get('[data-testid="openai-header-timeout-save"]').attributes('disabled')).toBeUndefined();
    await wrapper.get('[data-testid="openai-header-timeout-save"]').trigger('click');
    await flushPromises();
    expect(updateOpenAIResponseHeaderTimeoutSettings).toHaveBeenLastCalledWith({ enabled: true, seconds: 42, image_group_ids: [], image_seconds: 180 });
  });

  it("requires a successful reload after a timeout settings load failure", async () => {
    getOpenAIResponseHeaderTimeoutSettings.mockRejectedValueOnce(new Error('synthetic load failure'));
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const card = wrapper.get('#settings-section-openai-response-header-timeout').element.closest('.card')!;
    expect(card.textContent).toContain('admin.settings.openaiResponseHeaderTimeout.loadFailed');
    expect(wrapper.find('[data-testid="openai-header-timeout-save"]').exists()).toBe(false);
    const retry = card.querySelector('button')!;
    retry.click();
    await flushPromises();
    expect(getOpenAIResponseHeaderTimeoutSettings).toHaveBeenCalledTimes(2);
    expect(wrapper.find('[data-testid="openai-header-timeout-save"]').exists()).toBe(true);
    expect(updateOpenAIResponseHeaderTimeoutSettings).not.toHaveBeenCalled();
  });

  it("shows the site theme panel on the appearance tab without the settings save button", async () => {
    const wrapper = mountView();
    await flushPromises();
    expect(wrapper.findComponent(ThemeCustomizer).exists()).toBe(false);

    const tab = wrapper
      .findAll("button")
      .find((node) => node.text().includes("admin.settings.tabs.appearance"));
    expect(tab).toBeDefined();
    await tab!.trigger("click");
    await flushPromises();

    expect(wrapper.findComponent(ThemeCustomizer).exists()).toBe(true);
    const save = wrapper
      .findAll('button[type="submit"]')
      .find((node) => node.text().includes("admin.settings.saveSettings"));
    expect(save?.isVisible()).toBe(false);
    wrapper.unmount();
  });

  it("renders panel rate limit card and saves settings", async () => {
    getPanelRateLimitSettings.mockClear();
    updatePanelRateLimitSettings.mockClear();
    getPanelRateLimitSettings.mockResolvedValue({
      enabled: true,
      user_rpm: 240,
      heavy_rpm: 60,
      exempt_admin: true,
      public_ip_rpm: 300,
    });
    updatePanelRateLimitSettings.mockImplementation(async (payload) => payload);

    const wrapper = mountView();
    await flushPromises();

    expect(getPanelRateLimitSettings).toHaveBeenCalled();
    expect(wrapper.text()).toContain("admin.settings.panelRateLimit.title");
    expect(wrapper.text()).toContain("admin.settings.panelRateLimit.proxySafeNote");

    const userRpmInput = wrapper.find('[data-testid="panel-rate-limit-user-rpm"]');
    expect(userRpmInput.exists()).toBe(true);
    await userRpmInput.setValue("120");

    const saveButton = wrapper.find('[data-testid="panel-rate-limit-save"]');
    expect(saveButton.exists()).toBe(true);
    await saveButton.trigger("click");
    await flushPromises();

    expect(updatePanelRateLimitSettings).toHaveBeenCalledWith({
      enabled: true,
      user_rpm: 120,
      heavy_rpm: 60,
      exempt_admin: true,
      public_ip_rpm: 300,
    });
    expect(showSuccess).toHaveBeenCalled();
  });

  it("shows explicit payment sources without switching to a newly available provider", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openPaymentTab(wrapper);

    expect(wrapper.text()).toContain("支付来源");
    const alipaySource = wrapper.get('[data-testid="payment-visible-alipay-source"]');
    expect((alipaySource.element as HTMLSelectElement).value).toBe('official_alipay');
    expect(alipaySource.find('option[value="qufu_alipay"]').exists()).toBe(true);
    const wxpaySource = wrapper.get('[data-testid="payment-visible-wxpay-source"]');
    expect((wxpaySource.element as HTMLSelectElement).value).toBe('');
    expect(wxpaySource.find('option[value="qufu_wxpay"]').exists()).toBe(true);
    expect(wrapper.find('[data-testid="payment-visible-alipay-enabled"]').exists()).toBe(false);
    expect(wrapper.find('[data-testid="payment-visible-wxpay-enabled"]').exists()).toBe(false);
  });

  it("preserves concurrent policy edits and rejects cooldowns longer than code validity", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      email_code_protection: { enabled: true, ip_max: 14, cooldown_seconds: 90 },
      email_code_protection_revision: "existing-version",
    });
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);
    const input = wrapper.get('[data-testid="email-code-cooldown_seconds"]');
    expect(input.attributes("max")).toBe("900");
    await input.setValue("901");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).not.toHaveBeenCalled();
    await input.setValue("180");
    updateSettings.mockRejectedValueOnce({ status: 409, reason: "EMAIL_CODE_PROTECTION_CHANGED" });
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings.mock.calls[0]![0].email_code_protection).toEqual({ cooldown_seconds: 180 });
    expect(updateSettings.mock.calls[0]![0].email_code_protection_revision).toBe("existing-version");
    expect(showError).toHaveBeenLastCalledWith("admin.settings.emailCodeProtection.conflict");
    expect(updateSettings).toHaveBeenCalledTimes(1);
  });

  it("saves email code protection only after editing and validates its limits", async () => {
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);
    const toggle = wrapper.get<HTMLInputElement>('[data-testid="email-code-protection-toggle"]');
    expect(toggle.element.checked).toBe(false);
    expect(wrapper.find('[data-testid="email-code-ip_max"]').exists()).toBe(false);
    const save = async () => {
      await wrapper.find("form").trigger("submit.prevent");
      await flushPromises();
    };
    await save();
    expect(updateSettings.mock.calls[0]![0]).not.toHaveProperty("email_code_protection");
    await toggle.setValue(true);
    const limit = wrapper.get<HTMLInputElement>('[data-testid="email-code-ip_max"]');
    expect(limit.element.value).toBe("20");
    await limit.setValue("0");
    await save();
    expect(showError).toHaveBeenCalled();
    expect(updateSettings).toHaveBeenCalledTimes(1);
    await limit.setValue("12");
    await save();
    expect(updateSettings.mock.calls[1]![0].email_code_protection).toEqual({ enabled: true, ip_max: 12 });
    expect(updateSettings.mock.calls[1]![0].email_code_protection_revision).toBe("0");
    await toggle.setValue(false);
    await save();
    expect(updateSettings.mock.calls[2]![0].email_code_protection).toEqual({ enabled: false });
    expect(zhSettings.settings.emailCodeProtection.title).toBe("邮件验证码滥用防护");
    expect(enSettings.settings.emailCodeProtection.title).toContain("Email verification");
  });

  it.each([0, 1])("dismisses both email protection badges from entry %s across upgrades", async (index) => {
    const old = NEW_FEATURE_NOTICES.qqConnectLogin;
    const current = NEW_FEATURE_NOTICES.emailCodeProtection;
    localStorage.setItem("sub2api:new-feature-notices:v1:41", JSON.stringify([old]));
    const badges = (view: ReturnType<typeof mountView>, id: string) => view.findAllComponents(NewFeatureBadge)
      .filter(b => b.props("noticeId") === id)
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]'));
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);
    expect(badges(wrapper, old)).toHaveLength(0);
    expect(badges(wrapper, current)).toHaveLength(2);
    await badges(wrapper, current)[index]!.trigger("click");
    expect(badges(wrapper, current)).toHaveLength(0);
    wrapper.unmount();
    const reloaded = mountView();
    await flushPromises();
    await openSecurityTab(reloaded);
    expect(badges(reloaded, old)).toHaveLength(0);
    expect(badges(reloaded, current)).toHaveLength(0);
    const later = mount(NewFeatureBadge, { props: { noticeId: "fixture-future-email-C", userId: 41 }, global: { plugins: [createPinia()] } });
    expect(later.find('[data-testid="new-feature-badge"]').exists()).toBe(true);
    expect(updateSettings).not.toHaveBeenCalled();
  });

  it("loads and saves the registration IP limit independently of login protection", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      registration_ip_limit_enabled: false,
      login_rate_limit_enabled: true,
    });
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);
    const toggle = wrapper.get('[data-testid="registration-ip-limit-toggle"]');
    expect((toggle.element as HTMLInputElement).checked).toBe(false);
    await toggle.setValue(true);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(
      expect.objectContaining({ registration_ip_limit_enabled: true, login_rate_limit_enabled: true }),
    );
    await toggle.setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(
      expect.objectContaining({ registration_ip_limit_enabled: false, login_rate_limit_enabled: true }),
    );
  });

  it.each([undefined, false, true])("loads and saves the email alias block switch from %s", async (enabled) => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      registration_email_alias_block_enabled: enabled,
    });
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);
    const toggle = wrapper.get<HTMLInputElement>('[data-testid="registration-email-alias-block-toggle"]');
    const initial = enabled ?? true;
    expect(toggle.element.checked).toBe(initial);
    await toggle.setValue(!initial);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(
      expect.objectContaining({ registration_email_alias_block_enabled: !initial }),
    );
    await toggle.setValue(initial);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(
      expect.objectContaining({ registration_email_alias_block_enabled: initial }),
    );
  });

  it("loads and saves the login rate limit switch in security settings", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      login_rate_limit_enabled: false,
    });
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);

    const toggle = wrapper.get('[data-testid="login-rate-limit-toggle"]');
    expect((toggle.element as HTMLInputElement).checked).toBe(false);
    await toggle.setValue(true);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({ login_rate_limit_enabled: true }),
    );

    await toggle.setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(
      expect.objectContaining({ login_rate_limit_enabled: false }),
    );
  });

  it("does not replay stale security switches when saving another tab", async () => {
    getSettings.mockResolvedValue({
      ...baseSettingsResponse,
      step_up_enabled: false,
      session_binding_enabled: false,
    });
    const wrapper = mountView();
    await flushPromises();

    const current = {
      ...baseSettingsResponse,
      totp_enabled: true,
      step_up_enabled: true,
      session_binding_enabled: true,
      passkey_enabled: false,
    };
    updateSettings.mockImplementation(async (payload) => ({ ...current, ...payload }));
    await wrapper.get('[data-testid="compact-home-toggle"]').setValue(true);
    await wrapper.get("form").trigger("submit.prevent");
    await flushPromises();

    await openSecurityTab(wrapper);
    expect(wrapper.get<HTMLInputElement>('[data-testid="totp-toggle"]').element.checked).toBe(true);
    expect(wrapper.get<HTMLInputElement>('[data-testid="step-up-toggle"]').element.checked).toBe(true);
    await wrapper.get('[data-testid="compact-home-toggle"]').setValue(false);
    await wrapper.get("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings.mock.calls.map(([payload]) => payload.compact_home_enabled)).toEqual([true, false]);
    for (const [payload] of updateSettings.mock.calls) {
      expect(payload).not.toHaveProperty("totp_enabled");
      expect(payload).not.toHaveProperty("step_up_enabled");
      expect(payload).not.toHaveProperty("passkey_enabled");
      expect(payload).not.toHaveProperty("session_binding_enabled");
    }
  });

  it("keeps an explicit step-up disable across verification without replaying TOTP", async () => {
    getSettings.mockResolvedValue({
      ...baseSettingsResponse,
      step_up_enabled: true,
      totp_enabled: true,
      totp_encryption_key_configured: true,
    });
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);
    const totp = wrapper.get('[data-testid="totp-toggle"]');
    await totp.setValue(false);
    await totp.setValue(true);
    await wrapper.get('[data-testid="step-up-toggle"]').setValue(false);
    updateSettings.mockRejectedValueOnce({ reason: "STEP_UP_REQUIRED" });
    await wrapper.get("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledTimes(1);
    const prompt = wrapper.getComponent(TotpStepUpDialog).props("controller");
    expect(prompt.visible.value).toBe(true);
    prompt.onVerified();
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(2);
    for (const [payload] of updateSettings.mock.calls) {
      expect(payload.step_up_enabled).toBe(false);
      expect(payload).not.toHaveProperty("totp_enabled");
    }
  });

  it("retries explicit TOTP edits after a failed save and clears them only on success", async () => {
    getSettings.mockResolvedValue({ ...baseSettingsResponse, totp_encryption_key_configured: true });
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);
    await wrapper.get('[data-testid="totp-toggle"]').setValue(true);
    updateSettings.mockRejectedValueOnce(new Error("save failed"));
    for (let i = 0; i < 3; i++) {
      await wrapper.get("form").trigger("submit.prevent");
      await flushPromises();
    }
    expect(updateSettings.mock.calls.map(([payload]) => payload.totp_enabled)).toEqual([true, true, undefined]);
  });

  it("shows valid passkey RP configuration and persists the sign-in toggle", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openSecurityTab(wrapper);

    const settings = wrapper.get('[data-testid="passkey-settings"]');
    const toggle = settings.get('[data-testid="passkey-toggle"]');
    expect(toggle.attributes("disabled")).toBeUndefined();
    expect(settings.text()).toContain("sub3.nebula-spaces.com");
    expect(settings.text()).toContain("https://sub3.nebula-spaces.com");
    expect(settings.text()).not.toContain("webauthn.enabled");

    await toggle.setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({ passkey_enabled: false }),
    );
  });

  it("人机验证切换到腾讯天御并保存四项配置", async () => {
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);

    const masterToggle = wrapper.get('[data-testid="captcha-enabled-toggle"]');
    await masterToggle.setValue(true);
    // 默认选中 Turnstile
    expect(wrapper.text()).toContain("admin.settings.turnstile.siteKey");

    await wrapper.get('[data-testid="captcha-provider-tencent"]').trigger("click");
    await flushPromises();

    const card = wrapper
      .findAll(".card")
      .find((node) => node.text().includes("admin.settings.captcha.title"));
    expect(card).toBeDefined();
    expect(card!.text()).not.toContain("admin.settings.turnstile.siteKey");
    expect(card!.get('a[href="https://console.cloud.tencent.com/captcha"]').exists()).toBe(true);
    expect(card!.get('a[href="https://console.cloud.tencent.com/cam/capi"]').exists()).toBe(true);
    expect(
      card!.get('a[href="https://cloud.tencent.com/document/product/1110/36841"]').exists(),
    ).toBe(true);
    const inputs = card!.findAll("input").filter((input) => input.attributes("type") !== "checkbox");
    await inputs[0]!.setValue("123456789");
    await inputs[1]!.setValue("app-secret-value");
    await inputs[2]!.setValue("cloud-secret-id-value");
    await inputs[3]!.setValue("cloud-secret-key-value");

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        turnstile_enabled: false,
        tencent_captcha_enabled: true,
        aliyun_captcha_enabled: false,
        tencent_captcha_app_id: "123456789",
        tencent_captcha_app_secret_key: "app-secret-value",
        tencent_captcha_cloud_secret_id: "cloud-secret-id-value",
        tencent_captcha_cloud_secret_key: "cloud-secret-key-value",
        tencent_captcha_region: "cn",
      }),
    );
  });

  it("腾讯天御切换到国际站后保存站点并更新控制台入口", async () => {
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);

    await wrapper.get('[data-testid="captcha-enabled-toggle"]').setValue(true);
    await wrapper.get('[data-testid="captcha-provider-tencent"]').trigger("click");
    await wrapper.get('[data-testid="tencent-captcha-region-intl"]').trigger("click");

    const card = wrapper
      .findAll(".card")
      .find((node) => node.text().includes("admin.settings.captcha.title"));
    expect(card).toBeDefined();
    expect(card!.get('a[href="https://console.tencentcloud.com/captcha/graphical"]').exists()).toBe(
      true,
    );
    expect(card!.get('a[href="https://console.tencentcloud.com/cam/capi"]').exists()).toBe(true);

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        tencent_captcha_enabled: true,
        tencent_captcha_region: "intl",
      }),
    );
  });

  it("人机验证切换到阿里云并保存配置", async () => {
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);

    const masterToggle = wrapper.get('[data-testid="captcha-enabled-toggle"]');
    await masterToggle.setValue(true);

    await wrapper.get('[data-testid="captcha-provider-aliyun"]').trigger("click");
    await flushPromises();

    const card = wrapper
      .findAll(".card")
      .find((node) => node.text().includes("admin.settings.captcha.title"));
    expect(card).toBeDefined();
    expect(card!.text()).toContain("admin.settings.aliyunCaptcha.region");
    expect(card!.text()).not.toContain("admin.settings.turnstile.siteKey");
    const inputs = card!.findAll("input").filter((input) => input.attributes("type") !== "checkbox");
    await inputs[0]!.setValue("prefix-1");
    await inputs[1]!.setValue("scene-1");
    await inputs[2]!.setValue("ak-id");
    await inputs[3]!.setValue("ak-secret-value");

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        turnstile_enabled: false,
        tencent_captcha_enabled: false,
        aliyun_captcha_enabled: true,
        aliyun_captcha_prefix: "prefix-1",
        aliyun_captcha_scene_id: "scene-1",
        aliyun_captcha_access_key_id: "ak-id",
        aliyun_captcha_access_key_secret: "ak-secret-value",
        aliyun_captcha_region: "cn",
      }),
    );
  });

  it("关闭人机验证总开关会同时关闭所有服务商", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      tencent_captcha_enabled: true,
      tencent_captcha_app_id: "123456789",
      tencent_captcha_app_secret_key_configured: true,
      tencent_captcha_cloud_secret_id_configured: true,
      tencent_captcha_cloud_secret_key_configured: true,
    });
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);

    const masterToggle = wrapper.get('[data-testid="captcha-enabled-toggle"]');
    expect((masterToggle.element as HTMLInputElement).checked).toBe(true);
    // 加载后选中项跟随已启用的服务商
    expect(wrapper.text()).toContain("admin.settings.tencentCaptcha.appId");

    await masterToggle.setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        turnstile_enabled: false,
        tencent_captcha_enabled: false,
        aliyun_captcha_enabled: false,
      }),
    );
  });

  it("disables passkey sign-in when the RP configuration is unavailable", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      passkey_enabled: false,
      passkey_configured: false,
      passkey_rp_id: "",
      passkey_rp_origins: [],
    });
    const wrapper = mountView();

    await flushPromises();
    await openSecurityTab(wrapper);

    const settings = wrapper.get('[data-testid="passkey-settings"]');
    expect(settings.get('[data-testid="passkey-toggle"]').attributes("disabled")).toBeDefined();
    const status = settings.get('[data-testid="passkey-config-status"]');
    expect(status.text()).toContain(
      "admin.settings.security.passkeyNotConfigured",
    );
    expect(status.text()).toContain("webauthn.enabled");
    expect(status.text()).toContain("webauthn.rp_id");
    expect(status.text()).toContain("webauthn.rp_origins");
    expect(status.text()).toContain("然后重启服务");
  });

  it("loads, edits, validates, and saves forwarded client-IP headers", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      api_key_acl_trust_forwarded_ip: false,
      forwarded_client_ip_headers: ["cf-connecting-ip", "X-Real-IP"],
    });
    const wrapper = mountView();

    await flushPromises();
    await openSecurityTab(wrapper);

    const card = wrapper
      .findAll(".card")
      .find((node) => node.text().includes("admin.settings.apiKeyAcl.title"));
    expect(card).toBeDefined();
    const toggle = card!.get('input[type="checkbox"]');
    expect((toggle.element as HTMLInputElement).checked).toBe(false);
    expect(card!.find('[data-testid="forwarded-client-ip-headers-input"]').exists()).toBe(false);

    await toggle.setValue(true);
    expect(card!.findAll('[data-testid="forwarded-client-ip-header-tag"]')).toHaveLength(2);
    expect(card!.text()).toContain("Cf-Connecting-Ip");
    expect(card!.text()).toContain("X-Real-Ip");
    showError.mockClear();

    const input = card!.get('[data-testid="forwarded-client-ip-headers-input"]');
    await input.setValue("x-client-ip");
    await input.trigger("keydown", { key: "Enter" });
    await input.setValue("X-CLIENT-IP");
    await input.trigger("keydown", { key: "Enter" });
    await input.setValue("invalid header");
    await input.trigger("keydown", { key: "Enter" });
    expect(showError).toHaveBeenCalledTimes(1);
    expect(card!.findAll('[data-testid="forwarded-client-ip-header-tag"]')).toHaveLength(3);

    const realIpTag = card!
      .findAll('[data-testid="forwarded-client-ip-header-tag"]')
      .find((tag) => tag.text().includes("X-Real-Ip"));
    expect(realIpTag).toBeDefined();
    await realIpTag!.get("button").trigger("click");
    expect(card!.text()).not.toContain("X-Real-Ip");

    await toggle.setValue(false);
    expect(card!.find('[data-testid="forwarded-client-ip-headers-input"]').exists()).toBe(false);
    await toggle.setValue(true);
    expect(card!.text()).toContain("X-Client-Ip");

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        api_key_acl_trust_forwarded_ip: true,
        forwarded_client_ip_headers: ["Cf-Connecting-Ip", "X-Client-Ip"],
      }),
    );
  });

  it("loads, validates, and saves frontend_url_allowlist under password reset settings", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      email_verify_enabled: true,
      password_reset_enabled: true,
      frontend_url: "https://main.example.com",
      frontend_url_allowlist: [
        "https://mirror.example.com",
        "https://alt.example.com/portal",
      ],
    });
    const wrapper = mountView();

    await flushPromises();
    await openSecurityTab(wrapper);

    const textarea = wrapper.get('[data-testid="frontend-url-allowlist-input"]');
    expect((textarea.element as HTMLTextAreaElement).value).toBe(
      "https://mirror.example.com\nhttps://alt.example.com/portal",
    );

    // Invalid entry blocks submit and surfaces an error
    showError.mockClear();
    updateSettings.mockClear();
    await textarea.setValue("https://mirror.example.com\nhttps://user:pass@evil.example.com");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(showError).toHaveBeenCalledTimes(1);
    expect(updateSettings).not.toHaveBeenCalled();

    // Valid entries trim trailing slashes, skip blank lines, and deduplicate
    showError.mockClear();
    await textarea.setValue(
      "  https://mirror.example.com/ \n\nhttps://mirror.example.com\nhttps://new.example.com:8443/sub/\n",
    );
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(showError).not.toHaveBeenCalled();
    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        frontend_url: "https://main.example.com",
        frontend_url_allowlist: [
          "https://mirror.example.com",
          "https://new.example.com:8443/sub",
        ],
      }),
    );
  });

  it("loads, edits, and saves recharge bonus tiers and the notice", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      payment_recharge_bonus_tiers: [
        { min_amount: 500, bonus_percent: 30 },
        { min_amount: 100, bonus_percent: 20 },
      ],
      payment_recharge_bonus_notice: "满 100 送 20%",
    });
    const wrapper = mountView();

    await flushPromises();
    await openPaymentTab(wrapper);

    // 回填按阈值升序，并渲染区间预览（首段为「不赠送」）
    let rows = wrapper.findAll('[data-testid="recharge-bonus-tier-row"]');
    expect(rows).toHaveLength(2);
    const minValue = (row: (typeof rows)[number]) =>
      (row.get('[data-testid="recharge-bonus-tier-min-input"]').element as HTMLInputElement).value;
    expect(minValue(rows[0]!)).toBe("100");
    expect(minValue(rows[1]!)).toBe("500");
    expect(wrapper.get('[data-testid="recharge-bonus-tier-preview"]').text()).toContain(
      "admin.settings.payment.rechargeBonus.previewRangeNone",
    );

    await wrapper.get('[data-testid="recharge-bonus-tier-add"]').trigger("click");
    rows = wrapper.findAll('[data-testid="recharge-bonus-tier-row"]');
    expect(rows).toHaveLength(3);
    expect(rows[2]!.find('[data-testid="recharge-bonus-tier-incomplete"]').exists()).toBe(true);

    // 与已有档位重复的阈值行内报错，改成新阈值后消失
    await rows[2]!.get('[data-testid="recharge-bonus-tier-min-input"]').setValue("100");
    await rows[2]!.get('[data-testid="recharge-bonus-tier-percent-input"]').setValue("25");
    rows = wrapper.findAll('[data-testid="recharge-bonus-tier-row"]');
    expect(rows[2]!.find('[data-testid="recharge-bonus-tier-error"]').exists()).toBe(true);
    await rows[2]!.get('[data-testid="recharge-bonus-tier-min-input"]').setValue("1000");
    rows = wrapper.findAll('[data-testid="recharge-bonus-tier-row"]');
    expect(rows[2]!.find('[data-testid="recharge-bonus-tier-error"]').exists()).toBe(false);

    // 切到折扣模式：百分比 ≥ 100 行内报错，改回 < 100 后消失
    await wrapper.get('[data-testid="recharge-bonus-mode-discount"]').trigger("click");
    rows = wrapper.findAll('[data-testid="recharge-bonus-tier-row"]');
    await rows[2]!.get('[data-testid="recharge-bonus-tier-percent-input"]').setValue("100");
    rows = wrapper.findAll('[data-testid="recharge-bonus-tier-row"]');
    expect(rows[2]!.get('[data-testid="recharge-bonus-tier-error"]').text()).toContain("invalidDiscountPercent");
    await rows[2]!.get('[data-testid="recharge-bonus-tier-percent-input"]').setValue("25");
    rows = wrapper.findAll('[data-testid="recharge-bonus-tier-row"]');
    expect(rows[2]!.find('[data-testid="recharge-bonus-tier-error"]').exists()).toBe(false);
    expect(wrapper.get('[data-testid="recharge-bonus-tier-preview"]').text()).toContain(
      "admin.settings.payment.rechargeBonus.previewRangeDiscount",
    );

    const notice = wrapper.get('[data-testid="recharge-bonus-notice-input"]');
    expect((notice.element as HTMLTextAreaElement).value).toBe("满 100 送 20%");
    await notice.setValue("**新活动**");

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        payment_recharge_bonus_tiers: [
          { min_amount: 100, bonus_percent: 20 },
          { min_amount: 500, bonus_percent: 30 },
          { min_amount: 1000, bonus_percent: 25 },
        ],
        payment_recharge_bonus_mode: "discount",
        payment_recharge_bonus_notice: "**新活动**",
      }),
    );
  });

  it("drops incomplete recharge bonus rows and submits an empty list when cleared", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      payment_recharge_bonus_tiers: [{ min_amount: 100, bonus_percent: 20 }],
    });
    const wrapper = mountView();

    await flushPromises();
    await openPaymentTab(wrapper);

    await wrapper.get('[data-testid="recharge-bonus-tier-remove"]').trigger("click");
    await wrapper.get('[data-testid="recharge-bonus-tier-add"]').trigger("click");
    expect(wrapper.findAll('[data-testid="recharge-bonus-tier-row"]')).toHaveLength(1);

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({ payment_recharge_bonus_tiers: [] }),
    );
  });

  it("links payment guidance to README sections instead of removed payment docs", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openPaymentTab(wrapper);

    const paymentLinks = wrapper
      .findAll("a")
      .filter((node) =>
        ["查看支付配置说明", "查看支持的支付方式"].includes(node.text()),
      );

    expect(paymentLinks).toHaveLength(2);
    expect(paymentLinks[0]?.attributes("href")).toBe(
      "https://github.com/Wei-Shaw/sub2api/blob/main/docs/PAYMENT_CN.md",
    );
    expect(paymentLinks[1]?.attributes("href")).toBe(
      "https://github.com/Wei-Shaw/sub2api/blob/main/docs/PAYMENT_CN.md#支持的支付方式",
    );
    for (const link of paymentLinks) {
      expect(link.attributes("href")).toContain("docs/PAYMENT");
    }
  });

  it("preserves normalized payment source settings when saving unrelated settings", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openPaymentTab(wrapper);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(1);
    const payload = updateSettings.mock.calls[0]?.[0];
    expect(payload).toMatchObject({
      payment_visible_method_alipay_source: 'official_alipay',
      payment_visible_method_wxpay_source: '',
    });
    expect(payload).not.toHaveProperty('payment_visible_method_alipay_enabled');
    expect(payload).not.toHaveProperty('payment_visible_method_wxpay_enabled');
  });

  it("dismisses Wanfubao badges together and leaves the fee waiver notice independent", async () => {
    const storage = 'sub2api:new-feature-notices:v1:41';
    const old = NEW_FEATURE_NOTICES.resendEmailProvider;
    localStorage.setItem(storage, JSON.stringify([old]));
    const wrapper = mountView();
    await flushPromises();
    await openPaymentTab(wrapper);
    const badges = (id: string) => wrapper.findAllComponents(NewFeatureBadge)
      .filter(badge => badge.props('noticeId') === id)
      .flatMap(badge => badge.findAll('[data-testid="new-feature-badge"]'));
    expect(badges(NEW_FEATURE_NOTICES.wanfubaoPayment).length).toBeGreaterThanOrEqual(2);
    await badges(NEW_FEATURE_NOTICES.wanfubaoPayment)[0]!.trigger('click');
    await flushPromises();
    expect(badges(NEW_FEATURE_NOTICES.wanfubaoPayment)).toHaveLength(0);
    expect(badges(NEW_FEATURE_NOTICES.rechargeFeeWaiver).length).toBeGreaterThanOrEqual(2);
    expect(JSON.parse(localStorage.getItem(storage) ?? '[]')).toEqual(expect.arrayContaining([old, NEW_FEATURE_NOTICES.wanfubaoPayment]));
    wrapper.unmount();
    localStorage.removeItem(storage);
  });

  it("keeps the two recharge thresholds independent of the default fee and payment source", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse, payment_recharge_fee_rate: 2,
      payment_recharge_fee_waiver_min: 1000, payment_usdt_recharge_fee_waiver_min: 200,
    });
    const wrapper = mountView();
    await flushPromises();
    await openPaymentTab(wrapper);
    expect((wrapper.get('[data-testid="ordinary-waiver-min"]').element as HTMLInputElement).value).toBe('1000');
    await wrapper.get('[data-testid="usdt-waiver-min"]').setValue('0');
    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({
      payment_recharge_fee_rate: 2,
      payment_recharge_fee_waiver_min: 1000,
      payment_usdt_recharge_fee_waiver_min: 0,
    }));
  });

  it("saves Qufu only after an explicit source selection and retains the other method's source", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      payment_visible_method_alipay_source: 'official_alipay',
      payment_visible_method_wxpay_source: 'easypay_wxpay',
    });
    const wrapper = mountView();
    await flushPromises();
    await openPaymentTab(wrapper);
    await wrapper.get('[data-testid="payment-visible-alipay-source"]').setValue('qufu_alipay');
    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({
      payment_visible_method_alipay_source: 'qufu_alipay',
      payment_visible_method_wxpay_source: 'easypay_wxpay',
    }));
  });

  it("allows enabling Qufu alongside an official provider without changing the chosen source", async () => {
    const official = {
      id: 71, provider_key: 'alipay', name: 'Official', config: {}, supported_types: ['alipay'],
      enabled: true, payment_mode: '', refund_enabled: false, allow_user_refund: false, limits: '', sort_order: 0,
    };
    const qufu = { ...official, id: 72, provider_key: 'qufu', name: 'Qufu', supported_types: ['alipay', 'wxpay'], enabled: false };
    getProviders.mockResolvedValue({ data: [official, qufu] });
    const wrapper = mountView();
    await flushPromises();
    await openPaymentTab(wrapper);
    wrapper.findComponent(PaymentProviderList).vm.$emit('toggleField', qufu, 'enabled');
    await flushPromises();
    expect(updateProvider).toHaveBeenCalledWith(72, { enabled: true });
    expect((wrapper.get('[data-testid="payment-visible-alipay-source"]').element as HTMLSelectElement).value).toBe('official_alipay');
    expect(showError).not.toHaveBeenCalled();
  });

  it("submits the admin recharge affiliate rebate setting", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      affiliate_enabled: true,
      affiliate_admin_recharge_enabled: true,
    });

    const wrapper = mountView();

    await flushPromises();
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        affiliate_admin_recharge_enabled: true,
      }),
    );
  });

  it("submits Anthropic cache TTL injection gateway setting", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      enable_anthropic_cache_ttl_1h_injection: true,
    });

    const wrapper = mountView();

    await flushPromises();
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        enable_anthropic_cache_ttl_1h_injection: true,
      }),
    );
  });

  it("submits message cache_control rewrite gateway setting", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      rewrite_message_cache_control: true,
    });

    const wrapper = mountView();

    await flushPromises();
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        rewrite_message_cache_control: true,
      }),
    );
  });

  it("submits Claude OAuth system prompt injection gateway settings", async () => {
    const blocks = `[{"type":"text","text":"custom block","cache_control":true}]`;
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      enable_claude_oauth_system_prompt_injection: false,
      claude_oauth_system_prompt_blocks: blocks,
    });

    const wrapper = mountView();

    await flushPromises();
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        enable_claude_oauth_system_prompt_injection: false,
      }),
    );
    const payload = updateSettings.mock.calls[0][0] as {
      claude_oauth_system_prompt_blocks: string;
    };
    expect(JSON.parse(payload.claude_oauth_system_prompt_blocks)).toEqual([
      {
        enabled: true,
        type: "text",
        text: "custom block",
        cache_control: {
          type: "ephemeral",
          ttl: "5m",
        },
      },
    ]);
  });

  it("submits Antigravity user agent version gateway setting", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      antigravity_user_agent_version: "1.23.2",
    });

    const wrapper = mountView();

    await flushPromises();
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        antigravity_user_agent_version: "1.23.2",
      }),
    );
  });

  it("updates provider enablement immediately and reloads providers", async () => {
    const provider = {
      id: 7,
      provider_key: "alipay",
      name: "Official Alipay",
      config: {},
      supported_types: ["alipay"],
      enabled: false,
      payment_mode: "",
      refund_enabled: false,
      allow_user_refund: false,
      limits: "",
      sort_order: 0,
    };
    getProviders.mockReset();
    getProviders
      .mockResolvedValueOnce({ data: [provider] })
      .mockResolvedValueOnce({ data: [{ ...provider, enabled: true }] });
    updateProvider.mockResolvedValue({ data: { ...provider, enabled: true } });

    const PaymentProviderListStub = defineComponent({
      emits: ["toggleField"],
      setup(_, { emit }) {
        return () =>
          h(
            "button",
            {
              class: "provider-toggle-stub",
              onClick: () => emit("toggleField", provider, "enabled"),
            },
            "toggle provider",
          );
      },
    });

    const wrapper = mount(SettingsView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          Select: SelectStub,
          Toggle: ToggleStub,
          Icon: true,
          ConfirmDialog: true,
          PaymentProviderList: PaymentProviderListStub,
          PaymentProviderDialog: true,
          GroupBadge: true,
          GroupOptionItem: true,
          ProxySelector: true,
          ImageUpload: ImageUploadStub,
          BackupSettings: true,
        },
        plugins: [createPinia()],
      },
    });

    await flushPromises();
    await openPaymentTab(wrapper);
    await wrapper.get(".provider-toggle-stub").trigger("click");
    await flushPromises();

    expect(updateProvider).toHaveBeenCalledWith(7, { enabled: true });
    expect(getProviders).toHaveBeenCalledTimes(2);
  });

  it("renders advanced scheduler copy as local experimental gateway policy", async () => {
    const wrapper = mountView();

    await flushPromises();

    expect(wrapper.text()).toContain("OpenAI 实验调度策略");
    expect(wrapper.text()).toContain(
      "默认关闭。开启后仅影响本网关在 OpenAI 账号间的实验性调度选择逻辑",
    );
    expect(wrapper.text()).not.toContain("OpenAI 高级调度器");
  });

  it("summarizes target and other-model actions, then switches to all models", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      openai_fast_policy_settings: {
        rules: [
          {
            service_tier: "all",
            action: "filter",
            scope: "all",
            model_whitelist: ["gpt-5.6-sol"],
            fallback_action: "pass",
          },
        ],
      },
    });
    const wrapper = mountView();

    await flushPromises();
    await openGatewayTab(wrapper);

    const summary = wrapper.get('[data-testid="openai-fast-policy-summary-0"]');
    expect(summary.text()).toContain("目标模型");
    expect(summary.text()).toContain("过滤");
    expect(summary.text()).toContain("其他模型");
    expect(summary.text()).toContain("透传");

    await wrapper
      .get(
        '[role="group"][aria-labelledby="openai-fast-policy-models-label-0"] input[type="text"]',
      )
      .setValue("");
    expect(summary.text()).toContain("全部模型");
    expect(summary.text()).toContain("过滤");
    expect(summary.text()).not.toContain("其他模型");
    expect(summary.text()).not.toContain("透传");
  });

  it("loads and saves upstream billing probe settings from the gateway tab", async () => {
    getUpstreamBillingProbeSettings.mockResolvedValueOnce({
      enabled: false,
      interval_minutes: 45,
    });

    const wrapper = mountView();

    await flushPromises();
    await openGatewayTab(wrapper);

    const card = wrapper.get('[data-testid="upstream-billing-probe-settings"]');
    expect(card.isVisible()).toBe(true);
    expect(card.text()).toContain("上游倍率自动探测");
    expect(card.get('[data-testid="upstream-balance-recovery-hint"]').text()).toContain("人工关闭调度保持关闭");
    expect(
      (card.get('[data-testid="upstream-billing-probe-enabled"]').element as HTMLInputElement)
        .checked,
    ).toBe(false);
    expect(card.find('[data-testid="upstream-billing-probe-interval"]').exists()).toBe(false);

    await card.get('[data-testid="upstream-billing-probe-enabled"]').setValue(true);
    await card.get('[data-testid="upstream-billing-probe-interval"]').setValue(60);
    await card.get('[data-testid="upstream-billing-probe-save"]').trigger("click");
    await flushPromises();

    expect(updateUpstreamBillingProbeSettings).toHaveBeenCalledWith({
      enabled: true,
      interval_minutes: 60,
    });
    expect(showSuccess).toHaveBeenCalledWith("上游倍率自动探测设置已保存");
  });

  it("loads and saves configurable Grok cross-client model mapping", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      grok_default_text_model: "grok-4.1-fast",
      grok_cross_client_model_map_enabled: true,
    });
    const wrapper = mountView();

    await flushPromises();
    await openGatewayTab(wrapper);

    const modelInput = wrapper.get('[data-testid="grok-default-text-model"]');
    const mappingToggle = wrapper.get(
      '[data-testid="grok-cross-client-model-map-toggle"]',
    );
    expect((modelInput.element as HTMLInputElement).value).toBe("grok-4.1-fast");
    expect((mappingToggle.element as HTMLInputElement).checked).toBe(true);

    await modelInput.setValue("grok-custom-text");
    await mappingToggle.setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    const payload = updateSettings.mock.calls.at(-1)?.[0] as Record<string, unknown>;
    expect(payload.grok_default_text_model).toBe("grok-custom-text");
    expect(payload.grok_cross_client_model_map_enabled).toBe(false);
  });

  it("loads and saves the Grok video source URL switch", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      grok_video_source_url_enabled: true,
    });
    const wrapper = mountView();

    await flushPromises();
    await openGatewayTab(wrapper);

    const sourceURLToggle = wrapper.get(
      '[data-testid="grok-video-source-url-toggle"]',
    );
    expect((sourceURLToggle.element as HTMLInputElement).checked).toBe(true);

    await sourceURLToggle.setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    const payload = updateSettings.mock.calls.at(-1)?.[0] as Record<string, unknown>;
    expect(payload.grok_video_source_url_enabled).toBe(false);
  });

  it.each([
    [NEW_FEATURE_NOTICES.openai409OmitEncryptedHistory, 0],
    [NEW_FEATURE_NOTICES.openai409OmitEncryptedHistory, 1],
    [NEW_FEATURE_NOTICES.openaiSameUserContinuation, 0],
    [NEW_FEATURE_NOTICES.openaiSameUserContinuation, 1],
    [NEW_FEATURE_NOTICES.openaiPreserveReasoningID, 0],
    [NEW_FEATURE_NOTICES.openaiPreserveReasoningID, 1],
  ] as const)("persists %s dismissal from entry %s without dismissing other features", async (notice, index) => {
    const old = notice === NEW_FEATURE_NOTICES.openaiSameUserContinuation
      ? NEW_FEATURE_NOTICES.openai409OmitEncryptedHistory
      : NEW_FEATURE_NOTICES.protocolFeatureSwitches;
    localStorage.setItem('sub2api:new-feature-notices:v1:41', JSON.stringify([old]));
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const badges = () => wrapper.findAllComponents(NewFeatureBadge)
      .filter(b => b.props('noticeId') === notice)
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]'));
    expect(badges()).toHaveLength(2);
    expect((wrapper.get('[data-testid="openai-409-omit-encrypted-history-toggle"]').element as HTMLInputElement).checked).toBe(false);
    await badges()[index]!.trigger('click');
    expect(badges()).toHaveLength(0);
    expect(wrapper.get<HTMLInputElement>('[data-testid="openai-preserve-reasoning-id-toggle"]').element.checked).toBe(false);
    expect(updateSettings).not.toHaveBeenCalled();
    wrapper.unmount();
    const refreshed = mountView();
    await flushPromises();
    await openGatewayTab(refreshed);
    expect(refreshed.findAllComponents(NewFeatureBadge)
      .filter(b => b.props('noticeId') === old || b.props('noticeId') === notice)
      .flatMap(b => b.findAll('[data-testid="new-feature-badge"]'))).toHaveLength(0);
    const later = mount(NewFeatureBadge, { props: { noticeId: 'fixture-next-409-beta-notice', userId: 41 }, global: { plugins: [createPinia()] } });
    expect(later.find('[data-testid="new-feature-badge"]').exists()).toBe(true);
  });

  it("defaults same-user continuation off and saves only an explicit opt-in with 409 recovery", async () => {
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const toggle = wrapper.get<HTMLInputElement>('[data-testid="openai-same-user-continuation-toggle"]');
    expect(toggle.element.checked).toBe(false);
    expect(toggle.element.disabled).toBe(true);
    await wrapper.get('[data-testid="openai-409-omit-encrypted-history-toggle"]').setValue(true);
    expect(toggle.element.disabled).toBe(false);
    expect(toggle.element.checked).toBe(false);
    await toggle.setValue(true);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings.mock.calls.at(-1)?.[0]).toMatchObject({
      openai_same_user_continuation_enabled: true,
      openai_409_omit_encrypted_history_enabled: true,
    });
  });

  it("loads same-user continuation and allows disabling it independently", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      openai_409_omit_encrypted_history_enabled: true,
      openai_same_user_continuation_enabled: true,
    });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const toggle = wrapper.get<HTMLInputElement>('[data-testid="openai-same-user-continuation-toggle"]');
    expect(toggle.element.checked).toBe(true);
    await toggle.setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings.mock.calls.at(-1)?.[0]).toMatchObject({
      openai_same_user_continuation_enabled: false,
      openai_409_omit_encrypted_history_enabled: true,
    });
  });

  it("loads and saves the 409 encrypted history omission Beta", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      openai_409_omit_encrypted_history_enabled: true,
    });
    const wrapper = mountView();

    await flushPromises();
    await openGatewayTab(wrapper);

    const sourceURLToggle = wrapper.get(
      '[data-testid="openai-409-omit-encrypted-history-toggle"]',
    );
    expect((sourceURLToggle.element as HTMLInputElement).checked).toBe(true);

    await sourceURLToggle.setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    const payload = updateSettings.mock.calls.at(-1)?.[0] as Record<string, unknown>;
    expect(payload.openai_409_omit_encrypted_history_enabled).toBe(false);
  });

  it("loads and saves the 400 encrypted history omission Beta", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      openai_400_omit_encrypted_history_enabled: true,
      openai_409_omit_encrypted_history_enabled: false,
    });
    const wrapper = mountView();

    await flushPromises();
    await openGatewayTab(wrapper);

    const sourceURLToggle = wrapper.get(
      '[data-testid="openai-400-omit-encrypted-history-toggle"]',
    );
    expect((sourceURLToggle.element as HTMLInputElement).checked).toBe(true);

    await sourceURLToggle.setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    const payload = updateSettings.mock.calls.at(-1)?.[0] as Record<string, unknown>;
    expect(payload.openai_400_omit_encrypted_history_enabled).toBe(false);
    expect(payload.openai_409_omit_encrypted_history_enabled).toBe(false);
  });

  it.each([false, true])("loads and toggles OpenAI reasoning.id preservation (initial=%s)", async (enabled) => {
    if (enabled) {
      getSettings.mockResolvedValueOnce({
        ...baseSettingsResponse,
        openai_preserve_reasoning_id: true,
      });
    }
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);

    const toggle = wrapper.get<HTMLInputElement>('[data-testid="openai-preserve-reasoning-id-toggle"]');
    expect(toggle.element.checked).toBe(enabled);
    await toggle.setValue(!enabled);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings.mock.calls.at(-1)?.[0]).toMatchObject({
      openai_preserve_reasoning_id: !enabled,
    });
  });

  it("loads and saves global gateway retries", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, retry_mode: "full" });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const select = wrapper.get("#gateway-retry-mode");
    expect((select.element as HTMLSelectElement).value).toBe("full");
    await select.setValue("off");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings.mock.calls.at(-1)?.[0]).toMatchObject({ retry_mode: "off" });
  });

  it("loads and saves the OpenAI Responses first-token metric mode", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      openai_ttft_mode: "visible",
    });
    const wrapper = mountView();

    await flushPromises();
    await openGatewayTab(wrapper);

    const modeSelect = wrapper.get('[data-testid="openai-ttft-mode"]');
    expect((modeSelect.element as HTMLSelectElement).value).toBe("visible");

    await modeSelect.setValue("semantic");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    const payload = updateSettings.mock.calls.at(-1)?.[0] as Record<string, unknown>;
    expect(payload.openai_ttft_mode).toBe("semantic");
  });

  it("loads fail-safe-off Ollama Cloud usage refresh settings and saves an explicit opt-in", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openGatewayTab(wrapper);

    const card = wrapper.get('[data-testid="ollama-cloud-usage-global-settings"]');
    expect(card.isVisible()).toBe(true);
    expect(
      (card.get('[data-testid="ollama-cloud-usage-global-enabled"]').element as HTMLInputElement)
        .checked,
    ).toBe(false);
    expect(card.find('[data-testid="ollama-cloud-usage-global-interval"]').exists()).toBe(false);

    await card.get('[data-testid="ollama-cloud-usage-global-enabled"]').setValue(true);
    await card.get('[data-testid="ollama-cloud-usage-global-debounce"]').setValue(3);
    await card.get('[data-testid="ollama-cloud-usage-global-interval"]').setValue(90);
    await card.get('[data-testid="ollama-cloud-usage-global-save"]').trigger("click");
    await flushPromises();

    expect(updateOllamaCloudUsageSettings).toHaveBeenCalledWith({
      enabled: true,
      interval_minutes: 90,
      debounce_minutes: 3,
    });
  });

  it.each([false, true])("clears the OAuth rate without losing zero (weighted=%s)", async (weighted) => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      openai_low_upstream_rate_priority_enabled: !weighted,
      openai_advanced_scheduler_enabled: weighted,
      openai_oauth_scheduling_rate_multiplier: 0.7,
    });
    const wrapper = mountView();
    await flushPromises();
    const input = wrapper.get('[data-testid="openai-oauth-scheduling-rate-multiplier"]');
    expect(input.attributes("required")).toBeUndefined();
    await input.setValue("");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({
      openai_oauth_scheduling_rate_multiplier: null,
    }));
    await input.setValue("0");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({
      openai_oauth_scheduling_rate_multiplier: 0,
    }));
    updateSettings.mockClear();
    await input.setValue("-1");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).not.toHaveBeenCalled();
    expect(showError).toHaveBeenCalledWith("OAuth 调度参考倍率必须是非负数字，或留空以使用账号倍率。");
  });

  it("loads and preserves an explicitly cleared OAuth rate", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      openai_advanced_scheduler_enabled: true,
      openai_oauth_scheduling_rate_multiplier: null,
    });
    const wrapper = mountView();
    await flushPromises();
    const input = wrapper.get<HTMLInputElement>('[data-testid="openai-oauth-scheduling-rate-multiplier"]');
    expect(input.element.value).toBe("");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledWith(expect.objectContaining({
      openai_oauth_scheduling_rate_multiplier: null,
    }));
  });

  it("places and explains rate controls for both scheduling modes", async () => {
    const wrapper = mountView();

    await flushPromises();
    expect(
      wrapper.find('[data-testid="openai-oauth-scheduling-rate-multiplier"]').exists(),
    ).toBe(false);

    const lowRateToggle = wrapper.get('[data-testid="openai-low-rate-priority-toggle"]');
    await lowRateToggle.setValue(true);
    const priorityModeText = wrapper.text();
    expect(priorityModeText).toContain(
      "OAuth 账号按此参考倍率参与低倍率优先排序；留空时使用各自的账号倍率。",
    );
    expect(priorityModeText.indexOf("低倍率优先")).toBeLessThan(
      priorityModeText.indexOf("OAuth 调度参考倍率"),
    );
    expect(priorityModeText.indexOf("OAuth 调度参考倍率")).toBeLessThan(
      priorityModeText.indexOf("OpenAI 实验调度策略"),
    );

    const oauthRateInput = wrapper.get(
      '[data-testid="openai-oauth-scheduling-rate-multiplier"]',
    );
    await oauthRateInput.setValue("0.05");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        openai_low_upstream_rate_priority_enabled: true,
        openai_oauth_scheduling_rate_multiplier: 0.05,
      }),
    );

    await wrapper
      .get('[data-testid="openai-advanced-scheduler-toggle"]')
      .setValue(true);
    expect(
      wrapper.find('[data-testid="openai-low-rate-priority-toggle"]').exists(),
    ).toBe(false);
    expect(
      wrapper.find('[data-testid="openai-oauth-scheduling-rate-multiplier"]').exists(),
    ).toBe(true);
    const weightedModeText = wrapper.text();
    expect(weightedModeText).toContain(
      "计算“计费倍率”得分时，OAuth 账号使用此参考倍率；留空时使用各自的账号倍率。",
    );
    expect(weightedModeText).not.toContain(
      "OAuth 账号按此参考倍率参与低倍率优先排序；",
    );
    expect(weightedModeText.indexOf("订阅优先")).toBeLessThan(
      weightedModeText.indexOf("OAuth 调度参考倍率"),
    );
    expect(weightedModeText.indexOf("OAuth 调度参考倍率")).toBeLessThan(
      weightedModeText.indexOf("调度权值覆盖"),
    );
    expect(weightedModeText).toContain("计费倍率");
  });

  it("uses saved global fees for providers until settings are successfully saved", async () => {
    getSettings.mockResolvedValue({ ...baseSettingsResponse, payment_recharge_fee_rate: 2.5 });
    const wrapper = mountView();
    await flushPromises();
    await openPaymentTab(wrapper);
    expect(wrapper.findComponent(PaymentProviderDialog).props("globalFeeRate")).toBe(2.5);
    expect(wrapper.findComponent(PaymentProviderList).props("globalFeeRate")).toBe(2.5);
    await wrapper.get('[data-testid="payment-global-fee-rate"]').setValue("5");
    expect(wrapper.findComponent(PaymentProviderDialog).props("globalFeeRate")).toBe(2.5);
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledWith(expect.objectContaining({ payment_recharge_fee_rate: 5 }));
    expect(wrapper.findComponent(PaymentProviderDialog).props("globalFeeRate")).toBe(5);
    expect(wrapper.findComponent(PaymentProviderList).props("globalFeeRate")).toBe(5);
  });

  it("passes translated upload and remove labels to the payment help image uploader", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openPaymentTab(wrapper);

    const imageUploads = wrapper.findAll(".image-upload-stub");
    expect(imageUploads.length).toBeGreaterThan(0);

    const paymentHelpImageUpload = imageUploads.find(
      (node) => node.attributes("data-placeholder") === "admin.settings.payment.helpImagePlaceholder",
    );

    expect(paymentHelpImageUpload).toBeDefined();
    expect(paymentHelpImageUpload?.attributes("data-upload-label")).toBe("上传图片");
    expect(paymentHelpImageUpload?.attributes("data-remove-label")).toBe("移除");
  });

  it("normalizes null supported_types from API so provider card stays visible", async () => {
    // Backend returns null for supported_types when the list is empty
    // (Go nil slice → JSON null). Without normalization, ProviderCard's
    // isSelected() throws TypeError on null.includes(), causing the card
    // to vanish from the list.
    const providerWithNullTypes = {
      id: 42,
      provider_key: "easypay",
      name: "EasyPay",
      config: {},
      supported_types: null as unknown as string[],
      enabled: true,
      payment_mode: "",
      refund_enabled: false,
      allow_user_refund: false,
      limits: "",
      sort_order: 0,
    };
    getProviders.mockReset();
    getProviders.mockResolvedValue({ data: [providerWithNullTypes] });

    let receivedProviders: Array<Record<string, unknown>> = [];
    const PaymentProviderListCapture = defineComponent({
      props: {
        providers: {
          type: Array,
          default: () => [],
        },
      },
      setup(props) {
        return () => {
          receivedProviders = props.providers as Array<Record<string, unknown>>;
          return h("div", { class: "provider-list-capture" });
        };
      },
    });

    const wrapper = mount(SettingsView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          Select: SelectStub,
          Toggle: ToggleStub,
          Icon: true,
          ConfirmDialog: true,
          PaymentProviderList: PaymentProviderListCapture,
          PaymentProviderDialog: true,
          GroupBadge: true,
          GroupOptionItem: true,
          ProxySelector: true,
          ImageUpload: ImageUploadStub,
          BackupSettings: true,
        },
        plugins: [createPinia()],
      },
    });

    await flushPromises();
    await openPaymentTab(wrapper);

    // The provider should still be in the list
    expect(receivedProviders.length).toBe(1);
    // supported_types should be normalized to an empty array, not null
    expect(Array.isArray(receivedProviders[0].supported_types)).toBe(true);
    expect(receivedProviders[0].supported_types).toEqual([]);
  });
});

describe("admin SettingsView wechat connect controls", () => {
  beforeEach(() => {
    getSettings.mockReset();
    updateSettings.mockReset();
    getWebSearchEmulationConfig.mockReset();
    updateWebSearchEmulationConfig.mockReset();
    getAdminApiKey.mockReset();
    getOverloadCooldownSettings.mockReset();
    getRateLimit429CooldownSettings.mockReset();
    updateRateLimit429CooldownSettings.mockReset();
    getStreamTimeoutSettings.mockReset();
    getRectifierSettings.mockReset();
    getBetaPolicySettings.mockReset();
    getGroups.mockReset();
    listProxies.mockReset();
    getProviders.mockReset();
    updateProvider.mockReset();
    createProvider.mockReset();
    deleteProvider.mockReset();
    fetchPublicSettings.mockReset();
    adminSettingsFetch.mockReset();
    showError.mockReset();
    showSuccess.mockReset();

    getSettings.mockResolvedValue({
      ...baseSettingsResponse,
      payment_visible_method_wxpay_source: "official_wxpay",
    });
    updateSettings.mockImplementation(async (payload) => ({
      ...baseSettingsResponse,
      payment_visible_method_wxpay_source: "official_wxpay",
      ...payload,
    }));
    getWebSearchEmulationConfig.mockResolvedValue({
      enabled: false,
      providers: [],
    });
    updateWebSearchEmulationConfig.mockResolvedValue({
      enabled: false,
      providers: [],
    });
    getAdminApiKey.mockResolvedValue({
      exists: false,
      masked_key: "",
    });
    getOverloadCooldownSettings.mockResolvedValue({
      enabled: true,
      cooldown_minutes: 10,
    });
    getRateLimit429CooldownSettings.mockResolvedValue({
      enabled: true,
      cooldown_seconds: 5,
    });
    updateRateLimit429CooldownSettings.mockImplementation(async (payload) => payload);
    getStreamTimeoutSettings.mockResolvedValue({
      enabled: true,
      action: "temp_unsched",
      temp_unsched_minutes: 5,
      threshold_count: 3,
      threshold_window_minutes: 10,
    });
    getRectifierSettings.mockResolvedValue({
      enabled: true,
      thinking_signature_enabled: true,
      thinking_budget_enabled: true,
      apikey_signature_enabled: false,
      apikey_signature_patterns: [],
    });
    getBetaPolicySettings.mockResolvedValue({
      rules: [],
    });
    getGroups.mockResolvedValue([]);
    listProxies.mockResolvedValue({
      items: [],
    });
    getProviders.mockResolvedValue({
      data: [],
    });
    fetchPublicSettings.mockResolvedValue(undefined);
    adminSettingsFetch.mockResolvedValue(undefined);
  });

  it("loads and echoes WeChat Connect fields from the backend payload", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openSecurityTab(wrapper);

    expect(
      (
        wrapper.get('[data-testid="wechat-connect-mp-app-id"]')
          .element as HTMLInputElement
      ).value,
    ).toBe("wx-app-id-123");
    expect(
      (
        wrapper.get('[data-testid="wechat-connect-open-enabled"]')
          .element as HTMLInputElement
      ).checked,
    ).toBe(false);
    expect(
      (
        wrapper.get('[data-testid="wechat-connect-mp-enabled"]')
          .element as HTMLInputElement
      ).checked,
    ).toBe(true);
    expect(wrapper.find('[data-testid="wechat-connect-scopes"]').exists()).toBe(
      false,
    );
    expect(
      wrapper
        .get('[data-testid="wechat-connect-mp-app-secret"]')
        .attributes("placeholder"),
    ).toContain("密钥已配置");
    expect(
      (
        wrapper.get('[data-testid="wechat-connect-frontend-redirect-url"]')
          .element as HTMLInputElement
      ).value,
    ).toBe("/auth/wechat/callback");
  });

  it("links GitHub OAuth Apps guide to GitHub developer settings", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      github_oauth_enabled: true,
    });

    const wrapper = mountView();

    await flushPromises();
    await openSecurityTab(wrapper);

    const link = wrapper.get('[data-testid="github-oauth-apps-guide-link"]');
    expect(link.text()).toContain("OAuth Apps");
    expect(link.attributes("href")).toBe("https://github.com/settings/developers");
    expect(link.attributes("target")).toBe("_blank");
    expect(link.attributes("rel")).toContain("noopener");
  });

  it("saves WeChat Connect fields using the backend contract and clears the secret after save", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openSecurityTab(wrapper);

    await wrapper
      .get('[data-testid="wechat-connect-mp-app-id"]')
      .setValue("wx-app-id-updated");
    await wrapper
      .get('[data-testid="wechat-connect-mp-app-secret"]')
      .setValue("new-secret");
    await wrapper
      .get('[data-testid="wechat-connect-open-enabled"]')
      .setValue(true);
    await wrapper
      .get('[data-testid="wechat-connect-mp-enabled"]')
      .setValue(true);
    await wrapper
      .get('[data-testid="wechat-connect-redirect-url"]')
      .setValue("https://admin.example.com/api/v1/auth/oauth/wechat/callback");
    await wrapper
      .get('[data-testid="wechat-connect-frontend-redirect-url"]')
      .setValue("/auth/wechat/callback");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        wechat_connect_enabled: true,
        wechat_connect_app_id: "wx-app-id-updated",
        wechat_connect_open_enabled: true,
        wechat_connect_mp_enabled: true,
        wechat_connect_mp_app_id: "wx-app-id-updated",
        wechat_connect_mp_app_secret: "new-secret",
        wechat_connect_redirect_url:
          "https://admin.example.com/api/v1/auth/oauth/wechat/callback",
        wechat_connect_frontend_redirect_url: "/auth/wechat/callback",
      }),
    );
    expect(
      (
        wrapper.get('[data-testid="wechat-connect-mp-app-secret"]')
          .element as HTMLInputElement
      ).value,
    ).toBe("");
    expect(
      wrapper
        .get('[data-testid="wechat-connect-mp-app-secret"]')
        .attributes("placeholder"),
    ).toContain("密钥已配置");
  });

  it("collapses auth source defaults until the source is enabled", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openUsersTab(wrapper);

    expect(
      (
        wrapper.get('[data-testid="auth-source-email-enabled"]')
          .element as HTMLInputElement
      ).checked,
    ).toBe(false);
    expect(
      wrapper.find('[data-testid="auth-source-email-panel"]').exists(),
    ).toBe(false);
    expect(wrapper.text()).not.toContain("注册即授权");

    await wrapper
      .get('[data-testid="auth-source-email-enabled"]')
      .setValue(true);

    expect(
      wrapper.find('[data-testid="auth-source-email-panel"]').exists(),
    ).toBe(true);
    expect(wrapper.text()).toContain("首次绑定时授权");
  });

  it("preserves optional OIDC compatibility flags instead of forcing them on save", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      oidc_connect_enabled: true,
      oidc_connect_use_pkce: false,
      oidc_connect_validate_id_token: false,
    });

    const wrapper = mountView();

    await flushPromises();
    await openSecurityTab(wrapper);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        oidc_connect_use_pkce: false,
        oidc_connect_validate_id_token: false,
      }),
    );
  });
});

describe("admin SettingsView platform quota matrix", () => {
  beforeEach(() => {
    getSettings.mockReset();
    updateSettings.mockReset();
    getWebSearchEmulationConfig.mockReset();
    updateWebSearchEmulationConfig.mockReset();
    getAdminApiKey.mockReset();
    getOverloadCooldownSettings.mockReset();
    getRateLimit429CooldownSettings.mockReset();
    updateRateLimit429CooldownSettings.mockReset();
    getStreamTimeoutSettings.mockReset();
    getRectifierSettings.mockReset();
    getBetaPolicySettings.mockReset();
    getGroups.mockReset();
    listProxies.mockReset();
    getProviders.mockReset();
    updateProvider.mockReset();
    createProvider.mockReset();
    deleteProvider.mockReset();
    fetchPublicSettings.mockReset();
    adminSettingsFetch.mockReset();
    showError.mockReset();
    showSuccess.mockReset();
    localeRef.value = "zh-CN";

    getSettings.mockResolvedValue({ ...baseSettingsResponse });
    updateSettings.mockImplementation(async (payload) => ({
      ...baseSettingsResponse,
      ...payload,
    }));
    getWebSearchEmulationConfig.mockResolvedValue({ enabled: false, providers: [] });
    updateWebSearchEmulationConfig.mockResolvedValue({ enabled: false, providers: [] });
    getAdminApiKey.mockResolvedValue({ exists: false, masked_key: "" });
    getOverloadCooldownSettings.mockResolvedValue({});
    getRateLimit429CooldownSettings.mockResolvedValue({});
    updateRateLimit429CooldownSettings.mockResolvedValue({});
    getStreamTimeoutSettings.mockResolvedValue({});
    getRectifierSettings.mockResolvedValue({});
    getBetaPolicySettings.mockResolvedValue({});
    getGroups.mockResolvedValue([]);
    listProxies.mockResolvedValue({ items: [] });
    getProviders.mockResolvedValue({ data: [] });
  });

  it("从 baseSettings 加载默认平台配额数据并在 Users tab 渲染 6 平台行", async () => {
    const wrapper = mountView();
    await flushPromises();
    await openUsersTab(wrapper);

    expect(getSettings).toHaveBeenCalled();

    const html = wrapper.html();
    // 表格行的平台字段：font-mono 渲染纯英文 platform key
    expect(html).toContain("anthropic");
    expect(html).toContain("openai");
    expect(html).toContain("gemini");
    expect(html).toContain("antigravity");
    expect(html).toContain("typesafe");
  });

  it("保存时 updateSettings payload 应包含嵌套 default_platform_quotas 对象（含全平台）", async () => {
    const wrapper = mountView();
    await flushPromises();
    await openUsersTab(wrapper);

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalled();
    const lastCallArgs = updateSettings.mock.calls.at(-1);
    expect(lastCallArgs).toBeDefined();
    const payload = lastCallArgs![0] as Record<string, unknown>;

    // 应携带嵌套对象，而非扁平字段
    expect(payload).toHaveProperty("default_platform_quotas");
    const quotas = payload["default_platform_quotas"] as Record<string, unknown>;
    const platforms = ["anthropic", "openai", "gemini", "antigravity", "grok", "typesafe"];
    for (const p of platforms) {
      expect(quotas).toHaveProperty(p);
      const pq = quotas[p] as Record<string, unknown>;
      expect(pq).toHaveProperty("daily");
      expect(pq).toHaveProperty("weekly");
      expect(pq).toHaveProperty("monthly");
    }

    // 不应存在旧扁平字段
    expect(payload).not.toHaveProperty("default_platform_quota_anthropic_daily");
    expect(payload).not.toHaveProperty("default_platform_quota_openai_weekly");
  });

  it("预置 ollama_cloud/kimi 等新平台默认配额后不做修改直接保存，payload 仍包含（整体替换不丢行）", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      default_platform_quotas: {
        anthropic:   { daily: 5, weekly: null, monthly: null },
        ollama_cloud: { daily: 3, weekly: 30, monthly: 300 },
        kimi:         { daily: 1, weekly: null, monthly: null },
        zhipu:        { daily: null, weekly: 2, monthly: null },
        deepseek:     { daily: null, weekly: null, monthly: 4 },
        minimax:      { daily: 0.5, weekly: null, monthly: null },
        opencode_go:  { daily: 0.6, weekly: 6, monthly: 60 },
      },
    });

    const wrapper = mountView();
    await flushPromises();
    await openUsersTab(wrapper);

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    const payload = updateSettings.mock.calls.at(-1)![0] as Record<string, unknown>;
    const quotas = payload["default_platform_quotas"] as Record<string, Record<string, unknown>>;

    // 整体替换语义下，这些平台配额行必须原样出现在提交 payload 中
    expect(quotas["ollama_cloud"]).toEqual({ daily: 3, weekly: 30, monthly: 300 });
    expect(quotas["kimi"]).toEqual({ daily: 1, weekly: null, monthly: null });
    expect(quotas["zhipu"]).toEqual({ daily: null, weekly: 2, monthly: null });
    expect(quotas["deepseek"]).toEqual({ daily: null, weekly: null, monthly: 4 });
    expect(quotas["minimax"]).toEqual({ daily: 0.5, weekly: null, monthly: null });
    expect(quotas["opencode_go"]).toEqual({ daily: 0.6, weekly: 6, monthly: 60 });
    // 已知平台不受影响
    expect(quotas["anthropic"]).toEqual({ daily: 5, weekly: null, monthly: null });
  });

  it("加载后 form.default_platform_quotas 含全 6 平台，从嵌套 JSON 正确读取数值", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      default_platform_quotas: {
        anthropic: { daily: 5, weekly: null, monthly: null },
        openai:    { daily: null, weekly: 12.5, monthly: null },
        // gemini / antigravity 缺失 → 应被归一化为全 null
      },
    });

    const wrapper = mountView();
    await flushPromises();
    await openUsersTab(wrapper);

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    const payload = updateSettings.mock.calls.at(-1)![0] as Record<string, unknown>;
    const quotas = payload["default_platform_quotas"] as Record<string, Record<string, unknown>>;

    expect(quotas["anthropic"]?.["daily"]).toBe(5);
    expect(quotas["openai"]?.["weekly"]).toBe(12.5);
    // 缺失平台应补全为 null
    expect(quotas["gemini"]).toEqual({ daily: null, weekly: null, monthly: null });
    expect(quotas["antigravity"]).toEqual({ daily: null, weekly: null, monthly: null });
    expect(quotas["typesafe"]).toEqual({ daily: null, weekly: null, monthly: null });
  });

  it("空输入（v-model.number 产出 \"\"）在提交时清洗为 null 而非空字符串", async () => {
    // 模拟后端返回带有 anthropic daily 值的配额
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      default_platform_quotas: {
        anthropic: { daily: 10, weekly: null, monthly: null },
        openai:    { daily: null, weekly: null, monthly: null },
        gemini:    { daily: null, weekly: null, monthly: null },
        antigravity: { daily: null, weekly: null, monthly: null },
      },
    });

    const wrapper = mountView();
    await flushPromises();
    await openUsersTab(wrapper);

    // 找到 anthropic daily 输入框并清空（模拟用户删除值）
    const inputs = wrapper.findAll('input[type="number"]');
    const anthropicDailyInput = inputs.find((i) => {
      const parent = i.element.closest("tr");
      return parent?.textContent?.includes("anthropic");
    });

    if (anthropicDailyInput) {
      // 设置为空字符串，模拟 v-model.number 在清空时产出 ""
      await anthropicDailyInput.setValue("");
    }

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    const payload = updateSettings.mock.calls.at(-1)![0] as Record<string, unknown>;
    const quotas = payload["default_platform_quotas"] as Record<string, Record<string, unknown>>;
    // 不管输入是什么，提交值应为 null（而非 "" 或 NaN）
    expect(quotas["anthropic"]?.["daily"]).toBe(null);
  });
});

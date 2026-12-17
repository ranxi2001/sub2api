import { buildCodexModelCatalogUrl } from '@/api/codex'
import type { GroupPlatform } from '@/types'
import { OPENAI_CODEX_MODEL } from '@/utils/codexCatalogConfig'
import { encodeUtf8Base64, escapeTomlBasicString } from '@/utils/codexQuickConfig'

export const OPENAI_CC_SWITCH_CODEX_MODEL = OPENAI_CODEX_MODEL
export const GROK_CC_SWITCH_MODEL = 'grok-4.5'

export type CcSwitchClientType = 'claude' | 'gemini' | 'codex-http' | 'codex-websocket'

export interface CcSwitchImportConfig {
  app: string
  endpoint: string
  model?: string
}

export interface CcSwitchImportDeeplinkInput {
  baseUrl: string
  platform?: GroupPlatform | null
  clientType: CcSwitchClientType
  providerName: string
  apiKey: string
  usageScript: string
}

/**
 * Balance query CC Switch runs against the imported provider. CC Switch fills
 * `{{baseUrl}}` with the provider's stored base URL. Strip any trailing
 * `/v1` before building the usage endpoint.
 */
export const CC_SWITCH_USAGE_SCRIPT = `({
    request: {
      url: "{{baseUrl}}".replace(/\\/+$/, "").replace(/\\/v1$/, "") + "/v1/usage",
      method: "GET",
      headers: { "Authorization": "Bearer {{apiKey}}" }
    },
    extractor: function(response) {
      const remaining = response?.remaining ?? response?.quota?.remaining ?? response?.balance;
      const unit = response?.unit ?? response?.quota?.unit ?? "USD";
      return {
        isValid: response?.is_active ?? response?.isValid ?? true,
        remaining,
        unit
      };
    }
  })`

function withV1Endpoint(baseUrl: string): string {
  const normalizedBaseUrl = baseUrl.replace(/\/+$/, '')
  return normalizedBaseUrl.endsWith('/v1') ? normalizedBaseUrl : `${normalizedBaseUrl}/v1`
}

function withoutTrailingSlashes(baseUrl: string): string {
  return baseUrl.replace(/\/+$/, '')
}

export function resolveCcSwitchImportConfig(
  platform: GroupPlatform | undefined | null,
  clientType: CcSwitchClientType,
  baseUrl: string
): CcSwitchImportConfig {
  switch (platform || 'anthropic') {
    case 'antigravity':
      return {
        app: clientType === 'gemini' ? 'gemini' : 'claude',
        endpoint: `${baseUrl.replace(/\/+$/, '')}/antigravity`
      }
    case 'openai':
      return {
        app: 'codex',
        // CC Switch's Codex provider appends the OpenAI-compatible path itself.
        // Passing /v1 here can make the client request /v1/v1/....
        endpoint: withoutTrailingSlashes(baseUrl.trim()),
        model: OPENAI_CC_SWITCH_CODEX_MODEL
      }
    case 'composite':
      // Composite keys serve /v1/messages, /v1/responses and /v1beta, so the
      // client chosen in the import dialog decides the CC Switch app.
      if (clientType === 'gemini') {
        return {
          app: 'gemini',
          endpoint: baseUrl
        }
      }
      if (clientType === 'codex-http' || clientType === 'codex-websocket') {
        return {
          app: 'codex',
          endpoint: withoutTrailingSlashes(baseUrl),
          model: OPENAI_CC_SWITCH_CODEX_MODEL
        }
      }
      return {
        app: 'claude',
        endpoint: baseUrl
      }
    case 'gemini':
      return {
        app: 'gemini',
        endpoint: baseUrl
      }
    case 'grok':
      return {
        app: 'grokbuild',
        endpoint: withV1Endpoint(baseUrl),
        model: GROK_CC_SWITCH_MODEL
      }
    default:
      return {
        app: 'claude',
        endpoint: baseUrl
      }
  }
}

export function buildCcSwitchImportDeeplink(input: CcSwitchImportDeeplinkInput): string {
  const config = resolveCcSwitchImportConfig(input.platform, input.clientType, input.baseUrl)
  const entries: [string, string][] = [
    ['resource', 'provider'],
    ['app', config.app],
    ['name', input.providerName],
    ['homepage', input.baseUrl],
    ['endpoint', config.endpoint],
    ['apiKey', input.apiKey],
    ['configFormat', 'json'],
    ['usageEnabled', 'true'],
    ['usageScript', btoa(input.usageScript)],
    ['usageAutoInterval', '30']
  ]

  if (config.model) {
    entries.splice(2, 0, ['model', config.model])
  }

  if (config.app === 'codex') {
    const transport = input.clientType === 'codex-http' || input.clientType === 'codex-websocket'
      ? `supports_websockets = ${input.clientType === 'codex-websocket'}\n`
      : ''
    // Embed TOML rather than a query parameter: service_tier is a root setting.
    // CC Switch v4.0.25 still drops this field from imported TOML; its
    // deeplink/codex_link.rs whitelist uses ROW_TOP_FIELDS + CODEX_EXCLUSIVE_TOP.
    // Authenticate with the provider's own bearer token. requires_openai_auth makes
    // Codex take credentials from its OpenAI login store: a ChatGPT login sends a
    // ChatGPT token, and a missing stored key skips the model_catalog_url fetch,
    // leaving the model picker empty. CC Switch refills this value with apiKey.
    const model = escapeTomlBasicString(config.model ?? OPENAI_CC_SWITCH_CODEX_MODEL)
    const toml = `model_provider = "sub2api"
model = "${model}"
review_model = "${model}"
model_reasoning_effort = "high"
service_tier = "fast"
web_search = "live"

[model_providers.sub2api]
name = "${escapeTomlBasicString(input.providerName)}"
base_url = "${escapeTomlBasicString(config.endpoint)}"
model_catalog_url = "${escapeTomlBasicString(buildCodexModelCatalogUrl(config.endpoint))}"
wire_api = "responses"
${transport}requires_openai_auth = false
experimental_bearer_token = "${escapeTomlBasicString(input.apiKey)}"
http_headers = { "x-openai-actor-authorization" = "local-image-extension" }
`
    entries.push(['config', encodeUtf8Base64(JSON.stringify({
      auth: { OPENAI_API_KEY: input.apiKey },
      config: toml
    }))])
  }

  return `ccswitch://v1/import?${new URLSearchParams(entries).toString()}`
}

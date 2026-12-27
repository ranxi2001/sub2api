import type { LiandongSettings, LiandongCredentialStatus, LiandongCredentials } from '@/api/admin/settings'

export type LiandongForm = LiandongSettings & LiandongCredentialStatus & Required<LiandongCredentials>

export function createLiandongForm(data: Partial<LiandongSettings & LiandongCredentialStatus> = {}): LiandongForm {
  return {
    liandong_enabled: data.liandong_enabled ?? false,
    liandong_display_name: data.liandong_display_name ?? '',
    liandong_shop_url: data.liandong_shop_url ?? '',
    liandong_proxy_id: data.liandong_proxy_id ?? 0,
    liandong_proxy_url: data.liandong_proxy_url ?? '',
    liandong_goods_map: data.liandong_goods_map?.map(row => ({ ...row })) ?? [],
    liandong_sync_pricing: data.liandong_sync_pricing ?? false,
    liandong_merchant_token_configured: !!data.liandong_merchant_token_configured,
    liandong_merchant_cookie_configured: !!data.liandong_merchant_cookie_configured,
    liandong_merchant_token: '',
    liandong_merchant_cookie: '',
    liandong_clear_merchant_token: false,
    liandong_clear_merchant_cookie: false,
  }
}

export function liandongPayload(form: LiandongForm): LiandongSettings & LiandongCredentials {
  return {
    liandong_enabled: form.liandong_enabled,
    liandong_display_name: form.liandong_display_name,
    liandong_shop_url: form.liandong_shop_url,
    liandong_proxy_id: form.liandong_proxy_id,
    liandong_proxy_url: form.liandong_proxy_url,
    liandong_goods_map: form.liandong_goods_map,
    liandong_sync_pricing: form.liandong_sync_pricing,
    liandong_merchant_token: form.liandong_merchant_token.trim() || undefined,
    liandong_merchant_cookie: form.liandong_merchant_cookie.trim() || undefined,
    liandong_clear_merchant_token: form.liandong_clear_merchant_token,
    liandong_clear_merchant_cookie: form.liandong_clear_merchant_cookie,
  }
}

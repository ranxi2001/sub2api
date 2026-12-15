export function blank() {
  return {
    client_id: '', name: '', icon: '', description: '', launch_url: '', default_model: '',
    group_id: 0, quota: 0, display_mode: 'window', consent_mode: 'confirm', status: 'disabled',
    allowed_scopes: ['profile'], required_scopes: ['profile'], auto_create_key: false,
    allowed_models: [] as string[], redirect_uris: [] as string[], allowed_parent_origins: [] as string[]
  }
}
export type OAuthApp = ReturnType<typeof blank>

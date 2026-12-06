import { expect, it, vi } from 'vitest'
import { saveOAuthProxyPool } from '../admin/autoConfig'
const client = vi.hoisted(() => ({ put: vi.fn() }))
vi.mock('../client', () => ({ apiClient: client }))
it('updates membership with revision CAS without sending unrelated configuration', async () => {
 client.put.mockResolvedValue({ data: { static_proxy_ids: [1, 2], revision: 'next' } })
 await saveOAuthProxyPool([1, 2], 'previous')
 expect(client.put).toHaveBeenCalledWith('/admin/account-ops/auto-config', { static_proxy_ids: [1, 2], revision: 'previous' })
})

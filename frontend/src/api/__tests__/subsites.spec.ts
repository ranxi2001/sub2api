import { describe, expect, it, vi } from 'vitest'
import { subsitesAPI } from '../subsites'

const client = vi.hoisted(() => ({ put: vi.fn().mockResolvedValue({ data: {} }) }))
vi.mock('../client', () => ({ apiClient: client }))

describe('owner group price', () => {
  const group = { group_id: 5, group_name: 'Group', display_name: 'Local', sell_multiplier: 0.14 }

  it('does not send the previous markup together with a fixed price', async () => {
    await subsitesAPI.saveGroup(7, { ...group, floor: 0, effective_sell_multiplier: 0.12, markup_override: 0.5 })
    expect(client.put).toHaveBeenLastCalledWith('/my-sites/7/groups', { group_id: 5, sell_multiplier: 0.14 })
  })

  it('preserves the alias and listing status on legacy servers', async () => {
    const legacy = { ...group, enabled: false, purchase_multiplier: 0.08 }
    await subsitesAPI.saveGroup(7, legacy)
    expect(client.put).toHaveBeenLastCalledWith('/my-sites/7/groups', legacy)
  })
})

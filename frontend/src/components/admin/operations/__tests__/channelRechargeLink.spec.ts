import { expect, it } from 'vitest'
import { channelRechargeLink, validRechargeURL } from '../channelRechargeLink'
const channel = { id: 7, name: 'Seven', code: 'seven', revision: 1, members: 0, remark: '' }
it('uses an explicit recharge URL before the provider platform', () => {
  expect(channelRechargeLink({ ...channel, recharge_url: 'https://supplier.example/topup', platform_url: 'https://supplier.example' })).toBe('https://supplier.example/topup')
  expect(channelRechargeLink({ ...channel, platform_url: 'https://supplier.example' })).toBe('https://supplier.example')
  expect(channelRechargeLink(channel)).toBe('')
})
it.each(['javascript:alert(1)', '//supplier.example', 'https://user:password@supplier.example', 'https://supplier.example?token=secret'])('rejects an unsafe URL %s', value => {
  expect(validRechargeURL(value)).toBe(false)
})

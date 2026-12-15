import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'
import AppIcon from '../AppIcon.vue'
import AppIconPicker from '../AppIconPicker.vue'
import { convertIcon, isIconURL, uploadPrefix } from '../appIcons'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/components/common/BaseDialog.vue', () => ({
  default: { template: '<section><slot /><slot name="footer" /></section>' }
}))
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

async function picker() {
  const page = mount(AppIconPicker, { props: { modelValue: 'builtin:book:#0f766e' } })
  await page.get('button').trigger('click')
  return page
}

it('filters built-ins and applies color and symbol together only after confirmation', async () => {
  const page = await picker()
  expect(page.findAll('section [title]')).toHaveLength(40)
  await page.get('input').setValue('brain')
  expect(page.findAll('section [title]')).toHaveLength(1)
  await page.get('[title=brain]').trigger('click')
  await page.get('[aria-label="#2563eb"]').trigger('click')
  expect(page.emitted('update:modelValue')).toBeUndefined()
  await page.get('.btn-primary').trigger('click')
  expect(page.emitted('update:modelValue')).toEqual([['builtin:brain:#2563eb']])
  page.unmount()
})

it('rejects unsafe links, previews without a referrer and discards cancelled edits', async () => {
  const page = await picker()
  await page.get('[data-source=url]').trigger('click')
  for (const url of ['http://example.com', 'https://u:p@example.com', 'https://example.com/#x', 'data:text/html,test', 'https://example.com/' + 'a'.repeat(2048)]) {
    expect(isIconURL(url)).toBe(false)
    await page.get('input').setValue(url)
    expect(page.find('img').exists()).toBe(false)
    expect(page.get('.btn-primary').attributes('disabled')).toBeDefined()
  }
  await page.get('input').setValue('https://example.com/logo.png?v=1')
  expect(page.get('img').attributes('referrerpolicy')).toBe('no-referrer')
  await page.get('img').trigger('error')
  expect(page.get('[role=status]').text()).toBe('apps.iconLoadFailed')
  await page.get('.btn-secondary').trigger('click')
  expect(page.emitted('update:modelValue')).toBeUndefined()
  page.unmount()
})

it('resets the fallback when the image changes', async () => {
  const page = mount(AppIcon, { props: { value: 'https://example.com/old' } })
  await page.get('img').trigger('error')
  expect(page.find('img').exists()).toBe(false)
  await page.setProps({ value: 'https://example.com/new' })
  expect(page.get('img').attributes('src')).toBe('https://example.com/new')
})

it('resizes a dropped image, encodes WebP and applies only the encoded result', async () => {
  const page = await picker()
  await page.get('[data-source=upload]').trigger('click')
  const image = { width: 1024, height: 512, close: vi.fn() }
  vi.stubGlobal('createImageBitmap', vi.fn().mockResolvedValue(image))
  const drawImage = vi.fn()
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({ drawImage } as unknown as CanvasRenderingContext2D)
  const data = uploadPrefix + 'YQ=='
  vi.spyOn(HTMLCanvasElement.prototype, 'toDataURL').mockReturnValue(data)
  const file = new File(['test'], 'test.png', { type: 'image/png' })
  await page.get('[aria-busy]').trigger('drop', { dataTransfer: { files: [file] } })
  await flushPromises()
  expect(drawImage).toHaveBeenCalledWith(image, 0, 0, 256, 128)
  expect(image.close).toHaveBeenCalled()
  await page.get('.btn-primary').trigger('click')
  expect(page.emitted('update:modelValue')).toEqual([[data]])
  page.unmount()
})

it('rejects oversized or unsupported uploads before decoding', async () => {
  await expect(convertIcon(new File(['x'], 'test.svg', { type: 'image/svg+xml' }))).rejects.toThrow('invalid file')
  await expect(convertIcon(new File([new Uint8Array(2097153)], 'test.png', { type: 'image/png' }))).rejects.toThrow('invalid file')
})

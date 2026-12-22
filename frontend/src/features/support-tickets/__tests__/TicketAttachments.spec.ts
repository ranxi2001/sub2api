import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import TicketAttachmentPicker from '../TicketAttachmentPicker.vue'
import TicketAttachmentGallery from '../TicketAttachmentGallery.vue'
import TicketReplyBox from '../TicketReplyBox.vue'
import type { SupportTicketAttachment } from '@/api/supportTickets'

const mocks = vi.hoisted(() => ({
  upload: vi.fn(),
  remove: vi.fn(),
  fetchBlob: vi.fn(),
  success: vi.fn(),
  error: vi.fn(),
}))
vi.mock('vue-i18n', async () => ({
  ...(await vi.importActual<typeof import('vue-i18n')>('vue-i18n')),
  useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => (params ? `${key}:${JSON.stringify(params)}` : key) }),
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: mocks.success, showError: mocks.error }) }))
vi.mock('@/api/supportTickets', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/supportTickets')>()),
  uploadTicketAttachment: mocks.upload,
  deleteTicketAttachment: mocks.remove,
  fetchTicketAttachmentBlob: mocks.fetchBlob,
}))

const pngFile = (name = 'shot.png', size = 4) => new File([new Uint8Array(size)], name, { type: 'image/png' })
const uploaded = (id: number): SupportTicketAttachment => ({
  id, file_name: 'shot.png', content_type: 'image/png', size_bytes: 4,
  url: `/api/v1/support-tickets/attachments/${id}`, created_at: '2026-10-07T06:00:00Z',
})

beforeEach(() => {
  vi.clearAllMocks()
  mocks.remove.mockResolvedValue(undefined)
  let counter = 0
  URL.createObjectURL = vi.fn(() => `blob:mock-${++counter}`)
  URL.revokeObjectURL = vi.fn()
})

describe('ticket attachment picker', () => {
  it('uploads a picked file and reports the bound id once ready', async () => {
    mocks.upload.mockResolvedValue(uploaded(101))
    const wrapper = mount(TicketAttachmentPicker)
    await (wrapper.vm as unknown as { addFiles: (files: File[]) => void }).addFiles([pngFile()])
    await flushPromises()
    expect(mocks.upload).toHaveBeenCalledWith(expect.any(File), false)
    const item = wrapper.get('[data-testid="ticket-attachment-item"]')
    expect(item.attributes('data-status')).toBe('ready')
    expect(wrapper.emitted('change')?.at(-1)).toEqual([{ ids: [101], pending: false, failed: false }])
  })

  it('accepts files from a paste event and prevents the default text paste', async () => {
    mocks.upload.mockResolvedValue(uploaded(7))
    const wrapper = mount(TicketAttachmentPicker)
    const preventDefault = vi.fn()
    ;(wrapper.vm as unknown as { handlePaste: (event: unknown) => void }).handlePaste({
      clipboardData: { files: [pngFile('pasted.png')] },
      preventDefault,
    })
    expect(preventDefault).toHaveBeenCalled()
    await flushPromises()
    expect(mocks.upload).toHaveBeenCalledTimes(1)
    expect(wrapper.findAll('[data-testid="ticket-attachment-item"]')).toHaveLength(1)
  })

  it('rejects non-images and oversize files before uploading', async () => {
    const wrapper = mount(TicketAttachmentPicker, { props: { maxBytes: 10, maxPerMessage: 2 } })
    const vm = wrapper.vm as unknown as { addFiles: (files: File[]) => void }
    vm.addFiles([new File(['hello'], 'notes.txt', { type: 'text/plain' })])
    await flushPromises()
    expect(wrapper.get('[data-testid="ticket-attachment-error"]').text()).toBe('supportTickets.attachments.typeOnly')
    vm.addFiles([pngFile('big.png', 64)])
    await flushPromises()
    expect(wrapper.get('[data-testid="ticket-attachment-error"]').text()).toContain('supportTickets.attachments.tooLarge')
    expect(mocks.upload).not.toHaveBeenCalled()
    expect(wrapper.findAll('[data-testid="ticket-attachment-item"]')).toHaveLength(0)
  })

  it('caps the strip at the per-message limit', async () => {
    mocks.upload.mockResolvedValue(uploaded(1))
    const wrapper = mount(TicketAttachmentPicker, { props: { maxPerMessage: 1 } })
    const vm = wrapper.vm as unknown as { addFiles: (files: File[]) => void }
    vm.addFiles([pngFile('a.png'), pngFile('b.png')])
    await flushPromises()
    expect(wrapper.findAll('[data-testid="ticket-attachment-item"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="ticket-attachment-error"]').text()).toContain('supportTickets.attachments.tooMany')
  })

  it('deletes the server upload when a ready image is removed', async () => {
    mocks.upload.mockResolvedValue(uploaded(55))
    const wrapper = mount(TicketAttachmentPicker)
    await (wrapper.vm as unknown as { addFiles: (files: File[]) => void }).addFiles([pngFile()])
    await flushPromises()
    await wrapper.get('[data-testid="ticket-attachment-remove"]').trigger('click')
    await flushPromises()
    expect(mocks.remove).toHaveBeenCalledWith(55, false)
    expect(wrapper.findAll('[data-testid="ticket-attachment-item"]')).toHaveLength(0)
    expect(wrapper.emitted('change')?.at(-1)).toEqual([{ ids: [], pending: false, failed: false }])
  })

  it('blocks sending while an upload is in flight or failed', async () => {
    let resolveUpload: (value: SupportTicketAttachment) => void = () => {}
    mocks.upload.mockImplementation(() => new Promise<SupportTicketAttachment>((resolve) => { resolveUpload = resolve }))
    const wrapper = mount(TicketReplyBox, {
      props: { modelValue: 'hello', placeholder: 'p', 'onUpdate:modelValue': () => {} },
    })
    const picker = wrapper.findComponent(TicketAttachmentPicker)
    await (picker.vm as unknown as { addFiles: (files: File[]) => void }).addFiles([pngFile()])
    await flushPromises()
    expect(wrapper.get('[data-testid="ticket-reply-send"]').attributes('disabled')).toBeDefined()
    resolveUpload(uploaded(9))
    await flushPromises()
    expect(wrapper.get('[data-testid="ticket-reply-send"]').attributes('disabled')).toBeUndefined()
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('submit')).toEqual([['hello', [9]]])
  })
})

describe('ticket attachment gallery', () => {
  const BaseDialogStub = {
    props: ['show', 'title'],
    template: '<div v-if="show" data-testid="lightbox"><slot /></div>',
  }

  it('loads thumbnails through the authenticated API and opens the full image', async () => {
    mocks.fetchBlob.mockResolvedValue(new Blob(['png'], { type: 'image/png' }))
    const wrapper = mount(TicketAttachmentGallery, {
      props: { attachments: [uploaded(3)] },
      global: { stubs: { BaseDialog: BaseDialogStub } },
    })
    await flushPromises()
    expect(mocks.fetchBlob).toHaveBeenCalledWith(3, false)
    const thumb = wrapper.get('[data-testid="ticket-attachment-thumb"] img')
    expect(thumb.attributes('src')).toContain('blob:mock')
    await wrapper.get('[data-testid="ticket-attachment-thumb"]').trigger('click')
    expect(wrapper.get('[data-testid="ticket-attachment-full"]').attributes('src')).toContain('blob:mock')
  })
})

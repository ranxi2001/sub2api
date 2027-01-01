import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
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
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 42 } }) }))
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

const pdf = { ...uploaded(8), content_type: 'application/pdf', file_name: 'report.pdf', size_bytes: 2048 }

beforeEach(() => {
  vi.clearAllMocks()
  mocks.remove.mockResolvedValue(undefined)
  let counter = 0
  URL.createObjectURL = vi.fn(() => `blob:mock-${++counter}`)
  URL.revokeObjectURL = vi.fn()
})

describe('ticket attachment picker', () => {
  it('shows a dismissible PDF notice only in the admin picker', async () => {
    const global = { plugins: [createPinia()] }
    const badge = '[data-testid="new-feature-badge"]'
    expect(mount(TicketAttachmentPicker, { global }).find(badge).exists()).toBe(false)
    const wrapper = mount(TicketAttachmentPicker, { global, props: { admin: true } })
    await wrapper.get(badge).trigger('click')
    expect(wrapper.find(badge).exists()).toBe(false)
  })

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

  it('counts PDFs and images together and shows file metadata without a PDF preview', async () => {
    mocks.upload.mockResolvedValueOnce(pdf).mockResolvedValueOnce(uploaded(9))
    const wrapper = mount(TicketAttachmentPicker, { props: { maxPerMessage: 2 } })
    expect(wrapper.get('input').attributes('accept')).toContain('application/pdf,.pdf')
    wrapper.vm.addFiles([new File(['%PDF-1.7'], 'report.pdf'), pngFile(), pngFile()])
    await flushPromises()
    expect(mocks.upload).toHaveBeenCalledTimes(2)
    expect(wrapper.findAll('img')).toHaveLength(1)
    expect(wrapper.text()).toContain('report.pdf')
    expect(wrapper.text()).toContain('2 KB')
    expect(wrapper.text()).toContain('supportTickets.attachments.tooMany')
    expect(wrapper.emitted('change')?.at(-1)).toEqual([{ ids: [8, 9], pending: false, failed: false }])
  })

  it('rejects unsupported types and oversize files before uploading', async () => {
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

  it.each([false, true])('downloads PDFs only on click (admin=%s)', async (admin) => {
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    try {
      mocks.fetchBlob.mockResolvedValue(new Blob(['%PDF-1.7'], { type: 'application/pdf' }))
      const wrapper = mount(TicketAttachmentGallery, {
        props: { attachments: [pdf], admin },
        global: { stubs: { BaseDialog: BaseDialogStub } },
      })
      expect(mocks.fetchBlob).not.toHaveBeenCalled()
      expect(wrapper.find('img').exists()).toBe(false)
      expect(wrapper.text()).toContain('report.pdf')
      expect(wrapper.text()).toContain('2 KB')
      await wrapper.get('[data-testid="ticket-attachment-file"]').trigger('click')
      await flushPromises()
      expect(mocks.fetchBlob).toHaveBeenCalledWith(8, admin)
      expect(click.mock.contexts[0]).toMatchObject({ download: 'report.pdf', href: 'blob:mock-1' })
    } finally {
      click.mockRestore()
    }
  })

  it('allows retry after a failed PDF download', async () => {
    mocks.fetchBlob.mockRejectedValueOnce(new Error('unavailable'))
    const wrapper = mount(TicketAttachmentGallery, {
      props: { attachments: [pdf] },
      global: { stubs: { BaseDialog: BaseDialogStub } },
    })
    const button = wrapper.get('[data-testid="ticket-attachment-file"]')
    await button.trigger('click')
    await flushPromises()
    expect(mocks.error).toHaveBeenCalledWith('supportTickets.attachments.downloadFailed')
    expect(button.attributes('disabled')).toBeUndefined()
    expect(URL.createObjectURL).not.toHaveBeenCalled()
  })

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

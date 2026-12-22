import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import TicketAIReviewCard from '../TicketAIReviewCard.vue'
import type { SupportTicketAIReview } from '@/api/supportTickets'

vi.mock('vue-i18n', async () => ({
  ...(await vi.importActual<typeof import('vue-i18n')>('vue-i18n')),
  useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => (params ? `${key}:${JSON.stringify(params)}` : key) }),
}))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 } }) }))

const stubs = {
  NewFeatureBadge: { template: '<span data-testid="new-badge" />' },
  Icon: { template: '<span />' },
}

const successReview: SupportTicketAIReview = {
  ticket_id: 7,
  status: 'success',
  summary: '用户反馈 Key 返回 401',
  urgency_score: 82,
  authenticity_score: 90,
  relevance_score: 95,
  injection_risk: 'medium',
  suggested_category: 'API 使用问题',
  suggested_priority: 'high',
  model: 'review-model',
  group_id: 5,
  created_at: '2026-12-22T10:00:00Z',
  updated_at: '2026-12-22T10:00:30Z',
}

describe('ticket AI review card', () => {
  it('renders the summary, scores and risk of a finished review', () => {
    const wrapper = mount(TicketAIReviewCard, { props: { review: successReview }, global: { stubs } })
    expect(wrapper.get('[data-testid="ticket-ai-summary"]').text()).toBe('用户反馈 Key 返回 401')
    expect(wrapper.text()).toContain('supportTickets.aiReview.scores.urgency')
    expect(wrapper.text()).toContain('82')
    expect(wrapper.text()).toContain('90')
    expect(wrapper.text()).toContain('95')
    expect(wrapper.get('[data-testid="ticket-ai-risk"]').text()).toContain('supportTickets.aiReview.risks.medium')
    expect(wrapper.text()).toContain('API 使用问题')
    expect(wrapper.text()).toContain('supportTickets.aiReview.priorities.high')
    expect(wrapper.find('[data-testid="new-badge"]').exists()).toBe(true)
  })

  it('emits reReview from the action button', async () => {
    const wrapper = mount(TicketAIReviewCard, { props: { review: successReview }, global: { stubs } })
    await wrapper.get('[data-testid="ticket-ai-rereview"]').trigger('click')
    expect(wrapper.emitted('reReview')).toHaveLength(1)
  })

  it('shows the pending state and disables the button', () => {
    const wrapper = mount(TicketAIReviewCard, {
      props: { review: { ...successReview, status: 'pending' } },
      global: { stubs },
    })
    expect(wrapper.text()).toContain('supportTickets.aiReview.pending')
    expect(wrapper.get('[data-testid="ticket-ai-rereview"]').attributes('disabled')).toBeDefined()
  })

  it('shows the failure reason', () => {
    const wrapper = mount(TicketAIReviewCard, {
      props: { review: { ...successReview, status: 'failed', error: 'review request failed' } },
      global: { stubs },
    })
    expect(wrapper.text()).toContain('supportTickets.aiReview.failed')
    expect(wrapper.text()).toContain('review request failed')
  })

  it('shows the empty state without a review', () => {
    const wrapper = mount(TicketAIReviewCard, { props: {}, global: { stubs } })
    expect(wrapper.text()).toContain('supportTickets.aiReview.empty')
    expect(wrapper.get('[data-testid="ticket-ai-rereview"]').text()).toContain('supportTickets.aiReview.reviewNow')
  })
})

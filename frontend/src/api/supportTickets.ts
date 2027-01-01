/**
 * Support tickets ("网站工单") — user and admin endpoints.
 * Every call answers SUPPORT_TICKET_DISABLED (403) while the feature switch is off.
 */

import { apiClient } from './client'
import type { PaginatedResponse } from '@/types'

export type SupportTicketStatus = 'pending' | 'processing' | 'replied' | 'closed'
/** List filter: '' = every status, 'open' = every status except closed. */
export type SupportTicketStatusFilter = '' | 'open' | SupportTicketStatus
export type SupportTicketRole = 'user' | 'admin'
/** Statuses an admin can choose when replying. */
export type SupportTicketReplyStatus = 'replied' | 'processing' | 'closed'

/** Fallback per-message cap; the live value comes from the user summary. */
export const SUPPORT_TICKET_DEFAULT_MAX_MESSAGE_CHARS = 10000
export const SUPPORT_TICKET_TITLE_MAX = SUPPORT_TICKET_DEFAULT_MAX_MESSAGE_CHARS
export const SUPPORT_TICKET_BODY_MAX = SUPPORT_TICKET_DEFAULT_MAX_MESSAGE_CHARS
export const SUPPORT_TICKET_CATEGORY_MAX = 32
export const SUPPORT_TICKET_MAX_CATEGORIES = 20
export const SUPPORT_TICKET_NOTICE_MAX = 500
export const SUPPORT_TICKET_MAX_OPEN_LIMIT = 50
/** Attachments (#1418): the picker accept list mirrors the server sniffing. */
export const SUPPORT_TICKET_ATTACHMENT_ACCEPT = 'image/png,image/jpeg,image/gif,image/webp,application/pdf,.pdf'
/** Fallbacks matching the server defaults, used until a summary reports the real limits. */
export const SUPPORT_TICKET_ATTACHMENT_DEFAULT_MAX_BYTES = 5 * 1024 * 1024
export const SUPPORT_TICKET_ATTACHMENT_DEFAULT_MAX_PER_MESSAGE = 4
export const SUPPORT_TICKET_ATTACHMENT_MAX_SIZE_MB_LIMIT = 20
export const SUPPORT_TICKET_ATTACHMENT_MAX_PER_MESSAGE_LIMIT = 10

export interface SupportTicketUser {
  id: number
  email: string
  username: string
  status: string
  balance: number
  deleted: boolean
  created_at: string
  /** True when an admin has banned this user from submitting tickets. */
  support_ticket_banned: boolean
  /** Active stage-1 temporary ban expiry, when set. */
  temp_banned_until?: string
  /** Punishment ladder stage reached: 0 none, 1 temp ban served, >=2 permanent. */
  penalty_stage: number
}

/** One audit record of the ticket punishment ladder. */
export interface SupportTicketPenaltyEvent {
  id: number
  user_id: number
  kind: 'stage1_temp_ban' | 'stage2_permanent_ban' | 'admin_ban' | 'admin_unban' | 'admin_temp_ban_clear'
  stage: number
  reason?: string
  expires_at?: string
  created_at: string
}

/** Admin view of one user's ticket punishment state. */
export interface SupportTicketUserBanState {
  user_id: number
  support_ticket_banned: boolean
  temp_banned_until?: string
  penalty_stage: number
  events?: SupportTicketPenaltyEvent[]
}

export type SupportTicketAIReviewStatus = 'pending' | 'success' | 'failed'
export type SupportTicketAIReviewRisk = 'none' | 'low' | 'medium' | 'high'
export type SupportTicketAIReviewPriority = 'low' | 'normal' | 'high' | 'urgent'

/** AI pre-review of a ticket. Admin views only; never sent to the author. */
export interface SupportTicketAIReview {
  ticket_id: number
  status: SupportTicketAIReviewStatus
  summary?: string
  urgency_score?: number
  authenticity_score?: number
  relevance_score?: number
  injection_risk?: SupportTicketAIReviewRisk
  suggested_category?: string
  suggested_priority?: SupportTicketAIReviewPriority
  model?: string
  group_id?: number
  error?: string
  created_at: string
  updated_at: string
}

export interface SupportTicket {
  id: number
  user_id: number
  category: string
  title: string
  status: SupportTicketStatus
  message_count: number
  last_message_at: string
  last_message_role: SupportTicketRole
  user_unread: boolean
  admin_unread: boolean
  closed_at?: string
  closed_by_role?: SupportTicketRole
  created_at: string
  updated_at: string
  /** Admin views only. */
  user?: SupportTicketUser
  /** Admin views only: the AI pre-review, when one exists. */
  ai_review?: SupportTicketAIReview
}

/** One file attached to a message. `url` needs auth; fetch it as a blob. */
export interface SupportTicketAttachment {
  id: number
  ticket_id?: number
  message_id?: number
  file_name: string
  content_type: string
  size_bytes: number
  url: string
  created_at: string
}

export interface SupportTicketMessage {
  id: number
  author_role: SupportTicketRole
  /** Which admin replied; admin views only. */
  author_name?: string
  body: string
  attachments?: SupportTicketAttachment[]
  created_at: string
}

export interface SupportTicketDetail {
  ticket: SupportTicket
  messages: SupportTicketMessage[]
}

export interface SupportTicketUserSummary {
  unread_count: number
  open_count: number
  max_open: number
  categories: string[]
  notice: string
  /** True when an admin has banned this user from submitting tickets. */
  banned: boolean
  /** Active stage-1 temporary ban expiry, when set. */
  temp_banned_until?: string
  /** Configured per-message length cap (title and body). */
  max_message_chars: number
  attachment_max_bytes?: number
  attachment_max_per_message?: number
}

export interface SupportTicketAdminSummary {
  pending_count: number
  categories: string[]
  attachment_max_bytes?: number
  attachment_max_per_message?: number
}

/** AI pre-review settings: an in-system group + model analyzes new tickets. */
export interface SupportTicketAIReviewConfig {
  enabled: boolean
  group_id: number
  model: string
}

/** Admin settings card (系统设置 → 功能 → 网站工单). */
export interface SupportTicketConfig {
  categories: string[]
  max_open_per_user: number
  notice: string
  /** Creation thresholds; 0 disables one. */
  min_account_age_days: number
  min_total_recharge: number
  /** Per-message length cap in characters (title and body). */
  max_message_chars: number
  /** Consecutive user messages per ticket since the last admin reply; 0 disables. */
  max_pending_user_messages: number
  /** Blocked writes inside the window that trigger one punishment; 0 disables the ladder. */
  violation_limit: number
  violation_window_hours: number
  /** Stage-1 temporary ban length in hours. */
  temp_ban_hours: number
  attachment_max_size_mb?: number
  attachment_max_per_message?: number
  ai_review: SupportTicketAIReviewConfig
}

export interface CreateSupportTicketRequest {
  category: string
  title: string
  body: string
  attachment_ids?: number[]
}

/** Length as the server counts it: Unicode code points, not UTF-16 units. */
export function supportTicketLength(text: string): number {
  return [...text].length
}

// ---- users ----

export async function getMySummary(): Promise<SupportTicketUserSummary> {
  const { data } = await apiClient.get<SupportTicketUserSummary>('/support-tickets/summary')
  return data
}

export async function listMyTickets(params: { status?: SupportTicketStatusFilter; page: number; page_size: number }): Promise<PaginatedResponse<SupportTicket>> {
  const { data } = await apiClient.get<PaginatedResponse<SupportTicket>>('/support-tickets', { params })
  return data
}

export async function createTicket(request: CreateSupportTicketRequest): Promise<SupportTicketDetail> {
  const { data } = await apiClient.post<SupportTicketDetail>('/support-tickets', request)
  return data
}

export async function getMyTicket(id: number): Promise<SupportTicketDetail> {
  const { data } = await apiClient.get<SupportTicketDetail>(`/support-tickets/${id}`)
  return data
}

export async function replyMyTicket(id: number, body: string, attachmentIds: number[] = []): Promise<SupportTicketDetail> {
  const { data } = await apiClient.post<SupportTicketDetail>(`/support-tickets/${id}/messages`, { body, attachment_ids: attachmentIds })
  return data
}

export async function closeMyTicket(id: number): Promise<SupportTicketDetail> {
  const { data } = await apiClient.post<SupportTicketDetail>(`/support-tickets/${id}/close`)
  return data
}

export async function reopenMyTicket(id: number): Promise<SupportTicketDetail> {
  const { data } = await apiClient.post<SupportTicketDetail>(`/support-tickets/${id}/reopen`)
  return data
}

// ---- admins ----

export async function getAdminSummary(): Promise<SupportTicketAdminSummary> {
  const { data } = await apiClient.get<SupportTicketAdminSummary>('/admin/support-tickets/summary')
  return data
}

export async function listTickets(params: {
  status?: SupportTicketStatusFilter
  category?: string
  keyword?: string
  /** 'urgency' orders by the AI pre-review urgency score, highest first. */
  sort?: 'urgency'
  page: number
  page_size: number
}): Promise<PaginatedResponse<SupportTicket>> {
  const { data } = await apiClient.get<PaginatedResponse<SupportTicket>>('/admin/support-tickets', { params })
  return data
}

export async function getTicket(id: number): Promise<SupportTicketDetail> {
  const { data } = await apiClient.get<SupportTicketDetail>(`/admin/support-tickets/${id}`)
  return data
}

export async function replyTicket(id: number, body: string, status: SupportTicketReplyStatus, attachmentIds: number[] = []): Promise<SupportTicketDetail> {
  const { data } = await apiClient.post<SupportTicketDetail>(`/admin/support-tickets/${id}/messages`, { body, status, attachment_ids: attachmentIds })
  return data
}

/** processing, closed, or pending to reopen a closed ticket. */
export async function setTicketStatus(id: number, status: 'processing' | 'closed' | 'pending'): Promise<SupportTicketDetail> {
  const { data } = await apiClient.post<SupportTicketDetail>(`/admin/support-tickets/${id}/status`, { status })
  return data
}

export async function deleteTicket(id: number): Promise<void> {
  await apiClient.delete(`/admin/support-tickets/${id}`)
}

export async function getUserTicketBan(userId: number): Promise<SupportTicketUserBanState> {
  const { data } = await apiClient.get<SupportTicketUserBanState>(`/admin/support-tickets/users/${userId}/ticket-ban`)
  return data
}

export async function setUserTicketBan(userId: number, banned: boolean): Promise<SupportTicketUserBanState> {
  const { data } = await apiClient.post<SupportTicketUserBanState>(`/admin/support-tickets/users/${userId}/ticket-ban`, { banned })
  return data
}

export async function clearUserTempBan(userId: number): Promise<SupportTicketUserBanState> {
  const { data } = await apiClient.post<SupportTicketUserBanState>(`/admin/support-tickets/users/${userId}/ticket-temp-ban/clear`)
  return data
}

/** Queue a fresh AI pre-review; the returned record is pending until it lands. */
export async function reReviewTicket(id: number): Promise<SupportTicketAIReview> {
  const { data } = await apiClient.post<SupportTicketAIReview>(`/admin/support-tickets/${id}/ai-review`)
  return data
}

// ---- attachments (#1418) ----

function attachmentBase(admin: boolean): string {
  return admin ? '/admin/support-tickets/attachments' : '/support-tickets/attachments'
}

/** Uploads one file; the returned attachment binds when the message is sent. */
export async function uploadTicketAttachment(file: File, admin = false): Promise<SupportTicketAttachment> {
  const form = new FormData()
  form.append('file', file)
  const { data } = await apiClient.post<SupportTicketAttachment>(attachmentBase(admin), form, {
    headers: { 'Content-Type': 'multipart/form-data' },
    timeout: 120000,
  })
  return data
}

/** Removes one not-yet-sent upload (the composer's remove action). */
export async function deleteTicketAttachment(id: number, admin = false): Promise<void> {
  await apiClient.delete(`${attachmentBase(admin)}/${id}`)
}

/** Downloads one attachment through the authenticated API for display. */
export async function fetchTicketAttachmentBlob(id: number, admin = false): Promise<Blob> {
  const { data } = await apiClient.get<Blob>(`${attachmentBase(admin)}/${id}`, { responseType: 'blob' })
  return data
}

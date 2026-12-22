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
}

export interface SupportTicketMessage {
  id: number
  author_role: SupportTicketRole
  /** Which admin replied; admin views only. */
  author_name?: string
  body: string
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
}

export interface SupportTicketAdminSummary {
  pending_count: number
  categories: string[]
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
}

export interface CreateSupportTicketRequest {
  category: string
  title: string
  body: string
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

export async function replyMyTicket(id: number, body: string): Promise<SupportTicketDetail> {
  const { data } = await apiClient.post<SupportTicketDetail>(`/support-tickets/${id}/messages`, { body })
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

export async function replyTicket(id: number, body: string, status: SupportTicketReplyStatus): Promise<SupportTicketDetail> {
  const { data } = await apiClient.post<SupportTicketDetail>(`/admin/support-tickets/${id}/messages`, { body, status })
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

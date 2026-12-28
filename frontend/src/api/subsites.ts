import { apiClient } from './client'
import type { Announcement, PaginatedResponse } from '@/types'

export type SubsiteAnnouncementInput = Required<Pick<Announcement,
  'title' | 'content' | 'status' | 'notify_mode' | 'show_in_header'>>

export interface SubsiteBrand {
  site_name: string
  site_subtitle: string
  logo_url: string
  contact_url: string
  footer_text: string
}

export interface Subsite extends SubsiteBrand {
  id: number
  rebate_mode?: 'resale' | 'self'
  owner_user_id: number
  status: string
  opening_fee_amount: number
  opening_fee_status: string
}

export interface SubsiteDomain {
  id: number
  domain: string
  status: string
  kind: string
  verification_token?: string
}

export interface SubsiteGroup {
  group_id: number
  group_name: string
  enabled: boolean
  display_name: string
  purchase_multiplier: number
  sell_multiplier: number
}

export interface SubsiteOwnerGroup {
  group_id: number
  group_name: string
  display_name: string
  floor: number
  effective_sell_multiplier: number
  source: string
  markup_override: number | null
  sell_multiplier: number | null
}

export interface SubsiteCustomer {
  id: number
  username: string
  email: string
  status: string
  balance: number
}

export interface SubsiteEntry {
  id: number
  user_id: number
  group_id: number
  actual_cost: number
  purchase_amount: number
  commission_amount: number
  settlement_status: string
  created_at: string
}

export interface SubsiteLedger {
  totals: { commission: number; pending: number; settled: number }
  entries: SubsiteEntry[]
}

export interface SubsiteUsageWindow {
  requests: number
  amount: number
}

export interface AdminSubsiteOpsOverview {
  total_sites: number
  active_sites: number
  pending_sites: number
  today: SubsiteUsageWindow
  last_7_days: SubsiteUsageWindow
}

export interface AdminSubsiteGroupOps extends SubsiteGroup {
  today: SubsiteUsageWindow
  last_7_days: SubsiteUsageWindow
}

export interface SubsiteOpeningConfig {
  enabled: boolean
  opening_fee: number
  platform_domain_suffixes: string[]
  platform_prefix_min_length: number
  platform_reserved_prefixes: string[]
}

export interface SubsiteCreatePayload {
  site_name: string
  logo_url?: string
  domain_mode: 'platform' | 'custom' | 'none'
  platform_prefix?: string
  platform_suffix?: string
  custom_domain?: string
  turnstile_token?: string
  tencent_ticket?: string
  tencent_randstr?: string
}

export interface SubsiteOpeningResult {
  site: Subsite
  domain?: SubsiteDomain
}

export const subsitesAPI = {
  list: async () => (await apiClient.get<Subsite[]>('/my-sites')).data,
  openingConfig: async () => (await apiClient.get<SubsiteOpeningConfig>('/my-sites/opening-config')).data,
  create: async (payload: SubsiteCreatePayload) =>
    (await apiClient.post<SubsiteOpeningResult>('/my-sites', payload)).data,
  brand: async (id: number, data: SubsiteBrand) => (await apiClient.put(`/my-sites/${id}/brand`, data)).data,
  domains: async (id: number) => (await apiClient.get<SubsiteDomain[]>(`/my-sites/${id}/domains`)).data,
  addDomain: async (id: number, domain: string) =>
    (await apiClient.post<SubsiteDomain>(`/my-sites/${id}/domains`, { domain })).data,
  verify: async (id: number, domain: number) =>
    (await apiClient.post(`/my-sites/${id}/domains/${domain}/verify`)).data,
  markup: async (id: number) => (await apiClient.get<{ markup_rate: number }>(`/my-sites/${id}/markup`)).data,
  saveMarkup: async (id: number, markup_rate: number) =>
    (await apiClient.put(`/my-sites/${id}/markup`, { markup_rate })).data,
  groups: async (id: number) => (await apiClient.get<SubsiteOwnerGroup[]>(`/my-sites/${id}/groups`)).data,
  saveOverride: async (id: number, group_id: number, markup_override: number) =>
    (await apiClient.put(`/my-sites/${id}/groups`, { group_id, markup_override })).data,
  saveDisplayName: async (id: number, group_id: number, display_name: string) =>
    (await apiClient.put(`/my-sites/${id}/groups`, { group_id, display_name })).data,
  clearOverride: async (id: number, groupId: number) =>
    (await apiClient.delete(`/my-sites/${id}/groups/${groupId}`)).data,
  customers: async (id: number, page = 1) =>
    (await apiClient.get<SubsiteCustomer[]>(`/my-sites/${id}/customers`, { params: { page, page_size: 50 } })).data,
  announcements: async (id: number, page = 1) =>
    (await apiClient.get<PaginatedResponse<Announcement>>(`/my-sites/${id}/announcements`, { params: { page, page_size: 10 } })).data,
  createAnnouncement: async (id: number, data: SubsiteAnnouncementInput) =>
    (await apiClient.post<Announcement>(`/my-sites/${id}/announcements`, data)).data,
  updateAnnouncement: async (id: number, announcementId: number, data: SubsiteAnnouncementInput) =>
    (await apiClient.put<Announcement>(`/my-sites/${id}/announcements/${announcementId}`, data)).data,
  deleteAnnouncement: async (id: number, announcementId: number) =>
    (await apiClient.delete(`/my-sites/${id}/announcements/${announcementId}`)).data,
  ledger: async (id: number) => (await apiClient.get<SubsiteLedger>(`/my-sites/${id}/ledger`)).data
}

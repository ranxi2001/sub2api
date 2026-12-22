import { apiClient } from './client'
import type { PelicanShowcaseItem } from './pelicanShowcase'

export interface SelfSettings {
  enabled: boolean
  group_ids: number[]
}
export interface SelfOptions {
  groups: {
    id: number
    name: string
    models: Record<string, string[]>
  }[]
  max_count: number
}
export interface PersonalBank { revision: number; questions: string[] }
export type SelfScope = 'user' | 'mine' | 'admin'
export interface SelfWork extends PelicanShowcaseItem {
  group_name: string
  platform?: string
  question: string
  private?: {
    status: 'running' | 'success' | 'failed'
    personal?: boolean
    source_kind?: 'station' | 'user' | 'mine'
    source_id?: number
    error?: string
    cost: number | null
    removed: boolean
    user_id?: number
    request_id?: string
  }
}
export interface GroupedSelfWork extends SelfWork {
  platform: string
  group_count: number
}
export interface SelfSource {
  kind: 'station' | 'user' | 'mine'
  group: string
  item: PelicanShowcaseItem
}
export interface SelfInput {
  group_id: number
  prompt?: string
  personal_random?: boolean
  public?: boolean
  model_id: string
  reasoning_effort: string
  count: number
  source_kind?: string
  source_id?: number
}
export interface SelfQuote { estimated: number | null; max_tokens: number; question?: string }

const base = '/pelican-showcase/self-tests'
export const SELF_PAGE_SIZE = 5
const admin = '/admin' + base
const scopePath = (scope: SelfScope) => scope === 'admin' ? admin : scope === 'mine' ? base + '/mine' : base

export const pelicanSelf = {
  async settings() {
    return (await apiClient.get<SelfSettings>(admin + '/settings')).data
  },
  async save(data: SelfSettings) {
    return (await apiClient.put<SelfSettings>(admin + '/settings', data)).data
  },
  async questions() {
    return (await apiClient.get<PersonalBank>(base + '/questions')).data
  },
  async saveQuestions(bank: PersonalBank) {
    return (await apiClient.put<PersonalBank>(base + '/questions', bank)).data
  },
  async options() {
    return (await apiClient.get<SelfOptions>(base + '/options')).data
  },
  async quote(input: SelfInput) {
    return (await apiClient.post<SelfQuote>(base + '/quote', input)).data
  },
  async start(input: SelfInput, batchId: string) {
    return (await apiClient.post<{ ids: number[] }>(base, { ...input, batch_id: batchId, confirmed: true })).data
  },
  async list(scope: SelfScope, params: { page: number; group: string; model: string; question: string }) {
    return (await apiClient.get<{ items: SelfWork[]; has_more: boolean }>(scopePath(scope), { params: { ...params, page_size: 12 } })).data
  },
  async grouped(scope: 'user' | 'mine', groupId?: number, page = 1) {
    const params = { grouped: true, group_id: groupId, page, page_size: SELF_PAGE_SIZE }
    return (await apiClient.get<{ items: GroupedSelfWork[] }>(scopePath(scope), { params })).data.items
  },
  async setPublic(id: number, value: boolean) {
    await apiClient.put(base + '/mine/' + id + '/visibility', { public: value })
  },
  async item(scope: SelfScope, id: number) {
    return (await apiClient.get<SelfWork>((scope === 'user' ? base + '/items' : scopePath(scope)) + '/' + id)).data
  },
  async remove(id: number) {
    await apiClient.delete(admin + '/' + id)
  },
}

import { apiClient } from '../client'
import type { ApiKeyVerificationPayload } from '../teamKeyVerification'

export interface TransferDecision {
  batch_id: string
  count: number
  reviewed_at: string
  reviewed_by: number
  reason: string
  revoked_at?: string
  revoked_by?: number
  revoke_reason?: string
}

export interface TransferReview {
  user_id: number
  waiting_requests: number
  review_requests: number
  legacy_review_requests: number
  funds_pending: boolean
  candidates: Array<{ id: string; created_at: string }>
  traces?: Array<{
    id: string
    created_at: string
    api_key_id?: number
    client_request_id?: string
    turn?: number
  }>
  has_more: boolean
  snapshot: string
  history: TransferDecision[]
}

export type TransferReviewChange = (
  | { action: 'approve'; lease_ids: string[]; snapshot: string }
  | { action: 'revoke'; batch_id: string }
) & { reason: string; confirmed: boolean; verification: ApiKeyVerificationPayload }

export async function getTransferReview(userID: number, signal?: AbortSignal): Promise<TransferReview> {
  const { data } = await apiClient.get<TransferReview>(`/admin/users/${userID}/team-deposit-review`, { signal })
  return data
}

export async function changeTransferReview(userID: number, payload: TransferReviewChange): Promise<TransferDecision> {
  const { data } = await apiClient.post<TransferDecision>(`/admin/users/${userID}/team-deposit-review`, payload)
  return data
}

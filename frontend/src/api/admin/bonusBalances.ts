/**
 * 管理端：用户的渠道专用赠送余额（发放、扣回、总览、流水）
 */

import { apiClient } from '../client'
import type { PaginatedResponse } from '@/types'
import type {
  BonusBalance,
  BonusBalanceLog,
  BonusBalanceLogType,
  BonusBalanceOverview,
  GrantBonusBalanceRequest,
  RevokeBonusBalanceResponse
} from '@/types/bonusBalance'

export async function getOverview(userId: number): Promise<BonusBalanceOverview> {
  const { data } = await apiClient.get<BonusBalanceOverview>(`/admin/users/${userId}/bonus-balances`)
  return data
}

export async function grant(userId: number, payload: GrantBonusBalanceRequest): Promise<BonusBalance> {
  const { data } = await apiClient.post<BonusBalance>(`/admin/users/${userId}/bonus-balances`, payload)
  return data
}

/** amount 省略或为 0 表示扣回该笔全部剩余 */
export async function revoke(
  userId: number,
  bonusId: number,
  payload: { amount?: number; notes?: string } = {}
): Promise<RevokeBonusBalanceResponse> {
  const { data } = await apiClient.post<RevokeBonusBalanceResponse>(
    `/admin/users/${userId}/bonus-balances/${bonusId}/revoke`,
    payload
  )
  return data
}

export async function getLogs(
  userId: number,
  page = 1,
  pageSize = 20,
  filter: { type?: BonusBalanceLogType | ''; bonus_balance_id?: number } = {}
): Promise<PaginatedResponse<BonusBalanceLog>> {
  const params: Record<string, string | number> = { page, page_size: pageSize }
  if (filter.type) params.type = filter.type
  if (filter.bonus_balance_id) params.bonus_balance_id = filter.bonus_balance_id
  const { data } = await apiClient.get<PaginatedResponse<BonusBalanceLog>>(`/admin/users/${userId}/bonus-balances/logs`, { params })
  return data
}

export const bonusBalancesAPI = { getOverview, grant, revoke, getLogs }

export default bonusBalancesAPI

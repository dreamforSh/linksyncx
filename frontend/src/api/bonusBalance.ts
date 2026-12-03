/**
 * 用户端：渠道专用赠送余额
 */

import { apiClient } from './client'
import type { PaginatedResponse } from '@/types'
import type { BonusBalanceLog, BonusBalanceLogType, BonusBalanceOverview } from '@/types/bonusBalance'

export async function getOverview(): Promise<BonusBalanceOverview> {
  const { data } = await apiClient.get<BonusBalanceOverview>('/user/bonus-balances')
  return data
}

export async function getLogs(
  page = 1,
  pageSize = 20,
  type?: BonusBalanceLogType | ''
): Promise<PaginatedResponse<BonusBalanceLog>> {
  const params: Record<string, string | number> = { page, page_size: pageSize }
  if (type) params.type = type
  const { data } = await apiClient.get<PaginatedResponse<BonusBalanceLog>>('/user/bonus-balances/logs', { params })
  return data
}

export const bonusBalanceAPI = { getOverview, getLogs }

export default bonusBalanceAPI

/**
 * User Groups API endpoints (non-admin)
 * Handles group-related operations for regular users
 */

import { apiClient } from './client'
import { createCachedRequest, SHARED_LIST_TTL_MS } from './requestCache'
import type { Group } from '@/types'

/**
 * Get available groups that the current user can bind to API keys
 * This returns groups based on user's permissions:
 * - Standard groups: public (non-exclusive) or explicitly allowed
 * - Subscription groups: user has active subscription
 * @returns List of available groups
 */
// Keys, usage, channel status and monitor pages all read these two; a short shared cache keeps
// page-to-page navigation from refetching them. Any write by the user clears it.
export const getAvailable = createCachedRequest(
  async (): Promise<Group[]> => {
    const { data } = await apiClient.get<Group[]>('/groups/available')
    return data
  },
  { ttlMs: SHARED_LIST_TTL_MS, invalidateOn: ['/'] }
)

/**
 * Get current user's custom group rate multipliers
 * @returns Map of group_id to custom rate_multiplier
 */
export const getUserGroupRates = createCachedRequest(
  async (): Promise<Record<number, number>> => {
    const { data } = await apiClient.get<Record<number, number> | null>('/groups/rates')
    return data || {}
  },
  { ttlMs: SHARED_LIST_TTL_MS, invalidateOn: ['/'] }
)

export const userGroupsAPI = {
  getAvailable,
  getUserGroupRates
}

export default userGroupsAPI

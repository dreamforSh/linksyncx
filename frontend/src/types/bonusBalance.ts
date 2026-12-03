/**
 * 渠道专用赠送余额：通用余额（users.balance）任何渠道可用；赠送余额按笔发放，
 * 绑定渠道 / 分组 / 平台之一，只能用于该范围内的消费，可选到期时间。
 */

export type BonusScopeType = 'channel' | 'group' | 'platform'

export type BonusBalanceStatus = 'active' | 'exhausted' | 'expired' | 'revoked'

export type BonusBalanceSource = 'admin' | 'redeem' | 'promo' | 'activity'

export type BonusBalanceLogType = 'grant' | 'consume' | 'revoke' | 'expire'

export interface BonusBalance {
  id: number
  user_id: number
  scope_type: BonusScopeType
  scope_id?: number
  platform?: string
  scope_name: string
  scope_missing?: boolean
  amount: number
  remaining: number
  status: BonusBalanceStatus
  expires_at: string | null
  source: BonusBalanceSource
  source_ref?: string
  notes?: string
  revoked_at?: string | null
  expired_at?: string | null
  created_at: string
}

export interface BonusBalanceScopeSummary {
  scope_type: BonusScopeType
  scope_id?: number
  platform?: string
  scope_name: string
  scope_missing?: boolean
  remaining: number
  count: number
  next_expires_at: string | null
}

export interface BonusBalanceOverview {
  total_remaining: number
  scopes: BonusBalanceScopeSummary[]
  balances: BonusBalance[]
}

export interface BonusBalanceLog {
  id: number
  bonus_balance_id: number
  type: BonusBalanceLogType
  amount: number
  remaining_after: number
  request_id?: string
  api_key_id?: number
  operator_id?: number
  notes?: string
  scope_type: BonusScopeType
  scope_id?: number
  platform?: string
  scope_name: string
  created_at: string
}

export interface GrantBonusBalanceRequest {
  scope_type: BonusScopeType
  scope_id?: number
  platform?: string
  amount: number
  expires_in_days?: number
  expires_at?: string
  notes?: string
}

export interface RevokeBonusBalanceResponse {
  bonus_balance: BonusBalance
  revoked_amount: number
}

/** 兑换码 / 优惠码上的赠送范围字段（为空表示通用余额） */
export interface BonusScopeFields {
  bonus_scope_type?: BonusScopeType | ''
  bonus_scope_id?: number
  bonus_platform?: string
}

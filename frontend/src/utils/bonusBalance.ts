import type { BonusScopeType } from '@/types/bonusBalance'
import { platformDisplayName } from '@/constants/platformCatalog'

type Translate = (key: string, values?: Record<string, unknown>) => string

export interface BonusScopeLike {
  scope_type: BonusScopeType | string
  scope_name?: string
  platform?: string
  scope_id?: number
  scope_missing?: boolean
}

/** 赠送范围的展示文本，如「渠道：Claude 官方」「平台：OpenAI」 */
export function bonusScopeLabel(t: Translate, scope: BonusScopeLike): string {
  const type = (['channel', 'group', 'platform'] as string[]).includes(scope.scope_type)
    ? t(`bonusBalance.scopeType.${scope.scope_type}`)
    : scope.scope_type
  let name = scope.scope_name || ''
  if (scope.scope_type === 'platform') {
    name = platformDisplayName(scope.platform || scope.scope_name) || name
  } else if (!name && scope.scope_id) {
    name = `#${scope.scope_id}`
  }
  const label = t('bonusBalance.scopeLabel', { type, name })
  return scope.scope_missing ? `${label}（${t('bonusBalance.scopeMissing')}）` : label
}

/** 距到期的整天数（向上取整）；未设置到期时间返回 null */
export function daysUntil(iso: string | null | undefined, now: number = Date.now()): number | null {
  if (!iso) return null
  const ms = new Date(iso).getTime() - now
  if (!Number.isFinite(ms)) return null
  return Math.max(0, Math.ceil(ms / 86_400_000))
}

/** 7 天内到期视为「即将到期」 */
export function isExpiringSoon(iso: string | null | undefined, now: number = Date.now()): boolean {
  const days = daysUntil(iso, now)
  return days !== null && days <= 7
}

/** 用量记录：拆出赠送余额与通用余额各自支付的金额 */
export function splitUsageCost(actualCost: number, bonusCost?: number | null): { bonus: number; general: number } {
  const bonus = bonusCost && bonusCost > 0 ? Math.min(bonusCost, actualCost) : 0
  const general = Math.max(0, Math.round((actualCost - bonus) * 1e8) / 1e8)
  return { bonus, general }
}

/** 与仪表盘一致的美元格式：$12.50；不足 1 美分的金额保留 6 位小数 */
export function formatBonusUSD(amount: number | null | undefined): string {
  const v = Number(amount ?? 0)
  if (!Number.isFinite(v)) return '$0.00'
  const abs = Math.abs(v)
  const digits = abs > 0 && abs < 0.01 ? 6 : 2
  return `${v < 0 ? '-' : ''}$${abs.toFixed(digits)}`
}

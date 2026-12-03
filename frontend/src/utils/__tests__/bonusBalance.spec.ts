import { describe, expect, it } from 'vitest'
import { bonusScopeLabel, daysUntil, formatBonusUSD, isExpiringSoon, splitUsageCost } from '../bonusBalance'

const t = (key: string, params?: Record<string, unknown>) => (params ? `${key}:${JSON.stringify(params)}` : key)

describe('bonusBalance utils', () => {
  it('labels scopes, falling back to ids and marking deleted targets', () => {
    expect(bonusScopeLabel(t, { scope_type: 'channel', scope_name: 'A' })).toBe(
      'bonusBalance.scopeLabel:{"type":"bonusBalance.scopeType.channel","name":"A"}'
    )
    expect(bonusScopeLabel(t, { scope_type: 'group', scope_id: 9 })).toContain('"name":"#9"')
    expect(bonusScopeLabel(t, { scope_type: 'group', scope_name: '#9', scope_missing: true })).toContain('bonusBalance.scopeMissing')
  })

  it('computes days until expiry', () => {
    const now = Date.parse('2026-12-01T00:00:00Z')
    expect(daysUntil(null, now)).toBeNull()
    expect(daysUntil('2026-12-03T00:00:00Z', now)).toBe(2)
    expect(daysUntil('2026-11-30T00:00:00Z', now)).toBe(0)
    expect(isExpiringSoon('2026-12-05T00:00:00Z', now)).toBe(true)
    expect(isExpiringSoon('2026-12-20T00:00:00Z', now)).toBe(false)
    expect(isExpiringSoon(null, now)).toBe(false)
  })

  it('splits usage cost into bonus and general parts', () => {
    expect(splitUsageCost(1, undefined)).toEqual({ bonus: 0, general: 1 })
    expect(splitUsageCost(1, 0.3)).toEqual({ bonus: 0.3, general: 0.7 })
    expect(splitUsageCost(1, 2)).toEqual({ bonus: 1, general: 0 })
  })

  it('formats dollars with a plain $ regardless of locale', () => {
    expect(formatBonusUSD(12.5)).toBe('$12.50')
    expect(formatBonusUSD(0.000123)).toBe('$0.000123')
    expect(formatBonusUSD(-0.25)).toBe('-$0.25')
    expect(formatBonusUSD(undefined)).toBe('$0.00')
  })
})

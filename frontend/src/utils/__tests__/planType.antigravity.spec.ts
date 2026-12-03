import { describe, expect, it } from 'vitest'
import { antigravityPlanBadgeClass, antigravityPlanTypeLabel, antigravityTierIdFromExtra } from '../planType'

describe('antigravityPlanTypeLabel', () => {
  it.each([
    ['g1-ultra-lite-tier', 'Ultra 5x'],
    ['Ultra Lite', 'Ultra 5x'],
    ['g1-ultra-tier', 'Ultra 20x'],
    ['Ultra', 'Ultra'],
    ['ULTRA', 'Ultra'],
    ['g1-pro-tier', 'Pro'],
    ['Pro', 'Pro'],
    ['free-tier', 'Free'],
    ['Free', 'Free'],
    ['g1-pro-plus-tier', 'Pro'],
    ['g1-ultra-max-tier', 'Ultra'],
    ['Abnormal', ''],
    ['', ''],
    [null, ''],
    ['standard-tier', '']
  ])('%s → %s', (value, label) => {
    expect(antigravityPlanTypeLabel(value)).toBe(label)
  })

  it('gives Ultra 20x its own badge color', () => {
    expect(antigravityPlanBadgeClass('g1-ultra-tier')).toContain('fuchsia')
    expect(antigravityPlanBadgeClass('g1-ultra-lite-tier')).toContain('purple')
    expect(antigravityPlanBadgeClass('unknown')).toBe('')
  })
})

describe('antigravityTierIdFromExtra', () => {
  it('prefers paidTier over currentTier and accepts string tiers', () => {
    expect(antigravityTierIdFromExtra({ load_code_assist: { paidTier: { id: 'g1-ultra-lite-tier' }, currentTier: { id: 'free-tier' } } })).toBe('g1-ultra-lite-tier')
    expect(antigravityTierIdFromExtra({ load_code_assist: { currentTier: 'g1-pro-tier' } })).toBe('g1-pro-tier')
    expect(antigravityTierIdFromExtra({ load_code_assist: { paidTier: { id: '' }, currentTier: { id: 'free-tier' } } })).toBe('free-tier')
    expect(antigravityTierIdFromExtra({})).toBeNull()
    expect(antigravityTierIdFromExtra(null)).toBeNull()
  })
})

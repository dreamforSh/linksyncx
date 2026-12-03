import { beforeEach, describe, expect, it, vi } from 'vitest'
import { redeemAPI } from '../admin/redeem'

const { post } = vi.hoisted(() => ({ post: vi.fn() }))
vi.mock('../client', () => ({ apiClient: { post } }))

describe('admin redeem generate with channel bonus balance', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    post.mockResolvedValue({ data: [] })
  })

  it('sends channel scope and bonus validity days (0 = never expires)', async () => {
    await redeemAPI.generate(2, 'bonus_balance', 5, undefined, undefined, 7, {
      scope_type: 'channel',
      scope_id: 9,
      validity_days: 0
    })
    expect(post).toHaveBeenCalledWith('/admin/redeem-codes/generate', {
      count: 2,
      type: 'bonus_balance',
      value: 5,
      expires_in_days: 7,
      bonus_scope_type: 'channel',
      bonus_scope_id: 9,
      validity_days: 0
    })
  })

  it('sends bonus_platform for platform scope', async () => {
    await redeemAPI.generate(1, 'bonus_balance', 3, undefined, undefined, undefined, {
      scope_type: 'platform',
      platform: 'openai',
      validity_days: 30
    })
    expect(post).toHaveBeenCalledWith('/admin/redeem-codes/generate', {
      count: 1,
      type: 'bonus_balance',
      value: 3,
      bonus_scope_type: 'platform',
      bonus_platform: 'openai',
      validity_days: 30
    })
  })

  it('does not attach bonus fields to other code types', async () => {
    await redeemAPI.generate(1, 'balance', 10, undefined, undefined, undefined, {
      scope_type: 'channel',
      scope_id: 1,
      validity_days: 5
    })
    expect(post).toHaveBeenCalledWith('/admin/redeem-codes/generate', { count: 1, type: 'balance', value: 10 })
  })
})

import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

import UserBonusBalancePanel from '../UserBonusBalancePanel.vue'

const { getOverview, getLogs } = vi.hoisted(() => ({ getOverview: vi.fn(), getLogs: vi.fn() }))

vi.mock('@/api/bonusBalance', () => ({ bonusBalanceAPI: { getOverview, getLogs } }))

vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) => (params ? `${key}:${JSON.stringify(params)}` : key)
  })
}))

const stubs = {
  AnimatedNumber: { props: ['value', 'format'], template: '<span>{{ format ? format(value) : value }}</span>' },
  Select: true
}

describe('UserBonusBalancePanel', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    getLogs.mockResolvedValue({
      items: [
        {
          id: 1,
          bonus_balance_id: 2,
          type: 'consume',
          amount: -0.25,
          remaining_after: 1.75,
          scope_type: 'platform',
          platform: 'openai',
          scope_name: 'openai',
          created_at: '2026-12-01T00:00:00Z'
        }
      ],
      total: 1,
      page: 1,
      page_size: 10,
      pages: 1
    })
  })

  it('stays hidden for users who never received a bonus', async () => {
    getOverview.mockResolvedValue({ total_remaining: 0, scopes: [], balances: [] })
    const wrapper = mount(UserBonusBalancePanel, { props: { generalBalance: 3 }, global: { stubs } })
    await flushPromises()
    expect(wrapper.find('[data-testid="user-bonus-balance-panel"]').exists()).toBe(false)
    expect(wrapper.emitted('loaded')).toHaveLength(1)
  })

  it('shows the general balance and each scope with its next expiry, then the ledger', async () => {
    const soon = new Date(Date.now() + 2 * 86_400_000).toISOString()
    getOverview.mockResolvedValue({
      total_remaining: 4,
      scopes: [
        { scope_type: 'channel', scope_id: 7, scope_name: 'Claude 官方', remaining: 2.25, count: 2, next_expires_at: soon },
        { scope_type: 'group', scope_id: 3, scope_name: 'VIP', remaining: 1.75, count: 1, next_expires_at: null }
      ],
      balances: [{ id: 1 }]
    })
    const wrapper = mount(UserBonusBalancePanel, { props: { generalBalance: 3 }, global: { stubs } })
    await flushPromises()

    expect(wrapper.find('[data-testid="bonus-general-card"]').text()).toContain('$3.00')
    const cards = wrapper.findAll('[data-testid="bonus-scope-card"]')
    expect(cards).toHaveLength(2)
    expect(cards[0].text()).toContain('Claude 官方')
    expect(cards[0].text()).toContain('$2.25')
    expect(cards[0].text()).toContain('bonusBalance.nextExpiresAt')
    expect(cards[1].text()).toContain('bonusBalance.neverExpires')

    await wrapper.find('button[aria-expanded]').trigger('click')
    await flushPromises()
    expect(getLogs).toHaveBeenCalledWith(1, 10, '')
    expect(wrapper.text()).toContain('bonusBalance.logType.consume')
    expect(wrapper.text()).toContain('-$0.25')
  })
})

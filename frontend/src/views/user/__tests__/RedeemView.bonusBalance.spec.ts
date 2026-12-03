import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import RedeemView from '../RedeemView.vue'

const { redeem, getHistory, getOverview, refreshUser, showError, showWarning, showSuccess } = vi.hoisted(() => ({
  redeem: vi.fn(),
  getHistory: vi.fn(),
  getOverview: vi.fn(),
  refreshUser: vi.fn(),
  showError: vi.fn(),
  showWarning: vi.fn(),
  showSuccess: vi.fn()
}))

vi.mock('@/api', () => ({
  redeemAPI: { redeem, getHistory },
  authAPI: { getPublicSettings: vi.fn().mockResolvedValue({}) }
}))
vi.mock('@/api/bonusBalance', () => ({
  bonusBalanceAPI: { getOverview }
}))
vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({ user: { balance: 10, concurrency: 2 }, refreshUser })
}))
vi.mock('@/stores/subscriptions', () => ({
  useSubscriptionStore: () => ({ fetchActiveSubscriptions: vi.fn() })
}))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError, showWarning, showSuccess })
}))
vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) =>
        params ? `${key}(${Object.values(params).join('|')})` : key
    })
  }
})

const bonusHistoryItem = {
  id: 1,
  code: 'BONUS-CODE-1',
  type: 'bonus_balance',
  value: 5,
  status: 'used',
  used_at: '2026-03-08T00:00:00Z',
  created_at: '2026-03-01T00:00:00Z',
  bonus_scope_type: 'channel',
  bonus_scope_id: 7,
  validity_days: 30
}

const mountView = () =>
  mount(RedeemView, {
    global: { stubs: { AppLayout: { template: '<div><slot /></div>' }, Icon: true } }
  })

describe('user RedeemView channel bonus balance', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    refreshUser.mockResolvedValue({})
    getOverview.mockResolvedValue({
      total_remaining: 5,
      scopes: [{ scope_type: 'channel', scope_id: 7, scope_name: 'Claude Pool', remaining: 5, count: 1, next_expires_at: null }],
      balances: []
    })
  })

  it('renders bonus history with its own title, amount and resolved scope name', async () => {
    getHistory.mockResolvedValue({ items: [bonusHistoryItem], total: 1 })
    const wrapper = mountView()
    await flushPromises()

    const text = wrapper.text()
    expect(text).toContain('bonusBalance.redeemHistoryTitle')
    expect(text).not.toContain('common.unknown')
    expect(text).toContain('+$5.00')
    expect(wrapper.get('[data-test="history-bonus-scope"]').text()).toContain('Claude Pool')
    expect(getOverview).toHaveBeenCalledTimes(1)
  })

  it('does not load bonus scopes when history has no channel/group bonus items', async () => {
    getHistory.mockResolvedValue({
      items: [{ ...bonusHistoryItem, bonus_scope_type: 'platform', bonus_scope_id: undefined, bonus_platform: 'openai' }],
      total: 1
    })
    mountView()
    await flushPromises()
    expect(getOverview).not.toHaveBeenCalled()
  })

  it('shows the bonus amount and scope after redeeming a bonus code', async () => {
    getHistory.mockResolvedValue({ items: [], total: 0 })
    redeem.mockResolvedValue({ ...bonusHistoryItem, message: '' })
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('input#code').setValue('BONUS-CODE-1')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    const added = wrapper.get('[data-test="redeem-bonus-added"]').text()
    expect(added).toContain('bonusBalance.redeemAdded($5.00)')
    expect(wrapper.text()).toContain('Claude Pool')
    expect(wrapper.text()).toContain('bonusBalance.validityDaysShort(30)')
    expect(showSuccess).toHaveBeenCalledWith('redeem.codeRedeemSuccess')
  })
})

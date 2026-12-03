import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'

import UserBonusBalanceModal from '../UserBonusBalanceModal.vue'
import type { BonusBalanceOverview } from '@/types/bonusBalance'

const { getOverview, grant, revoke, getLogs, showSuccess, showError } = vi.hoisted(() => ({
  getOverview: vi.fn(),
  grant: vi.fn(),
  revoke: vi.fn(),
  getLogs: vi.fn(),
  showSuccess: vi.fn(),
  showError: vi.fn()
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    bonusBalances: { getOverview, grant, revoke, getLogs },
    channels: { list: vi.fn().mockResolvedValue({ items: [{ id: 7, name: 'Claude 官方' }] }) },
    groups: { getAll: vi.fn().mockResolvedValue([]) }
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showSuccess, showError })
}))

vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) => (params ? `${key}:${JSON.stringify(params)}` : key)
  })
}))

// 范围选择器单独有交互，这里用桩直接回写 v-model。
const PickerStub = defineComponent({
  name: 'BonusScopePicker',
  props: ['modelValue'],
  emits: ['update:modelValue'],
  setup(_, { emit }) {
    return () =>
      h('button', {
        type: 'button',
        'data-testid': 'pick-channel',
        onClick: () => emit('update:modelValue', { scope_type: 'channel', scope_id: 7 })
      })
  }
})

const overview: BonusBalanceOverview = {
  total_remaining: 3,
  scopes: [{ scope_type: 'channel', scope_id: 7, scope_name: 'Claude 官方', remaining: 3, count: 1, next_expires_at: null }],
  balances: [
    {
      id: 11,
      user_id: 5,
      scope_type: 'channel',
      scope_id: 7,
      scope_name: 'Claude 官方',
      amount: 5,
      remaining: 3,
      status: 'active',
      expires_at: null,
      source: 'admin',
      created_at: '2026-12-01T00:00:00Z'
    }
  ]
}

const user = { id: 5, email: 'u@example.com', balance: 1.5 } as never

async function mountModal() {
  const wrapper = mount(UserBonusBalanceModal, {
    props: { show: false, user },
    global: {
      stubs: {
        BaseDialog: { props: ['show', 'title'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
        BonusScopePicker: PickerStub,
        AnimatedNumber: { props: ['value', 'format'], template: '<span>{{ format ? format(value) : value }}</span>' },
        Select: true
      }
    }
  })
  await wrapper.setProps({ show: true })
  await flushPromises()
  return wrapper
}

describe('UserBonusBalanceModal', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    getOverview.mockResolvedValue(overview)
    grant.mockResolvedValue({ ...overview.balances[0], id: 12 })
    revoke.mockResolvedValue({ bonus_balance: { ...overview.balances[0], remaining: 0 }, revoked_amount: 3 })
    getLogs.mockResolvedValue({ items: [], total: 0, page: 1, page_size: 20, pages: 1 })
  })

  it('loads the overview when opened and lists grants', async () => {
    const wrapper = await mountModal()
    expect(getOverview).toHaveBeenCalledWith(5)
    expect(wrapper.findAll('[data-testid="bonus-balance-row"]')).toHaveLength(1)
    expect(wrapper.text()).toContain('Claude 官方')
  })

  it('validates and submits a grant with scope, amount and expiry days', async () => {
    const wrapper = await mountModal()
    await wrapper.find('[data-testid="bonus-grant-form"]').trigger('submit')
    expect(grant).not.toHaveBeenCalled()
    expect(showError).toHaveBeenCalledWith('bonusBalance.admin.invalidAmount')

    await wrapper.find('#bonus-grant-amount').setValue('2.5')
    await wrapper.find('#bonus-grant-days').setValue('30')
    await wrapper.find('#bonus-grant-notes').setValue('  活动补偿  ')
    await wrapper.find('[data-testid="pick-channel"]').trigger('click')
    await wrapper.find('[data-testid="bonus-grant-form"]').trigger('submit')
    await flushPromises()

    expect(grant).toHaveBeenCalledWith(5, {
      scope_type: 'channel',
      scope_id: 7,
      platform: undefined,
      amount: 2.5,
      expires_in_days: 30,
      notes: '活动补偿'
    })
    expect(showSuccess).toHaveBeenCalled()
    expect(wrapper.emitted('changed')).toHaveLength(1)
    expect(getOverview).toHaveBeenCalledTimes(2)
  })

  it('rejects a grant without a scope target and out-of-range expiry days', async () => {
    const wrapper = await mountModal()
    await wrapper.find('#bonus-grant-amount').setValue('1')
    await wrapper.find('[data-testid="bonus-grant-form"]').trigger('submit')
    expect(showError).toHaveBeenLastCalledWith('bonusBalance.admin.invalidTarget')

    await wrapper.find('#bonus-grant-days').setValue('9999')
    await wrapper.find('[data-testid="pick-channel"]').trigger('click')
    await wrapper.find('[data-testid="bonus-grant-form"]').trigger('submit')
    expect(grant).not.toHaveBeenCalled()
    expect(showError).toHaveBeenLastCalledWith('bonusBalance.admin.invalidDays')
  })

  it('revokes the whole remaining amount when no amount is entered', async () => {
    const wrapper = await mountModal()
    await wrapper.find('[data-testid="bonus-revoke-open"]').trigger('click')
    await wrapper.find('[data-testid="bonus-revoke-submit"]').trigger('submit')
    await flushPromises()
    expect(revoke).toHaveBeenCalledWith(5, 11, { amount: undefined, notes: undefined })
    expect(wrapper.emitted('changed')).toHaveLength(1)
  })
})

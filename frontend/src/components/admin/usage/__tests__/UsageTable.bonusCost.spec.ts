import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'

vi.mock('@/utils/ipGeoLookup', () => ({
  getEntry: vi.fn(() => ({ status: 'idle' as const })),
  fetchOne: vi.fn(),
  fetchBatch: vi.fn()
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn(), showError: vi.fn() }) }))
vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) => {
        if (key === 'bonusBalance.paidByBonus') return 'Bonus'
        if (key === 'bonusBalance.costBreakdown') return `Bonus ${params?.bonus} + general ${params?.general}`
        return key
      }
    })
  }
})

import UsageTable from '../UsageTable.vue'

const DataTableStub = {
  props: ['data'],
  template: `
    <div>
      <div v-for="row in data" :key="row.request_id" :data-request-id="row.request_id">
        <slot name="cell-cost" :row="row" />
      </div>
    </div>
  `
}

const baseRow = {
  model: 'claude-sonnet-4-5',
  total_cost: 0.5,
  rate_multiplier: 1,
  account_rate_multiplier: 1,
  input_cost: 0,
  output_cost: 0,
  cache_creation_cost: 0,
  cache_read_cost: 0,
  input_tokens: 0,
  output_tokens: 0,
  cache_creation_tokens: 0,
  cache_read_tokens: 0,
  billing_mode: 'token',
  image_count: 0
}

const mountTable = (rows: Record<string, unknown>[]) =>
  mount(UsageTable, {
    props: { data: rows as never, loading: false, columns: [] },
    global: { stubs: { DataTable: DataTableStub, EmptyState: true, Icon: true, Teleport: true } }
  })

describe('admin UsageTable bonus cost badge', () => {
  it('shows a bonus badge with the bonus/general breakdown when bonus_cost > 0', () => {
    const wrapper = mountTable([
      { ...baseRow, request_id: 'with-bonus', actual_cost: 0.5, bonus_cost: 0.12 },
      { ...baseRow, request_id: 'no-bonus', actual_cost: 0.5 },
      { ...baseRow, request_id: 'zero-bonus', actual_cost: 0.5, bonus_cost: 0 }
    ])

    const badge = wrapper.get('[data-request-id="with-bonus"] [data-testid="bonus-cost-badge"]')
    expect(badge.text()).toBe('Bonus $0.120000')
    expect(badge.attributes('title')).toBe('Bonus $0.120000 + general $0.380000')
    // 费用主数字不变
    expect(wrapper.get('[data-request-id="with-bonus"]').text()).toContain('$0.500000')

    expect(wrapper.find('[data-request-id="no-bonus"] [data-testid="bonus-cost-badge"]').exists()).toBe(false)
    expect(wrapper.find('[data-request-id="zero-bonus"] [data-testid="bonus-cost-badge"]').exists()).toBe(false)
  })

  it('caps the bonus part at actual_cost', () => {
    const wrapper = mountTable([{ ...baseRow, request_id: 'capped', actual_cost: 0.1, bonus_cost: 0.3 }])
    const badge = wrapper.get('[data-testid="bonus-cost-badge"]')
    expect(badge.text()).toBe('Bonus $0.100000')
    expect(badge.attributes('title')).toBe('Bonus $0.100000 + general $0.000000')
  })
})

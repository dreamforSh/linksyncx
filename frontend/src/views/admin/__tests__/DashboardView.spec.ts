import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

import type { DashboardStats, ModelStat } from '@/types'
import DashboardView from '../DashboardView.vue'

const {
  getSnapshotV2,
  getUserUsageTrend,
  getUserSpendingRanking,
  getCostTrend,
  getModelStats,
  getUsageTrend,
  getUserBreakdown
} = vi.hoisted(() => ({
  getSnapshotV2: vi.fn(),
  getUserUsageTrend: vi.fn(),
  getUserSpendingRanking: vi.fn(),
  getCostTrend: vi.fn(),
  getModelStats: vi.fn(),
  getUsageTrend: vi.fn(),
  getUserBreakdown: vi.fn()
}))

vi.mock('@/api/admin/dashboard', () => ({
  getCostTrend,
  getModelStats,
  getUsageTrend,
  getUserBreakdown
}))

vi.mock('vue-chartjs', () => ({
  Line: { name: 'Line', props: ['data', 'options'], template: '<div class="line-chart" />' }
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    dashboard: {
      getSnapshotV2,
      getUserUsageTrend,
      getUserSpendingRanking
    }
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn()
  })
}))

vi.mock('vue-router', () => ({
  useRouter: () => ({
    push: vi.fn()
  })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) => params ? `${key}:${JSON.stringify(params)}` : key,
      locale: { value: 'en' }
    })
  }
})

const formatLocalDate = (date: Date): string => {
  const year = date.getFullYear()
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

const createDashboardStats = (): DashboardStats => ({
  total_users: 0,
  today_new_users: 0,
  active_users: 0,
  hourly_active_users: 0,
  stats_updated_at: '',
  stats_stale: false,
  total_api_keys: 0,
  active_api_keys: 0,
  total_accounts: 0,
  normal_accounts: 0,
  error_accounts: 0,
  ratelimit_accounts: 0,
  overload_accounts: 0,
  total_requests: 0,
  total_input_tokens: 0,
  total_output_tokens: 0,
  total_cache_creation_tokens: 0,
  total_cache_read_tokens: 0,
  total_tokens: 0,
  total_cost: 0,
  total_actual_cost: 0,
  today_requests: 0,
  today_input_tokens: 0,
  today_output_tokens: 0,
  today_cache_creation_tokens: 0,
  today_cache_read_tokens: 0,
  today_tokens: 0,
  today_cost: 0,
  today_actual_cost: 0,
  average_duration_ms: 0,
  uptime: 0,
  rpm: 0,
  tpm: 0
})

describe('admin DashboardView', () => {
  beforeEach(() => {
    setActivePinia(createPinia())

    getSnapshotV2.mockReset()
    getUserUsageTrend.mockReset()
    getUserSpendingRanking.mockReset()

    getSnapshotV2.mockResolvedValue({
      stats: createDashboardStats(),
      trend: [],
      models: []
    })
    getUserUsageTrend.mockResolvedValue({
      trend: [],
      start_date: '',
      end_date: '',
      granularity: 'hour'
    })
    getUserSpendingRanking.mockResolvedValue({
      ranking: [],
      total_actual_cost: 0,
      total_requests: 0,
      total_tokens: 0,
      start_date: '',
      end_date: ''
    })
    for (const fn of [getCostTrend, getModelStats, getUsageTrend, getUserBreakdown]) fn.mockReset()
    getCostTrend.mockResolvedValue({ trend: [], start_date: '', end_date: '', granularity: 'hour' })
    getModelStats.mockResolvedValue({ models: [], start_date: '', end_date: '' })
    getUsageTrend.mockResolvedValue({ trend: [], start_date: '', end_date: '', granularity: 'hour' })
    getUserBreakdown.mockResolvedValue({ users: [], start_date: '', end_date: '' })
  })

  // The fork replaced upstream's per-user line chart (and its tokens/spending toggle)
  // with TopUsersCard, which ranks the same per-user trend.
  it('loads the per-user trend into TopUsersCard', async () => {
    const trend = [{ date: '2026-01-01', user_id: 2, username: 'spender', email: '', requests: 1, tokens: 10, cost: 5, actual_cost: 5 }]
    getUserUsageTrend.mockResolvedValueOnce({ trend, start_date: '', end_date: '', granularity: 'hour' })
    const wrapper = mount(DashboardView, {
      global: { stubs: {
        AppLayout: { template: '<div><slot /></div>' }, LoadingSpinner: true,
        Icon: true, DateRangePicker: true, Select: true, ModelDistributionChart: true,
        TokenUsageTrend: true, RouterLink: true,
        TopUsersCard: { name: 'TopUsersCard', props: ['trend', 'loading'], template: '<div class="top-users" />' }
      } }
    })
    await flushPromises()
    expect(getUserUsageTrend).toHaveBeenCalledWith(expect.objectContaining({ limit: 12 }))
    const card = wrapper.findComponent({ name: 'TopUsersCard' })
    expect(card.props('trend')).toEqual(trend)
    expect(card.props('loading')).toBe(false)
    wrapper.unmount()
  })

  it('uses last 24 hours as default dashboard range', async () => {
    mount(DashboardView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          LoadingSpinner: true,
          Icon: true,
          DateRangePicker: true,
          Select: true,
          ModelDistributionChart: true,
          TokenUsageTrend: true,
          Line: true
        }
      }
    })

    await flushPromises()

    const now = new Date()
    const yesterday = new Date(now.getTime() - 24 * 60 * 60 * 1000)

    expect(getSnapshotV2).toHaveBeenCalledTimes(1)
    expect(getSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({
      start_date: formatLocalDate(yesterday),
      end_date: formatLocalDate(now),
      granularity: 'hour',
      include_group_stats: true
    }))
  })

  it.each([
    { name: 'measured zero cache', unknown: false },
    { name: 'unknown historical cache', unknown: true }
  ])('uses raw rather than billable cache counts in the $name breakdown', async ({ unknown }) => {
    const stats = createDashboardStats()
    stats.today_cache_read_tokens = 4_820_000
    stats.today_cache_creation_tokens = 9000
    getSnapshotV2.mockResolvedValue({ stats, trend: [], models: [] })
    const model: ModelStat = {
      model: 'test-model', requests: 1, input_tokens: 0, output_tokens: 7,
      cache_creation_tokens: 9000, cache_read_tokens: 4_820_000, total_tokens: 4_829_007,
      cost: 1, actual_cost: 1,
      raw_input_tokens: 100, raw_output_tokens: 7, raw_cache_creation_tokens: 0, raw_cache_read_tokens: 0,
      raw_usage_known_requests: unknown ? 0 : 1, raw_usage_unknown_requests: unknown ? 1 : 0
    }
    getModelStats.mockResolvedValue({ models: [model], start_date: '', end_date: '' })
    const wrapper = mount(DashboardView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          Icon: true, DateRangePicker: true, ModelDistributionChart: true,
          TokenUsageTrend: true, RevenueProfitTrend: true, GroupDistributionChart: true,
          TodayModelUsageCard: true, UsageHeatmap: true, Line: true
        }
      }
    })
    await flushPromises()
    const breakdown = wrapper.get('[data-testid="dashboard-cache-breakdown"]').text()
    expect(breakdown).not.toContain('4.82M')
    expect(breakdown).not.toContain('9K')
    if (unknown) {
      expect(breakdown).toBe('usage.rawUsageUnknown')
    } else {
      expect(breakdown).toContain('"read":"0"')
      expect(breakdown).toContain('"write":"0"')
    }
    wrapper.unmount()
  })

  it('loads today, cost, customer and heatmap data for the insight cards', async () => {
    mount(DashboardView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          Icon: true,
          DateRangePicker: true,
          ModelDistributionChart: true,
          TokenUsageTrend: true,
          RevenueProfitTrend: true,
          GroupDistributionChart: true,
          Line: true
        }
      }
    })

    await flushPromises()

    const now = new Date()
    const yesterday = new Date(now.getTime() - 24 * 60 * 60 * 1000)
    const range = { start_date: formatLocalDate(yesterday), end_date: formatLocalDate(now) }

    // Today's per-model card ignores the range filter
    expect(getModelStats).toHaveBeenCalledWith({ start_date: formatLocalDate(now), end_date: formatLocalDate(now) })
    expect(getCostTrend).toHaveBeenCalledWith({ ...range, granularity: 'hour' })
    expect(getUserBreakdown).toHaveBeenCalledWith({ ...range, sort_by: 'actual_cost', limit: 15 })
    // The hourly main trend already feeds the heatmap; no second hourly fetch
    expect(getUsageTrend).not.toHaveBeenCalled()
  })
})

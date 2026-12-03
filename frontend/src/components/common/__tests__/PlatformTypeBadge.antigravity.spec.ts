import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'

import PlatformTypeBadge from '../PlatformTypeBadge.vue'

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key }),
  }
})

function mountPlan(planType: string) {
  return mount(PlatformTypeBadge, {
    props: { platform: 'antigravity', type: 'oauth', planType },
  })
}

describe('PlatformTypeBadge Antigravity plan tiers', () => {
  it('shows Ultra Lite as Ultra 5x and full Ultra as Ultra 20x', () => {
    const lite = mountPlan('g1-ultra-lite-tier')
    expect(lite.text()).toContain('Ultra 5x')
    expect(lite.text()).not.toContain('g1-ultra-lite-tier')
    expect(lite.html()).toContain('bg-purple-100')

    const ultra = mountPlan('g1-ultra-tier')
    expect(ultra.text()).toContain('Ultra 20x')
    expect(ultra.html()).toContain('bg-fuchsia-100')
  })

  it('falls back to the normalized plan_type when no tier id is known', () => {
    expect(mountPlan('Ultra').text()).toContain('Ultra')
    expect(mountPlan('Pro').html()).toContain('bg-blue-100')
    expect(mountPlan('Free').html()).toContain('bg-gray-100')
    expect(mountPlan('Abnormal').text()).toContain('admin.accounts.subscriptionAbnormal')
  })
})

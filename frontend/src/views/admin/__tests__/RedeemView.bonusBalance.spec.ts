import { beforeEach, describe, expect, it, vi } from 'vitest'
import { DOMWrapper, flushPromises, mount } from '@vue/test-utils'

import RedeemView from '../RedeemView.vue'

const { listRedeemCodes, generateRedeemCodes, getAllGroups, listChannels, showSuccess, showError, showInfo } =
  vi.hoisted(() => ({
    listRedeemCodes: vi.fn(),
    generateRedeemCodes: vi.fn(),
    getAllGroups: vi.fn(),
    listChannels: vi.fn(),
    showSuccess: vi.fn(),
    showError: vi.fn(),
    showInfo: vi.fn()
  }))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    redeem: {
      list: listRedeemCodes,
      generate: generateRedeemCodes,
      delete: vi.fn(),
      batchDelete: vi.fn(),
      batchUpdate: vi.fn(),
      exportCodes: vi.fn()
    },
    groups: { getAll: getAllGroups },
    channels: { list: listChannels }
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showSuccess, showError, showInfo })
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copyToClipboard: vi.fn() })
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

const DataTableStub = {
  props: ['columns', 'data'],
  template: `
    <table>
      <tbody>
        <tr v-for="row in data" :key="row.id" :data-row-id="row.id">
          <td v-for="column in columns" :key="column.key">
            <slot :name="'cell-' + column.key" :row="row" :value="row[column.key]">{{ row[column.key] }}</slot>
          </td>
        </tr>
      </tbody>
    </table>
  `
}

const SelectStub = {
  props: ['modelValue', 'options'],
  emits: ['update:modelValue', 'change'],
  setup(
    props: { options: Array<{ value: unknown; label: string }> },
    { emit }: { emit: (event: string, ...args: unknown[]) => void }
  ) {
    const onChange = (event: Event) => {
      const raw = (event.target as HTMLSelectElement).value
      const option = props.options.find((item) => String(item.value ?? '') === raw)
      const value = option ? option.value : raw
      emit('update:modelValue', value)
      emit('change', value, option ?? null)
    }
    return { onChange }
  },
  template: `
    <select v-bind="$attrs" :value="modelValue ?? ''" @change="onChange">
      <option v-for="option in options" :key="String(option.value ?? '')" :value="option.value ?? ''">
        {{ option.label }}
      </option>
    </select>
  `
}

// 生成弹窗用真实 Teleport 渲染到 body：VTU 的 `Teleport: true` 替身会在父组件每次重渲染时
// 重新挂载其子组件，导致 BonusScopePicker 反复重新加载、已选范围丢失。
const body = () => new DOMWrapper(document.body)

const mountView = () =>
  mount(RedeemView, {
    attachTo: document.body,
    global: {
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        TablePageLayout: {
          template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>'
        },
        DataTable: DataTableStub,
        Pagination: true,
        ConfirmDialog: true,
        Select: SelectStub,
        GroupBadge: true,
        GroupOptionItem: true,
        Icon: true
      }
    }
  })

const openBonusGenerateDialog = async () => {
  const wrapper = mountView()
  await flushPromises()
  await wrapper.get('[data-test="generate-open"]').trigger('click')
  await body().get('[data-test="generate-type-select"]').setValue('bonus_balance')
  await flushPromises()
  return wrapper
}

const emptyPage = { items: [], total: 0, page: 1, page_size: 20, pages: 0 }

describe('admin RedeemView channel bonus balance codes', () => {
  beforeEach(() => {
    localStorage.clear()
    document.body.innerHTML = ''
    vi.clearAllMocks()
    listRedeemCodes.mockResolvedValue(emptyPage)
    getAllGroups.mockResolvedValue([{ id: 3, name: 'VIP Group', platform: 'anthropic' }])
    listChannels.mockResolvedValue({ items: [{ id: 7, name: 'Claude Pool' }], total: 1 })
    generateRedeemCodes.mockResolvedValue([{ id: 1, code: 'BONUS-1' }])
  })

  it('offers bonus_balance in the type filter and the generate dialog', async () => {
    const wrapper = mountView()
    await flushPromises()
    const filterOptions = wrapper.findAll('select')[0].findAll('option').map((o) => o.element.value)
    expect(filterOptions).toContain('bonus_balance')

    await wrapper.get('[data-test="generate-open"]').trigger('click')
    const typeOptions = body().get('[data-test="generate-type-select"]').findAll('option').map((o) => o.element.value)
    expect(typeOptions).toContain('bonus_balance')
    wrapper.unmount()
  })

  it('submits scope + validity days for a channel bonus code', async () => {
    const wrapper = await openBonusGenerateDialog()

    await body().get('[data-test="generate-value-input"]').setValue('5')
    // 默认范围类型为渠道；选择渠道 #7
    await body().get('[data-testid="bonus-scope-target"]').setValue('7')
    await body().get('[data-test="generate-bonus-validity-days"]').setValue('30')
    await body().get('[data-test="generate-form"]').trigger('submit')
    await flushPromises()

    expect(showError).not.toHaveBeenCalled()
    expect(generateRedeemCodes).toHaveBeenCalledWith(1, 'bonus_balance', 5, undefined, undefined, undefined, {
      scope_type: 'channel',
      scope_id: 7,
      platform: undefined,
      validity_days: 30
    })
    wrapper.unmount()
  })

  it('rejects a bonus code without a scope target', async () => {
    const wrapper = await openBonusGenerateDialog()
    await body().get('[data-test="generate-form"]').trigger('submit')
    await flushPromises()

    expect(showError).toHaveBeenCalledWith('bonusBalance.admin.invalidTarget')
    expect(generateRedeemCodes).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('rejects a non-positive amount', async () => {
    const wrapper = await openBonusGenerateDialog()
    await body().get('[data-test="generate-value-input"]').setValue('0')
    await body().get('[data-testid="bonus-scope-target"]').setValue('7')
    await body().get('[data-test="generate-form"]').trigger('submit')
    await flushPromises()

    expect(showError).toHaveBeenCalledWith('bonusBalance.admin.invalidAmount')
    expect(generateRedeemCodes).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('shows amount + resolved scope name in the list with a single channel lookup', async () => {
    listRedeemCodes.mockResolvedValue({
      items: [
        { id: 1, code: 'B-1', type: 'bonus_balance', value: 12.5, status: 'unused', used_by: null, used_at: null,
          created_at: '2026-01-01T00:00:00Z', bonus_scope_type: 'channel', bonus_scope_id: 7, validity_days: 30 },
        { id: 2, code: 'B-2', type: 'bonus_balance', value: 3, status: 'unused', used_by: null, used_at: null,
          created_at: '2026-01-01T00:00:00Z', bonus_scope_type: 'channel', bonus_scope_id: 8 },
        { id: 3, code: 'B-3', type: 'bonus_balance', value: 1, status: 'unused', used_by: null, used_at: null,
          created_at: '2026-01-01T00:00:00Z', bonus_scope_type: 'group', bonus_scope_id: 3 }
      ],
      total: 3, page: 1, page_size: 20, pages: 1
    })
    const wrapper = mountView()
    await flushPromises()

    const labels = wrapper.findAll('[data-test="bonus-scope-label"]').map((n) => n.text())
    expect(labels[0]).toContain('Claude Pool')
    // 未知渠道退化为 #id
    expect(labels[1]).toContain('#8')
    expect(labels[2]).toContain('VIP Group')
    expect(wrapper.get('[data-row-id="1"]').text()).toContain('$12.50')
    expect(wrapper.get('[data-row-id="1"]').text()).toContain('bonusBalance.redeemType')
    expect(wrapper.get('[data-row-id="1"]').text()).toContain('bonusBalance.validityDaysShort(30)')
    expect(listChannels).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })
})

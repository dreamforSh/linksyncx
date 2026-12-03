import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

import PromoCodesView from '../PromoCodesView.vue'

const { listPromo, createPromo, updatePromo, getAllGroups, listChannels, showSuccess, showError } = vi.hoisted(() => ({
  listPromo: vi.fn(),
  createPromo: vi.fn(),
  updatePromo: vi.fn(),
  getAllGroups: vi.fn(),
  listChannels: vi.fn(),
  showSuccess: vi.fn(),
  showError: vi.fn()
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    promo: {
      list: listPromo,
      create: createPromo,
      update: updatePromo,
      delete: vi.fn(),
      getUsages: vi.fn()
    },
    groups: { getAll: getAllGroups },
    channels: { list: listChannels }
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showSuccess, showError })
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

const baseCode = {
  code: 'WELCOME',
  bonus_amount: 2,
  max_uses: 0,
  used_count: 0,
  status: 'active',
  expires_at: null,
  notes: null,
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z'
}

const mountView = () =>
  mount(PromoCodesView, {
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
        BaseDialog: {
          props: ['show'],
          template: '<section v-if="show"><slot /><slot name="footer" /></section>'
        },
        Select: SelectStub,
        Icon: true
      }
    }
  })

describe('admin PromoCodesView issue as channel bonus balance', () => {
  beforeEach(() => {
    localStorage.clear()
    document.body.innerHTML = ''
    vi.clearAllMocks()
    listPromo.mockResolvedValue({ items: [], total: 0 })
    createPromo.mockResolvedValue({})
    updatePromo.mockResolvedValue({})
    getAllGroups.mockResolvedValue([{ id: 3, name: 'VIP Group', platform: 'anthropic' }])
    listChannels.mockResolvedValue({ items: [{ id: 7, name: 'Claude Pool' }], total: 1 })
  })

  const openCreate = async () => {
    const wrapper = mountView()
    await flushPromises()
    const createButton = wrapper.findAll('button').find((b) => b.text().includes('admin.promo.createCode'))
    await createButton!.trigger('click')
    return wrapper
  }

  it('creates a general-balance promo code without bonus fields by default', async () => {
    const wrapper = await openCreate()
    expect(wrapper.find('[data-test="create-bonus-validity-days"]').exists()).toBe(false)
    await wrapper.get('#create-promo-form').trigger('submit')
    await flushPromises()

    const payload = createPromo.mock.calls[0][0]
    expect(payload).not.toHaveProperty('bonus_scope_type')
    expect(payload).not.toHaveProperty('bonus_validity_days')
  })

  it('creates a group-scoped bonus promo code with validity days', async () => {
    const wrapper = await openCreate()
    const issueAs = wrapper.get('[data-test="create-issue-as"]')
    await issueAs.get('[data-testid="bonus-scope-type"]').setValue('group')
    await flushPromises()
    await wrapper.get('[data-test="create-issue-as"] [data-testid="bonus-scope-target"]').setValue('3')
    await wrapper.get('[data-test="create-bonus-validity-days"]').setValue('14')
    await wrapper.get('#create-promo-form').trigger('submit')
    await flushPromises()

    expect(showError).not.toHaveBeenCalled()
    expect(createPromo).toHaveBeenCalledWith(
      expect.objectContaining({
        bonus_amount: 1,
        bonus_scope_type: 'group',
        bonus_scope_id: 3,
        bonus_validity_days: 14
      })
    )
    expect(createPromo.mock.calls[0][0]).not.toHaveProperty('bonus_platform')
  })

  it('requires a scope target when issuing as bonus balance', async () => {
    const wrapper = await openCreate()
    await wrapper.get('[data-test="create-issue-as"] [data-testid="bonus-scope-type"]').setValue('channel')
    await flushPromises()
    await wrapper.get('#create-promo-form').trigger('submit')
    await flushPromises()

    expect(showError).toHaveBeenCalledWith('bonusBalance.admin.invalidTarget')
    expect(createPromo).not.toHaveBeenCalled()
  })

  it('shows issue mode in the list and can switch a bonus code back to general balance', async () => {
    listPromo.mockResolvedValue({
      items: [
        { ...baseCode, id: 1, bonus_scope_type: 'channel', bonus_scope_id: 7, bonus_validity_days: 30 },
        { ...baseCode, id: 2, code: 'PLAIN', bonus_validity_days: 0 }
      ],
      total: 2
    })
    const wrapper = mountView()
    await flushPromises()

    const issueCells = wrapper.findAll('[data-test="promo-issue-as"]').map((n) => n.text())
    expect(issueCells[0]).toContain('bonusBalance.issueAsBonus')
    expect(issueCells[0]).toContain('Claude Pool')
    expect(issueCells[0]).toContain('bonusBalance.validityDaysShort(30)')
    expect(issueCells[1]).toContain('bonusBalance.issueAsGeneral')
    expect(listChannels).toHaveBeenCalledTimes(1)
    expect(getAllGroups).not.toHaveBeenCalled()

    const editButton = wrapper.get('[data-row-id="1"]').findAll('button').find((b) => b.attributes('title') === 'common.edit')
    await editButton!.trigger('click')
    await flushPromises()
    const typeSelect = wrapper.get('[data-test="edit-issue-as"] [data-testid="bonus-scope-type"]')
    expect((typeSelect.element as HTMLSelectElement).value).toBe('channel')
    expect((wrapper.get('[data-test="edit-bonus-validity-days"]').element as HTMLInputElement).value).toBe('30')

    await typeSelect.setValue('')
    await wrapper.get('#edit-promo-form').trigger('submit')
    await flushPromises()

    expect(updatePromo).toHaveBeenCalledWith(1, expect.objectContaining({ bonus_scope_type: '' }))
    expect(updatePromo.mock.calls[0][1]).not.toHaveProperty('bonus_scope_id')
  })
})

import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import Select from '../Select.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
let wrapper: ReturnType<typeof mount>
afterEach(() => { wrapper?.unmount(); document.body.innerHTML = '' })

async function press(key: string) {
  document.activeElement!.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }))
  await nextTick()
}

async function open(searchable: boolean | 'auto' = 'auto') {
  wrapper = mount(Select, {
    attachTo: document.body,
    props: { modelValue: 'alpha', searchable, options: [
      { value: 'alpha', label: 'Alpha' },
      { value: 'disabled', label: 'Disabled', disabled: true },
      { value: 'beta', label: 'Beta' },
    ] },
  })
  wrapper.get<HTMLButtonElement>('button').element.focus()
  await press('ArrowDown')
  await nextTick()
}

describe('Select keyboard focus', () => {
  it.each([false, 'auto'] as const)('selects an enabled option without a search input (%s)', async (searchable) => {
    await open(searchable)
    expect(document.activeElement).toBe(document.querySelector('[role="listbox"]'))
    await press('ArrowDown')
    await press('Enter')
    expect(wrapper.emitted('update:modelValue')).toEqual([['beta']])
    expect(wrapper.get('button').attributes('aria-expanded')).toBe('false')
    expect(document.activeElement).toBe(wrapper.get('button').element)
  })

  it('allows Escape to close a non-searchable dropdown and restore trigger focus', async () => {
    await open(false)
    await press('Escape')
    expect(wrapper.get('button').attributes('aria-expanded')).toBe('false')
    expect(document.activeElement).toBe(wrapper.get('button').element)
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('keeps focus in the search input when search is enabled', async () => {
    await open(true)
    expect(document.activeElement).toBe(document.querySelector('.select-search-input'))
    await press('ArrowDown')
    await press('Enter')
    expect(wrapper.emitted('update:modelValue')).toEqual([['beta']])
  })
})

describe('Select keyboard navigation extras', () => {
  async function openList(options: Array<{ value: string; label: string; disabled?: boolean }>, modelValue = options[0].value) {
    wrapper = mount(Select, { attachTo: document.body, props: { modelValue, searchable: false, options } })
    wrapper.get<HTMLButtonElement>('button').element.focus()
    await press('ArrowDown')
    await nextTick()
  }
  const focusedLabel = () => document.querySelector('.select-option-focused')?.textContent?.trim()

  it('jumps to the first and last enabled option with Home and End', async () => {
    await openList([
      { value: 'a', label: 'Apple' },
      { value: 'b', label: 'Banana' },
      { value: 'c', label: 'Cherry' },
      { value: 'd', label: 'Durian', disabled: true },
    ], 'b')
    await press('End')
    expect(focusedLabel()).toBe('Cherry')
    await press('Home')
    expect(focusedLabel()).toBe('Apple')
  })

  it('moves the highlight by typing the start of a label and cycles on a repeated letter', async () => {
    await openList([
      { value: 'a', label: 'Apple' },
      { value: 'b1', label: 'Banana' },
      { value: 'c', label: 'Cherry' },
      { value: 'b2', label: 'Blueberry' },
    ])
    await press('b')
    expect(focusedLabel()).toBe('Banana')
    await press('b')
    expect(focusedLabel()).toBe('Blueberry')
    await press(' ')
    expect(wrapper.emitted('update:modelValue')).toEqual([['b2']])
  })

  it('exposes the highlighted option through aria-activedescendant', async () => {
    await open(false)
    const listbox = document.querySelector('[role="listbox"]')!
    const active = listbox.getAttribute('aria-activedescendant')
    expect(active).toBeTruthy()
    expect(document.getElementById(active!)?.textContent).toContain('Alpha')
    expect(wrapper.get('button').attributes('aria-haspopup')).toBe('listbox')
  })

  it('stops Escape from reaching document listeners such as a surrounding dialog', async () => {
    const dialogEscape = vi.fn()
    const onKeydown = (e: KeyboardEvent) => { if (e.key === 'Escape') dialogEscape() }
    document.addEventListener('keydown', onKeydown)
    try {
      await open(false)
      await press('Escape')
      expect(wrapper.get('button').attributes('aria-expanded')).toBe('false')
      expect(dialogEscape).not.toHaveBeenCalled()
    } finally {
      document.removeEventListener('keydown', onKeydown)
    }
  })

  it('closes on a click outside even when an ancestor stops click propagation', async () => {
    const host = document.createElement('div')
    host.addEventListener('click', (e) => e.stopPropagation())
    const outside = document.createElement('button')
    host.appendChild(outside)
    document.body.appendChild(host)
    await open(false)
    outside.click()
    await nextTick()
    expect(wrapper.get('button').attributes('aria-expanded')).toBe('false')
  })
})

import { afterEach, describe, expect, it, vi } from 'vitest'
import { effectScope, nextTick, ref } from 'vue'
import { useDropdownDismiss } from '@/composables/useDropdownDismiss'

const setup = () => {
  const open = ref(false)
  const trigger = document.createElement('button')
  const panel = document.createElement('div')
  const outside = document.createElement('button')
  document.body.append(trigger, panel, outside)
  const scope = effectScope()
  scope.run(() => useDropdownDismiss(open, { inside: [ref(trigger), ref(panel)], returnFocus: ref(trigger) }))
  return { open, trigger, panel, outside, scope }
}

afterEach(() => {
  document.body.innerHTML = ''
})

describe('useDropdownDismiss', () => {
  it('closes on a click outside but not on clicks inside the trigger or panel', async () => {
    const { open, trigger, panel, outside, scope } = setup()
    open.value = true
    panel.click()
    trigger.click()
    expect(open.value).toBe(true)
    outside.click()
    expect(open.value).toBe(false)
    scope.stop()
  })

  it('closes on Escape, returns focus to the trigger and keeps the event from reaching a dialog', async () => {
    const { open, trigger, scope } = setup()
    const dialogEscape = vi.fn()
    document.addEventListener('keydown', dialogEscape)
    open.value = true
    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    expect(open.value).toBe(false)
    expect(document.activeElement).toBe(trigger)
    expect(dialogEscape).not.toHaveBeenCalled()
    document.removeEventListener('keydown', dialogEscape)
    scope.stop()
  })

  it('only listens while open', async () => {
    const add = vi.spyOn(document, 'addEventListener')
    const { open, scope } = setup()
    expect(add).not.toHaveBeenCalled()
    open.value = true
    await nextTick()
    expect(add).toHaveBeenCalledWith('click', expect.any(Function), true)
    const remove = vi.spyOn(document, 'removeEventListener')
    open.value = false
    expect(remove).toHaveBeenCalledWith('click', expect.any(Function), true)
    scope.stop()
    add.mockRestore()
    remove.mockRestore()
  })
})

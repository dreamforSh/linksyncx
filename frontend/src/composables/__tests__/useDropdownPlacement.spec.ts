import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { defineComponent, h, nextTick, ref } from 'vue'
import { useDropdownPlacement } from '@/composables/useDropdownPlacement'

const Harness = defineComponent({
  setup() {
    const open = ref(false)
    const trigger = ref<HTMLElement | null>(null)
    const panel = ref<HTMLElement | null>(null)
    const { side, style } = useDropdownPlacement({ open, trigger, panel, minWidth: 200 })
    return { open, trigger, panel, side, style }
  },
  render() {
    return h('div', [
      h('button', { ref: 'trigger' }, 'open'),
      this.open ? h('div', { ref: 'panel', class: 'panel', style: this.style, 'data-placement': this.side }) : null
    ])
  }
})

afterEach(() => {
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})

describe('useDropdownPlacement', () => {
  it('measures the mounted panel and flips above a trigger near the viewport bottom', async () => {
    // Trigger 40px above the bottom of a 768px viewport; the panel needs 300px.
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({
      x: 100, y: 700, top: 700, bottom: 740, left: 100, right: 300, width: 200, height: 40, toJSON: () => ({})
    } as DOMRect)
    vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function (this: HTMLElement) {
      return this.classList.contains('panel') ? 300 : 40
    })
    const wrapper = mount(Harness, { attachTo: document.body })
    ;(wrapper.vm as unknown as { open: boolean }).open = true
    await nextTick()
    await nextTick()
    const panel = wrapper.get('.panel').element as HTMLElement
    expect(panel.dataset.placement).toBe('top')
    expect(panel.style.bottom).toBe(`${window.innerHeight - 700 + 4}px`)
    expect(panel.style.maxHeight).toBe(`${700 - 4 - 8}px`)
    wrapper.unmount()
  })

  it('stays below when the panel fits', async () => {
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({
      x: 100, y: 100, top: 100, bottom: 140, left: 100, right: 300, width: 200, height: 40, toJSON: () => ({})
    } as DOMRect)
    vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(300)
    const wrapper = mount(Harness, { attachTo: document.body })
    ;(wrapper.vm as unknown as { open: boolean }).open = true
    await nextTick()
    await nextTick()
    const panel = wrapper.get('.panel').element as HTMLElement
    expect(panel.dataset.placement).toBe('bottom')
    expect(panel.style.top).toBe('144px')
    wrapper.unmount()
  })
})

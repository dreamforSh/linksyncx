import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, effectScope, h, nextTick, ref } from 'vue'
import { mount } from '@vue/test-utils'
import { easeOutCubic, useAnimatedNumber } from '@/composables/useAnimatedNumber'
import AnimatedNumber from '@/components/common/AnimatedNumber.vue'

// 手动驱动的 rAF：frame(t) 以时间戳 t 执行当前排队的一帧
let queue = new Map<number, FrameRequestCallback>()
let nextId = 1
function frame(timestamp: number) {
  const callbacks = [...queue.values()]
  queue = new Map()
  callbacks.forEach((cb) => cb(timestamp))
}

let reducedMotion = false
let visibility: DocumentVisibilityState = 'visible'

beforeEach(() => {
  queue = new Map()
  nextId = 1
  reducedMotion = false
  visibility = 'visible'
  vi.stubGlobal('requestAnimationFrame', vi.fn((cb: FrameRequestCallback) => {
    const id = nextId++
    queue.set(id, cb)
    return id
  }))
  vi.stubGlobal('cancelAnimationFrame', vi.fn((id: number) => {
    queue.delete(id)
  }))
  vi.spyOn(window, 'matchMedia').mockImplementation(
    (query: string) =>
      ({
        matches: query.includes('prefers-reduced-motion') ? reducedMotion : false,
        media: query,
        onchange: null,
        addListener: vi.fn(),
        removeListener: vi.fn(),
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        dispatchEvent: vi.fn()
      }) as unknown as MediaQueryList
  )
  vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => visibility)
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

function setup(initial: number | null | undefined, duration = 500) {
  const source = ref<number | null | undefined>(initial)
  const scope = effectScope()
  const result = scope.run(() => useAnimatedNumber(source, { duration }))!
  return { source, scope, ...result }
}

describe('useAnimatedNumber', () => {
  it('shows the initial value without animating', () => {
    const { current, isAnimating, scope } = setup(42)
    expect(current.value).toBe(42)
    expect(isAnimating.value).toBe(false)
    expect(requestAnimationFrame).not.toHaveBeenCalled()
    scope.stop()
  })

  it('eases from the old value to the new one with easeOutCubic and lands exactly on the target', async () => {
    const { source, current, isAnimating, scope } = setup(0)
    source.value = 100
    await nextTick()
    expect(isAnimating.value).toBe(true)
    expect(current.value).toBe(0)

    frame(1000) // 第一帧确定起点
    expect(current.value).toBe(0)
    frame(1250) // 一半时长
    expect(current.value).toBeCloseTo(100 * easeOutCubic(0.5))
    expect(current.value).toBeGreaterThan(50) // ease-out：前半程走得更快
    frame(1500)
    expect(current.value).toBe(100)
    expect(isAnimating.value).toBe(false)
    expect(queue.size).toBe(0)
    scope.stop()
  })

  it('jumps straight to the target when the user prefers reduced motion', async () => {
    reducedMotion = true
    const { source, current, isAnimating, scope } = setup(10)
    source.value = 20
    await nextTick()
    expect(current.value).toBe(20)
    expect(isAnimating.value).toBe(false)
    expect(requestAnimationFrame).not.toHaveBeenCalled()
    scope.stop()
  })

  it('jumps straight to the target while the page is hidden, and finishes if hidden mid-animation', async () => {
    visibility = 'hidden'
    const { source, current, isAnimating, scope } = setup(0)
    source.value = 50
    await nextTick()
    expect(current.value).toBe(50)
    expect(requestAnimationFrame).not.toHaveBeenCalled()

    visibility = 'visible'
    source.value = 80
    await nextTick()
    frame(0)
    frame(100)
    expect(isAnimating.value).toBe(true)
    visibility = 'hidden'
    document.dispatchEvent(new Event('visibilitychange'))
    expect(current.value).toBe(80)
    expect(isAnimating.value).toBe(false)
    expect(queue.size).toBe(0)
    scope.stop()
  })

  it('continues from the current frame when the target changes mid-animation', async () => {
    const { source, current, target, scope } = setup(0)
    source.value = 100
    await nextTick()
    frame(0)
    frame(250)
    const midway = current.value!
    expect(midway).toBeGreaterThan(0)
    expect(midway).toBeLessThan(100)

    source.value = 200
    await nextTick()
    expect(target.value).toBe(200)
    expect(queue.size).toBe(1) // 旧帧已取消，只剩新动画的一帧
    frame(300) // 新动画起点：仍停在中途值，不会跳回 0 或 100
    expect(current.value).toBe(midway)
    frame(550)
    expect(current.value).toBeCloseTo(midway + (200 - midway) * easeOutCubic(0.5))
    frame(800)
    expect(current.value).toBe(200)
    scope.stop()
  })

  it('treats null/undefined/NaN as "no value" without animating, and recovers by jumping', async () => {
    const { source, current, target, isAnimating, scope } = setup(null)
    expect(current.value).toBeNull()

    source.value = 30
    await nextTick()
    expect(current.value).toBe(30) // 从无值恢复：直接显示，不从 0 滚动
    expect(isAnimating.value).toBe(false)

    source.value = Number.NaN
    await nextTick()
    expect(current.value).toBeNull()
    expect(target.value).toBeNull()

    source.value = undefined
    await nextTick()
    expect(current.value).toBeNull()
    expect(requestAnimationFrame).not.toHaveBeenCalled()
    scope.stop()
  })

  it('stops a running animation when the value becomes invalid', async () => {
    const { source, current, isAnimating, scope } = setup(0)
    source.value = 10
    await nextTick()
    frame(0)
    source.value = null
    await nextTick()
    expect(current.value).toBeNull()
    expect(isAnimating.value).toBe(false)
    expect(queue.size).toBe(0)
    scope.stop()
  })

  it('cancels the pending frame and visibility listener when the scope is disposed', async () => {
    const removeListener = vi.spyOn(document, 'removeEventListener')
    const { source, scope } = setup(0)
    source.value = 100
    await nextTick()
    frame(0)
    expect(queue.size).toBe(1)
    scope.stop()
    expect(cancelAnimationFrame).toHaveBeenCalled()
    expect(queue.size).toBe(0)
    expect(removeListener).toHaveBeenCalledWith('visibilitychange', expect.any(Function))
  })

  it('can count up from zero on mount', () => {
    const scope = effectScope()
    const { current, isAnimating } = scope.run(() => useAnimatedNumber(ref(10), { animateOnMount: true }))!
    expect(current.value).toBe(0)
    expect(isAnimating.value).toBe(true)
    frame(0)
    frame(500)
    expect(current.value).toBe(10)
    scope.stop()
  })
})

describe('AnimatedNumber', () => {
  const Host = defineComponent({
    props: { value: { type: Number, default: null } },
    setup(props) {
      return () => h(AnimatedNumber, { value: props.value, format: (n: number) => `$${n.toFixed(2)}` })
    }
  })

  it('renders only the final value at rest, and hides per-frame digits from screen readers while animating', async () => {
    const wrapper = mount(Host, { props: { value: 1 } })
    expect(wrapper.text()).toBe('$1.00')
    expect(wrapper.find('[aria-hidden="true"]').exists()).toBe(false)

    await wrapper.setProps({ value: 3 })
    frame(0)
    frame(250)
    await nextTick()
    const visual = wrapper.get('[aria-hidden="true"]')
    expect(visual.text()).not.toBe('$3.00')
    expect(wrapper.get('.sr-only').text()).toBe('$3.00')

    frame(500)
    await nextTick()
    expect(wrapper.text()).toBe('$3.00')
    expect(wrapper.find('.sr-only').exists()).toBe(false)

    wrapper.unmount()
    expect(queue.size).toBe(0)
  })

  it('shows the placeholder for missing values and supports decimals/prefix/suffix', () => {
    expect(mount(AnimatedNumber, { props: { value: null } }).text()).toBe('—')
    expect(mount(AnimatedNumber, { props: { value: Number.NaN, placeholder: '-' } }).text()).toBe('-')
    const text = mount(AnimatedNumber, { props: { value: 12.5, decimals: 1, prefix: '≈', suffix: '%' } }).text()
    expect(text).toMatch(/^≈12[.,]5%$/)
  })
})

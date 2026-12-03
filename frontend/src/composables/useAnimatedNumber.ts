import { getCurrentScope, onScopeDispose, readonly, ref, toValue, watch, type MaybeRefOrGetter, type Ref } from 'vue'

export interface UseAnimatedNumberOptions {
  /** 动画时长（毫秒），默认 500 */
  duration?: number
  /** 缓动函数，输入/输出均为 0~1，默认 easeOutCubic */
  easing?: (t: number) => number
  /** 首次挂载时是否从 0 滚动到初始值，默认 false（直接显示初始值） */
  animateOnMount?: boolean
}

export interface UseAnimatedNumberReturn {
  /** 当前帧的显示值；源值不是有限数字（null/undefined/NaN/Infinity）时为 null */
  current: Readonly<Ref<number | null>>
  /** 动画终点（最近一次有效的源值）；源值无效时为 null */
  target: Readonly<Ref<number | null>>
  /** 是否正在逐帧过渡。可读文本（屏幕阅读器）应只在 false 时跟随 current，或始终读 target */
  isAnimating: Readonly<Ref<boolean>>
  /** 立即结束动画并跳到终点 */
  finish: () => void
}

export const easeOutCubic = (t: number): number => 1 - Math.pow(1 - t, 3)

const DEFAULT_DURATION = 500

function toFiniteNumber(value: unknown): number | null {
  return typeof value === 'number' && Number.isFinite(value) ? value : null
}

function prefersReducedMotion(): boolean {
  return (
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches
  )
}

function isDocumentHidden(): boolean {
  return typeof document !== 'undefined' && document.visibilityState === 'hidden'
}

/**
 * 数字变化过渡：源值变化时用 requestAnimationFrame 从当前显示值缓动到新值。
 *
 * - 系统开启「减少动态效果」、页面不可见、或运行环境没有 rAF 时直接跳到目标值；
 *   动画途中页面被切到后台也立即跳到终点（后台 rAF 会暂停，回来时不再补播）。
 * - 目标值中途变化：从当前帧的显示值继续缓动到新目标，不会先跳回旧终点。
 * - 源值为 null/undefined/NaN/Infinity 时 current 为 null，且不做动画；恢复为有效值时直接显示，不从 0 滚动。
 * - 所在作用域（组件）卸载时取消未完成的帧。
 */
export function useAnimatedNumber(
  source: MaybeRefOrGetter<number | null | undefined>,
  options: UseAnimatedNumberOptions = {}
): UseAnimatedNumberReturn {
  const duration = Math.max(0, options.duration ?? DEFAULT_DURATION)
  const easing = options.easing ?? easeOutCubic

  const initial = toFiniteNumber(toValue(source))
  const target = ref<number | null>(initial)
  const current = ref<number | null>(initial)
  const isAnimating = ref(false)

  let frameId: number | null = null
  let from = 0
  let startTime: number | null = null
  let listeningVisibility = false

  function onVisibilityChange() {
    if (isDocumentHidden()) finish()
  }

  function setVisibilityListener(on: boolean) {
    if (typeof document === 'undefined' || on === listeningVisibility) return
    listeningVisibility = on
    if (on) document.addEventListener('visibilitychange', onVisibilityChange)
    else document.removeEventListener('visibilitychange', onVisibilityChange)
  }

  function cancelFrame() {
    if (frameId !== null) {
      cancelAnimationFrame(frameId)
      frameId = null
    }
  }

  function stop() {
    cancelFrame()
    startTime = null
    isAnimating.value = false
    setVisibilityListener(false)
  }

  function finish() {
    stop()
    current.value = target.value
  }

  function step(timestamp: number) {
    frameId = null
    const to = target.value
    if (to === null) {
      finish()
      return
    }
    // 起点取第一帧的时间戳：与后续帧同一时钟，也不依赖 performance.now 是否可用
    if (startTime === null) startTime = timestamp
    const progress = duration > 0 ? Math.min(1, (timestamp - startTime) / duration) : 1
    if (progress >= 1) {
      finish()
      return
    }
    current.value = from + (to - from) * easing(progress)
    frameId = requestAnimationFrame(step)
  }

  function animateTo(to: number | null) {
    target.value = to
    const start = current.value
    const canAnimate =
      to !== null &&
      start !== null &&
      start !== to &&
      duration > 0 &&
      typeof requestAnimationFrame === 'function' &&
      !prefersReducedMotion() &&
      !isDocumentHidden()

    if (!canAnimate) {
      finish()
      return
    }

    // 中途改目标：从当前显示值重新起算，时长重新计时
    cancelFrame()
    from = start
    startTime = null
    isAnimating.value = true
    setVisibilityListener(true)
    frameId = requestAnimationFrame(step)
  }

  // getter 返回原始值，只有数值真正变化（含有效 ↔ 无效）时才触发
  watch(() => toFiniteNumber(toValue(source)), animateTo)

  if (options.animateOnMount && initial !== null && initial !== 0) {
    current.value = 0
    animateTo(initial)
  }

  if (getCurrentScope()) {
    onScopeDispose(stop)
  }

  return {
    current: readonly(current),
    target: readonly(target),
    isAnimating: readonly(isAnimating),
    finish
  }
}

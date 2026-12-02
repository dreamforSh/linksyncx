import { computed, getCurrentScope, nextTick, onScopeDispose, ref, toValue, watch, type MaybeRefOrGetter, type Ref } from 'vue'
import { computeDropdownPlacement, type DropdownTriggerBox } from '@/utils/dropdownPlacement'

export interface UseDropdownPlacementOptions {
  /** Whether the panel is open; listeners only live while it is. */
  open: Ref<boolean>
  /** Element the panel hangs from (its bounding box is measured). */
  trigger: Ref<HTMLElement | null | undefined>
  /** The teleported panel itself, for measuring its natural height. */
  panel: Ref<HTMLElement | null | undefined>
  minWidth?: MaybeRefOrGetter<number>
  /** See computeDropdownPlacement: 'min' lets the panel grow wider than the trigger. */
  widthMode?: 'fixed' | 'min'
  zIndex?: number | string
  /** Upper bound for the panel's max-height (px); the room next to the trigger still wins when smaller. */
  maxHeightCap?: MaybeRefOrGetter<number | undefined>
  /**
   * Called when the trigger has been scrolled completely out of the viewport while open, so a
   * fixed panel is not left floating over unrelated content. Typically closes the dropdown.
   */
  onTriggerHidden?: () => void
}

/**
 * Positions a dropdown panel teleported to <body> next to its trigger: flips above when there is
 * no room below, clamps the height to the available room, stays inside the viewport horizontally
 * and follows the trigger on scroll/resize (at most once per animation frame).
 *
 * The first frame is placed from the trigger box alone; the natural panel height is measured right
 * after it mounts (before paint) and the placement is corrected in the same tick, so the panel never
 * visibly jumps.
 */
export function useDropdownPlacement(options: UseDropdownPlacementOptions) {
  const { open, trigger, panel } = options
  const triggerBox = ref<DropdownTriggerBox | null>(null)
  const viewport = ref({ width: 0, height: 0 })
  const naturalHeight = ref(0)
  /** While true the panel renders without max-height so its natural height can be measured. */
  const measuring = ref(false)
  let frame = 0
  let listening = false

  const placement = computed(() =>
    triggerBox.value
      ? computeDropdownPlacement({
          trigger: triggerBox.value,
          viewport: viewport.value,
          panelHeight: naturalHeight.value,
          minWidth: toValue(options.minWidth) ?? 200,
          widthMode: options.widthMode ?? 'fixed'
        })
      : null
  )

  const side = computed<'top' | 'bottom'>(() => placement.value?.placement ?? 'bottom')

  const style = computed(() => {
    const result: Record<string, string> = { position: 'fixed', zIndex: String(options.zIndex ?? 100000020) }
    const value = placement.value
    if (!value) return result
    result.left = `${value.left}px`
    if ((options.widthMode ?? 'fixed') === 'min') {
      result.minWidth = `${value.width}px`
      result.maxWidth = `${value.maxWidth}px`
    } else {
      result.width = `${value.width}px`
    }
    if (value.placement === 'top') result.bottom = `${value.bottom}px`
    else result.top = `${value.top}px`
    if (!measuring.value) {
      const cap = toValue(options.maxHeightCap)
      result.maxHeight = `${cap ? Math.min(cap, value.maxHeight) : value.maxHeight}px`
    }
    return result
  })

  const measureTrigger = () => {
    const el = trigger.value
    if (!el) return
    const rect = el.getBoundingClientRect()
    viewport.value = { width: window.innerWidth, height: window.innerHeight }
    triggerBox.value = { top: rect.top, bottom: rect.bottom, left: rect.left, width: rect.width }
    if (options.onTriggerHidden && open.value && (rect.bottom < 0 || rect.top > viewport.value.height)) {
      options.onTriggerHidden()
    }
  }

  const measurePanel = () => {
    naturalHeight.value = panel.value?.offsetHeight ?? 0
    measuring.value = false
  }

  /** Re-measures the panel's natural height, e.g. after its content changed size. */
  const remeasure = () => {
    if (!open.value) return
    measureTrigger()
    measuring.value = true
    nextTick(measurePanel)
  }

  const schedule = (task: () => void) => {
    if (frame) return
    frame = requestAnimationFrame(() => {
      frame = 0
      task()
    })
  }

  const handleScroll = (event: Event) => {
    // Scrolling inside the panel (its option list) does not move the trigger.
    if (event.target instanceof Node && panel.value?.contains(event.target)) return
    schedule(measureTrigger)
  }

  const handleResize = () => schedule(remeasure)

  const addListeners = () => {
    if (listening) return
    listening = true
    window.addEventListener('scroll', handleScroll, { capture: true, passive: true })
    window.addEventListener('resize', handleResize)
  }

  const removeListeners = () => {
    if (frame) {
      cancelAnimationFrame(frame)
      frame = 0
    }
    if (!listening) return
    listening = false
    window.removeEventListener('scroll', handleScroll, { capture: true })
    window.removeEventListener('resize', handleResize)
  }

  // 'sync' so the trigger is measured before the panel's first render reads the style.
  watch(
    open,
    (value) => {
      if (!value) {
        removeListeners()
        return
      }
      measureTrigger()
      measuring.value = true
      addListeners()
    },
    { flush: 'sync', immediate: true }
  )

  // Measure the natural height once the panel element is actually in the DOM. A nextTick queued
  // from the sync watcher above can run before the render flush (the panel is not mounted yet,
  // so it would measure 0 and never flip); a post-flush watcher on the element cannot.
  watch(
    () => panel.value,
    (el) => {
      if (el && open.value) measurePanel()
    },
    { flush: 'post' }
  )

  if (getCurrentScope()) onScopeDispose(removeListeners)

  return { placement, side, style, measuring, update: measureTrigger, remeasure }
}

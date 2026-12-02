import { getCurrentScope, onScopeDispose, watch, type Ref } from 'vue'

type MaybeElementRef = Ref<HTMLElement | null | undefined>

export interface UseDropdownDismissOptions {
  /** Elements that count as "inside" (trigger wrapper, teleported panel, …). */
  inside: MaybeElementRef[]
  /** Element to focus after an Escape close (usually the trigger button). */
  returnFocus?: MaybeElementRef
  /** Defaults to setting `open` to false. */
  onClose?: () => void
}

/**
 * Closes a dropdown on a click outside it or on Escape, with listeners that only live while it
 * is open (so dozens of closed dropdowns on a page cost nothing per click).
 *
 * Both listeners use the capture phase: BaseDialog stops click propagation inside the modal and
 * closes on a bubbling Escape, so a dropdown inside a dialog must see the click first, and its
 * Escape must close only the dropdown, never the dialog around it.
 */
export function useDropdownDismiss(open: Ref<boolean>, options: UseDropdownDismissOptions) {
  const close = () => {
    if (options.onClose) options.onClose()
    else open.value = false
  }

  const isInside = (target: EventTarget | null) =>
    target instanceof Node && options.inside.some((el) => el.value?.contains(target))

  const handleClick = (event: MouseEvent) => {
    if (!open.value || isInside(event.target)) return
    close()
  }

  const handleKeydown = (event: KeyboardEvent) => {
    if (event.key !== 'Escape' || !open.value) return
    event.stopPropagation()
    // Escape cancels an IME composition first.
    if (event.isComposing) return
    event.preventDefault()
    close()
    options.returnFocus?.value?.focus()
  }

  let listening = false
  const add = () => {
    if (listening) return
    listening = true
    document.addEventListener('click', handleClick, true)
    document.addEventListener('keydown', handleKeydown, true)
  }
  const remove = () => {
    if (!listening) return
    listening = false
    document.removeEventListener('click', handleClick, true)
    document.removeEventListener('keydown', handleKeydown, true)
  }

  watch(open, (value) => (value ? add() : remove()), { immediate: true, flush: 'sync' })
  if (getCurrentScope()) onScopeDispose(remove)

  return { close }
}

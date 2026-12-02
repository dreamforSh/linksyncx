export interface DropdownTriggerBox {
  top: number
  bottom: number
  left: number
  width: number
}

export interface DropdownPlacementInput {
  trigger: DropdownTriggerBox
  viewport: { width: number; height: number }
  /** Natural (unclamped) height of the open panel; 0 when not measured yet. */
  panelHeight: number
  /** Narrowest width the panel may take; the trigger width wins when it is wider. */
  minWidth?: number
  /**
   * 'fixed' (default): the panel is exactly `width` wide.
   * 'min': `width` is a floor and the panel may grow up to `maxWidth` to fit long labels.
   */
  widthMode?: 'fixed' | 'min'
}

export interface DropdownPlacement {
  placement: 'top' | 'bottom'
  /** Distance from the viewport top (bottom placement). */
  top?: number
  /** Distance from the viewport bottom (top placement). */
  bottom?: number
  left: number
  width: number
  /** Widest the panel may grow from `left` without leaving the viewport. */
  maxWidth: number
  /** Room on the chosen side; the option list scrolls within it. */
  maxHeight: number
}

export const DROPDOWN_GAP = 4
export const DROPDOWN_VIEWPORT_MARGIN = 8
const MIN_PANEL_HEIGHT = 160

/**
 * Places a panel teleported to <body> (position: fixed) under its trigger. It flips above when it
 * does not fit below and there is more room above, and clamps the height to the room it gets.
 * Horizontally it starts at the trigger's left edge and slides left just enough to stay inside
 * the viewport, so a trigger near the right edge never squeezes the panel.
 */
export function computeDropdownPlacement({
  trigger,
  viewport,
  panelHeight,
  minWidth = 200,
  widthMode = 'fixed'
}: DropdownPlacementInput): DropdownPlacement {
  const margin = DROPDOWN_VIEWPORT_MARGIN
  const spaceBelow = viewport.height - trigger.bottom - DROPDOWN_GAP - margin
  const spaceAbove = trigger.top - DROPDOWN_GAP - margin
  const placement = panelHeight > spaceBelow && spaceAbove > spaceBelow ? 'top' : 'bottom'
  const maxHeight = Math.max(MIN_PANEL_HEIGHT, Math.floor(placement === 'top' ? spaceAbove : spaceBelow))
  const usableWidth = Math.max(0, viewport.width - margin * 2)
  const width = Math.min(Math.max(trigger.width, minWidth), usableWidth)
  const left = Math.max(margin, Math.min(trigger.left, viewport.width - margin - width))
  const maxWidth = widthMode === 'min' ? Math.max(width, viewport.width - margin - left) : width
  return placement === 'top'
    ? { placement, bottom: viewport.height - trigger.top + DROPDOWN_GAP, left, width, maxWidth, maxHeight }
    : { placement, top: trigger.bottom + DROPDOWN_GAP, left, width, maxWidth, maxHeight }
}

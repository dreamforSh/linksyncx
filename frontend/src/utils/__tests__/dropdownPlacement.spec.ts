import { describe, expect, it } from 'vitest'
import { computeDropdownPlacement } from '@/utils/dropdownPlacement'

const viewport = { width: 1280, height: 800 }
const trigger = (top: number, left = 100, width = 240) => ({ top, bottom: top + 40, left, width })

describe('computeDropdownPlacement', () => {
  it('opens below and clamps its height to the room below', () => {
    const p = computeDropdownPlacement({ trigger: trigger(100), viewport, panelHeight: 300 })
    expect(p).toMatchObject({ placement: 'bottom', top: 144, left: 100, width: 240, maxWidth: 240 })
    expect(p.maxHeight).toBe(800 - 140 - 4 - 8)
  })

  it('flips above when the panel does not fit below and there is more room above', () => {
    const p = computeDropdownPlacement({ trigger: trigger(700), viewport, panelHeight: 300 })
    expect(p).toMatchObject({ placement: 'top', bottom: 800 - 700 + 4 })
    expect(p.maxHeight).toBe(700 - 4 - 8)
  })

  it('in min-width mode lets the panel grow to the right edge but never below the trigger width', () => {
    const p = computeDropdownPlacement({ trigger: trigger(100, 1000, 120), viewport, panelHeight: 100, minWidth: 200, widthMode: 'min' })
    expect(p.width).toBe(200)
    expect(p.left).toBe(1000)
    expect(p.maxWidth).toBe(1280 - 8 - 1000)
  })

  it('slides left instead of squeezing near the right edge, and fits narrow phones', () => {
    const near = computeDropdownPlacement({ trigger: trigger(100, 1200, 60), viewport, panelHeight: 100, minWidth: 200 })
    expect(near).toMatchObject({ left: 1280 - 8 - 200, width: 200 })
    const phone = computeDropdownPlacement({ trigger: trigger(100, 20, 400), viewport: { width: 360, height: 640 }, panelHeight: 100 })
    expect(phone).toMatchObject({ left: 8, width: 344 })
  })
})

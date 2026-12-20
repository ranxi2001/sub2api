import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import PlazaScrollArea from '../PlazaScrollArea.vue'

enableAutoUnmount(afterEach)
afterEach(() => { vi.unstubAllGlobals() })

async function render(slim = false) {
  let measure!: () => void
  const observe = vi.fn()
  vi.stubGlobal('ResizeObserver', class {
    constructor(callback: () => void) { measure = callback }
    observe = observe
    disconnect() {}
  })
  const wrapper = mount(PlazaScrollArea, { attachTo: document.body, props: { label: 'Prices', slim } })
  const viewport = wrapper.get<HTMLElement>('[data-plaza-scroll]')
  const track = wrapper.get<HTMLElement>('[role="scrollbar"]')
  const thumb = wrapper.get<HTMLElement>('[data-plaza-thumb]').element
  // jsdom has no layout or native scroll bounds.
  const size = { height: 200, content: 800 }
  let top = 0
  Object.defineProperties(viewport.element, {
    clientHeight: { get: () => size.height },
    scrollHeight: { get: () => size.content },
    scrollTop: { get: () => top, set: (y: number) => { top = Math.max(0, Math.min(y, size.content - size.height)) } }
  })
  measure()
  await nextTick()
  return { viewport, track, thumb, size, measure, observe }
}

describe('PlazaScrollArea', () => {
  it('shows the scrollbar before interaction and tracks content, viewport and scroll changes', async () => {
    const { viewport, track, thumb, size, measure, observe } = await render()
    expect(observe).toHaveBeenCalledWith(viewport.element)
    expect(observe).toHaveBeenCalledWith(viewport.element.firstElementChild)
    expect(track.isVisible()).toBe(true)
    expect(track.attributes('aria-controls')).toBe(viewport.element.id)
    expect(track.attributes('aria-orientation')).toBe('vertical')
    expect(thumb.style.height).toBe('25%')
    viewport.element.scrollTop = 300
    await viewport.trigger('scroll')
    expect(track.attributes('aria-valuenow')).toBe('50')
    expect(thumb.style.top).toBe('50%')
    size.content = 1600
    measure()
    await nextTick()
    expect(thumb.style.height).toBe('12.5%')
    expect(track.attributes('aria-valuenow')).toBe('21')
    size.height = 1600
    measure()
    await nextTick()
    expect(track.isVisible()).toBe(false)
  })

  it('scrolls the filter under the pointer and hands the wheel back at its edges', async () => {
    const { viewport, track, size, measure } = await render(true)
    function wheel(deltaY: number, ctrlKey = false) {
      const event = new WheelEvent('wheel', { deltaY, ctrlKey, cancelable: true })
      track.element.dispatchEvent(event)
      return event.defaultPrevented
    }
    expect(viewport.attributes('tabindex')).toBe('0')
    expect(wheel(-40)).toBe(false)
    expect(wheel(40, true)).toBe(false)
    expect(wheel(40)).toBe(true)
    expect(viewport.element.scrollTop).toBe(40)
    viewport.element.scrollTop = size.content - size.height
    expect(wheel(40)).toBe(false)
    size.content = size.height
    measure()
    await nextTick()
    expect(track.isVisible()).toBe(false)
    expect(viewport.attributes('tabindex')).toBeUndefined()
  })

  it('handles arrows, pages and boundaries without intercepting unrelated keys', async () => {
    const { viewport, track } = await render()
    for (const [key, top] of [
      ['ArrowDown', 48], ['PageDown', 248], ['ArrowUp', 200], ['End', 600], ['PageUp', 400], ['Home', 0], ['Tab', 0]
    ] as const) {
      const event = new KeyboardEvent('keydown', { key, cancelable: true })
      track.element.dispatchEvent(event)
      expect(event.defaultPrevented).toBe(key !== 'Tab')
      expect(viewport.element.scrollTop).toBe(top)
    }
  })

  it('preserves the grab offset and ignores other pointers and moves after release', async () => {
    const { viewport, track, thumb } = await render()
    track.element.setPointerCapture = vi.fn()
    track.element.getBoundingClientRect = () => new DOMRect(0, 10, 20, 200)
    thumb.getBoundingClientRect = () => new DOMRect(0, 10, 8, 50)
    Object.defineProperty(thumb, 'offsetHeight', { value: 50 })
    function pointer(type: string, clientY: number, pointerId = 1) {
      const event = new MouseEvent(type, { clientY })
      Object.defineProperty(event, 'pointerId', { value: pointerId })
      track.element.dispatchEvent(event)
    }
    pointer('pointerdown', 20)
    expect(track.element.setPointerCapture).toHaveBeenCalledWith(1)
    expect(viewport.element.scrollTop).toBe(0)
    pointer('pointermove', 95)
    expect(viewport.element.scrollTop).toBe(300)
    pointer('pointermove', 170, 2)
    expect(viewport.element.scrollTop).toBe(300)
    pointer('pointerup', 95)
    pointer('pointermove', 170)
    expect(viewport.element.scrollTop).toBe(300)
  })
})

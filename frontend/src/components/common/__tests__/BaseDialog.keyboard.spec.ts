import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { h, nextTick } from 'vue'
import BaseDialog from '../BaseDialog.vue'
import Select from '../Select.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

enableAutoUnmount(afterEach)
afterEach(() => { document.body.replaceChildren() })
const tab = (shiftKey = false) => document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', shiftKey, cancelable: true }))

describe('BaseDialog keyboard navigation', () => {
  it('wraps focus in both directions, skips disabled controls and restores the trigger', async () => {
    const trigger = document.createElement('button')
    document.body.append(trigger)
    trigger.focus()
    const wrapper = mount(BaseDialog, {
      attachTo: document.body,
      props: { show: true, title: 'Test', showCloseButton: false },
      slots: { default: '<button disabled>Disabled</button><div style="display:none"><button>Hidden</button></div><button tabindex="-2">Skipped</button><input id="first"><button id="last">Done</button>' }
    })
    await nextTick()
    const first = document.getElementById('first')!
    const last = document.getElementById('last')!
    expect(document.activeElement).toBe(first)
    tab(true)
    expect(document.activeElement).toBe(last)
    tab()
    expect(document.activeElement).toBe(first)
    await wrapper.setProps({ show: false })
    expect(document.activeElement).toBe(trigger)
    trigger.remove()
  })

  it('leaves IME Escape to the input method', async () => {
    const wrapper = mount(BaseDialog, { attachTo: document.body, props: { show: true, title: 'IME' } })
    await nextTick()
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', isComposing: true, cancelable: true }))
    expect(wrapper.emitted('close')).toBeUndefined()
  })

  it('keeps Tab in an informational dialog without controls', async () => {
    const wrapper = mount(BaseDialog, { attachTo: document.body, props: { show: true, title: 'Info', showCloseButton: false } })
    await nextTick()
    const panel = document.querySelector('.modal-content')!
    expect(document.activeElement).toBe(panel)
    tab()
    expect(document.activeElement).toBe(panel)
    wrapper.unmount()
  })

  it('returns a teleported Select Tab origin to the trigger and leaves Escape to the Select', async () => {
    const wrapper = mount(BaseDialog, {
      attachTo: document.body, props: { show: true, title: 'With Select' },
      slots: { default: () => [h(Select, { modelValue: 'one', searchable: true, options: [{ value: 'one', label: 'One' }] }), h('button', 'Next control')] }
    })
    await nextTick()
    const trigger = document.querySelector<HTMLButtonElement>('.select-trigger')!
    trigger.click()
    await nextTick()
    await nextTick()
    const search = document.querySelector<HTMLInputElement>('.select-search-input')!
    expect(document.activeElement).toBe(search)
    search.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true }))
    expect(document.activeElement).toBe(trigger)
    await nextTick()
    trigger.click()
    await nextTick()
    await nextTick()
    document.querySelector('.select-search-input')!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
    expect(wrapper.emitted('close')).toBeUndefined()
    expect(document.activeElement).toBe(trigger)
  })

  it('uses the highest zIndex even if a lower dialog opens later', async () => {
    const upper = mount(BaseDialog, { attachTo: document.body, props: { show: true, title: 'Upper', zIndex: 90 } })
    await nextTick()
    const upperControl = document.activeElement
    const lower = mount(BaseDialog, { attachTo: document.body, props: { show: true, title: 'Lower', zIndex: 60 } })
    await nextTick()
    expect(document.activeElement).toBe(upperControl)
    tab(true)
    expect(document.activeElement).toBe(upperControl)
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }))
    expect(upper.emitted('close')).toHaveLength(1)
    expect(lower.emitted('close')).toBeUndefined()
    await lower.setProps({ zIndex: 100 })
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }))
    expect(lower.emitted('close')).toHaveLength(1)
  })

  it('only traps the topmost dialog and returns to its parent control', async () => {
    const parent = mount(BaseDialog, { attachTo: document.body, props: { show: true, title: 'Parent' } })
    await nextTick()
    const parentControl = document.activeElement
    const child = mount(BaseDialog, { attachTo: document.body, props: { show: true, title: 'Child' } })
    await nextTick()
    const childControl = document.activeElement
    tab(true)
    expect(document.activeElement).toBe(childControl)
    await child.setProps({ show: false })
    expect(document.activeElement).toBe(parentControl)
    parent.unmount()
  })
})

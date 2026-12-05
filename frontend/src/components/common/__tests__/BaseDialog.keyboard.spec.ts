import { afterEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import BaseDialog from '../BaseDialog.vue'

enableAutoUnmount(afterEach)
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

  it('keeps Tab in an informational dialog without controls', async () => {
    const wrapper = mount(BaseDialog, { attachTo: document.body, props: { show: true, title: 'Info', showCloseButton: false } })
    await nextTick()
    const panel = document.querySelector('.modal-content')!
    expect(document.activeElement).toBe(panel)
    tab()
    expect(document.activeElement).toBe(panel)
    wrapper.unmount()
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

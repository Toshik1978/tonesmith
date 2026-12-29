import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, describe, expect, it } from 'vitest'
import { defineComponent, h, nextTick, ref } from 'vue'

import { installDialogPolyfill } from '../testing/dialogPolyfill'
import { setTwice } from '../testing/recipeClasses'
import { createToasts, toastsKey } from '../composables/useToasts'
import DetailDialog from './DetailDialog.vue'
import { buttonVariants } from './ui/button'
import ToastHost from './ToastHost.vue'

enableAutoUnmount(afterEach)

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())

const content =
  '<label>Note <input data-testid="first" /></label><button type="button" data-testid="last">Save</button>'

type Options = { open?: boolean }

function dialog(options: Options = {}) {
  return mount(DetailDialog, {
    attachTo: document.body,
    props: { open: options.open ?? true, title: 'Note details' },
    slots: { default: content },
  })
}

// press sends a key to the element and says whether the dialog left it alone (true) or took it over (false).
function press(element: Element, key: string, shiftKey = false) {
  const event = new KeyboardEvent('keydown', { key, shiftKey, bubbles: true, cancelable: true })
  element.dispatchEvent(event)

  return !event.defaultPrevented
}

describe('detail dialog', () => {
  it('is a modal dialog element that stays closed, and renders nothing, until it is opened', () => {
    const wrapper = dialog({ open: false })

    const element = wrapper.get('dialog').element
    expect(element.hasAttribute('open')).toBe(false)
    expect(wrapper.find('[data-testid="first"]').exists()).toBe(false)
  })

  it('shows its title and content in the modal when open, named by the title', () => {
    const wrapper = dialog()

    const element = wrapper.get('dialog')
    expect(element.element.hasAttribute('open')).toBe(true)
    const heading = element.get('h2')
    expect(heading.text()).toBe('Note details')
    expect(element.attributes('aria-labelledby')).toBe(heading.attributes('id'))
    expect(element.find('[data-testid="first"]').exists()).toBe(true)
  })

  it('opens and closes as its open prop changes', async () => {
    const wrapper = dialog({ open: false })

    await wrapper.setProps({ open: true })
    expect(wrapper.get('dialog').element.hasAttribute('open')).toBe(true)

    await wrapper.setProps({ open: false })
    expect(wrapper.get('dialog').element.hasAttribute('open')).toBe(false)
    expect(wrapper.find('[data-testid="first"]').exists()).toBe(false)
    expect(wrapper.emitted('update:open')).toBeUndefined()
  })

  it('asks to close from its close button, which has an accessible name', async () => {
    const wrapper = dialog()

    const button = wrapper.get('button[aria-label="Close"]')
    expect(button.attributes('type')).toBe('button')
    await button.trigger('click')

    expect(wrapper.emitted('update:open')).toEqual([[false]])
  })

  it('asks to close on Escape, which the browser reports as a cancel event, and leaves closing to its owner', async () => {
    const wrapper = dialog()
    const element = wrapper.get('dialog').element
    const cancel = new Event('cancel', { cancelable: true })

    element.dispatchEvent(cancel)

    expect(cancel.defaultPrevented).toBe(true)
    expect(wrapper.emitted('update:open')).toEqual([[false]])
    expect(element.hasAttribute('open')).toBe(true)
  })

  // A file input reports a choice that was cancelled by an event of the same name, which bubbles.
  it('stays open when the choice of a file in it is cancelled', () => {
    const wrapper = dialog()

    wrapper
      .get('[data-testid="first"]')
      .element.dispatchEvent(new Event('cancel', { bubbles: true }))

    expect(wrapper.emitted('update:open')).toBeUndefined()
  })

  it('asks to close when the backdrop is clicked, but not when the dialog content is', async () => {
    const wrapper = dialog()
    const element = wrapper.get('dialog')

    await wrapper.get('[data-testid="first"]').trigger('pointerdown')
    await wrapper.get('[data-testid="first"]').trigger('click')
    expect(wrapper.emitted('update:open')).toBeUndefined()

    await element.trigger('pointerdown')
    await element.trigger('click')
    expect(wrapper.emitted('update:open')).toEqual([[false]])
  })

  it('does not close when a press inside the content is released on the backdrop, as when selecting text', async () => {
    const wrapper = dialog()
    const element = wrapper.get('dialog')

    await wrapper.get('[data-testid="first"]').trigger('pointerdown')
    await element.trigger('click')

    expect(wrapper.emitted('update:open')).toBeUndefined()
  })

  it('asks to close when the browser closes it by itself', () => {
    const wrapper = dialog()
    const element = wrapper.get('dialog').element

    // A browser removes the open attribute before it reports the close.
    element.removeAttribute('open')
    element.dispatchEvent(new Event('close'))

    expect(wrapper.emitted('update:open')).toEqual([[false]])
  })

  it('ignores a late close event of an earlier showing while it is open', () => {
    const wrapper = dialog()

    wrapper.get('dialog').element.dispatchEvent(new Event('close'))

    expect(wrapper.emitted('update:open')).toBeUndefined()
  })

  it('returns the focus to the opener when it is removed while open', async () => {
    const opener = document.createElement('button')
    document.body.append(opener)
    opener.focus()
    const wrapper = dialog({ open: false })
    await wrapper.setProps({ open: true })

    wrapper.unmount()

    expect(document.activeElement).toBe(opener)
    opener.remove()
  })

  it('moves focus into the dialog when it opens and back to the opener when it closes', async () => {
    const opener = document.createElement('button')
    document.body.append(opener)
    opener.focus()
    const wrapper = dialog({ open: false })

    await wrapper.setProps({ open: true })
    expect(wrapper.get('dialog').element.contains(document.activeElement)).toBe(true)

    await wrapper.setProps({ open: false })
    expect(document.activeElement).toBe(opener)
    opener.remove()
  })

  it('returns focus to the opener when Escape closes it through its owner', async () => {
    const Host = defineComponent({
      setup() {
        const open = ref(false)

        return () => [
          h('button', { id: 'opener', onClick: () => (open.value = true) }, 'Open'),
          h(
            DetailDialog,
            {
              open: open.value,
              'onUpdate:open': (value: boolean) => (open.value = value),
              title: 'T',
            },
            () => h('button', 'Inside'),
          ),
        ]
      },
    })
    const wrapper = mount(Host, { attachTo: document.body })
    const opener = wrapper.get<HTMLButtonElement>('#opener')
    opener.element.focus()

    await opener.trigger('click')
    expect(wrapper.get('dialog').element.hasAttribute('open')).toBe(true)
    expect(wrapper.get('dialog').element.contains(document.activeElement)).toBe(true)

    wrapper.get('dialog').element.dispatchEvent(new Event('cancel', { cancelable: true }))
    await nextTick()

    expect(wrapper.get('dialog').element.hasAttribute('open')).toBe(false)
    expect(document.activeElement).toBe(opener.element)
  })

  describe('focus trap', () => {
    it('wraps Tab from the last control to the first, and Shift+Tab from the first to the last', () => {
      const wrapper = dialog()
      const element = wrapper.get('dialog').element
      const close = element.querySelector<HTMLElement>('button[aria-label="Close"]')!
      const last = element.querySelector<HTMLElement>('[data-testid="last"]')!

      last.focus()
      expect(press(last, 'Tab')).toBe(false)
      expect(document.activeElement).toBe(close)

      expect(press(close, 'Tab', true)).toBe(false)
      expect(document.activeElement).toBe(last)
    })

    it.each([
      ['hidden', '<button type="button" data-testid="last" hidden>Save</button>'],
      ['inert', '<div inert><button type="button" data-testid="last">Save</button></div>'],
    ])('skips a control that is %s at the end', (_, last) => {
      const wrapper = mount(DetailDialog, {
        attachTo: document.body,
        props: { open: true, title: 'Note details' },
        slots: { default: `<input data-testid="first" />${last}` },
      })
      const element = wrapper.get('dialog').element
      const close = element.querySelector<HTMLElement>('button[aria-label="Close"]')!
      const first = element.querySelector<HTMLElement>('[data-testid="first"]')!

      first.focus()

      // The first input is now the last control that can be reached; Tab wraps to the close button.
      expect(press(first, 'Tab')).toBe(false)
      expect(document.activeElement).toBe(close)
      expect(press(close, 'Tab', true)).toBe(false)
      expect(document.activeElement).toBe(first)
    })

    it('leaves Tab alone between the first and last controls', () => {
      const wrapper = dialog()
      const input = wrapper.get<HTMLInputElement>('[data-testid="first"]').element

      input.focus()

      expect(press(input, 'Tab')).toBe(true)
      expect(press(input, 'Tab', true)).toBe(true)
    })

    it('ignores other keys', () => {
      const wrapper = dialog()
      const last = wrapper.get<HTMLElement>('[data-testid="last"]').element

      last.focus()

      expect(press(last, 'a')).toBe(true)
    })
  })

  describe('size', () => {
    it('fills the screen below the sm breakpoint and is large, with a scrolling body, above it', () => {
      const wrapper = dialog()

      const box = wrapper.get('[data-dialog-box]')
      expect(box.classes()).toEqual(expect.arrayContaining(['h-dvh', 'w-full']))
      expect(box.classes()).toEqual(
        expect.arrayContaining(['sm:h-[90dvh]', 'sm:max-w-5xl', 'sm:rounded-lg', 'sm:border-x']),
      )
      // While it fills the screen it has no corners and no border at its sides.
      expect(box.classes().filter((name) => /^(rounded|border$|border-x)/.test(name))).toEqual([])
      expect(wrapper.get('[data-dialog-body]').classes()).toContain('overflow-y-auto')
    })
  })

  describe('look', () => {
    it('is that of the design system, without a class of DaisyUI or a shadow', () => {
      const wrapper = dialog()

      const element = wrapper.get('dialog')
      expect(element.classes()).not.toContain('modal')
      expect(wrapper.get('h2').classes()).toContain('title-section')
      expect(wrapper.get('button[aria-label="Close"]').classes()).toEqual(
        buttonVariants({ variant: 'ghost', size: 'icon' }).split(' '),
      )
      const box = wrapper.get('[data-dialog-box]')
      expect(box.classes()).toContain('bg-background')
      expect(box.classes().filter((name) => name.includes('shadow'))).toEqual([])
      expect(setTwice(element.attributes('class')!)).toEqual([])
      expect(setTwice(box.attributes('class')!)).toEqual([])
    })
  })

  describe('toasts', () => {
    // While the dialog is modal the rest of the page is inert, so the toasts must be shown inside the dialog.
    function pageWithDialog(open: boolean) {
      const toasts = createToasts()
      const Page = (props: { open: boolean }) => [
        h(ToastHost),
        h(DetailDialog, { open: props.open, title: 'T' }, () => h('button', 'Inside')),
      ]
      const wrapper = mount(Page, {
        attachTo: document.body,
        props: { open },
        global: { provide: { [toastsKey as symbol]: toasts } },
      })

      return { wrapper, toasts }
    }

    it('shows a toast pushed while the dialog is open inside the dialog, and in the page again after it closes', async () => {
      const { wrapper, toasts } = pageWithDialog(false)
      const element = wrapper.get('dialog').element

      await wrapper.setProps({ open: true })
      toasts.success('Saved')
      await nextTick()

      expect(element.querySelector('[aria-live="polite"]')?.textContent).toContain('Saved')
      expect(element.querySelector('[data-toast] button')).not.toBeNull()

      await wrapper.setProps({ open: false })
      await nextTick()

      expect(element.querySelector('[aria-live="polite"]')).toBeNull()
      expect(document.querySelector('[aria-live="polite"]')?.textContent).toContain('Saved')
    })

    it('lets go of the toasts when it is removed while open', async () => {
      const { wrapper, toasts } = pageWithDialog(true)
      expect(toasts.target.value).not.toBeNull()

      wrapper.unmount()

      expect(toasts.target.value).toBeNull()
    })

    it('gives the toasts back to the page when the browser closed the dialog by itself', async () => {
      const { wrapper, toasts } = pageWithDialog(true)
      const element = wrapper.get('dialog').element
      element.removeAttribute('open')

      await wrapper.setProps({ open: false })

      expect(toasts.target.value).toBeNull()
    })

    it('keeps Tab inside the dialog across a toast, whose dismiss button is the last control', async () => {
      const { wrapper, toasts } = pageWithDialog(true)
      toasts.error('Could not save')
      await nextTick()

      const dismiss = wrapper.get<HTMLElement>('dialog [data-toast] button').element
      const close = wrapper.get<HTMLElement>('dialog button[aria-label="Close"]').element
      dismiss.focus()

      expect(press(dismiss, 'Tab')).toBe(false)
      expect(document.activeElement).toBe(close)
    })
  })
})

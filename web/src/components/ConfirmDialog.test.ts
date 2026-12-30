import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, describe, expect, it } from 'vitest'

import { installDialogPolyfill } from '../testing/dialogPolyfill'
import { setTwice } from '../testing/recipeClasses'
import ConfirmDialog from './ConfirmDialog.vue'
import { buttonVariants } from './ui/button'

enableAutoUnmount(afterEach)

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())

function question(open = true) {
  return mount(ConfirmDialog, {
    attachTo: document.body,
    props: { open, title: 'Delete this role?', confirm: 'Delete role' },
    slots: { default: '<p>Its achievements are deleted with it.</p>' },
  })
}

const recipe = (options: Parameters<typeof buttonVariants>[0]) => buttonVariants(options).split(' ')

describe('confirm dialog', () => {
  it('renders nothing until it is opened', () => {
    const wrapper = question(false)

    expect(wrapper.get('dialog').element.hasAttribute('open')).toBe(false)
    expect(wrapper.find('button').exists()).toBe(false)
  })

  it('is a modal question, named by its title and described by its text', () => {
    const wrapper = question()

    const dialog = wrapper.get('dialog')
    expect(dialog.element.hasAttribute('open')).toBe(true)
    expect(dialog.attributes('role')).toBe('alertdialog')
    expect(wrapper.get(`[id="${dialog.attributes('aria-labelledby')}"]`).text()).toBe(
      'Delete this role?',
    )
    expect(wrapper.get(`[id="${dialog.attributes('aria-describedby')}"]`).text()).toBe(
      'Its achievements are deleted with it.',
    )
  })

  it('does not go on before it is ready to', async () => {
    const wrapper = question()
    await wrapper.setProps({ ready: false })
    const confirm = wrapper.get('[data-action="confirm"]')
    expect(confirm.attributes('aria-disabled')).toBe('true')
    await confirm.trigger('click')
    expect(wrapper.emitted('confirm')).toBeUndefined()
    expect(wrapper.emitted('update:open')).toBeUndefined()

    await wrapper.setProps({ ready: true })
    await confirm.trigger('click')
    expect(wrapper.emitted('confirm')).toHaveLength(1)
  })

  it('starts on the safe answer, so that nobody is one Enter away from a loss', () => {
    const wrapper = question()

    expect(document.activeElement).toBe(wrapper.get('[data-action="cancel"]').element)
    expect(wrapper.get('[data-action="cancel"]').text()).toBe('Cancel')
  })

  it('starts on the safe answer also when the browser put the focus on its text, which it does when the text scrolls', async () => {
    const showModal = HTMLDialogElement.prototype.showModal
    HTMLDialogElement.prototype.showModal = function focusingTheBox(this: HTMLDialogElement) {
      showModal.call(this)
      const box = this.querySelector<HTMLElement>('[data-dialog-box]')!
      box.tabIndex = -1
      box.focus()
    }
    try {
      const wrapper = question(false)
      await wrapper.setProps({ open: true })

      expect(document.activeElement).toBe(wrapper.get('[data-action="cancel"]').element)
    } finally {
      HTMLDialogElement.prototype.showModal = showModal
    }
  })

  it('confirms and asks to close when the action is pressed', async () => {
    const wrapper = question()

    const confirm = wrapper.get('[data-action="confirm"]')
    expect(confirm.text()).toBe('Delete role')
    await confirm.trigger('click')

    expect(wrapper.emitted('confirm')).toHaveLength(1)
    expect(wrapper.emitted('update:open')).toEqual([[false]])
  })

  it('only asks to close on its cancel button, whose label can be changed', async () => {
    const wrapper = question()
    await wrapper.setProps({ cancel: 'Stay' })

    const cancel = wrapper.get('[data-action="cancel"]')
    expect(cancel.text()).toBe('Stay')
    await cancel.trigger('click')

    expect(wrapper.emitted('confirm')).toBeUndefined()
    expect(wrapper.emitted('update:open')).toEqual([[false]])
  })

  it.each([
    [
      'Escape',
      (dialog: HTMLElement) => dialog.dispatchEvent(new Event('cancel', { cancelable: true })),
    ],
    [
      'a click on the backdrop',
      (dialog: HTMLElement) => {
        dialog.dispatchEvent(new Event('pointerdown', { bubbles: true }))
        dialog.dispatchEvent(new Event('click', { bubbles: true }))
      },
    ],
  ])('takes %s as the safe answer', (_, act) => {
    const wrapper = question()

    act(wrapper.get('dialog').element)

    expect(wrapper.emitted('confirm')).toBeUndefined()
    expect(wrapper.emitted('update:open')).toEqual([[false]])
  })

  it('marks the action as a loss, unless it asks for consent to something that loses nothing', async () => {
    const wrapper = question()
    const confirm = wrapper.get('[data-action="confirm"]')

    expect(confirm.classes()).toEqual(recipe({ variant: 'destructive' }))
    await wrapper.setProps({ consent: true })
    expect(confirm.classes()).toEqual(recipe({ variant: 'default' }))
  })

  it('has the look of the design system, without a shadow', () => {
    const wrapper = question()

    const element = wrapper.get('dialog')
    expect(element.classes()).not.toContain('modal')
    expect(wrapper.get('h2').classes()).toEqual(['title-section'])
    expect(wrapper.get('[data-action="cancel"]').classes()).toEqual(recipe({ variant: 'outline' }))
    const box = wrapper.get('[data-dialog-box]')
    expect(box.classes()).toEqual(
      expect.arrayContaining(['rounded-lg', 'border', 'border-border', 'bg-background']),
    )
    expect(box.classes().filter((name) => name.includes('shadow'))).toEqual([])
    expect(setTwice(element.attributes('class')!)).toEqual([])
    expect(setTwice(box.attributes('class')!)).toEqual([])
  })

  it('has buttons that do not submit a form it stands in', () => {
    const wrapper = question()

    expect(wrapper.findAll('button').map((button) => button.attributes('type'))).toEqual([
      'button',
      'button',
    ])
  })

  it('keeps Tab inside it and gives the focus back when it closes', async () => {
    const opener = document.createElement('button')
    document.body.append(opener)
    opener.focus()
    const wrapper = question(false)

    await wrapper.setProps({ open: true })
    const confirm = wrapper.get<HTMLElement>('[data-action="confirm"]')
    confirm.element.focus()
    await confirm.trigger('keydown', { key: 'Tab' })
    expect(document.activeElement).toBe(wrapper.get('[data-action="cancel"]').element)

    await wrapper.setProps({ open: false })
    expect(document.activeElement).toBe(opener)
    opener.remove()
  })
})

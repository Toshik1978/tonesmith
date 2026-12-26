import { afterEach, describe, expect, it } from 'vitest'

import { installDialogPolyfill } from '../testing/dialogPolyfill'
import { focusAfterAction } from './focusAfterAction'

let removePolyfill: (() => void) | null = null

afterEach(() => {
  removePolyfill?.()
  removePolyfill = null
  document.body.replaceChildren()
})

function add<K extends keyof HTMLElementTagNameMap>(tag: K): HTMLElementTagNameMap[K] {
  const element = document.createElement(tag)
  document.body.append(element)

  return element
}

describe('focusAfterAction', () => {
  it('focuses the control when the focus is on the body', async () => {
    const button = add('button')

    await focusAfterAction(() => button)

    expect(document.activeElement).toBe(button)
  })

  it('focuses the control when the focus is on the dialog itself', async () => {
    const dialog = add('dialog')
    dialog.tabIndex = -1
    dialog.focus()
    const button = add('button')

    await focusAfterAction(() => button)

    expect(document.activeElement).toBe(button)
  })

  it('focuses the control when the focus is still on a control that was removed or disabled', async () => {
    const removed = add('button')
    removed.focus()
    removed.remove()
    const target = add('button')
    await focusAfterAction(() => target)
    expect(document.activeElement).toBe(target)

    const disabled = add('button')
    disabled.focus()
    disabled.disabled = true
    const next = add('button')
    await focusAfterAction(() => next)
    expect(document.activeElement).toBe(next)
  })

  it('leaves the focus where the user moved it', async () => {
    const elsewhere = add('input')
    elsewhere.focus()
    const button = add('button')

    await focusAfterAction(() => button)

    expect(document.activeElement).toBe(elsewhere)
  })

  it('takes the first control that is there, enabled and visible', async () => {
    removePolyfill = installDialogPolyfill()
    const gone = add('button')
    gone.remove()
    const disabled = add('button')
    disabled.disabled = true
    const hidden = add('button')
    hidden.hidden = true
    const heading = add('h3')
    heading.tabIndex = -1

    await focusAfterAction(
      () => null,
      () => gone,
      () => disabled,
      () => hidden,
      () => heading,
    )

    expect(document.activeElement).toBe(heading)
  })

  it('reads a control only once the page is updated', async () => {
    let late: HTMLElement | null = null
    const button = add('button')

    const done = focusAfterAction(() => late)
    late = button
    await done

    expect(document.activeElement).toBe(button)
  })

  it('does nothing when no control is left', async () => {
    await focusAfterAction(
      () => null,
      () => undefined,
    )

    expect(document.activeElement).toBe(document.body)
  })
})

import { flushPromises } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

import { useRetryLoad } from './useRetryLoad'

let button: HTMLButtonElement
let heading: HTMLElement

beforeEach(() => {
  document.body.innerHTML = '<h2 tabindex="-1">Title</h2><button type="button">Try again</button>'
  heading = document.querySelector('h2')!
  button = document.querySelector('button')!
  button.focus()
})

afterEach(() => {
  document.body.innerHTML = ''
})

describe('retry of a load', () => {
  it('runs one load at a time', async () => {
    let release: () => void = () => {}
    let calls = 0
    const { retry, retrying } = useRetryLoad(
      () =>
        new Promise<void>((resolve) => {
          calls++
          release = resolve
        }),
      () => heading,
    )

    const first = retry()
    const second = retry()
    expect(retrying.value).toBe(true)
    release()
    await Promise.all([first, second])

    expect(calls).toBe(1)
    expect(retrying.value).toBe(false)
  })

  it('leaves the focus on the button that asked while the load failed again', async () => {
    const { retry } = useRetryLoad(
      async () => {},
      () => heading,
    )

    await retry()

    expect(document.activeElement).toBe(button)
  })

  it('gives the focus to the button that asked when its press did not and the load failed again', async () => {
    button.blur()
    const { retry } = useRetryLoad(
      async () => {},
      () => heading,
    )

    await retry(button)

    expect(document.activeElement).toBe(button)
  })

  it('gives the focus to the first control that can take it when the button went with the failure', async () => {
    const { retry } = useRetryLoad(
      async () => {
        button.remove()
      },
      () => null,
      () => heading,
    )

    await retry(button)
    await flushPromises()

    expect(document.activeElement).toBe(heading)
  })

  it('can be asked again after the load threw', async () => {
    let calls = 0
    const { retry, retrying } = useRetryLoad(async () => {
      calls++
      if (calls === 1) {
        throw new Error('down')
      }
    })

    await expect(retry()).rejects.toThrow('down')
    expect(retrying.value).toBe(false)
    await retry()

    expect(calls).toBe(2)
  })
})

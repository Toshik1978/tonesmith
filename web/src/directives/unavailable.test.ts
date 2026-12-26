import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import { defineComponent, ref } from 'vue'

import { vUnavailable } from './unavailable'

enableAutoUnmount(afterEach)

// form mounts a form with a submit button that counts its presses and the submissions of the form.
function form(initial: boolean) {
  const busy = ref(initial)
  const presses = ref(0)
  const submissions = ref(0)
  const wrapper = mount(
    defineComponent({
      directives: { unavailable: vUnavailable },
      setup: () => ({ busy, presses, submissions }),
      template: `
        <form @submit.prevent="submissions++">
          <button type="submit" v-unavailable="busy" @click="presses++">Save {{ presses }}</button>
        </form>`,
    }),
    { attachTo: document.body },
  )

  return { wrapper, button: wrapper.get('button'), busy, presses, submissions }
}

describe('a button that is unavailable', () => {
  it('says so without being disabled, so that it keeps the focus', async () => {
    const { button, busy, wrapper } = form(false)
    expect(button.attributes('aria-disabled')).toBeUndefined()
    button.element.focus()

    busy.value = true
    await wrapper.vm.$nextTick()

    expect(button.attributes('aria-disabled')).toBe('true')
    expect(button.attributes('disabled')).toBeUndefined()
    expect(document.activeElement).toBe(button.element)
  })

  it('ignores a press, which neither its listener nor the form sees', async () => {
    const { button, presses, submissions } = form(true)

    button.element.click()

    expect(presses.value).toBe(0)
    expect(submissions.value).toBe(0)
  })

  it('takes presses again when it is available', async () => {
    const { button, busy, presses, submissions, wrapper } = form(true)

    busy.value = false
    await wrapper.vm.$nextTick()
    button.element.click()

    expect(button.attributes('aria-disabled')).toBeUndefined()
    expect(presses.value).toBe(1)
    expect(submissions.value).toBe(1)
  })
})

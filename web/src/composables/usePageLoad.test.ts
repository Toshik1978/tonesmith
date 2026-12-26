import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import { defineComponent, h, ref } from 'vue'

import LoadFailure from '../components/LoadFailure.vue'
import { problem, stubApi, versionResponse } from '../testing/apiStub'
import { usePageLoad } from './usePageLoad'

enableAutoUnmount(afterEach)

// opened mounts a page that loads the version with the composable. The service gives the answers one after the other,
// and the last again and again; null is a server that does not answer.
async function opened(...answers: (Response | Promise<Response> | null)[]) {
  let asked = 0
  const { client } = stubApi({
    'GET /api/v1/version': async () => {
      const answer = await answers[Math.min(asked++, answers.length - 1)]
      if (!answer) {
        throw new TypeError('Failed to fetch')
      }

      return answer.clone()
    },
  })

  const page = defineComponent(() => {
    const heading = ref<HTMLElement | null>(null)
    const { data, loadError, retrying, retry } = usePageLoad(
      () => client.GET('/api/v1/version'),
      'The version could not be loaded.',
      () => heading.value,
    )

    return () => [
      h('h2', { ref: heading, tabindex: -1 }, 'About'),
      loadError.value
        ? h(LoadFailure, { message: loadError.value, busy: retrying.value, onRetry: retry })
        : h('p', data.value === null ? 'not known' : `version ${data.value.version}`),
    ]
  })
  const wrapper = mount(page, { attachTo: document.body })
  await flushPromises()

  const tryAgain = async () => {
    const button = wrapper.get<HTMLButtonElement>('[data-action="retry"]')
    button.element.focus()
    await button.trigger('click')
    await flushPromises()
  }

  return { wrapper, tryAgain, asked: () => asked }
}

describe('the load of a page', () => {
  it('asks once when the page opens, and gives what was loaded', async () => {
    const { wrapper, asked } = await opened(versionResponse())

    expect(wrapper.text()).toContain('version 1.2.3')
    expect(asked()).toBe(1)
  })

  it('has nothing to show until the answer is there', async () => {
    let answer: (response: Response) => void = () => {}
    const { wrapper } = await opened(new Promise<Response>((resolve) => (answer = resolve)))
    expect(wrapper.text()).toContain('not known')

    answer(versionResponse())
    await flushPromises()
    expect(wrapper.text()).toContain('version 1.2.3')
  })

  it.each([
    ['refuses', problem(500, 'internal_error')],
    ['does not answer', null],
  ])('says so when the server %s, and loads again when asked to', async (_, failure) => {
    const { wrapper, tryAgain, asked } = await opened(failure, failure, versionResponse())
    expect(wrapper.get('[role="alert"]').text()).toBe('The version could not be loaded.')

    await tryAgain()
    expect(wrapper.get('[role="alert"]').text()).toBe('The version could not be loaded.')
    expect(document.activeElement).toBe(wrapper.get('[data-action="retry"]').element)

    await tryAgain()
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('version 1.2.3')
    expect(document.activeElement).toBe(wrapper.get('h2').element)
    expect(asked()).toBe(3)
  })
})

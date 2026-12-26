import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import { createMemoryHistory } from 'vue-router'

import App from './App.vue'
import { apiKey } from './api/client'
import { createToasts, toastsKey } from './composables/useToasts'
import { createAppRouter } from './router'
import { stubApi, versionResponse } from './testing/apiStub'

enableAutoUnmount(afterEach)

// appFor mounts the application at path.
async function appFor(path: string) {
  const { client } = stubApi({ 'GET /api/v1/version': versionResponse })
  const toasts = createToasts()
  const router = createAppRouter(createMemoryHistory())
  await router.push(path)

  const wrapper = mount(App, {
    global: {
      plugins: [router],
      provide: { [apiKey as symbol]: client, [toastsKey as symbol]: toasts },
    },
  })
  await flushPromises()

  return { wrapper, toasts }
}

describe('App', () => {
  it('renders the start page inside the application shell', async () => {
    const { wrapper } = await appFor('/')

    expect(wrapper.get('header h1').text()).toBe('ToneSmith')
    expect(wrapper.get('main h2').text()).toBe('Nothing here yet')
  })

  it('says that a page does not exist, and leads to the start page', async () => {
    const { wrapper } = await appFor('/no/such/page')

    expect(wrapper.get('main h2').text()).toBe('Page not found')
    expect(wrapper.get('main a').attributes('href')).toBe('/')
  })

  it('shows the toasts pushed from a page', async () => {
    const { wrapper, toasts } = await appFor('/')

    toasts.success('Saved')
    await flushPromises()

    expect(wrapper.get('[aria-live="polite"]').text()).toContain('Saved')
  })
})

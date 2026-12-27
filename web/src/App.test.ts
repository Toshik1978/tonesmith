import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import { createMemoryHistory } from 'vue-router'

import App from './App.vue'
import { apiKey } from './api/client'
import { otherUserNote, otherUserSignedIn, takeOtherUserNote } from './api/expectedUser'
import { createSession, sessionKey } from './composables/useSession'
import { createToasts, toastsKey } from './composables/useToasts'
import { createAppRouter } from './router'
import { meResponse, stubApi, versionResponse } from './testing/apiStub'

enableAutoUnmount(afterEach)

// appFor mounts the application at path.
async function appFor(path: string) {
  const { client } = stubApi({
    'GET /api/v1/me': () => meResponse(),
    'GET /api/v1/version': versionResponse,
  })
  const toasts = createToasts()
  const session = createSession(client)
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push(path)

  const wrapper = mount(App, {
    global: {
      plugins: [router],
      provide: {
        [sessionKey as symbol]: session,
        [apiKey as symbol]: client,
        [toastsKey as symbol]: toasts,
      },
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

  // The page of a link tells a signed-in user to sign out first, which the menu is there for.
  it.each(['/', '/no/such/page', '/link'])(
    'has the menu of the signed-in account on %s',
    async (path) => {
      const { wrapper } = await appFor(path)

      expect(wrapper.get('header button').attributes('aria-label')).toBe('Account: Ada Admin')
    },
  )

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

  it('says after a reload for another account why the page was reloaded, once', async () => {
    otherUserSignedIn(() => undefined)

    const { wrapper } = await appFor('/')

    expect(wrapper.get('[aria-live="polite"]').text()).toContain(otherUserNote)
    expect(takeOtherUserNote()).toBeNull()
  })
})

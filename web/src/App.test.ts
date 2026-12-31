import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import { createMemoryHistory } from 'vue-router'

import App from './App.vue'
import { apiKey } from './api/client'
import { otherUserNote, otherUserSignedIn, takeOtherUserNote } from './api/expectedUser'
import { createSession, sessionKey } from './composables/useSession'
import { createToasts, toastsKey } from './composables/useToasts'
import { createAppRouter } from './router'
import { meResponse, problem, stubApi, versionResponse } from './testing/apiStub'

enableAutoUnmount(afterEach)

// appFor mounts the application at path.
async function appFor(path: string, me = () => meResponse(), version = versionResponse) {
  const server = { me }
  const { client } = stubApi({
    'GET /api/v1/me': () => server.me(),
    'GET /api/v1/version': version,
    'GET /api/v1/songs': () => Response.json({ songs: [], next_cursor: null, add_to: [] }),
    'GET /api/v1/songs/recent': () => Response.json({ songs: [] }),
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

  return { wrapper, toasts, session, server }
}

describe('App', () => {
  it('opens on Songs', async () => {
    const { wrapper } = await appFor('/')

    expect(wrapper.get('header h1').text()).toBe('ToneSmith')
    expect(wrapper.get('main h2').text()).toBe('Songs')
    expect(wrapper.findAll('nav a').map((link) => link.text())).toEqual([
      'Songs',
      'Library',
      'To sort',
    ])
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

describe('App behind a login in front of the service', () => {
  const external = () => meResponse({ external_auth: true })

  it.each([
    ['ended', () => new Response('', { status: 401 }), 'Your sign-in has ended.'],
    ['is refused', () => problem(403, 'no_access'), 'You have no access to this ToneSmith.'],
  ])('says above the page that the access %s, and keeps the page', async (_, answer, message) => {
    const { wrapper, session, server } = await appFor('/', external)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)

    server.me = answer
    await session.refresh()
    await flushPromises()

    expect(wrapper.get('[role="alert"]').text()).toContain(message)
    expect(wrapper.get('[data-action="reload"]').text()).toBe('Reload the page')
    expect(wrapper.get('main h2').text()).toBe('Songs')
  })

  it('takes the message away once the user signed in again in another tab', async () => {
    const { wrapper, session, server } = await appFor('/', external)
    server.me = () => new Response('', { status: 401 })
    await session.refresh()

    server.me = external
    await session.refresh()
    await flushPromises()

    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it('shows the message alone when the first request is refused already', async () => {
    const refused = () => problem(403, 'no_access')
    const { wrapper } = await appFor('/', refused, refused)

    expect(wrapper.get('[role="alert"]').text()).toContain('You have no access')
    expect(wrapper.get('main').text()).toBe('')
  })

  it('shows nothing but the deletion after the account is deleted', async () => {
    const { wrapper, session } = await appFor('/', external)

    session.markDeleted()
    await flushPromises()

    expect(wrapper.get('main').text()).toContain('Your account and its data are deleted.')
    expect(wrapper.find('main h2').text()).toBe('Your account is deleted')
  })
})

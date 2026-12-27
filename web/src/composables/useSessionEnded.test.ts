import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'

import { meResponse, problem, stubApi } from '../testing/apiStub'
import { createSession, sessionKey } from './useSession'
import { useSessionEnded } from './useSessionEnded'
import { createToasts, toastsKey } from './useToasts'

enableAutoUnmount(afterEach)

const firstUser = '0b0e5f0e-3d5c-4a55-9d0e-6f1d4c1b2a10'
const secondUser = '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa'

// opened mounts a page that has sessionEnded, on the path, with a server that no longer knows the user. signedIn is
// what the server says of /me, which the test may change, and meRequests counts the asks.
async function opened(path = '/somewhere', external = false) {
  const state = { signedIn: true, meRequests: 0, userId: firstUser }
  const { client } = stubApi({
    'GET /api/v1/me': () => {
      state.meRequests++

      return state.signedIn
        ? meResponse({ id: state.userId, external_auth: external })
        : problem(401, 'unauthenticated')
    },
  })
  const otherUser = vi.fn()
  const session = createSession(client, otherUser)
  await session.refresh()
  state.meRequests = 0

  let sessionEnded!: ReturnType<typeof useSessionEnded>
  const page = defineComponent(() => {
    sessionEnded = useSessionEnded()

    return () => h('p', 'page')
  })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/somewhere', component: page },
      { path: '/elsewhere', component: page },
      { path: '/sign-in', name: 'sign-in', component: page },
      { path: '/open-to-all', component: page, meta: { public: true } },
    ],
  })
  await router.push(path)
  const toasts = createToasts()
  mount(RouterView, {
    attachTo: document.body,
    global: {
      plugins: [router],
      provide: {
        [sessionKey as symbol]: session,
        [toastsKey as symbol]: toasts,
      },
    },
  })
  await flushPromises()

  const messages = () => toasts.items.value.map(({ message }) => message)

  return { state, session, router, messages, otherUser, ended: () => sessionEnded() }
}

describe('a session that has ended', () => {
  it('leads to the sign-in page, to return afterwards, and tells the user', async () => {
    const { state, session, router, messages, ended } = await opened('/somewhere')
    state.signedIn = false

    await ended()

    expect(session.isSignedIn.value).toBe(false)
    expect(router.currentRoute.value.name).toBe('sign-in')
    expect(router.currentRoute.value.query).toEqual({ redirect: '/somewhere' })
    expect(messages()).toEqual(['Your session has ended. Sign in again.'])
  })

  it('is told once to two requests that meet it together', async () => {
    const { state, router, messages, ended } = await opened()
    state.signedIn = false

    const [first, second] = [ended(), ended()]
    await flushPromises()

    await Promise.all([first, second])
    expect(state.meRequests).toBe(1)
    expect(router.currentRoute.value.query).toEqual({ redirect: '/somewhere' })
    expect(messages()).toHaveLength(1)
  })

  it('is told once to a request that meets it after the user was led to the sign-in page', async () => {
    const { state, router, messages, ended } = await opened()
    state.signedIn = false
    await ended()

    await ended()

    expect(router.currentRoute.value.fullPath).toBe('/sign-in?redirect=/somewhere')
    expect(messages()).toHaveLength(1)
  })

  it('is told also when the client thought nobody was signed in, when the user is on another page', async () => {
    // A refresh that failed leaves nobody signed in, and the page stays.
    const { state, session, router, messages, ended } = await opened('/elsewhere')
    state.signedIn = false
    await session.refresh()
    expect(session.isSignedIn.value).toBe(false)

    await ended()

    expect(router.currentRoute.value.fullPath).toBe('/sign-in?redirect=/elsewhere')
    expect(messages()).toEqual(['Your session has ended. Sign in again.'])
  })

  it('is not told when the same user is signed in again by then', async () => {
    const { router, messages, otherUser, ended } = await opened()

    await ended()

    expect(router.currentRoute.value.fullPath).toBe('/somewhere')
    expect(messages()).toEqual([])
    expect(otherUser).not.toHaveBeenCalled()
  })

  it('loads the page anew when another user is signed in by then', async () => {
    const { state, router, messages, otherUser, ended } = await opened()
    state.userId = secondUser

    await ended()

    expect(otherUser).toHaveBeenCalledOnce()
    expect(router.currentRoute.value.fullPath).toBe('/somewhere')
    expect(messages()).toEqual([])
  })

  it('names no page to return to from one that is open to all', async () => {
    // Such a page holds what it was opened with in memory only, such as the token of a link.
    const { state, router, messages, ended } = await opened('/open-to-all')
    state.signedIn = false

    await ended()

    expect(router.currentRoute.value.fullPath).toBe('/sign-in')
    expect(messages()).toHaveLength(1)
  })

  it('is told again when the telling before failed to lead away', async () => {
    const { state, router, messages, ended } = await opened()
    state.signedIn = false
    const replace = vi.spyOn(router, 'replace').mockRejectedValueOnce(new Error('no way'))

    await expect(ended()).rejects.toThrow('no way')
    replace.mockRestore()
    await ended()

    expect(router.currentRoute.value.name).toBe('sign-in')
    expect(messages()).toEqual(['Your session has ended. Sign in again.'])
  })

  // The code step leaves a signed-in user on the sign-in page, whose address says where they were going.
  it('is told on the sign-in page to a user who is signed in there, who stays', async () => {
    const { state, session, router, messages, ended } = await opened('/sign-in?redirect=/elsewhere')
    state.signedIn = false

    await ended()

    expect(session.isSignedIn.value).toBe(false)
    expect(session.ends.value).toBe(1)
    expect(router.currentRoute.value.fullPath).toBe('/sign-in?redirect=/elsewhere')
    expect(messages()).toEqual(['Your session has ended. Sign in again.'])
  })

  it('is not counted when the account only could not be read', async () => {
    const { state, session } = await opened()
    state.signedIn = false

    await session.refresh()

    expect(session.ends.value).toBe(0)
  })
})

describe('the end of a login in front of the service', () => {
  it('leaves the page where it is, because there is no sign-in page to lead to', async () => {
    const { state, router, messages, ended } = await opened('/somewhere', true)
    state.signedIn = false

    await ended()

    expect(state.meRequests).toBe(0)
    expect(router.currentRoute.value.fullPath).toBe('/somewhere')
    expect(messages()).toEqual([])
  })
})

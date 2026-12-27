import { describe, expect, it } from 'vitest'
import { createMemoryHistory } from 'vue-router'

import { createSession } from './composables/useSession'
import { createAppRouter } from './router'
import { meResponse, problem, stubApi } from './testing/apiStub'

function routerFor(user: 'signed-out' | 'signed-in') {
  const { client, fetch } = stubApi({
    'GET /api/v1/me': () =>
      user === 'signed-out' ? problem(401, 'unauthenticated') : meResponse(),
  })

  return { router: createAppRouter(createMemoryHistory(), createSession(client)), fetch }
}

describe('the routes of the application', () => {
  it.each([
    ['/', 'home'],
    ['/no/such/page', 'not-found'],
  ])('opens %s as %s for a signed-in user', async (path, name) => {
    const { router } = routerFor('signed-in')

    await router.push(path)

    expect(router.currentRoute.value.name).toBe(name)
    expect(router.currentRoute.value.fullPath).toBe(path)
  })

  // The service answers a path whose last segment has a dot with 404, not with the app.
  it('has no fixed path whose last segment contains a dot', () => {
    const paths = routerFor('signed-in')
      .router.getRoutes()
      .map((route) => route.path)
      .filter((path) => !path.includes(':'))

    expect(paths).toContain('/')
    expect(paths.filter((path) => path.split('/').at(-1)!.includes('.'))).toEqual([])
  })
})

describe('router guards', () => {
  it('sends a signed-out visitor from the start page to sign in, without a return address', async () => {
    const { router } = routerFor('signed-out')

    await router.push('/')

    expect(router.currentRoute.value.name).toBe('sign-in')
    expect(router.currentRoute.value.query).toEqual({})
  })

  it('sends a signed-out visitor from any other page to sign in, to return afterwards', async () => {
    const { router } = routerFor('signed-out')

    await router.push('/no/such/page?x=1')

    expect(router.currentRoute.value.name).toBe('sign-in')
    expect(router.currentRoute.value.query).toEqual({ redirect: '/no/such/page?x=1' })
  })

  it('keeps the query and fragment of the start page to return to', async () => {
    const { router } = routerFor('signed-out')

    await router.push('/?sort=name#top')

    expect(router.currentRoute.value.query).toEqual({ redirect: '/?sort=name#top' })
  })

  it.each([
    ['/no/such/page', '/'],
    ['//evil.example.com', '/'],
    ['/?from=mail#top', '/?from=mail#top'],
  ])(
    'sends a signed-in user who opens the sign-in page with the return address %s to %s',
    async (redirect, path) => {
      const { router } = routerFor('signed-in')

      await router.push(`/sign-in?redirect=${encodeURIComponent(redirect)}`)

      expect(router.currentRoute.value.fullPath).toBe(path)
    },
  )

  it('leads a signed-in user from the sign-in page to the page it names', async () => {
    const { router } = routerFor('signed-in')
    router.addRoute({ path: '/notes', component: { render: () => null } })

    await router.push('/sign-in?redirect=/notes')

    expect(router.currentRoute.value.fullPath).toBe('/notes')
  })

  it('opens the page of a one-time link without a session', async () => {
    const { router } = routerFor('signed-out')

    await router.push('/link')

    expect(router.currentRoute.value.name).toBe('link-complete')
  })

  it('keeps a signed-in user away from the sign-in page', async () => {
    const { router } = routerFor('signed-in')

    await router.push('/sign-in')

    expect(router.currentRoute.value.name).toBe('home')
  })

  it('asks the server who is signed in once, not on every navigation', async () => {
    const { router, fetch } = routerFor('signed-in')

    await router.push('/')
    await router.push('/no/such/page')
    await router.push('/')

    expect(fetch).toHaveBeenCalledTimes(1)
  })
})

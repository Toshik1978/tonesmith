import { beforeEach, describe, expect, it } from 'vitest'
import { createMemoryHistory } from 'vue-router'

import { keepReturnPath, keptReturnPath } from './composables/returnPath'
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
    ['/library', 'library'],
    ['/library/entries/7', 'library-entry'],
    ['/no/such/page', 'not-found'],
  ])('opens %s as %s for a signed-in user', async (path, name) => {
    const { router } = routerFor('signed-in')

    await router.push(path)

    expect(router.currentRoute.value.name).toBe(name)
    expect(router.currentRoute.value.fullPath).toBe(path)
  })

  it.each([
    ['/', '/library'],
    ['/?q=setup#top', '/library?q=setup#top'],
  ])('leads from %s to %s', async (path, library) => {
    const { router } = routerFor('signed-in')

    await router.push(path)

    expect(router.currentRoute.value.fullPath).toBe(library)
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

    expect(router.currentRoute.value.query).toEqual({ redirect: '/library?sort=name#top' })
  })

  it.each([
    ['/no/such/page', '/library'],
    ['//evil.example.com', '/library'],
    ['/?from=mail#top', '/library?from=mail#top'],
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

    expect(router.currentRoute.value.name).toBe('library')
  })

  it('asks the server who is signed in once, not on every navigation', async () => {
    const { router, fetch } = routerFor('signed-in')

    await router.push('/')
    await router.push('/no/such/page')
    await router.push('/')

    expect(fetch).toHaveBeenCalledTimes(1)
  })
})

describe('coming back from an identity provider', () => {
  beforeEach(() => window.sessionStorage.clear())

  // The service ends every sign-in through a provider on the start page.
  it('goes on from the start page to the page that was kept, once', async () => {
    const { router } = routerFor('signed-in')
    keepReturnPath('/settings/identities?from=sign-in')

    await router.push('/')
    expect(router.currentRoute.value.fullPath).toBe('/settings/identities?from=sign-in')
    expect(keptReturnPath()).toBeNull()

    await router.push('/')
    expect(router.currentRoute.value.name).toBe('library')
  })

  it.each(['//evil.example.com/', '/auth/oidc/corp/start?intent=link', '/no/such/page'])(
    'stays on the start page when what was kept is no page of the application: %s',
    async (kept) => {
      const { router } = routerFor('signed-in')
      keepReturnPath(kept)

      await router.push('/')

      expect(router.currentRoute.value.fullPath).toBe('/library')
    },
  )

  it('opens the page that was asked for, and forgets what was kept', async () => {
    const { router } = routerFor('signed-in')
    keepReturnPath('/settings/sessions')

    await router.push('/settings/identities')

    expect(router.currentRoute.value.name).toBe('identities')
    expect(keptReturnPath()).toBeNull()
  })

  it('keeps the return address while the visitor is signed out', async () => {
    const { router } = routerFor('signed-out')
    keepReturnPath('/settings/identities')

    await router.push('/sign-in?error=sign_in_refused')

    expect(keptReturnPath()).toBe('/settings/identities')
  })

  // A link that could not start or did not finish comes back to the sign-in page, which a signed-in user does not see.
  it('takes a failed link of an identity to the page of the identities, with its code', async () => {
    const { router } = routerFor('signed-in')

    await router.push('/sign-in?error=provider_unavailable')

    expect(router.currentRoute.value.name).toBe('identities')
    expect(router.currentRoute.value.query).toEqual({ error: 'provider_unavailable' })
  })
})

describe('a kept return address and a later way to the start page', () => {
  it('leaves a navigation inside the application where it was going', async () => {
    let signedIn = false
    const { client } = stubApi({
      'GET /api/v1/me': () => (signedIn ? meResponse() : problem(401, 'unauthenticated')),
    })
    const session = createSession(client)
    const router = createAppRouter(createMemoryHistory(), session)
    await router.push('/sign-in')
    keepReturnPath('/settings/sessions')

    // Signed in meanwhile, in another tab.
    signedIn = true
    await session.refresh()
    await router.push('/')

    expect(router.currentRoute.value.fullPath).toBe('/library')
  })
})

describe('router guards behind a login in front of the service', () => {
  it.each([
    '/sign-in',
    '/link#some-token',
    '/settings/security',
    '/settings/sessions',
    '/settings/identities',
    '/settings/admin/providers',
    '/settings/admin/instance',
  ])('has no page %s', async (path) => {
    const { client } = stubApi({ 'GET /api/v1/me': () => meResponse({ external_auth: true }) })
    const router = createAppRouter(createMemoryHistory(), createSession(client))

    await router.push(path)

    expect(router.currentRoute.value.name).toBe('library')
  })
})

describe('the sections of the harness page of the navigation', () => {
  it.each([
    ['/__harness/navigation', ['Library', 'Songs', 'Rigs', 'To sort']],
    ['/__harness/dialog', ['Library']],
    ['/', ['Library']],
  ])('are, when the application was opened at %s, %j', (opened, labels) => {
    const history = createMemoryHistory()
    history.replace(opened)

    const { routes } = createAppRouter(history).options

    expect(routes.flatMap((route) => route.meta?.section?.label ?? [])).toEqual(labels)
  })
})

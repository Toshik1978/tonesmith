import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, RouterView } from 'vue-router'

import { apiKey } from '../../api/client'
import type { components } from '../../api/schema'
import { createSession, sessionKey } from '../../composables/useSession'
import { createToasts, toastsKey } from '../../composables/useToasts'
import { createAppRouter } from '../../router'
import { meResponse, problem, stubApi, type Me } from '../../testing/apiStub'
import { installDialogPolyfill } from '../../testing/dialogPolyfill'
import { alertVariants } from '../../components/ui/alert'
import { buttonVariants } from '../../components/ui/button'
import { daisyClassesIn } from '../../testing/recipeClasses'

// The identities of identity providers that are linked to an account: one for each provider, listed, linked and
// unlinked (001/FR-027).

type LinkedIdentity = components['schemas']['LinkedIdentity']
type Responder = (request: Request) => Response | Promise<Response>

const acme: LinkedIdentity = {
  id: '11111111-1111-4111-8111-111111111111',
  provider_slug: 'acme-id',
  provider_name: 'Acme ID',
  email_hint: '<img src=x>@example.com',
  linked_at: '2026-03-01T08:00:00Z',
  last_used_at: null,
}
const providers = [
  { slug: 'acme-id', display_name: 'Acme ID' },
  { slug: 'corp', display_name: 'Corp' },
]

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())
beforeEach(() => window.sessionStorage.clear())
enableAutoUnmount(afterEach)

interface Options {
  me?: Partial<Me>
  identities?: LinkedIdentity[]
  providers?: typeof providers
  passwordSignIn?: boolean
  routes?: Record<string, Responder>
  path?: string
}

// opened mounts the router view on the Linked identities section.
async function opened(options: Options = {}) {
  let identities = options.identities ?? [acme]
  const { client, fetch } = stubApi({
    'GET /api/v1/me': () => meResponse({ is_admin: false, ...options.me }),
    'GET /api/v1/me/identities': () => Response.json(identities),
    'GET /api/v1/auth/options': () =>
      Response.json({
        password_sign_in: options.passwordSignIn ?? true,
        passkeys: true,
        providers: options.providers ?? providers,
      }),
    [`DELETE /api/v1/me/identities/${acme.id}`]: () => {
      identities = []

      return new Response(null, { status: 204 })
    },
    ...options.routes,
  })
  const session = createSession(client)
  const toasts = createToasts()
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push(options.path ?? '/settings/identities')
  const Root = defineComponent({ render: () => h(RouterView) })
  const wrapper = mount(Root, {
    attachTo: document.body,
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

  const toasted = () => toasts.items.value.map((toast) => toast.message)

  return { wrapper, router, fetch, toasted }
}

type Wrapper = Awaited<ReturnType<typeof opened>>['wrapper']

const unlinkButton = (wrapper: Wrapper) => wrapper.find('[aria-label="Unlink Acme ID"]')
const dialog = (wrapper: Wrapper) => wrapper.get('dialog[role="alertdialog"]')
const alerts = (wrapper: Wrapper) =>
  wrapper.findAll('[role="alert"]:not(dialog)').map((alert) => alert.text())

async function ask(wrapper: Wrapper) {
  await unlinkButton(wrapper).trigger('click')
  await flushPromises()
}

async function answer(wrapper: Wrapper, action: 'confirm' | 'cancel') {
  await dialog(wrapper).get(`[data-action="${action}"]`).trigger('click')
  await flushPromises()
}

async function unlink(wrapper: Wrapper) {
  await ask(wrapper)
  await answer(wrapper, 'confirm')
}

describe('the linked identities', () => {
  it('lists each with its facts, and takes the email for text', async () => {
    const { wrapper } = await opened()

    expect(wrapper.get('h3').text()).toBe('Linked identities')
    const item = wrapper.get('[data-identities] li')
    expect(item.get('h4').text()).toBe('Acme ID')
    expect(item.text()).toContain('<img src=x>@example.com')
    expect(item.find('img').exists()).toBe(false)
    expect(item.get('time').attributes('datetime')).toBe(acme.linked_at)
    expect(item.text()).toContain('Never')
  })

  it('says that there is none yet', async () => {
    const { wrapper } = await opened({ identities: [] })

    expect(wrapper.text()).toContain('No identity is linked yet.')
  })

  it('offers to try again when the list cannot be loaded', async () => {
    let failing = true
    const { wrapper } = await opened({
      routes: {
        'GET /api/v1/me/identities': () =>
          failing ? problem(500, 'internal_error') : Response.json([acme]),
      },
    })
    expect(wrapper.text()).toContain('Your linked identities could not be loaded.')

    failing = false
    await wrapper.get('button').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-identities] li').exists()).toBe(true)
  })
})

describe('linking an identity', () => {
  it('offers the providers that have none linked yet, by navigation', async () => {
    const { wrapper } = await opened()

    const links = wrapper.findAll('a[href^="/auth/oidc/"]')
    expect(links.map((link) => link.text())).toEqual(['Link Corp'])
    expect(links[0]!.attributes('href')).toBe(
      '/auth/oidc/corp/start?intent=link&expected_user=0b0e5f0e-3d5c-4a55-9d0e-6f1d4c1b2a10',
    )
    expect(wrapper.text()).toContain('Linking needs')
  })

  it.each([
    [{ providers: [] }, 'No identity provider is set up.'],
    [{ providers: [providers[0]!] }, 'every provider that is set up'],
  ])('says why there is nothing to link: %j', async (options, words) => {
    const { wrapper } = await opened(options)

    expect(wrapper.find('a[href^="/auth/oidc/"]').exists()).toBe(false)
    expect(wrapper.text()).toContain(words)
  })

  it('does not take providers that could not be loaded for none', async () => {
    const { wrapper } = await opened({
      routes: { 'GET /api/v1/auth/options': () => problem(500, 'internal_error') },
    })

    expect(wrapper.text()).toContain('The identity providers could not be loaded.')
    expect(wrapper.text()).not.toContain('No identity provider is set up.')
  })

  it('says on return what was linked, once', async () => {
    const before = await opened({ identities: [] })
    const link = before.wrapper.get('a[href^="/auth/oidc/acme-id/"]')
    link.element.addEventListener('click', (event: Event) => event.preventDefault())
    await link.trigger('click')
    before.wrapper.unmount()

    const { wrapper } = await opened()
    expect(wrapper.get('[role="status"]').text()).toBe('Acme ID is linked.')
    wrapper.unmount()

    const reloaded = await opened()
    expect(reloaded.wrapper.text()).not.toContain('is linked.')
  })

  it('claims nothing when the visitor came back without linking', async () => {
    window.sessionStorage.setItem(
      'tonesmith.linking',
      JSON.stringify({ slug: 'corp', user: '0b0e5f0e-3d5c-4a55-9d0e-6f1d4c1b2a10' }),
    )

    const { wrapper } = await opened()

    expect(wrapper.text()).not.toContain('is linked.')
  })

  it('announces why a link came back without one, and cleans the address', async () => {
    window.sessionStorage.setItem('tonesmith.linking', 'acme-id')
    const { wrapper, router } = await opened({
      path: '/settings/identities?error=identity_linked_elsewhere',
    })

    expect(alerts(wrapper)).toEqual(['This identity is already linked to another account.'])
    expect(router.currentRoute.value.fullPath).toBe('/settings/identities')
    expect(wrapper.text()).not.toContain('is linked.')
  })

  it('asks for a recent sign-in when the link needed one', async () => {
    const { wrapper } = await opened({
      path: '/settings/identities?error=reconfirmation_required',
    })

    expect(wrapper.get('[role="alert"]').text()).toContain('Linking needs a recent sign-in.')
    expect(wrapper.find('[data-action="sign-in-again"]').exists()).toBe(true)
  })
})

describe('unlinking an identity', () => {
  it('asks first and says what then signs the user in', async () => {
    const { wrapper, fetch } = await opened({
      me: { has_passkey: true },
      identities: [
        acme,
        {
          ...acme,
          id: '22222222-2222-4222-8222-222222222222',
          provider_slug: 'corp',
          provider_name: 'Corp',
        },
      ],
    })

    await ask(wrapper)

    expect(dialog(wrapper).get('h2').text()).toBe('Unlink Acme ID?')
    expect(dialog(wrapper).text()).toContain(
      'After this you can sign in with your password, a passkey or Corp.',
    )
    await answer(wrapper, 'cancel')
    expect(fetch.mock.calls.map(([r]) => r.method)).not.toContain('DELETE')
  })

  it.each([
    ['password sign-in is off', { passwordSignIn: false }],
    ['there is no password', { me: { has_password: false } }],
  ])('says that nothing else would sign the user in while %s', async (_, options) => {
    const { wrapper } = await opened(options)

    await ask(wrapper)

    expect(dialog(wrapper).text()).toContain('Nothing else would sign you in')
  })

  it('unlinks, says so and goes to the heading', async () => {
    const { wrapper, toasted } = await opened()

    await unlink(wrapper)

    expect(toasted()).toEqual(['Acme ID is unlinked.'])
    expect(wrapper.find('[data-identities] li').exists()).toBe(false)
    expect(document.activeElement).toBe(wrapper.get('h3').element)
  })

  it('shows the refusal of the last way in, in the words of the server', async () => {
    const { wrapper } = await opened({
      routes: {
        [`DELETE /api/v1/me/identities/${acme.id}`]: () =>
          problem(409, 'last_sign_in_method', 'This is your last way to sign in.'),
      },
    })

    await unlink(wrapper)

    expect(alerts(wrapper)).toEqual(['This is your last way to sign in.'])
    expect(unlinkButton(wrapper).exists()).toBe(true)
  })

  it('asks for a recent sign-in', async () => {
    const { wrapper } = await opened({
      routes: {
        [`DELETE /api/v1/me/identities/${acme.id}`]: () => problem(403, 'reconfirmation_required'),
      },
    })

    await unlink(wrapper)

    expect(wrapper.get('[role="alert"]').text()).toContain('Unlinking needs a recent sign-in.')
  })

  it('leads to sign in when the session has ended', async () => {
    let ended = false
    const { wrapper, router } = await opened({
      routes: {
        'GET /api/v1/me': () =>
          ended ? problem(401, 'unauthenticated') : meResponse({ is_admin: false }),
        [`DELETE /api/v1/me/identities/${acme.id}`]: () => {
          ended = true

          return problem(401, 'unauthenticated')
        },
      },
    })

    await unlink(wrapper)

    expect(router.currentRoute.value.name).toBe('sign-in')
  })
})

describe('what the pages know of the other ways in', () => {
  const options = 'GET /api/v1/auth/options'

  it.each([
    ['being checked', () => new Promise<Response>(() => {})],
    ['could not be checked', () => problem(500, 'internal_error')],
  ])('says that it is %s before unlinking', async (words, respond) => {
    const { wrapper } = await opened({ routes: { [options]: respond } })

    await ask(wrapper)

    expect(dialog(wrapper).text()).toContain(words)
    expect(dialog(wrapper).text()).not.toContain('your password')
  })

  it('does not tell another user what the one before them left to link', async () => {
    window.sessionStorage.setItem(
      'tonesmith.linking',
      JSON.stringify({ slug: 'acme-id', user: 'somebody-else' }),
    )

    const { wrapper } = await opened()

    expect(wrapper.text()).not.toContain('is linked.')
  })
})

describe('the look of the linked identities', () => {
  it('draws the titles, each identity and its action', async () => {
    const { wrapper } = await opened()

    expect(wrapper.get('h3').classes()).toEqual(['title-section'])
    expect(wrapper.get('[data-identities] h4').classes()).toEqual(['title-sub'])
    expect(wrapper.get('#link-heading').classes()).toEqual(['title-sub'])
    expect(wrapper.get('[data-identities] li').classes()).toEqual(
      'flex flex-col gap-2 rounded-lg border border-border p-4'.split(' '),
    )
    expect(wrapper.get('dl').classes()).not.toContain('items-baseline')
    const terms = wrapper.findAll('dt')
    expect(terms).not.toHaveLength(0)
    for (const term of terms) {
      expect(term.classes()).toEqual(['font-semibold'])
    }
    const facts = wrapper.findAll('dd')
    expect(facts).not.toHaveLength(0)
    for (const fact of facts) {
      // A value has the size and the colour of text: only where it breaks is said.
      expect(fact.classes().filter((name) => !name.startsWith('break-'))).toEqual([])
    }
    expect(unlinkButton(wrapper).classes()).toEqual(
      buttonVariants({ variant: 'outline' }).split(' '),
    )
    expect(wrapper.get('[role="status"]').classes()).toEqual(['sr-only'])
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })

  it('draws what was linked as a success', async () => {
    window.sessionStorage.setItem(
      'tonesmith.linking',
      JSON.stringify({ slug: 'acme-id', user: '0b0e5f0e-3d5c-4a55-9d0e-6f1d4c1b2a10' }),
    )

    const { wrapper } = await opened()

    expect(wrapper.get('[role="status"]').classes()).toEqual(
      alertVariants({ variant: 'success' }).split(' '),
    )
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })

  it.each([
    ['a link that failed', '/settings/identities?error=identity_linked_elsewhere', {}],
    [
      'an unlinking that was refused',
      '/settings/identities',
      { [`DELETE /api/v1/me/identities/${acme.id}`]: () => problem(500, 'internal') },
    ],
  ])('draws %s as a failure', async (_, path, routes) => {
    const { wrapper } = await opened({ path, routes })
    if (path === '/settings/identities') {
      await unlink(wrapper)
    }

    expect(wrapper.get('[role="alert"]:not(dialog)').classes()).toEqual(
      alertVariants({ variant: 'destructive' }).split(' '),
    )
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })
})

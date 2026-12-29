import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, RouterView } from 'vue-router'

import { apiKey } from '../../api/client'
import type { components } from '../../api/schema'
import LoadingMessage from '../../components/LoadingMessage.vue'
import { createSession, sessionKey } from '../../composables/useSession'
import { createToasts, toastsKey } from '../../composables/useToasts'
import { createAppRouter } from '../../router'
import { meResponse, problem, stubApi, type Me } from '../../testing/apiStub'
import { installDialogPolyfill } from '../../testing/dialogPolyfill'
import { removeWebAuthn, stubWebAuthn } from '../../testing/webauthn'
import { alertVariants } from '../../components/ui/alert'
import { buttonVariants } from '../../components/ui/button'
import { daisyClassesIn } from '../../testing/recipeClasses'

type SessionInfo = components['schemas']['Session']

const here: SessionInfo = {
  id: '11111111-1111-4111-8111-111111111111',
  current: true,
  created_at: '2026-03-01T08:00:00Z',
  last_used_at: '2026-03-04T09:10:00Z',
  device: 'Mozilla/5.0 (X11; Linux x86_64) Firefox/140.0',
  ip: '203.0.113.7',
}
const elsewhere: SessionInfo = {
  id: '22222222-2222-4222-8222-222222222222',
  current: false,
  created_at: '2026-02-01T08:00:00Z',
  last_used_at: '2026-02-02T09:10:00Z',
  device: '',
  ip: null,
}

type Responder = (request: Request) => Response | Promise<Response>

let removePolyfill: () => void
beforeAll(() => {
  removePolyfill = installDialogPolyfill()
})
afterAll(() => removePolyfill())
enableAutoUnmount(afterEach)
afterEach(removeWebAuthn)

// opened mounts the application's router view on the Sessions section, signed in as me. Ending every session signs the
// user out: the stubbed server answers GET /api/v1/me with 401 afterwards.
async function opened(routes: Record<string, Responder> = {}, me: Partial<Me> = {}) {
  const state = { ended: false }
  const toasts = createToasts()
  const otherUser = vi.fn()
  const { client, fetch } = stubApi({
    'GET /api/v1/me': () =>
      state.ended ? problem(401, 'unauthenticated') : meResponse({ is_admin: false, ...me }),
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    'GET /api/v1/me/identities': () => Response.json([]),
    'GET /api/v1/me/sessions': () => Response.json([here, elsewhere]),
    'DELETE /api/v1/me/sessions': () => {
      state.ended = true

      return new Response(null, { status: 204 })
    },
    ...routes,
  })
  const session = createSession(client, otherUser)
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push('/settings/sessions')
  const wrapper = mount(defineComponent({ render: () => h(RouterView) }), {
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

  return { wrapper, router, session, fetch, toasts, state, otherUser }
}

type Opened = Awaited<ReturnType<typeof opened>>
type Wrapper = Opened['wrapper']

const signOutButton = (wrapper: Wrapper) => wrapper.get('[data-action="sign-out-everywhere"]')
const question = (wrapper: Wrapper) => wrapper.get('dialog[role="alertdialog"]')
const asked = (wrapper: Wrapper) => question(wrapper).find('[data-dialog-box]').exists()
const rows = (wrapper: Wrapper) => wrapper.findAll('[data-sessions-list] > li')

async function ask(wrapper: Wrapper) {
  ;(signOutButton(wrapper).element as HTMLElement).focus()
  await signOutButton(wrapper).trigger('click')
  await flushPromises()
}

async function answer(wrapper: Wrapper, action: 'confirm' | 'cancel') {
  await question(wrapper).get(`[data-action="${action}"]`).trigger('click')
  await flushPromises()
}

const deletions = (fetch: Opened['fetch']) =>
  fetch.mock.calls.filter(([request]) => request.method === 'DELETE')

const toasted = (toasts: Opened['toasts']) => toasts.items.value.map((toast) => toast.message)

const yes = 'Every session of yours ends, including this one, and you sign in again on each device.'
const ends = 'Every session of yours ends, including this one, but'
const no = `${ends} you could not sign in again now: you have no password, passkey or linked identity that can sign you in. Before you sign out, ask an administrator for a password reset link.`
const unknown = `${ends} it could not be checked whether you could sign in again now. Before you sign out, try again, or ask an administrator for help.`
const without = { has_password: false, can_sign_in_again: false }

describe('Sessions section', () => {
  it('lists the sessions with their device, address and times, marking the current one', async () => {
    const { wrapper } = await opened()

    expect(wrapper.get('h3').text()).toBe('Sessions')
    expect(rows(wrapper)).toHaveLength(2)
    const [current, other] = rows(wrapper)
    expect(current!.text()).toContain('This session')
    expect(current!.text()).toContain('Firefox/140.0')
    expect(current!.text()).toContain('203.0.113.7')
    expect(current!.findAll('dt').map((term) => term.text())).toEqual([
      'Device',
      'Address',
      'Signed in',
      'Last used',
    ])
    expect(current!.findAll('time').map((time) => time.attributes('datetime'))).toEqual([
      here.created_at,
      here.last_used_at,
    ])
    expect(other!.text()).not.toContain('This session')
    expect(other!.findAll('dd').map((value) => value.text())).toEqual(
      expect.arrayContaining(['Unknown device', 'Unknown']),
    )
    // There is no operation that ends one other session.
    expect(wrapper.find('[data-sessions-list] button').exists()).toBe(false)
  })

  it('says that it is loading until the list arrives', async () => {
    const { wrapper } = await opened({
      'GET /api/v1/me/sessions': () => new Promise<Response>(() => {}),
    })

    expect(wrapper.findComponent(LoadingMessage).props('text')).toBe('Loading your sessions…')
    expect(wrapper.find('[data-sessions-list]').exists()).toBe(false)
  })

  it('offers another try when the sessions cannot be loaded, and takes the focus to the heading', async () => {
    let failing = true
    const { wrapper } = await opened({
      'GET /api/v1/me/sessions': () =>
        failing ? problem(500, 'internal') : Response.json([here, elsewhere]),
    })
    expect(wrapper.get('[role="alert"]').text()).toBe('Your sessions could not be loaded.')

    failing = false
    ;(wrapper.get('[data-action="retry"]').element as HTMLElement).focus()
    await wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(rows(wrapper)).toHaveLength(2)
    expect(document.activeElement).toBe(wrapper.get('h3').element)
  })

  it('leads to the sign-in page when the session has ended at the load', async () => {
    let ended = false
    const { router, toasts } = await opened({
      'GET /api/v1/me': () => (ended ? problem(401, 'unauthenticated') : meResponse()),
      'GET /api/v1/me/sessions': () => {
        ended = true

        return problem(401, 'unauthenticated')
      },
    })

    expect(router.currentRoute.value.name).toBe('sign-in')
    expect(router.currentRoute.value.query.redirect).toBe('/settings/sessions')
    expect(toasted(toasts)).toEqual(['Your session has ended. Sign in again.'])
  })

  it('asks before it signs out everywhere, with the safe answer focused, and Cancel ends nothing', async () => {
    const { wrapper, fetch } = await opened()

    await ask(wrapper)

    expect(question(wrapper).get('h2').text()).toBe('Sign out everywhere?')
    expect(question(wrapper).text()).toContain(yes)
    expect(document.activeElement).toBe(question(wrapper).get('[data-action="cancel"]').element)
    await answer(wrapper, 'cancel')

    expect(asked(wrapper)).toBe(false)
    expect(deletions(fetch)).toHaveLength(0)
    expect(document.activeElement).toBe(signOutButton(wrapper).element)
  })

  it('names the passkey as a way back in', async () => {
    stubWebAuthn()
    const { wrapper } = await opened({}, { has_passkey: true, has_authenticator: true })

    await ask(wrapper)

    expect(question(wrapper).text()).toContain(
      'you sign in again on each device, with a passkey, or with your password and a code of your authenticator app or a recovery code.',
    )
  })

  it('signs out everywhere, leaves for the sign-in page and says so', async () => {
    const { wrapper, router, session, fetch, toasts } = await opened()

    await ask(wrapper)
    await answer(wrapper, 'confirm')

    expect(deletions(fetch)).toHaveLength(1)
    expect(session.isSignedIn.value).toBe(false)
    expect(router.currentRoute.value.fullPath).toBe('/sign-in')
    expect(toasted(toasts)).toEqual(['You are signed out everywhere.'])
  })

  it('offers it also while the sessions cannot be loaded', async () => {
    const { wrapper, router } = await opened({
      'GET /api/v1/me/sessions': () => problem(500, 'internal'),
    })

    await ask(wrapper)
    await answer(wrapper, 'confirm')

    expect(router.currentRoute.value.name).toBe('sign-in')
  })

  it('tells a user who could not sign in again before they sign out, and lets them', async () => {
    const { wrapper, fetch, router } = await opened({}, without)

    await ask(wrapper)

    expect(question(wrapper).text()).toContain(no)
    // A session on a shared computer must still be endable.
    await answer(wrapper, 'confirm')
    expect(deletions(fetch)).toHaveLength(1)
    expect(router.currentRoute.value.name).toBe('sign-in')
  })

  it('asks the server before it puts the question', async () => {
    let changed = false
    const { wrapper } = await opened({
      'GET /api/v1/me': () => meResponse(changed ? without : {}),
    })

    changed = true
    await ask(wrapper)

    expect(question(wrapper).text()).toContain(no)
  })

  it('promises nothing when the server does not say', async () => {
    let failing = false
    const { wrapper } = await opened({
      'GET /api/v1/me': () => (failing ? problem(500, 'internal') : meResponse()),
    })

    failing = true
    await ask(wrapper)

    expect(question(wrapper).text()).toContain(unknown)
  })

  it.each([
    ['could not sign in again any more', () => meResponse(without), no],
    ['cannot be told whether they could', () => problem(500, 'internal'), unknown],
  ])('asks again, and ends nothing, when the user %s by the answer', async (_, later, words) => {
    let changed = false
    const { wrapper, fetch, router } = await opened({
      'GET /api/v1/me': () => (changed ? later() : meResponse()),
    })
    await ask(wrapper)

    changed = true
    await answer(wrapper, 'confirm')

    expect(deletions(fetch)).toHaveLength(0)
    expect(router.currentRoute.value.name).toBe('sessions')
    expect(asked(wrapper)).toBe(true)
    expect(question(wrapper).text()).toContain(words)
    expect(document.activeElement).toBe(question(wrapper).get('[data-action="cancel"]').element)
  })

  it.each(['before the question', 'at the answer', 'at the sign-out'])(
    'says that the session has ended when it ended %s',
    async (when) => {
      let ended = false
      const { wrapper, router, toasts } = await opened({
        'GET /api/v1/me': () => (ended ? problem(401, 'unauthenticated') : meResponse()),
        'DELETE /api/v1/me/sessions': () => {
          ended = true

          return problem(401, 'unauthenticated')
        },
      })

      ended = when === 'before the question'
      await ask(wrapper)
      if (when !== 'before the question') {
        ended = when === 'at the answer'
        await answer(wrapper, 'confirm')
      }

      expect(router.currentRoute.value.name).toBe('sign-in')
      expect(router.currentRoute.value.query.redirect).toBe('/settings/sessions')
      expect(toasted(toasts)).toEqual(['Your session has ended. Sign in again.'])
    },
  )

  it('has the page loaded anew when another user is signed in by the question', async () => {
    let other = false
    const { wrapper, otherUser, fetch } = await opened({
      'GET /api/v1/me': () =>
        meResponse(other ? { id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa' } : {}),
    })

    other = true
    await ask(wrapper)

    expect(otherUser).toHaveBeenCalled()
    expect(question(wrapper).text()).toContain(unknown)
    expect(deletions(fetch)).toHaveLength(0)
  })

  it('stays on the page with the reason when the server refuses to end the sessions', async () => {
    const { wrapper, router, session } = await opened({
      'DELETE /api/v1/me/sessions': () => problem(500, 'internal'),
    })

    await ask(wrapper)
    await answer(wrapper, 'confirm')

    expect(wrapper.get('p[role="alert"]').text()).toBe(
      'Something went wrong on the server. Try again.',
    )
    expect(session.isSignedIn.value).toBe(true)
    expect(router.currentRoute.value.name).toBe('sessions')
    expect(document.activeElement).toBe(signOutButton(wrapper).element)
  })

  it('says a refusal in a toast when the page was left meanwhile', async () => {
    let release: (response: Response) => void = () => {}
    const { wrapper, router, toasts } = await opened({
      'DELETE /api/v1/me/sessions': () => new Promise<Response>((resolve) => (release = resolve)),
      'PATCH /api/v1/me': () => meResponse(),
    })
    await ask(wrapper)
    await answer(wrapper, 'confirm')
    await router.push('/settings/account')
    await flushPromises()

    release(problem(500, 'internal'))
    await flushPromises()

    expect(toasted(toasts)).toEqual([
      'Signing out everywhere failed. Something went wrong on the server. Try again.',
    ])
  })

  it('says that nothing was ended when the page was left before the question had to be asked again', async () => {
    let held = false
    let release: (response: Response) => void = () => {}
    const { wrapper, router, toasts, fetch } = await opened({
      'GET /api/v1/me': () =>
        held ? new Promise<Response>((resolve) => (release = resolve)) : meResponse(),
    })
    await ask(wrapper)
    held = true
    await answer(wrapper, 'confirm')
    held = false
    await router.push('/settings/account')
    await flushPromises()

    release(meResponse(without))
    await flushPromises()

    expect(deletions(fetch)).toHaveLength(0)
    expect(toasted(toasts)).toEqual([
      'You were not signed out, because you could not sign in again now: you have no password, passkey or linked identity that can sign you in.',
    ])
  })

  it('sends one request, however often the button is pressed while it runs', async () => {
    const { wrapper, fetch } = await opened({
      'DELETE /api/v1/me/sessions': () => new Promise<Response>(() => {}),
    })
    await ask(wrapper)
    await answer(wrapper, 'confirm')

    await signOutButton(wrapper).trigger('click')
    await flushPromises()

    expect(asked(wrapper)).toBe(false)
    expect(deletions(fetch)).toHaveLength(1)
  })
})

describe('signing out everywhere with an authenticator app', () => {
  it('says that signing in again takes a code too', async () => {
    const { wrapper } = await opened({}, { has_authenticator: true })

    await ask(wrapper)

    expect(question(wrapper).text()).toContain(
      'sign in again on each device, with a code of your authenticator app or a recovery code.',
    )
  })
})

describe('the look of the sessions', () => {
  it('draws the title, each session, the action and a refusal', async () => {
    const { wrapper } = await opened({
      'DELETE /api/v1/me/sessions': () => problem(500, 'internal'),
    })

    expect(wrapper.get('h3').classes()).toEqual(['title-section'])
    expect(rows(wrapper)).toHaveLength(2)
    for (const row of rows(wrapper)) {
      expect(row.classes()).toEqual(
        'flex flex-col gap-2 rounded-lg border border-border p-4'.split(' '),
      )
      expect(row.get('dl').classes()).not.toContain('items-baseline')
      for (const term of row.findAll('dt')) {
        expect(term.classes()).toEqual(['font-semibold'])
      }
      for (const fact of row.findAll('dd')) {
        // A value has the size and the colour of text: only where it breaks is said.
        expect(fact.classes().filter((name) => !name.startsWith('break-'))).toEqual([])
      }
    }
    expect(rows(wrapper)[0]!.findAll('dd')).not.toHaveLength(0)
    expect(rows(wrapper)[0]!.get('p').classes()).toEqual(['font-semibold'])
    expect(signOutButton(wrapper).classes()).toEqual(
      buttonVariants({ variant: 'outline' }).split(' '),
    )
    await ask(wrapper)
    await answer(wrapper, 'confirm')
    expect(wrapper.get('p[role="alert"]').classes()).toEqual(
      alertVariants({ variant: 'destructive' }).split(' '),
    )
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })
})

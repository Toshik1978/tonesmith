import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory } from 'vue-router'

import { apiKey } from '../api/client'
import { createSession, sessionKey } from '../composables/useSession'
import { createToasts, toastsKey } from '../composables/useToasts'
import { createAppRouter } from '../router'
import { meResponse, problem, stubApi, type Me } from '../testing/apiStub'
import { removeWebAuthn, stubWebAuthn } from '../testing/webauthn'
import SignInAgain from './SignInAgain.vue'

type Responder = (request: Request) => Response | Promise<Response>

// opened mounts the answer to a refused change on the Account page of a signed-in user. The server says who they are
// with me, and with asked once the page has loaded; signing out ends the session.
async function opened(me: Partial<Me> = {}, asked?: Responder, signOut?: Responder) {
  let loaded = false
  let signedIn = true
  const signOuts = vi.fn()
  const otherUser = vi.fn()
  const toasts = createToasts()
  const { client } = stubApi({
    'GET /api/v1/me': (request) => {
      if (!signedIn) {
        return problem(401, 'unauthenticated')
      }

      return loaded && asked ? asked(request) : meResponse(me)
    },
    'POST /api/v1/auth/sign-out': (request) => {
      signOuts()
      if (signOut) {
        return signOut(request)
      }
      signedIn = false

      return new Response(null, { status: 204 })
    },
  })
  const session = createSession(client, otherUser)
  await session.ensureLoaded()
  const router = createAppRouter(createMemoryHistory(), session)
  await router.push('/settings/account')
  loaded = true
  const wrapper = mount(SignInAgain, {
    attachTo: document.body,
    props: { action: 'Setting a first password', next: 'set the password' },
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
  const ended = () => {
    signedIn = false
  }

  return { wrapper, session, router, signOuts, otherUser, toasts, ended }
}

type Wrapper = Awaited<ReturnType<typeof opened>>['wrapper']

const button = (wrapper: Wrapper) => wrapper.find('[data-action="sign-in-again"]')
const message = (wrapper: Wrapper) => wrapper.get('[role="alert"]').text()

async function press(wrapper: Wrapper) {
  await button(wrapper).trigger('click')
  await flushPromises()
}

const stay = 'Stay signed in and ask an administrator for a password reset link.'
const couldNot = `Setting a first password needs a recent sign-in, but you could not sign in again now: you have no password. ${stay}`
const unknown =
  'Setting a first password needs a recent sign-in, but it could not be checked whether you could sign in again now. Stay signed in and try again, or ask an administrator for help.'

const without = { has_password: false, can_sign_in_again: false }

enableAutoUnmount(afterEach)
afterEach(removeWebAuthn)

describe('signing in again', () => {
  it('offers it to a user who could, and returns to the page afterwards', async () => {
    const { wrapper, session, router, signOuts } = await opened()

    expect(message(wrapper)).toBe(
      'Setting a first password needs a recent sign-in. Sign in again with your password, and then set the password within 5 minutes.',
    )
    expect(wrapper.find('[role="alert"] button').exists()).toBe(false)
    await press(wrapper)

    expect(signOuts).toHaveBeenCalledTimes(1)
    expect(session.isSignedIn.value).toBe(false)
    expect(router.currentRoute.value.name).toBe('sign-in')
    expect(router.currentRoute.value.query.redirect).toBe('/settings/account')
    expect(wrapper.emitted('signedOut')).toHaveLength(1)
  })

  const needs = 'Setting a first password needs a recent sign-in.'
  const within = 'and then set the password within 5 minutes.'

  it.each([
    [{ has_password: false, has_passkey: true }, `Sign in again with your passkey, ${within}`],
    [{ has_passkey: true }, `Sign in again with your passkey, or with your password, ${within}`],
    [
      { has_passkey: true, has_authenticator: true },
      `Sign in again with your passkey, or with your password and a code of your authenticator app or a recovery code, ${within}`,
    ],
  ])('names the ways in of an account with a passkey: %j', async (me, words) => {
    stubWebAuthn()
    const { wrapper } = await opened(me)

    expect(message(wrapper)).toBe(`${needs} ${words}`)
    expect(button(wrapper).exists()).toBe(true)
  })

  it('does not count a passkey in a browser that cannot use one', async () => {
    const { wrapper } = await opened({ has_password: false, has_passkey: true })

    expect(message(wrapper)).toBe(
      `Setting a first password needs a recent sign-in, but you could not sign in again now: this browser cannot use passkeys and you have no password. ${stay}`,
    )
    expect(button(wrapper).exists()).toBe(false)
  })

  it('tells a user who could not to stay signed in, and whom to ask', async () => {
    const { wrapper } = await opened(without)

    expect(message(wrapper)).toBe(couldNot)
    expect(button(wrapper).exists()).toBe(false)
  })

  it.each<[string, Responder]>([
    ['the server fails', () => problem(500, 'internal')],
    [
      'the server does not answer',
      () => {
        throw new TypeError('network down')
      },
    ],
  ])('takes "not known" for "could not" when %s', async (_, asked) => {
    const { wrapper, session } = await opened({}, asked)

    expect(message(wrapper)).toBe(unknown)
    expect(button(wrapper).exists()).toBe(false)
    expect(session.isSignedIn.value).toBe(true)
  })

  it('says nothing until the server has answered', async () => {
    const { wrapper } = await opened({}, () => new Promise<Response>(() => {}))

    expect(wrapper.text()).toBe('')
  })

  it.each([
    ['could not sign in again any more', () => meResponse(without), couldNot],
    ['cannot be told whether they could', () => problem(500, 'internal'), unknown],
  ])('does not sign out a user who %s when they press', async (_, answer, words) => {
    let changed = false
    const { wrapper, session, signOuts } = await opened({}, () =>
      changed ? answer() : meResponse(),
    )
    ;(button(wrapper).element as HTMLElement).focus()

    changed = true
    await press(wrapper)

    expect(signOuts).not.toHaveBeenCalled()
    expect(session.isSignedIn.value).toBe(true)
    expect(message(wrapper)).toBe(words)
    expect(button(wrapper).exists()).toBe(false)
    // The button that had the focus is gone, and the text that stays says why.
    expect(document.activeElement).toBe(wrapper.get('[role="alert"]').element)
  })

  it('does not sign out when it was taken away while the server was asked', async () => {
    let held = false
    let answer: (response: Response) => void = () => {}
    const { wrapper, signOuts } = await opened({}, () =>
      held ? new Promise<Response>((resolve) => (answer = resolve)) : meResponse(),
    )

    held = true
    await press(wrapper)
    wrapper.unmount()
    answer(meResponse())
    await flushPromises()

    expect(signOuts).not.toHaveBeenCalled()
  })

  it('signs out once, however often the button is pressed', async () => {
    const { wrapper, signOuts } = await opened()

    await button(wrapper).trigger('click')
    await press(wrapper)

    expect(signOuts).toHaveBeenCalledTimes(1)
  })

  it('says that signing out failed, and stays', async () => {
    const { wrapper, session, router } = await opened({}, undefined, () => problem(500, 'internal'))

    await press(wrapper)

    expect(message(wrapper)).toContain('Signing out failed. Try again.')
    expect(button(wrapper).exists()).toBe(true)
    expect(session.isSignedIn.value).toBe(true)
    expect(router.currentRoute.value.path).toBe('/settings/account')
  })

  it.each(['before it asks', 'at the press', 'at the sign-out'])(
    'says that the session has ended when it ended %s',
    async (when) => {
      let ended = false
      const { wrapper, router, toasts, signOuts } = await opened(
        {},
        () => {
          if (when === 'before it asks' || ended) {
            return problem(401, 'unauthenticated')
          }

          return meResponse()
        },
        () => {
          ended = true

          return problem(401, 'unauthenticated')
        },
      )
      if (when !== 'before it asks') {
        ended = when === 'at the press'
        await press(wrapper)
      }

      expect(signOuts).toHaveBeenCalledTimes(when === 'at the sign-out' ? 1 : 0)
      expect(router.currentRoute.value.name).toBe('sign-in')
      expect(router.currentRoute.value.query.redirect).toBe('/settings/account')
      expect(toasts.items.value.map((toast) => toast.message)).toEqual([
        'Your session has ended. Sign in again.',
      ])
    },
  )

  it('takes nothing of an answer about another user, and has the page loaded anew', async () => {
    const { wrapper, session, otherUser } = await opened({}, () =>
      meResponse({ id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa' }),
    )

    expect(otherUser).toHaveBeenCalled()
    expect(button(wrapper).exists()).toBe(false)
    expect(session.user.value?.id).toBe('0b0e5f0e-3d5c-4a55-9d0e-6f1d4c1b2a10')
  })
})

describe('the answer to an old sign-in of an account with an authenticator app', () => {
  it('says beforehand that signing in again takes a code too', async () => {
    const { wrapper } = await opened({ has_authenticator: true })

    expect(message(wrapper)).toContain(
      'Sign in again with your password and a code of your authenticator app or a recovery code',
    )
  })
})

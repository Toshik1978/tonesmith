import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, RouterView } from 'vue-router'

import { apiKey } from '../api/client'
import { createSession, sessionKey } from '../composables/useSession'
import { createToasts, toastsKey } from '../composables/useToasts'
import { createAppRouter } from '../router'
import { meResponse, problem, problemWithFields, stubApi } from '../testing/apiStub'
import { refusing, removeWebAuthn, stubWebAuthn, waiting as open } from '../testing/webauthn'
import { alertVariants } from '../components/ui/alert'
import { buttonVariants } from '../components/ui/button'
import { inputClass } from '../components/ui/field'
import { daisyClassesIn } from '../testing/recipeClasses'

enableAutoUnmount(afterEach)

const Notes = defineComponent({ render: () => h('p', 'notes') })

const signedInResponse = () => new Response(null, { status: 204 })

// waiting answers as the service does when it says how long to wait, in seconds.
function waiting(status: number, code: string, seconds: string): Response {
  const response = problem(status, code)
  response.headers.set('retry-after', seconds)

  return response
}

// opened mounts the sign-in page, to which the visitor came from path, with a server that answers signIn.
async function opened(
  path: string,
  signIn: () => Response,
  me?: () => Response,
  code?: () => Response,
  routes: Record<string, () => Response | Promise<Response>> = {},
) {
  let signedIn = false
  const { client, fetch } = stubApi({
    'GET /api/v1/auth/options': () =>
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    'GET /api/v1/me': () => {
      if (!signedIn) {
        return problem(401, 'unauthenticated')
      }

      return me ? me() : meResponse()
    },
    'POST /api/v1/auth/sign-in': () => {
      const response = signIn()
      signedIn = response.status === 204

      return response
    },
    'POST /api/v1/auth/sign-in/code': () => {
      const response = code!()
      signedIn = response.ok

      return response
    },
    ...Object.fromEntries(
      Object.entries(routes).map(([key, respond]) => [
        key,
        async () => {
          const response = await respond()
          if (key.endsWith('/finish')) {
            signedIn = response.status === 204
          }

          return response
        },
      ]),
    ),
  })
  const session = createSession(client)
  const toasts = createToasts()
  const router = createAppRouter(createMemoryHistory(), session)
  // A page beside the start page, which is where a sign-in leads when there is no page to return to.
  router.addRoute({ path: '/notes', component: Notes })
  await router.push(path)
  const wrapper = mount(
    { render: () => h(RouterView) },
    {
      attachTo: document.body,
      global: {
        plugins: [router],
        provide: {
          [sessionKey as symbol]: session,
          [apiKey as symbol]: client,
          [toastsKey as symbol]: toasts,
        },
      },
    },
  )
  await flushPromises()

  const submit = async () => {
    await wrapper.get('input[type="email"]').setValue('user@example.com')
    await wrapper.get('input[type="password"]').setValue('a made-up passphrase')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
  }

  return { wrapper, router, session, fetch, submit, toasts }
}

afterEach(removeWebAuthn)

describe('signing in', () => {
  it('sends the email and password and leaves for the start page', async () => {
    const { router, session, fetch, submit } = await opened(
      '/',
      () => new Response(null, { status: 204 }),
    )
    expect(router.currentRoute.value.name).toBe('sign-in')

    await submit()

    const sent = fetch.mock.calls
      .map(([request]) => request)
      .find(({ method }) => method === 'POST')!
    expect(await sent.json()).toEqual({
      email: 'user@example.com',
      password: 'a made-up passphrase',
    })
    expect(session.isSignedIn.value).toBe(true)
    expect(router.currentRoute.value.fullPath).toBe('/')
  })

  it('returns to the page that was asked for, with its query and fragment', async () => {
    const { router, submit } = await opened(
      '/notes?sort=name#top',
      () => new Response(null, { status: 204 }),
    )
    expect(router.currentRoute.value.name).toBe('sign-in')

    await submit()

    expect(router.currentRoute.value.fullPath).toBe('/notes?sort=name#top')
  })

  it('goes to the start page for a return address that leads elsewhere', async () => {
    const { router, submit } = await opened(
      '/sign-in?redirect=//evil.example.com',
      () => new Response(null, { status: 204 }),
    )

    await submit()

    expect(router.currentRoute.value.fullPath).toBe('/')
  })

  it('shows the refusal in the words of the server and stays', async () => {
    const { wrapper, router, submit } = await opened('/', () =>
      problem(401, 'invalid_credentials', 'The email or password is not correct.'),
    )

    await submit()

    expect(wrapper.get('[role="alert"]').text()).toBe('The email or password is not correct.')
    expect(router.currentRoute.value.name).toBe('sign-in')
  })

  it('says that the server did not answer', async () => {
    const { wrapper, submit } = await opened('/', () => {
      throw new TypeError('network down')
    })

    await submit()

    expect(wrapper.get('[role="alert"]').text()).toBe('The server did not answer. Try again.')
  })

  // Password managers fill and save by these; paste is never in their way.
  it('asks for a labelled email and password that password managers recognise', async () => {
    const { wrapper } = await opened('/sign-in', signedInResponse)

    expect(wrapper.get('h2').text()).toBe('Sign in')
    const email = wrapper.get('input[type="email"]')
    const password = wrapper.get('input[type="password"]')
    expect(wrapper.get(`label[for="${email.attributes('id')}"]`).text()).toContain('Email')
    expect(wrapper.get(`label[for="${password.attributes('id')}"]`).text()).toContain('Password')
    expect(email.attributes('autocomplete')).toBe('username')
    expect(password.attributes('autocomplete')).toBe('current-password')
    expect(email.attributes('required')).toBeDefined()
    expect(password.attributes('maxlength')).toBeUndefined()
  })

  it('clears a refused password and puts the focus back into it', async () => {
    const { wrapper, submit } = await opened('/', () =>
      problem(401, 'invalid_credentials', 'The email or password is not correct.'),
    )

    await submit()

    const password = wrapper.get<HTMLInputElement>('input[type="password"]')
    expect(password.element.value).toBe('')
    expect(document.activeElement).toBe(password.element)
    expect(wrapper.get('button[type="submit"]').attributes('aria-disabled')).toBeUndefined()
    expect(wrapper.get<HTMLInputElement>('input[type="email"]').element.value).toBe(
      'user@example.com',
    )
  })

  it.each([
    [429, 'throttled', '60', 'Too many failed sign-ins. Try again in 1 minute.'],
    [429, 'throttled', '840', 'Too many failed sign-ins. Try again in 14 minutes.'],
    [429, 'throttled', '1', 'Too many failed sign-ins. Try again in 1 second.'],
    [503, 'busy', '10', 'The service is busy right now. Try again in 10 seconds.'],
  ])('says when to try again after %i %s, Retry-After %s', async (status, code, wait, message) => {
    const { wrapper, submit } = await opened('/', () => waiting(status, code, wait))

    await submit()

    expect(wrapper.get('[role="alert"]').text()).toBe(message)
  })

  it('marks the field the server refuses, and gives it the focus', async () => {
    const { wrapper, submit } = await opened('/', () =>
      problemWithFields([{ field: 'email', message: 'Enter an email address.' }]),
    )

    await submit()

    const email = wrapper.get('input[type="email"]')
    expect(email.attributes('aria-invalid')).toBe('true')
    expect(wrapper.get(`[id="${email.attributes('aria-describedby')}"]`).text()).toBe(
      'Enter an email address.',
    )
    expect(document.activeElement).toBe(email.element)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.get('input[type="password"]').attributes('aria-invalid')).toBeUndefined()
  })

  it('takes no second press while the sign-in runs', async () => {
    let answer: (response: Response) => void = () => {}
    const { wrapper, fetch, submit } = await opened(
      '/',
      () => new Promise<Response>((resolve) => (answer = resolve)) as unknown as Response,
    )

    await submit()
    await submit()

    expect(wrapper.get('button[type="submit"]').attributes('aria-disabled')).toBe('true')
    expect(wrapper.get('input[type="email"]').attributes('readonly')).toBeDefined()
    expect(fetch.mock.calls.filter(([request]) => request.method === 'POST')).toHaveLength(1)
    answer(signedInResponse())
    await flushPromises()
  })

  it('says so when the account cannot be read after signing in, and tries again', async () => {
    let failing = true
    const { wrapper, router, session, submit } = await opened('/', signedInResponse, () =>
      failing ? problem(500, 'internal_error') : meResponse(),
    )

    await submit()

    expect(router.currentRoute.value.name).toBe('sign-in')
    expect(wrapper.get('[role="alert"]').text()).toBe(
      'You are signed in, but your account could not be loaded.',
    )
    expect(wrapper.get<HTMLInputElement>('input[type="password"]').element.value).toBe('')

    failing = false
    await wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(session.isSignedIn.value).toBe(true)
    expect(router.currentRoute.value.fullPath).toBe('/')
  })
})

describe('an account with an authenticator app', () => {
  const next = () => Response.json({ next: 'code' })
  const codeAccepted = () => Response.json({ recovery_code_used: false, recovery_codes_left: 8 })

  // giveCode answers the code step, which the right password leads to.
  async function giveCode(page: Awaited<ReturnType<typeof opened>>) {
    await page.wrapper.get('input[name="code"]').setValue('123456')
    await page.wrapper.get('form').trigger('submit')
    await flushPromises()
  }

  it('asks for the code with no password left in the page, and signs in with it', async () => {
    const page = await opened('/notes', next, undefined, codeAccepted)

    await page.submit()

    expect(page.router.currentRoute.value.name).toBe('sign-in')
    expect(page.wrapper.find('input[type="password"]').exists()).toBe(false)
    expect(document.activeElement).toBe(page.wrapper.get('input[name="code"]').element)

    await giveCode(page)

    expect(page.session.isSignedIn.value).toBe(true)
    expect(page.router.currentRoute.value.fullPath).toBe('/notes')
  })

  it('goes back to an empty password field and says why when the step has expired', async () => {
    const page = await opened('/', next, undefined, () =>
      problem(401, 'sign_in_expired', 'The sign-in is over. Enter the password again.'),
    )
    await page.submit()

    await giveCode(page)

    expect(page.wrapper.get('[role="alert"]').text()).toBe(
      'The sign-in is over. Enter the password again.',
    )
    const password = page.wrapper.get('input[type="password"]').element as HTMLInputElement
    expect(password.value).toBe('')
    expect(document.activeElement).toBe(password)
    expect(page.wrapper.find('input[name="code"]').exists()).toBe(false)
  })

  it('offers another try when the account cannot be loaded after the code', async () => {
    let broken = true
    const page = await opened(
      '/',
      next,
      () => (broken ? problem(500, 'internal_error') : meResponse()),
      codeAccepted,
    )
    await page.submit()

    await giveCode(page)

    expect(page.wrapper.get('[role="alert"]').text()).toContain('your account could not be loaded')
    expect(page.wrapper.get('input[name="code"]').isVisible()).toBe(false)
    broken = false
    await page.wrapper
      .findAll('button')
      .find((button) => button.text() === 'Try again')!
      .trigger('click')
    await flushPromises()
    expect(page.router.currentRoute.value.fullPath).toBe('/')
  })

  it('is signed in before Continue is pressed after a recovery code', async () => {
    const page = await opened('/', next, undefined, () =>
      Response.json({ recovery_code_used: true, recovery_codes_left: 7 }),
    )
    await page.submit()

    await giveCode(page)

    expect(page.wrapper.text()).toContain('7 recovery codes left')
    expect(page.session.isSignedIn.value).toBe(true)
    await page.router.push('/notes')
    expect(page.router.currentRoute.value.fullPath).toBe('/notes')
  })

  // afterRecoveryCode signs in up to the notice about the recovery codes, on a server that can fail to say who is signed
  // in while broken.
  async function afterRecoveryCode(broken: { me: boolean }) {
    const page = await opened(
      '/notes',
      next,
      () => (broken.me ? problem(500, 'internal_error') : meResponse()),
      () => Response.json({ recovery_code_used: true, recovery_codes_left: 7 }),
    )
    await page.submit()
    await giveCode(page)

    return page
  }

  const press = async (page: Awaited<ReturnType<typeof opened>>, name: string) => {
    await page.wrapper
      .findAll('button')
      .find((button) => button.text() === name)!
      .trigger('click')
    await flushPromises()
  }

  // onlyTheLoadFailed expects the page to say that the account could not be loaded, and nothing of a sign-out.
  function onlyTheLoadFailed(page: Awaited<ReturnType<typeof opened>>) {
    expect(page.wrapper.text()).toContain('your account could not be loaded')
    expect(page.wrapper.text()).not.toContain('signed out')
    expect(page.wrapper.find('input[type="password"]').exists()).toBe(false)
  }

  it('does not take a failed read of the account on Continue for a sign-out', async () => {
    const broken = { me: false }
    const page = await afterRecoveryCode(broken)
    broken.me = true

    await press(page, 'Continue')

    onlyTheLoadFailed(page)
    broken.me = false
    await press(page, 'Try again')
    expect(page.router.currentRoute.value.fullPath).toBe('/notes')
  })

  it('keeps the notice when the account cannot be read as the code is accepted', async () => {
    const broken = { me: true }
    const page = await afterRecoveryCode(broken)

    expect(page.wrapper.text()).toContain('7 recovery codes left')
    expect(page.wrapper.text()).not.toContain('signed out')
    expect(page.wrapper.find('input[type="password"]').exists()).toBe(false)

    await press(page, 'Continue')
    onlyTheLoadFailed(page)
    broken.me = false
    await press(page, 'Try again')
    expect(page.router.currentRoute.value.fullPath).toBe('/notes')
  })
})

describe('signing in with a passkey', () => {
  const ceremony = () =>
    Response.json({ ceremony_id: '0192f3a0-1c1e-7000-8000-000000000001', options: {} })
  const passkeys = {
    'POST /api/v1/auth/passkey/start': ceremony,
    'POST /api/v1/auth/passkey/finish': signedInResponse,
  }
  const passwordOnly = () => new Response(null, { status: 500 })

  const withRoutes = (
    routes: Record<string, () => Response | Promise<Response>> = {},
    path = '/notes',
  ) => opened(path, passwordOnly, undefined, undefined, { ...passkeys, ...routes })

  type Opened = Awaited<ReturnType<typeof opened>>

  const button = (page: Opened) =>
    page.wrapper.findAll('button').find((found) => found.text() === 'Sign in with a passkey')
  const press = async (page: Opened) => {
    ;(button(page)!.element as HTMLElement).focus()
    await button(page)!.trigger('click')
    await flushPromises()
  }
  const posts = (page: Opened) =>
    page.fetch.mock.calls
      .map(([request]) => request)
      .filter((request) => request.method === 'POST')
      .map((request) => new URL(request.url).pathname)

  it('signs in without an address or a password and returns to the page asked for', async () => {
    stubWebAuthn()
    const page = await withRoutes()

    // Nothing is started before the person asks: each start takes a place of their network.
    expect(posts(page)).toEqual([])
    await press(page)

    expect(posts(page)).toEqual(['/api/v1/auth/passkey/start', '/api/v1/auth/passkey/finish'])
    expect(page.session.isSignedIn.value).toBe(true)
    expect(page.router.currentRoute.value.fullPath).toBe('/notes')
  })

  it('is not offered where the browser cannot use passkeys', async () => {
    const page = await withRoutes()

    expect(button(page)).toBeUndefined()
  })

  it('is not offered where the instance cannot use passkeys', async () => {
    stubWebAuthn()
    const page = await withRoutes({
      'GET /api/v1/auth/options': () => Response.json({ password_sign_in: true, passkeys: false }),
    })

    expect(button(page)).toBeUndefined()
  })

  it('is offered when the server cannot say what the instance can do', async () => {
    stubWebAuthn()
    const page = await withRoutes({
      'GET /api/v1/auth/options': () => problem(500, 'internal_error'),
    })

    expect(button(page)).toBeDefined()
  })

  it('says nothing when the person closes the dialog of the device', async () => {
    stubWebAuthn({ get: refusing('NotAllowedError') })
    const page = await withRoutes()

    await press(page)

    expect(page.wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(button(page)!.attributes('aria-disabled')).toBeUndefined()
    expect(document.activeElement).toBe(button(page)!.element)
  })

  it.each([
    [
      'a refused answer',
      () => problem(401, 'passkey_refused', 'The passkey was not accepted.'),
      'The passkey was not accepted.',
    ],
    [
      'a failing server',
      () => problem(500, 'internal_error'),
      'Something went wrong on the server. Try again.',
    ],
  ])('says so for %s', async (_, respond, says) => {
    stubWebAuthn()
    const page = await withRoutes({ 'POST /api/v1/auth/passkey/finish': respond })

    await press(page)

    expect(page.wrapper.get('[role="alert"]').text()).toBe(says)
    expect(page.router.currentRoute.value.name).toBe('sign-in')
  })

  it('says when to try again when too many sign-ins are under way', async () => {
    stubWebAuthn()
    const page = await withRoutes({
      'POST /api/v1/auth/passkey/start': () => waiting(429, 'throttled', '60'),
    })

    await press(page)

    expect(page.wrapper.get('[role="alert"]').text()).toBe(
      'Too many sign-ins in progress. Try again in 1 minute.',
    )
  })

  it('says so when the device fails', async () => {
    stubWebAuthn({ get: refusing('SecurityError') })
    const page = await withRoutes()

    await press(page)

    expect(page.wrapper.get('[role="alert"]').text()).toBe(
      'The passkey could not be used. Try again.',
    )
  })

  it('takes no other press while the dialog of the device is open', async () => {
    const device = stubWebAuthn({ get: open })
    const page = await withRoutes()

    await press(page)
    await press(page)
    await page.submit()

    expect(device.get).toHaveBeenCalledTimes(1)
    expect(posts(page)).toEqual(['/api/v1/auth/passkey/start'])
    expect(button(page)!.attributes('aria-disabled')).toBe('true')
    expect(page.wrapper.get('button[type="submit"]').attributes('aria-disabled')).toBe('true')
    expect(page.wrapper.get('[role="status"]').text()).toBe('Waiting for your device…')
  })

  it('says no more that it waits once the dialog of the device is closed', async () => {
    stubWebAuthn({ get: refusing('NotAllowedError') })
    const page = await withRoutes()

    await press(page)

    expect(page.wrapper.get('[role="status"]').text()).toBe('')
  })

  it('is not offered while the code of the authenticator app is asked for', async () => {
    stubWebAuthn()
    const page = await opened('/', () => Response.json({ next: 'code' }))
    expect(button(page)).toBeDefined()

    await page.submit()

    expect(page.wrapper.find('input[name="code"]').exists()).toBe(true)
    expect(button(page)).toBeUndefined()
  })

  // leftBeforeTheAnswer leaves the page while the server has the answer of the device, and then lets it answer.
  async function leftBeforeTheAnswer(response: Response) {
    stubWebAuthn()
    let respond!: (answered: Response) => void
    const page = await withRoutes({
      'POST /api/v1/auth/passkey/finish': () => new Promise<Response>((done) => (respond = done)),
    })
    await press(page)

    // To another page: unmounting the whole application would reset the router too.
    await page.router.push('/link')
    respond(response)
    await flushPromises()

    return page
  }

  it('leads nowhere when the sign-in is answered after the page was left', async () => {
    const page = await leftBeforeTheAnswer(signedInResponse())

    expect(page.session.isSignedIn.value).toBe(true)
    expect(page.router.currentRoute.value.name).toBe('link-complete')
  })

  it('says in a toast what was refused after the page was left', async () => {
    const page = await leftBeforeTheAnswer(
      problem(401, 'passkey_refused', 'The passkey was not accepted.'),
    )

    expect(page.toasts.items.value.map((toast) => toast.message)).toEqual([
      'Signing in failed. The passkey was not accepted.',
    ])
  })

  it('closes the dialog of the device when the page is left', async () => {
    const device = stubWebAuthn({ get: open })
    const page = await withRoutes()
    await press(page)

    page.wrapper.unmount()
    await flushPromises()

    expect(device.get.mock.calls[0]![0].signal!.aborted).toBe(true)
    expect(posts(page)).toEqual(['/api/v1/auth/passkey/start'])
  })
})

const acme = { slug: 'acme-id', display_name: 'Acme ID' }

// options answers what the sign-in page offers.
const options =
  (given: { password_sign_in?: boolean; passkeys?: boolean; providers?: (typeof acme)[] } = {}) =>
  () =>
    Response.json({ password_sign_in: true, passkeys: true, providers: [acme], ...given })

// signInPage opens the sign-in page at path with what the instance offers.
function signInPage(
  given: Parameters<typeof options>[0] = {},
  path = '/sign-in',
  signIn: () => Response = signedInResponse,
  code?: () => Response,
) {
  return opened(path, signIn, undefined, code, { 'GET /api/v1/auth/options': options(given) })
}

const providerLinks = (wrapper: Awaited<ReturnType<typeof opened>>['wrapper']) =>
  wrapper.findAll('a[href^="/auth/oidc/"]').map((link) => [link.text(), link.attributes('href')])

describe('signing in through a provider', () => {
  beforeEach(() => window.sessionStorage.clear())

  it('offers a link for each provider beside the password', async () => {
    const { wrapper } = await signInPage()

    expect(providerLinks(wrapper)).toEqual([
      ['Sign in with Acme ID', '/auth/oidc/acme-id/start?intent=signin'],
    ])
    expect(wrapper.find('input[type="password"]').exists()).toBe(true)
  })

  it('shows only that it is loading until it is known what the page offers', async () => {
    const { wrapper } = await opened('/sign-in', signedInResponse, undefined, undefined, {
      'GET /api/v1/auth/options': () => new Promise<Response>(() => {}),
    })

    expect(wrapper.find('input').exists()).toBe(false)
    await vi.waitFor(() => expect(wrapper.text()).toContain('Checking how you can sign in…'))
  })

  it('offers no provider and the password when the options cannot be had', async () => {
    const { wrapper } = await opened('/sign-in', signedInResponse, undefined, undefined, {
      'GET /api/v1/auth/options': () => problem(500, 'internal_error'),
    })

    expect(providerLinks(wrapper)).toEqual([])
    expect(wrapper.find('input[type="password"]').exists()).toBe(true)
  })

  it('has no password form while password sign-in is off', async () => {
    stubWebAuthn()
    const { wrapper } = await signInPage({ password_sign_in: false })

    expect(wrapper.find('form').exists()).toBe(false)
    expect(wrapper.find('input').exists()).toBe(false)
    expect(wrapper.text()).toContain('Password sign-in is turned off on this instance.')
    expect(wrapper.text()).toContain('Sign in with a passkey')
    expect(providerLinks(wrapper)).toHaveLength(1)
  })

  it('says whom to ask when there is no way to sign in at all', async () => {
    const { wrapper } = await signInPage({ password_sign_in: false, providers: [] })

    expect(wrapper.find('form').exists()).toBe(false)
    expect(wrapper.find('button').exists()).toBe(false)
    expect(wrapper.text()).toContain('no other way to sign in is available here')
    expect(wrapper.text()).toContain('Ask an administrator')
  })

  it('takes the form away when the server says that password sign-in was turned off', async () => {
    let on = true
    const { wrapper, submit } = await opened(
      '/sign-in',
      () => problem(403, 'password_sign_in_off', 'Password sign-in is turned off.'),
      undefined,
      undefined,
      { 'GET /api/v1/auth/options': () => options({ password_sign_in: on })() },
    )

    on = false
    await submit()

    expect(wrapper.find('form').exists()).toBe(false)
    expect(wrapper.get('[role="alert"]').text()).toBe('Password sign-in is turned off.')
    expect(providerLinks(wrapper)).toHaveLength(1)
    expect(document.activeElement).toBe(wrapper.get('h2').element)
  })

  it('takes the alert away when another try finds password sign-in on', async () => {
    let answer = options({ password_sign_in: true })
    const { wrapper, submit } = await opened(
      '/sign-in',
      () => problem(403, 'password_sign_in_off', 'Password sign-in is turned off.'),
      undefined,
      undefined,
      { 'GET /api/v1/auth/options': () => answer() },
    )
    answer = () => problem(500, 'internal_error')
    await submit()
    expect(wrapper.text()).toContain('Password sign-in is turned off.')

    answer = options({ password_sign_in: true })
    await wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(wrapper.text()).not.toContain('Password sign-in is turned off.')
  })

  it('takes the code step away when password sign-in was turned off meanwhile', async () => {
    let on = true
    const { wrapper, submit } = await opened(
      '/sign-in',
      () => Response.json({ next: 'code' }),
      undefined,
      () => problem(403, 'password_sign_in_off', 'Password sign-in is turned off.'),
      { 'GET /api/v1/auth/options': () => options({ password_sign_in: on })() },
    )
    await submit()

    on = false
    await wrapper.get('input[name="code"]').setValue('123456')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(wrapper.find('form').exists()).toBe(false)
    expect(wrapper.get('[role="alert"]').text()).toBe('Password sign-in is turned off.')
  })

  it.each([
    ['provider_unavailable', 'The provider could not be reached.'],
    ['sign_in_refused', 'This identity is not linked to an account here.'],
    ['something_new', 'Signing in with the provider failed. Try again.'],
  ])('announces a sign-in that came back with %s, and cleans the address', async (code, words) => {
    const { wrapper, router } = await signInPage({}, `/sign-in?error=${code}`)

    expect(wrapper.get('[role="alert"]').text()).toContain(words)
    expect(wrapper.text()).not.toContain(code)
    expect(router.currentRoute.value.fullPath).toBe('/sign-in')
  })

  it('keeps the page to return to for the way through the provider', async () => {
    await signInPage({}, '/sign-in?redirect=/notes')

    expect(window.sessionStorage.getItem('tonesmith.return_path')).toBe('/notes')
  })

  it('returns to that page after a sign-in that failed at the provider', async () => {
    window.sessionStorage.setItem('tonesmith.return_path', '/notes')
    const { router, submit } = await signInPage({}, '/sign-in?error=provider_denied')

    await submit()

    expect(router.currentRoute.value.path).toBe('/notes')
    expect(window.sessionStorage.getItem('tonesmith.return_path')).toBeNull()
  })

  it('forgets a page to return to when the visit has none', async () => {
    window.sessionStorage.setItem('tonesmith.return_path', '/notes')

    await signInPage()

    expect(window.sessionStorage.getItem('tonesmith.return_path')).toBeNull()
  })
})

describe('providers that are not known', () => {
  beforeEach(() => window.sessionStorage.clear())

  it('are said to be missing, with another try beside the password form', async () => {
    let failing = true
    const { wrapper } = await opened('/sign-in', signedInResponse, undefined, undefined, {
      'GET /api/v1/auth/options': () => (failing ? problem(500, 'internal_error') : options()()),
    })
    expect(wrapper.text()).toContain('The identity providers could not be loaded.')
    expect(wrapper.find('input[type="password"]').exists()).toBe(true)

    failing = false
    await wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(providerLinks(wrapper)).toHaveLength(1)
    expect(wrapper.text()).not.toContain('could not be loaded')
  })

  it('are not said to be missing when they were read', async () => {
    const { wrapper } = await signInPage()

    expect(wrapper.text()).not.toContain('could not be loaded')
  })
})

describe('the passkey button and the providers', () => {
  it('stand in one group, and the empty status takes no room in it', async () => {
    stubWebAuthn()
    const { wrapper } = await signInPage()

    const group = wrapper.get('[data-other-ways]')
    expect(group.find('button').exists()).toBe(true)
    expect(group.find('a[href^="/auth/oidc/"]').exists()).toBe(true)
    expect(group.classes()).toContain('gap-2')
    expect(group.get('[role="status"]').classes()).toEqual(['sr-only'])
  })
})

describe('a join that failed', () => {
  beforeEach(() => window.sessionStorage.clear())

  const message = async (code: string) => {
    const { wrapper } = await signInPage({}, `/sign-in?error=${code}`)

    return wrapper.get('[role="alert"]').text()
  }

  it.each([
    'flow_gone',
    'provider_denied',
    'provider_unavailable',
    'provider_not_found',
    'not_verified',
    'identity_linked_elsewhere',
    'throttled',
    'internal_error',
  ])('sends the invitee back to the invite link after %s, once', async (code) => {
    window.sessionStorage.setItem('tonesmith.joining', '1')

    expect(await message(code)).toContain('pen your invite link again')
    expect(await message(code)).not.toContain('invite link')
  })

  it('does not when the invite itself is gone', async () => {
    window.sessionStorage.setItem('tonesmith.joining', '1')

    const words = await message('link_gone')

    expect(words).toContain('expired or has already been used')
    expect(words).not.toContain('again')
  })

  it('is forgotten by a visit without a failure', async () => {
    window.sessionStorage.setItem('tonesmith.joining', '1')

    await signInPage()

    expect(window.sessionStorage.getItem('tonesmith.joining')).toBeNull()
  })
})

describe('the look of the sign-in page', () => {
  const outline = buttonVariants({ variant: 'outline' }).split(' ')
  const button = (wrapper: Awaited<ReturnType<typeof opened>>['wrapper'], text: string) =>
    wrapper.findAll('button').find((found) => found.text() === text)!

  it('draws the title, the fields and one main action, the other ways in outline', async () => {
    stubWebAuthn()
    const { wrapper } = await signInPage()

    expect(wrapper.get('h2').classes()).toEqual(['title-page'])
    for (const input of wrapper.findAll('input')) {
      expect(input.classes()).toEqual(inputClass.split(' '))
    }
    for (const label of wrapper.findAll('label')) {
      expect(label.classes()).toEqual(['font-semibold'])
    }
    expect(button(wrapper, 'Sign in').classes()).toEqual(buttonVariants().split(' '))
    expect(button(wrapper, 'Sign in with a passkey').classes()).toEqual(outline)
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })

  it('draws a refusal as a destructive alert', async () => {
    const { wrapper, submit } = await opened('/', () => problem(401, 'invalid_credentials'))

    await submit()

    expect(wrapper.get('[role="alert"]').classes()).toEqual(
      alertVariants({ variant: 'destructive' }).split(' '),
    )
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })

  it('draws the message of a refused field in destructive', async () => {
    const { wrapper, submit } = await opened('/', () =>
      problemWithFields([
        { field: 'email', message: 'must be an email address' },
        { field: 'password', message: 'is required' },
      ]),
    )

    await submit()

    for (const input of wrapper.findAll('input')) {
      const id = input.attributes('aria-describedby')
      expect(wrapper.get(`[id="${id}"]`).classes()).toEqual(['text-destructive'])
    }
    expect(daisyClassesIn(wrapper.element)).toEqual([])
  })
})

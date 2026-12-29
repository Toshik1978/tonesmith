import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createWebHistory } from 'vue-router'

import { apiKey } from '../api/client'
import CodeStep from '../components/CodeStep.vue'
import { createSession, sessionKey } from '../composables/useSession'
import { createAppRouter } from '../router'
import { meResponse, problem, problemWithFields, stubApi } from '../testing/apiStub'
import LinkComplete from './LinkComplete.vue'
import { alertVariants } from '../components/ui/alert'
import { buttonVariants } from '../components/ui/button'
import { inputClass } from '../components/ui/field'
import { daisyClassesIn, setTwice } from '../testing/recipeClasses'

const token = 'A'.repeat(43)
const password = 'correct horse battery'

interface Options {
  // fragment is the URL fragment the page is opened with; the default is the token.
  fragment?: string
  inspect?: () => Response | Promise<Response>
  complete?: () => Response
  // signedIn opens the page in a browser where a user is signed in already.
  signedIn?: boolean
  // me answers who is signed in once the link is completed.
  me?: () => Response
  // code answers the code that an account with an authenticator app is asked for.
  code?: () => Response
  // security answers how the account is protected, which is asked after a reset of one with passkeys.
  security?: () => Response
  // offers answers what the instance offers to sign in with.
  offers?: () => Response | Promise<Response>
  // identities answers the identities of the account, which are asked after a reset.
  identities?: () => Response
}

const openLink = () =>
  Response.json({
    id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa',
    purpose: 'setup',
    email: 'admin@example.com',
    expires_at: '2026-12-10T00:00:00Z',
  })

enableAutoUnmount(afterEach)

afterEach(() => window.history.replaceState(null, '', '/'))

// opened mounts the link page the way the browser would open it, with the stubbed server answering. The router keeps
// its history in the browser's, so that what the page leaves in the address and the history can be read.
async function opened(options: Options = {}) {
  let signedIn = options.signedIn ?? false
  const { client, fetch } = stubApi({
    'GET /api/v1/me': () => {
      if (!signedIn) {
        return problem(401, 'unauthenticated')
      }

      return options.me ? options.me() : meResponse()
    },
    'POST /api/v1/links/inspect': options.inspect ?? openLink,
    'POST /api/v1/links/complete':
      options.complete ??
      (() => {
        signedIn = true

        return new Response(null, { status: 204 })
      }),
    'GET /api/v1/me/security': () => options.security!(),
    'GET /api/v1/me/identities': () => options.identities?.() ?? Response.json([]),
    'GET /api/v1/auth/options': () =>
      options.offers?.() ??
      Response.json({ password_sign_in: true, passkeys: true, providers: [] }),
    'POST /api/v1/auth/sign-in/code': () => {
      const response = options.code!()
      signedIn = response.ok

      return response
    },
  })
  const session = createSession(client)
  window.history.replaceState(null, '', `/link#${options.fragment ?? token}`)
  const router = createAppRouter(createWebHistory(), session)
  await router.push(window.location.pathname + window.location.hash)
  const leaveFor = vi.fn()
  const wrapper = mount(LinkComplete, {
    attachTo: document.body,
    props: { leaveFor },
    global: {
      plugins: [router],
      provide: { [sessionKey as symbol]: session, [apiKey as symbol]: client },
    },
  })
  await flushPromises()

  return { wrapper, router, session, fetch, leaveFor }
}

type Opened = Awaited<ReturnType<typeof opened>>

// requested lists the requests the page sent, as "METHOD /path".
function requested(fetch: Opened['fetch']) {
  return fetch.mock.calls.map(([r]) => `${r.method} ${new URL(r.url).pathname}`)
}

// requestBody returns the JSON body of the first request the page sent to the path.
async function requestBody(fetch: Opened['fetch'], path: string) {
  const request = fetch.mock.calls.map(([r]) => r).find((r) => new URL(r.url).pathname === path)

  return request ? ((await request.clone().json()) as Record<string, unknown>) : undefined
}

async function fillAndSubmit(wrapper: Opened['wrapper'], name = 'Ada Admin', secret = password) {
  await wrapper.get('input[name="display_name"]').setValue(name)
  await wrapper.get('input[name="password"]').setValue(secret)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
}

// describedBy returns the texts that describe the field, in the order in which a screen reader says them.
function describedBy(wrapper: Opened['wrapper'], name: string) {
  const ids = wrapper.get(`input[name="${name}"]`).attributes('aria-describedby') ?? ''

  return ids
    .split(' ')
    .filter(Boolean)
    .map((id) => wrapper.get(`[id="${id}"]`).text())
}

const hint = 'At least 12 characters. Common passwords are refused.'

describe('the page of a one-time link', () => {
  it('sends the token of the fragment in the request body only', async () => {
    const { fetch } = await opened()

    expect(await requestBody(fetch, '/api/v1/links/inspect')).toEqual({ token })
    for (const [request] of fetch.mock.calls) {
      expect(request.url).not.toContain(token)
      expect(JSON.stringify([...request.headers])).not.toContain(token)
    }
  })

  it('removes the token from the address bar and the history', async () => {
    const before = window.history.length

    await opened()

    expect(window.location.pathname).toBe('/link')
    expect(window.location.hash).toBe('')
    expect(JSON.stringify(window.history.state)).not.toContain(token)
    expect(window.history).toHaveLength(before)
  })

  it('takes the token of a second link opened in the same tab', async () => {
    const second = 'B'.repeat(43)
    let gone = true
    const { wrapper, router, fetch } = await opened({
      inspect: () => (gone ? problem(410, 'link_gone') : openLink()),
    })

    gone = false
    await router.push(`/link#${second}`)
    await flushPromises()

    expect(window.location.hash).toBe('')
    expect(wrapper.find('form').exists()).toBe(true)
    const sent = fetch.mock.calls.map(([r]) => r).filter((r) => r.url.endsWith('/links/inspect'))
    expect(await sent.at(-1)!.json()).toEqual({ token: second })
  })

  it('asks for a display name and a password, with the rules said beforehand', async () => {
    const { wrapper } = await opened()

    expect(wrapper.get('h2').text()).toBe('Set up your account')
    const email = wrapper.get<HTMLInputElement>('input[name="email"]')
    expect(email.element.value).toBe('admin@example.com')
    // The address is there for a password manager to save with the password; it cannot be changed.
    expect(email.attributes('autocomplete')).toBe('username')
    expect(email.attributes('readonly')).toBeDefined()
    expect(wrapper.get('input[name="display_name"]').attributes('autocomplete')).toBe('name')
    const field = wrapper.get('input[name="password"]')
    expect(field.attributes('type')).toBe('password')
    expect(field.attributes('autocomplete')).toBe('new-password')
    expect(field.attributes('maxlength')).toBeUndefined()
    expect(describedBy(wrapper, 'password')).toEqual([hint])
    for (const name of ['email', 'display_name', 'password']) {
      const id = wrapper.get(`input[name="${name}"]`).attributes('id')
      expect(wrapper.find(`label[for="${id}"]`).exists()).toBe(true)
    }
  })

  it('creates the account, signs the holder in and opens the start page', async () => {
    const { wrapper, router, session, fetch } = await opened()

    await fillAndSubmit(wrapper)

    expect(await requestBody(fetch, '/api/v1/links/complete')).toEqual({
      token,
      display_name: 'Ada Admin',
      password,
    })
    expect(session.isSignedIn.value).toBe(true)
    expect(router.currentRoute.value.name).toBe('home')
  })

  it('says so when the account cannot be read afterwards, and tries again', async () => {
    let failing = true
    const { wrapper, router } = await opened({
      me: () => (failing ? problem(500, 'internal_error') : meResponse()),
    })

    await fillAndSubmit(wrapper)

    expect(wrapper.get('h2').text()).toBe('Your account is ready')
    expect(wrapper.get('[role="alert"]').text()).toBe(
      'You are signed in, but your account could not be loaded.',
    )
    expect(wrapper.find('form').exists()).toBe(false)

    failing = false
    await wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(router.currentRoute.value.name).toBe('home')
  })

  it.each([
    ['an expired, used or unknown link', () => problem(410, 'link_gone')],
    [
      'a token the service does not accept',
      () => problemWithFields([{ field: 'token', message: 'Use at least 43 characters.' }]),
    ],
  ])('gives one message with what to do next for %s', async (_, inspect) => {
    const { wrapper } = await opened({ inspect })

    expect(wrapper.get('h2').text()).toBe('This link cannot be used')
    expect(wrapper.get('[role="alert"]').text()).toContain('Ask for a new one')
    expect(wrapper.find('form').exists()).toBe(false)
    expect(wrapper.get('a[href="/sign-in"]').text()).toBe('Go to sign in')
  })

  it('refuses a page opened without a token without asking the service', async () => {
    const { wrapper, fetch } = await opened({ fragment: '' })

    expect(wrapper.get('[role="alert"]').text()).toContain('Ask for a new one')
    expect(requested(fetch)).not.toContain('POST /api/v1/links/inspect')
  })

  it('gives the same message when the link turns out used, with the focus on the heading', async () => {
    const { wrapper } = await opened({ complete: () => problem(410, 'link_gone') })

    await fillAndSubmit(wrapper)

    expect(wrapper.get('[role="alert"]').text()).toContain('Ask for a new one')
    expect(wrapper.find('form').exists()).toBe(false)
    expect(document.activeElement).toBe(wrapper.get('h2').element)
  })

  it.each([
    ['the service fails', () => problem(500, 'internal_error')],
    [
      'the service cannot be reached',
      () => {
        throw new TypeError('network down')
      },
    ],
  ])('offers another check of the link when %s', async (_, failure) => {
    let failing = true
    const { wrapper } = await opened({ inspect: () => (failing ? failure() : openLink()) })

    expect(wrapper.get('h2').text()).toBe('This link could not be checked')
    expect(wrapper.find('form').exists()).toBe(false)

    failing = false
    await wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('form').exists()).toBe(true)
  })

  it.each([
    ['weak_password', 'password', 'The password is too common; choose another.'],
    ['invalid_display_name', 'display_name', 'Enter a name of 1 to 80 characters.'],
  ])('ties a refusal with %s to its field', async (code, name, detail) => {
    const { wrapper } = await opened({ complete: () => problem(422, code, detail) })

    await fillAndSubmit(wrapper)

    const field = wrapper.get(`input[name="${name}"]`)
    expect(field.attributes('aria-invalid')).toBe('true')
    expect(describedBy(wrapper, name)[0]).toBe(detail)
    expect(document.activeElement).toBe(field.element)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    // The rules stay in sight.
    expect(describedBy(wrapper, 'password').at(-1)).toBe(hint)
  })

  it('ties what the request validation refuses to the fields, the first one with the focus', async () => {
    const { wrapper } = await opened({
      complete: () =>
        problemWithFields([
          { field: 'password', message: 'Use at least 12 characters.' },
          { field: 'display_name', message: 'This field is required.' },
        ]),
    })

    await fillAndSubmit(wrapper, '', 'short')

    expect(describedBy(wrapper, 'display_name')).toEqual(['This field is required.'])
    expect(describedBy(wrapper, 'password')).toEqual(['Use at least 12 characters.', hint])
    expect(document.activeElement).toBe(wrapper.get('input[name="display_name"]').element)
  })

  it.each([
    [409, 'email_taken', 'An account with this email already exists.'],
    [500, 'internal_error', 'Something went wrong on the server. Try again.'],
  ])('keeps the form and says so after %i %s', async (status, code, message) => {
    const { wrapper } = await opened({
      complete: () => problem(status, code, status < 500 ? message : 'hidden'),
    })

    await fillAndSubmit(wrapper)

    expect(wrapper.get('[role="alert"]').text()).toBe(message)
    expect(wrapper.find('form').exists()).toBe(true)
  })

  it('says when to try again when the service is busy', async () => {
    const { wrapper } = await opened({
      complete: () => {
        const response = problem(503, 'busy')
        response.headers.set('retry-after', '10')

        return response
      },
    })

    await fillAndSubmit(wrapper)

    expect(wrapper.get('[role="alert"]').text()).toBe(
      'The service is busy right now. Try again in 10 seconds.',
    )
  })

  it('leaves a signed-in user signed in, and the link unused', async () => {
    const { wrapper, session, fetch } = await opened({ signedIn: true })

    expect(wrapper.get('h2').text()).toBe('Someone is already signed in')
    expect(wrapper.get('[role="alert"]').text()).toContain('admin@example.com')
    expect(wrapper.get('[role="alert"]').text()).toContain('Sign out first')
    expect(wrapper.find('form').exists()).toBe(false)
    expect(wrapper.get('a[href="/"]').text()).toBe('Go to ToneSmith')
    expect(requested(fetch)).toEqual(['GET /api/v1/me'])
    expect(session.isSignedIn.value).toBe(true)
    expect(window.location.hash).toBe('')
  })

  it('says the same when somebody signed in meanwhile, in another tab', async () => {
    const { wrapper } = await opened({ complete: () => problem(409, 'signed_in') })

    await fillAndSubmit(wrapper)

    expect(wrapper.get('h2').text()).toBe('Someone is already signed in')
    expect(wrapper.find('form').exists()).toBe(false)
  })

  const openResetLink = () =>
    Response.json({
      id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa',
      purpose: 'reset',
      email: 'ada@example.com',
      expires_at: '2026-12-10T00:00:00Z',
    })

  async function setPassword(wrapper: Opened['wrapper'], secret = password) {
    await wrapper.get('input[name="password"]').setValue(secret)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
  }

  it('asks only for a new password for a reset link', async () => {
    const { wrapper } = await opened({ inspect: openResetLink })

    expect(wrapper.get('h2').text()).toBe('Choose a new password')
    expect(wrapper.get<HTMLInputElement>('input[name="email"]').element.value).toBe(
      'ada@example.com',
    )
    expect(wrapper.find('input[name="display_name"]').exists()).toBe(false)
    const id = wrapper.get('input[name="password"]').attributes('id')
    expect(wrapper.get(`label[for="${id}"]`).text()).toContain('New password')
    expect(describedBy(wrapper, 'password')).toEqual([hint])
    expect(wrapper.get('button[type="submit"]').text()).toBe('Set password')
  })

  it('sets the new password, signs the holder in and opens the start page', async () => {
    const { wrapper, router, session, fetch } = await opened({ inspect: openResetLink })

    await setPassword(wrapper)

    expect(await requestBody(fetch, '/api/v1/links/complete')).toEqual({ token, password })
    expect(session.isSignedIn.value).toBe(true)
    expect(router.currentRoute.value.name).toBe('home')
  })

  it('says that the password is set when the account cannot be read afterwards', async () => {
    const { wrapper } = await opened({
      inspect: openResetLink,
      me: () => problem(500, 'internal_error'),
    })

    await setPassword(wrapper)

    expect(wrapper.get('h2').text()).toBe('Your password is set')
  })

  it('ties a refused new password to its field', async () => {
    const detail = 'The password is too common; choose another.'
    const { wrapper } = await opened({
      inspect: openResetLink,
      complete: () => problem(422, 'weak_password', detail),
    })

    await setPassword(wrapper)

    const field = wrapper.get('input[name="password"]')
    expect(describedBy(wrapper, 'password')[0]).toBe(detail)
    expect(document.activeElement).toBe(field.element)
  })
})

describe('a reset link for an account with an authenticator app', () => {
  const reset = () =>
    Response.json({
      id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa',
      purpose: 'reset',
      email: 'admin@example.com',
      expires_at: '2026-12-10T00:00:00Z',
    })

  // toCode opens the link and sets the new password, after which the code is asked for.
  async function toCode(code: () => Response) {
    const page = await opened({
      inspect: reset,
      complete: () => Response.json({ next: 'code' }),
      code,
    })
    await page.wrapper.get('input[name="password"]').setValue(password)
    await page.wrapper.get('form').trigger('submit')
    await flushPromises()

    return page
  }

  async function giveCode(page: Opened) {
    await page.wrapper.get('input[name="code"]').setValue('123456')
    await page.wrapper.get('form').trigger('submit')
    await flushPromises()
  }

  it('asks for the code, with the password gone, and signs in with it', async () => {
    const page = await toCode(() =>
      Response.json({ recovery_code_used: false, recovery_codes_left: 8 }),
    )

    expect(page.wrapper.get('h2').text()).toBe('Enter your code')
    expect(page.wrapper.text()).toContain('Your new password is set.')
    expect(page.wrapper.find('input[type="password"]').exists()).toBe(false)
    expect(document.activeElement).toBe(page.wrapper.get('input[name="code"]').element)

    await giveCode(page)

    expect(page.session.isSignedIn.value).toBe(true)
    expect(page.router.currentRoute.value.fullPath).toBe('/')
  })

  it('leads to the sign-in page when the step has expired, as the link is used up', async () => {
    const page = await toCode(() => problem(401, 'sign_in_expired', 'The sign-in is over.'))

    await giveCode(page)

    expect(page.wrapper.get('h2').text()).toBe('Your password is set')
    expect(page.wrapper.get('[role="alert"]').text()).toContain('Sign in with the new password')
    expect(page.wrapper.find('input').exists()).toBe(false)
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
    expect(page.wrapper.get('a').attributes('href')).toBe('/sign-in')
  })

  it('is signed in before Continue after a recovery code, so leaving opens the app', async () => {
    const page = await toCode(() =>
      Response.json({ recovery_code_used: true, recovery_codes_left: 7 }),
    )

    await giveCode(page)

    expect(page.wrapper.text()).toContain('7 recovery codes left')
    expect(page.session.isSignedIn.value).toBe(true)
    await page.router.push('/')
    expect(page.router.currentRoute.value.name).toBe('home')
  })

  it.each([
    ['on Continue', false],
    ['as the code is accepted and on Continue', true],
  ])('does not take a failed read of the account %s for a sign-out', async (_, atOnce) => {
    let broken = atOnce
    const page = await opened({
      inspect: reset,
      complete: () => Response.json({ next: 'code' }),
      code: () => Response.json({ recovery_code_used: true, recovery_codes_left: 7 }),
      me: () => (broken ? problem(500, 'internal_error') : meResponse()),
    })
    await page.wrapper.get('input[name="password"]').setValue(password)
    await page.wrapper.get('form').trigger('submit')
    await flushPromises()
    await giveCode(page)
    expect(page.wrapper.text()).toContain('7 recovery codes left')

    broken = true
    const press = async (name: string) => {
      await page.wrapper
        .findAll('button')
        .find((button) => button.text() === name)!
        .trigger('click')
      await flushPromises()
    }
    await press('Continue')

    expect(page.wrapper.text()).toContain('your account could not be loaded')
    expect(page.wrapper.text()).not.toContain('took too long or was ended')
    // The step is hidden and kept: nothing took it for the end of the sign-in.
    expect(page.wrapper.findComponent(CodeStep).exists()).toBe(true)
    expect(page.wrapper.get('h2').text()).toBe('Your password is set')
    broken = false
    await press('Try again')
    expect(page.router.currentRoute.value.name).toBe('home')
  })
})

describe('a reset link for an account with passkeys', () => {
  const passkey = {
    id: '0192f3a0-1c1e-7000-8000-00000000000a',
    name: 'Old phone',
    created_at: '2026-12-01T08:00:00Z',
    last_used_at: null,
  }
  const security = () =>
    Response.json({
      authenticator: null,
      passkeys: [passkey],
      passkeys_available: true,
      password_removable: true,
    })
  const reset = () =>
    Response.json({
      id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa',
      purpose: 'reset',
      email: 'admin@example.com',
      expires_at: '2026-12-10T00:00:00Z',
    })
  const me = () => meResponse({ has_passkey: true })

  async function setPassword(page: Opened) {
    await page.wrapper.get('input[name="password"]').setValue(password)
    await page.wrapper.get('form').trigger('submit')
    await flushPromises()
  }

  const press = async (page: Opened, name: string) => {
    await page.wrapper
      .findAll('button')
      .find((button) => button.text() === name)!
      .trigger('click')
    await flushPromises()
  }

  // theRemaining expects the page to show the passkeys that the reset has left.
  function theRemaining(page: Opened) {
    expect(page.wrapper.get('h2').text()).toBe('Your password is set')
    expect(page.wrapper.findAll('li').map((item) => item.text())).toEqual([
      expect.stringContaining('Old phone'),
    ])
    expect(page.wrapper.text()).toContain('can still sign in to your account')
    expect(page.wrapper.get('a').attributes('href')).toBe('/settings/security')
    expect(page.router.currentRoute.value.name).toBe('link-complete')
  }

  it('shows the passkeys that remain before it goes on', async () => {
    const page = await opened({ inspect: reset, me, security })

    await setPassword(page)

    theRemaining(page)
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)

    await press(page, 'Continue')

    expect(page.router.currentRoute.value.name).toBe('home')
  })

  it('shows them after the code of the authenticator app too', async () => {
    const page = await opened({
      inspect: reset,
      me,
      security,
      complete: () => Response.json({ next: 'code' }),
      code: () => Response.json({ recovery_code_used: false, recovery_codes_left: 8 }),
    })
    await setPassword(page)

    await page.wrapper.get('input[name="code"]').setValue('123456')
    await page.wrapper.get('form').trigger('submit')
    await flushPromises()

    theRemaining(page)
    expect(document.activeElement).toBe(page.wrapper.get('h2').element)
  })

  it('shows them when the account could first not be read', async () => {
    let broken = true
    const page = await opened({
      inspect: reset,
      security,
      me: () => (broken ? problem(500, 'internal_error') : me()),
    })
    await setPassword(page)

    broken = false
    await press(page, 'Try again')

    theRemaining(page)
  })

  it('leads to sign in when the session has ended before the passkeys are read', async () => {
    let ended = false
    const page = await opened({
      inspect: reset,
      me: () => (ended ? problem(401, 'unauthenticated') : me()),
      security: () => {
        ended = true

        return problem(401, 'unauthenticated')
      },
    })

    await setPassword(page)

    expect(page.router.currentRoute.value.name).toBe('sign-in')
  })

  it('offers another try when the passkeys cannot be loaded', async () => {
    let broken = true
    const page = await opened({
      inspect: reset,
      me,
      security: () => (broken ? problem(500, 'internal_error') : security()),
    })
    await setPassword(page)
    expect(page.wrapper.get('[role="alert"]').text()).toBe(
      'Your other ways to sign in could not be loaded.',
    )

    broken = false
    await press(page, 'Try again')

    theRemaining(page)
  })

  it('does not say that these can sign in when another try finds nothing', async () => {
    let broken = true
    const page = await opened({
      inspect: reset,
      me,
      security: () =>
        broken
          ? problem(500, 'internal_error')
          : Response.json({
              authenticator: null,
              passkeys: [],
              passkeys_available: true,
              password_removable: false,
            }),
    })
    await setPassword(page)

    broken = false
    await press(page, 'Try again')

    expect(page.wrapper.text()).toContain('No passkey or linked identity can sign in')
    expect(page.wrapper.text()).not.toContain('These can still sign in')
  })
})

const linkOf = (purpose: 'setup' | 'invite' | 'reset') => () =>
  Response.json({
    id: '5c1c6a53-8a0e-4a3c-8b64-52f3f0f1d9aa',
    purpose,
    email: 'admin@example.com',
    expires_at: '2026-12-10T00:00:00Z',
  })

const offering =
  (password_sign_in: boolean, providers = [{ slug: 'acme-id', display_name: 'Acme ID' }]) =>
  () =>
    Response.json({ password_sign_in, passkeys: true, providers })

const joinLinks = (wrapper: Opened['wrapper']) =>
  wrapper.findAll('a[href^="/auth/oidc/"]').map((link) => [link.text(), link.attributes('href')])

describe('joining through a provider', () => {
  it('is offered with an invite, beside the password', async () => {
    const { wrapper } = await opened({ inspect: linkOf('invite'), offers: offering(true) })

    expect(joinLinks(wrapper)).toEqual([
      ['Join with Acme ID', '/auth/oidc/acme-id/start?intent=invite'],
    ])
    expect(wrapper.find('input[name="password"]').exists()).toBe(true)
  })

  // The browser may have opened another invite since, or forgotten this one.
  it('inspects the link again before it leaves', async () => {
    const { wrapper, fetch, leaveFor } = await opened({
      inspect: linkOf('invite'),
      offers: offering(true),
    })
    const inspected = () =>
      requested(fetch).filter((request) => request === 'POST /api/v1/links/inspect').length
    expect(inspected()).toBe(1)

    await wrapper.get('a[href^="/auth/oidc/"]').trigger('click')
    await flushPromises()

    expect(inspected()).toBe(2)
    expect(leaveFor).toHaveBeenCalledExactlyOnceWith(
      `${window.location.origin}/auth/oidc/acme-id/start?intent=invite`,
    )
  })

  it('does not leave with an invite that is gone meanwhile', async () => {
    let gone = false
    const { wrapper, leaveFor } = await opened({
      inspect: () => (gone ? problem(410, 'link_gone') : linkOf('invite')()),
      offers: offering(true),
    })
    gone = true

    await wrapper.get('a[href^="/auth/oidc/"]').trigger('click')
    await flushPromises()

    expect(leaveFor).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('This link cannot be used')
  })

  it.each(['setup', 'reset'] as const)('is not offered with a %s link', async (purpose) => {
    const { wrapper } = await opened({ inspect: linkOf(purpose), offers: offering(true) })

    expect(joinLinks(wrapper)).toEqual([])
  })

  it('is the only way of an invite while password sign-in is off', async () => {
    const { wrapper } = await opened({ inspect: linkOf('invite'), offers: offering(false) })

    expect(wrapper.find('form').exists()).toBe(false)
    expect(wrapper.text()).toContain('Password sign-in is turned off on this instance.')
    expect(joinLinks(wrapper)).toHaveLength(1)
  })

  it('leaves an invite with whom to ask when there is no provider either', async () => {
    const { wrapper } = await opened({ inspect: linkOf('invite'), offers: offering(false, []) })

    expect(wrapper.find('form').exists()).toBe(false)
    expect(wrapper.text()).toContain('Ask an administrator')
  })

  it('takes the form of a reset link away while password sign-in is off', async () => {
    const { wrapper } = await opened({ inspect: linkOf('reset'), offers: offering(false) })

    expect(wrapper.find('form').exists()).toBe(false)
    expect(wrapper.text()).toContain('a password cannot be set now')
    expect(wrapper.find('a[href="/sign-in"]').exists()).toBe(true)
  })

  it('sets up the first account with a password all the same', async () => {
    const { wrapper } = await opened({ offers: offering(false) })

    expect(wrapper.find('input[name="password"]').exists()).toBe(true)
  })

  it('takes the form away when the server says that password sign-in was turned off', async () => {
    let on = true
    const { wrapper } = await opened({
      inspect: linkOf('invite'),
      offers: () => offering(on)(),
      complete: () => problem(403, 'password_sign_in_off', 'Password sign-in is turned off.'),
    })

    on = false
    await fillAndSubmit(wrapper)

    expect(wrapper.find('form').exists()).toBe(false)
    expect(joinLinks(wrapper)).toHaveLength(1)
    expect(document.activeElement).toBe(wrapper.get('h2').element)
  })

  it('says that the password is off when that ends the step of the code', async () => {
    const { wrapper } = await opened({
      inspect: linkOf('reset'),
      complete: () => Response.json({ next: 'code' }),
      code: () => problem(403, 'password_sign_in_off', 'Password sign-in is turned off.'),
    })
    await wrapper.get('input[name="password"]').setValue(password)
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    await wrapper.get('input[name="code"]').setValue('123456')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(wrapper.get('[role="alert"]').text()).toContain('Password sign-in is turned off')
    expect(wrapper.get('[role="alert"]').text()).not.toContain('Sign in with the new password')
  })

  it('shows after a reset the identities that still sign in', async () => {
    const { wrapper, router } = await opened({
      inspect: linkOf('reset'),
      identities: () =>
        Response.json([
          {
            id: '11111111-1111-4111-8111-111111111111',
            provider_slug: 'acme-id',
            provider_name: 'Acme ID',
            email_hint: '<b>ada</b>@example.com',
            linked_at: '2026-03-01T08:00:00Z',
          },
        ]),
    })

    await wrapper.get('input[name="password"]').setValue(password)
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(router.currentRoute.value.name).toBe('link-complete')
    expect(wrapper.text()).toContain('Acme ID')
    expect(wrapper.text()).toContain('<b>ada</b>@example.com')
    expect(wrapper.find('b').exists()).toBe(false)
    expect(wrapper.find('a[href="/settings/identities"]').exists()).toBe(true)
  })
})

describe('a link page that cannot tell what the instance offers', () => {
  const failing = () => problem(500, 'internal_error')
  const off = () => problem(403, 'password_sign_in_off', 'Password sign-in is turned off.')
  const alerts = (page: Opened) => page.wrapper.findAll('[role="alert"]').map((a) => a.text())

  it('says why a password was refused when the options cannot be read again', async () => {
    let broken = false
    const page = await opened({
      inspect: linkOf('invite'),
      offers: () => (broken ? failing() : offering(true)()),
      complete: off,
    })

    broken = true
    await fillAndSubmit(page.wrapper)

    expect(alerts(page)).toContain('Password sign-in is turned off.')
  })

  it.each(['invite', 'reset'] as const)(
    'says why the form of an %s link went away',
    async (purpose) => {
      let on = true
      const page = await opened({
        inspect: linkOf(purpose),
        offers: () => offering(on)(),
        complete: off,
      })

      on = false
      if (purpose === 'invite') {
        await fillAndSubmit(page.wrapper)
      } else {
        await page.wrapper.get('input[name="password"]').setValue(password)
        await page.wrapper.get('form').trigger('submit')
        await flushPromises()
      }

      expect(page.wrapper.find('form').exists()).toBe(false)
      expect(alerts(page)).toEqual(['Password sign-in is turned off.'])
    },
  )

  it('offers another try for the providers of an invite, beside the password', async () => {
    let broken = true
    const page = await opened({
      inspect: linkOf('invite'),
      offers: () => (broken ? failing() : offering(true)()),
    })
    expect(page.wrapper.text()).toContain('The identity providers could not be loaded.')
    expect(page.wrapper.find('input[name="password"]').exists()).toBe(true)

    broken = false
    await page.wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(joinLinks(page.wrapper)).toHaveLength(1)
  })

  it('keeps checking a second link that was opened while the first waited', async () => {
    let inspected = 0
    let release = () => {}
    const page = await opened({
      // The second link is not answered, so nothing may be shown of it.
      inspect: () => (++inspected === 1 ? linkOf('invite')() : new Promise<Response>(() => {})),
      offers: () =>
        new Promise<Response>((resolve) => {
          release = () => resolve(offering(true)())
        }),
    })
    const first = release

    await page.router.push(`/link#${'B'.repeat(43)}`)
    await flushPromises()
    first()
    await flushPromises()

    expect(inspected).toBe(2)
    expect(page.wrapper.find('form').exists()).toBe(false)
  })

  it('takes the alert away when another try finds password sign-in on', async () => {
    let offers = offering(true)
    const page = await opened({
      inspect: linkOf('invite'),
      offers: () => offers(),
      complete: off,
    })
    offers = failing as ReturnType<typeof offering>
    await fillAndSubmit(page.wrapper)
    expect(alerts(page)).toContain('Password sign-in is turned off.')

    offers = offering(true)
    await page.wrapper.get('[data-action="retry"]').trigger('click')
    await flushPromises()

    expect(alerts(page)).not.toContain('Password sign-in is turned off.')
  })

  it('remembers for the tab that a join was started', async () => {
    window.sessionStorage.clear()
    const page = await opened({ inspect: linkOf('invite'), offers: offering(true) })

    await page.wrapper.get('a[href^="/auth/oidc/"]').trigger('click')

    expect(window.sessionStorage.getItem('tonesmith.joining')).toBe('1')
    expect(page.wrapper.find('.divider').exists()).toBe(false)
  })
})

describe('the look of the page of a one-time link', () => {
  const alert = (variant: 'destructive' | 'warning') => alertVariants({ variant }).split(' ')

  // theLinks expects every link that stands alone to look like a link in text, 44 px high, with the focus of a button.
  function theLinks(page: Opened, count: number) {
    const links = page.wrapper.findAll('a:not([href^="/auth/"])')
    expect(links).toHaveLength(count)
    for (const link of links) {
      expect(link.classes()).toEqual([
        'inline-flex',
        'min-h-11',
        'items-center',
        'text-primary',
        'underline',
        'underline-offset-4',
        ...buttonVariants()
          .split(' ')
          .filter((name) => name.startsWith('focus-visible:')),
      ])
      expect(setTwice(link.attributes('class')!)).toEqual([])
    }
  }

  it('draws the title, the fields, the hint and the main action', async () => {
    const page = await opened({ inspect: linkOf('invite'), offers: offering(true) })

    expect(page.wrapper.get('h2').classes()).toEqual(['title-page'])
    for (const input of page.wrapper.findAll('input')) {
      expect(input.classes()).toEqual(inputClass.split(' '))
    }
    for (const label of page.wrapper.findAll('label')) {
      expect(label.classes()).toEqual(['font-semibold'])
    }
    expect(page.wrapper.get('[data-hint]').classes()).toEqual(['text-sm', 'text-muted-foreground'])
    expect(page.wrapper.get('button').classes()).toEqual(buttonVariants().split(' '))
    expect(daisyClassesIn(page.wrapper.element)).toEqual([])
  })

  it('draws the messages of refused fields in destructive', async () => {
    const page = await opened({
      complete: () =>
        problemWithFields([
          { field: 'display_name', message: 'is required' },
          { field: 'password', message: 'is required' },
        ]),
    })

    await fillAndSubmit(page.wrapper)

    for (const name of ['display_name', 'password']) {
      const id = page.wrapper.get(`input[name="${name}"]`).attributes('aria-describedby')!
      expect(page.wrapper.get(`[id="${id.split(' ')[0]}"]`).classes()).toEqual(['text-destructive'])
    }
    expect(daisyClassesIn(page.wrapper.element)).toEqual([])
  })

  it('draws a failure of the form as a destructive alert', async () => {
    const page = await opened({ complete: () => problem(500, 'internal_error') })

    await fillAndSubmit(page.wrapper)

    expect(page.wrapper.get('[role="alert"]').classes()).toEqual(alert('destructive'))
    expect(daisyClassesIn(page.wrapper.element)).toEqual([])
  })

  it.each([
    ['a link that is gone', { inspect: () => problem(410, 'link_gone') }, 'destructive'],
    ['a browser that is signed in', { signedIn: true }, 'warning'],
    [
      'a reset while password sign-in is off',
      { inspect: linkOf('reset'), offers: offering(false) },
      'warning',
    ],
  ] as const)('draws %s as an alert with a link', async (_, given, variant) => {
    const page = await opened(given)

    expect(page.wrapper.get('[role="alert"]').classes()).toEqual(alert(variant))
    theLinks(page, 1)
    expect(daisyClassesIn(page.wrapper.element)).toEqual([])
  })

  it.each([
    ['sign_in_expired', 401],
    ['password_sign_in_off', 403],
  ])('draws a step of the code that ended with %s as a warning', async (code, status) => {
    const page = await opened({
      inspect: linkOf('reset'),
      complete: () => Response.json({ next: 'code' }),
      code: () => problem(status, code),
    })
    await page.wrapper.get('input[name="password"]').setValue(password)
    await page.wrapper.get('form').trigger('submit')
    await flushPromises()
    await page.wrapper.get('input[name="code"]').setValue('123456')
    await page.wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(page.wrapper.get('[role="alert"]').classes()).toEqual(alert('warning'))
    theLinks(page, 1)
    expect(daisyClassesIn(page.wrapper.element)).toEqual([])
  })

  it('draws what a reset has left as boxes, with the links and the main action', async () => {
    const page = await opened({
      inspect: linkOf('reset'),
      identities: () =>
        Response.json([
          {
            id: '0192f3a0-1c1e-7000-8000-00000000000b',
            provider_name: 'Acme ID',
            email_hint: 'a***@example.com',
            linked_at: '2026-12-01T08:00:00Z',
          },
        ]),
    })
    await page.wrapper.get('input[name="password"]').setValue(password)
    await page.wrapper.get('form').trigger('submit')
    await flushPromises()

    const box = page.wrapper.get('li')
    expect(box.classes()).toEqual(['rounded-lg', 'border', 'border-border', 'p-4'])
    const [name, ...facts] = box.findAll('p')
    expect(name!.classes()).toEqual(['font-semibold', 'break-words'])
    expect(facts).toHaveLength(2)
    for (const fact of facts) {
      expect(fact.classes()).toEqual(expect.arrayContaining(['text-sm', 'text-muted-foreground']))
    }
    theLinks(page, 2)
    expect(page.wrapper.get('button').classes()).toEqual(buttonVariants().split(' '))
    expect(daisyClassesIn(page.wrapper.element)).toEqual([])
  })
})
